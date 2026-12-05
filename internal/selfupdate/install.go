package selfupdate

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"time"

	"github.com/BSH2409/hunkyard/internal/buildinfo"
)

const (
	maxChecksumsBytes = 1 << 20
	maxManifestBytes  = 64 << 10
	maxBinaryBytes    = 200 << 20
)

// updateTarget is a verified-to-exist release and the binary it replaces.
type updateTarget struct {
	FromVersion string
	ToVersion   string
	Manifest    ReleaseManifest
	AssetName   string
	AssetSHA256 string
	BinaryPath  string // symlinks resolved
}

func (r releaseServer) prepareUpdate(ctx context.Context, toVersion, binaryPath string) (updateTarget, error) {
	resolved, err := filepath.EvalSymlinks(binaryPath)
	if err != nil {
		return updateTarget{}, err
	}
	checksums, err := r.downloadReleaseFile(ctx, toVersion, "checksums.txt", maxChecksumsBytes)
	if errors.Is(err, errReleaseFileMissing) {
		return updateTarget{}, fmt.Errorf("There is no Hunkyard release %s. Releases are listed at %s.", toVersion, releasesURL) //nolint:staticcheck // A sentence shown to the user as it is.
	}
	if err != nil {
		return updateTarget{}, err
	}
	sums, err := parseChecksums(checksums)
	if err != nil {
		return updateTarget{}, err
	}
	asset := binaryAssetName(runtime.GOOS, runtime.GOARCH)
	if sums[asset] == "" {
		return updateTarget{}, fmt.Errorf("release %s has no %s", toVersion, asset)
	}
	manifestBytes, err := r.downloadReleaseFile(ctx, toVersion, "release.json", maxManifestBytes)
	if errors.Is(err, errReleaseFileMissing) {
		return updateTarget{}, &releaseBeforeSelfUpdateError{version: toVersion}
	}
	if err != nil {
		return updateTarget{}, err
	}
	if sums["release.json"] == "" || sha256Hex(manifestBytes) != sums["release.json"] {
		return updateTarget{}, fmt.Errorf("release.json for %s does not match checksums.txt", toVersion)
	}
	var manifest ReleaseManifest
	if err := json.Unmarshal(manifestBytes, &manifest); err != nil || manifest.Version != toVersion || manifest.StoreFormat < 1 {
		return updateTarget{}, fmt.Errorf("release.json for %s is invalid", toVersion)
	}
	return updateTarget{FromVersion: buildinfo.Version, ToVersion: toVersion, Manifest: manifest, AssetName: asset, AssetSHA256: sums[asset], BinaryPath: resolved}, nil
}

// installBinary downloads and verifies the release binary beside the
// current one, then swaps it in, keeping the current binary at
// previousBinaryPath. rollback puts that binary back.
func (r releaseServer) installBinary(ctx context.Context, target updateTarget) (rollback func() error, err error) {
	dir := filepath.Dir(target.BinaryPath)
	staged, err := os.CreateTemp(dir, ".hunkyard-update-*")
	if err != nil {
		return nil, fmt.Errorf("cannot write to %s (%w). Reinstall Hunkyard into a folder you own:\n  curl -fsSL https://raw.githubusercontent.com/BSH2409/hunkyard/main/install.sh | HUNKYARD_INSTALL_DIR=\"$HOME/.local/bin\" bash", dir, err)
	}
	stagedPath := staged.Name()
	defer os.Remove(stagedPath)
	err = r.downloadVerified(ctx, target, staged)
	err = errors.Join(err, staged.Close())
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(stagedPath, 0755); err != nil {
		return nil, err
	}
	if err := checkReportedVersion(ctx, stagedPath, target.ToVersion); err != nil {
		return nil, err
	}
	previous := previousBinaryPath(target.BinaryPath)
	if err := clearPreviousBinary(previous); err != nil {
		return nil, err
	}
	if err := swapBinary(stagedPath, target.BinaryPath, previous); err != nil {
		return nil, err
	}
	return func() error { return os.Rename(previous, target.BinaryPath) }, nil
}

// swapBinary puts staged at binary and keeps the replaced file at previous.
// Unix links the old file aside and renames over it in one step, so the path
// always holds a complete binary. Windows cannot replace a running
// executable, so it renames the running file aside first.
func swapBinary(staged, binary, previous string) error {
	if runtime.GOOS == "windows" {
		if err := os.Rename(binary, previous); err != nil {
			return err
		}
		if err := os.Rename(staged, binary); err != nil {
			return errors.Join(err, os.Rename(previous, binary))
		}
		return nil
	}
	if err := os.Link(binary, previous); err != nil {
		return err
	}
	if err := os.Rename(staged, binary); err != nil {
		return errors.Join(err, os.Remove(previous))
	}
	return nil
}

