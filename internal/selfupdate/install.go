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
	if err := os.Remove(previous); err != nil && !os.IsNotExist(err) {
		return nil, fmt.Errorf("removing %s from an earlier update: %w", previous, err)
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

// RemovePreviousBinary deletes the binary an earlier update kept. Windows
// keeps the file locked while that update's process runs, so this happens on
// a later run.
func RemovePreviousBinary(binaryPath string) {
	if resolved, err := filepath.EvalSymlinks(binaryPath); err == nil {
		binaryPath = resolved
	}
	_ = os.Remove(previousBinaryPath(binaryPath))
}

// withUpdateLock runs fn while holding lockDir/update.lock, refusing when
// another update holds it.
func withUpdateLock(lockDir string, fn func() error) error {
	if err := os.MkdirAll(lockDir, 0700); err != nil {
		return err
	}
	file, err := os.OpenFile(filepath.Join(lockDir, "update.lock"), os.O_RDWR|os.O_CREATE, 0600)
	if err != nil {
		return err
	}
	defer file.Close()
	if err := lockFile(file); err != nil {
		return errors.New("another update is running")
	}
	defer unlockFile(file)
	return fn()
}