func (r releaseServer) downloadVerified(ctx context.Context, target updateTarget, out io.Writer) error {
	response, err := r.openReleaseFile(ctx, target.ToVersion, target.AssetName)
	if err != nil {
		return err
	}
	defer response.Body.Close()
	hash := sha256.New()
	written, err := io.Copy(io.MultiWriter(out, hash), io.LimitReader(response.Body, maxBinaryBytes+1))
	if err != nil {
		return fmt.Errorf("downloading %s: %w", target.AssetName, err)
	}
	if written > maxBinaryBytes {
		return fmt.Errorf("%s is larger than %d bytes", target.AssetName, maxBinaryBytes)
	}
	if hex.EncodeToString(hash.Sum(nil)) != target.AssetSHA256 {
		return fmt.Errorf("%s does not match its checksum; nothing was installed", target.AssetName)
	}
	return nil
}

func checkReportedVersion(ctx context.Context, binary, version string) error {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	output, err := exec.CommandContext(ctx, binary, "--version").Output()
	if err != nil {
		return fmt.Errorf("the downloaded binary cannot run on this system: %w", err)
	}
	fields := strings.Fields(string(output))
	if len(fields) < 2 || fields[0] != "hunkyard" || fields[1] != version {
		return fmt.Errorf("the downloaded binary reports %q, not hunkyard %s", strings.TrimSpace(firstLine(string(output))), version)
	}
	return nil
}

func sha256Hex(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])
}

func firstLine(text string) string {
	line, _, _ := strings.Cut(text, "\n")
	return line
}

func previousBinaryPath(binaryPath string) string {
	if strings.HasSuffix(binaryPath, ".exe") {
		return strings.TrimSuffix(binaryPath, ".exe") + ".old.exe"
	}
	return binaryPath + ".old"
}

// retiredBinaryPrefix names a kept binary that an update could not remove,
// such as one a running daemon still holds open on Windows.
const retiredBinaryPrefix = ".hunkyard-retired-"

// clearPreviousBinary frees previous for the binary this update replaces. A
// binary kept by an earlier update that is still running cannot be removed
// on Windows, but it can be renamed: it moves aside under
// retiredBinaryPrefix, and a later run removes it.
func clearPreviousBinary(previous string) error {
	removeErr := os.Remove(previous)
	if removeErr == nil || os.IsNotExist(removeErr) {
		return nil
	}
	retired := filepath.Join(filepath.Dir(previous), retiredBinaryPrefix+strconv.FormatInt(time.Now().UnixNano(), 36)+filepath.Ext(previous))
	if err := os.Rename(previous, retired); err != nil {
		return fmt.Errorf("removing %s from an earlier update: %w", previous, errors.Join(removeErr, err))
	}
	return nil
}

// retiredBinaries lists the kept binaries set aside beside binaryPath.
func retiredBinaries(binaryPath string) []string {
	matches, _ := filepath.Glob(filepath.Join(filepath.Dir(binaryPath), retiredBinaryPrefix+"*"))
	return matches
}

// RemovePreviousBinary deletes the binaries earlier updates kept. Windows
// keeps such a file locked while a process runs it, so this happens on a
// later run, and a file still in use stays for the next one.
func RemovePreviousBinary(binaryPath string) {
	if resolved, err := filepath.EvalSymlinks(binaryPath); err == nil {
		binaryPath = resolved
	}
	for _, kept := range append(retiredBinaries(binaryPath), previousBinaryPath(binaryPath)) {
		_ = os.Remove(kept)
	}
}

// withUpdateLock runs fn while holding lockDir/update.lock, refusing when
// another update holds it.
func withUpdateLock(lockDir string, fn func() error) error {
	if err := os.MkdirAll(lockDir, 0700); err != nil {
		return err
	}
	lockPath := filepath.Join(lockDir, "update.lock")
	file, err := os.OpenFile(lockPath, os.O_RDWR|os.O_CREATE, 0600)
	if err != nil {
		return err
	}
	defer file.Close()
	acquired, err := tryLockFile(file)
	if err != nil {
		return fmt.Errorf("locking %s: %w", lockPath, err)
	}
	if !acquired {
		return fmt.Errorf("Another hunkyard update is running (it holds %s). Wait for it to finish, then run hunkyard update again.", lockPath) //nolint:staticcheck // A sentence shown to the user as it is.
	}
	defer unlockFile(file)
	return fn()
}
