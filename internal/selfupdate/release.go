// Package selfupdate installs Hunkyard releases in place and keeps the daily
// update check.
package selfupdate

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"path"
	"regexp"
	"strings"

	"github.com/BSH2409/hunkyard/internal/buildinfo"
	"github.com/BSH2409/hunkyard/internal/preferences"
)

const releasesURL = "https://github.com/BSH2409/hunkyard/releases"

var releaseTagPattern = regexp.MustCompile(`^v\d+\.\d+\.\d+([-+][0-9A-Za-z.-]+)?$`)

var sha256Pattern = regexp.MustCompile(`^[0-9a-f]{64}$`)

// releaseServer is where releases are published: baseURL/latest,
// baseURL/tag/<version> and baseURL/download/<version>/<file>.
type releaseServer struct {
	baseURL string
	client  *http.Client
}

func githubReleases() releaseServer {
	return releaseServer{baseURL: releasesURL, client: newAllowlistedClient(releaseHosts, nil)}
}

// ReleaseManifest is a release's release.json.
type ReleaseManifest struct {
	Version           string `json:"version"`
	StoreFormat       int    `json:"store_format"`
	ReadsStoreFormats []int  `json:"reads_store_formats"`
	NotesURL          string `json:"notes_url"`
}

// BuildReleaseManifest describes the running binary, for the release
// workflow's release.json.
func BuildReleaseManifest() ReleaseManifest {
	return ReleaseManifest{
		Version:           buildinfo.Version,
		StoreFormat:       preferences.CurrentStoreFormat,
		ReadsStoreFormats: preferences.ReadableStoreFormats(),
		NotesURL:          releasesURL + "/tag/" + buildinfo.Version,
	}
}

// errReleaseFileMissing reports a file the release server does not have.
var errReleaseFileMissing = errors.New("not found")

// releaseBeforeSelfUpdateError reports a release published before
// `hunkyard update` existed: it has no release.json and no _post-update to
// finish an update, so only install.sh can install it.
type releaseBeforeSelfUpdateError struct{ version string }

func (e *releaseBeforeSelfUpdateError) Error() string {
	return fmt.Sprintf("Hunkyard %s was released before hunkyard update, which cannot install it.", e.version)
}

// manifest describes such a release: every one of them reads and writes
// format 1 stores only.
func (e *releaseBeforeSelfUpdateError) manifest() ReleaseManifest {
	return ReleaseManifest{Version: e.version, StoreFormat: 1, ReadsStoreFormats: []int{1}, NotesURL: releasesURL + "/tag/" + e.version}
}

func installScriptCommand(version string) string {
	return "curl -fsSL https://raw.githubusercontent.com/BSH2409/hunkyard/main/install.sh | HUNKYARD_VERSION=" + version + " bash"
}

// resolveLatestVersion follows baseURL/latest to the newest release's tag
// page, without the rate-limited GitHub API.
func (r releaseServer) resolveLatestVersion(ctx context.Context) (string, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, r.baseURL+"/latest", nil)
	if err != nil {
		return "", err
	}
	response, err := r.client.Do(request)
	if err != nil {
		return "", fmt.Errorf("finding the latest release: %w", err)
	}
	response.Body.Close()
	if response.StatusCode != http.StatusOK {
		return "", fmt.Errorf("finding the latest release: %s", response.Status)
	}
	version := path.Base(response.Request.URL.Path)
	if !releaseTagPattern.MatchString(version) {
		return "", fmt.Errorf("unexpected latest release %q", version)
	}
	return version, nil
}

func (r releaseServer) downloadReleaseFile(ctx context.Context, version, name string, maxBytes int64) ([]byte, error) {
	response, err := r.openReleaseFile(ctx, version, name)
	if err != nil {
		return nil, err
	}
	defer response.Body.Close()
	data, err := io.ReadAll(io.LimitReader(response.Body, maxBytes+1))
	if err != nil {
		return nil, fmt.Errorf("downloading %s: %w", name, err)
	}
	if int64(len(data)) > maxBytes {
		return nil, fmt.Errorf("%s is larger than %d bytes", name, maxBytes)
	}
	return data, nil
}

func (r releaseServer) openReleaseFile(ctx context.Context, version, name string) (*http.Response, error) {
	request, err := http.NewRequestWithContext(ctx, http.MethodGet, r.baseURL+"/download/"+version+"/"+name, nil)
	if err != nil {
		return nil, err
	}
	response, err := r.client.Do(request)
	if err != nil {
		return nil, fmt.Errorf("downloading %s: %w", name, err)
	}
	if response.StatusCode != http.StatusOK {
		response.Body.Close()
		if response.StatusCode == http.StatusNotFound {
			return nil, fmt.Errorf("downloading %s for %s: %w", name, version, errReleaseFileMissing)
		}
		return nil, fmt.Errorf("downloading %s for %s: %s", name, version, response.Status)
	}
	return response, nil
}

func binaryAssetName(goos, goarch string) string {
	name := "hunkyard-" + goos + "-" + goarch
	if goos == "windows" {
		name += ".exe"
	}
	return name
}

// parseChecksums reads sha256sum output: "<hex>  <name>" or "<hex> *<name>".
func parseChecksums(data []byte) (map[string]string, error) {
	sums := map[string]string{}
	scanner := bufio.NewScanner(bytes.NewReader(data))
	for scanner.Scan() {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		sum, name, ok := strings.Cut(line, " ")
		name = strings.TrimPrefix(strings.TrimLeft(name, " "), "*")
		if !ok || !sha256Pattern.MatchString(sum) || name == "" {
			return nil, fmt.Errorf("invalid checksums line %q", line)
		}
		if _, seen := sums[name]; seen {
			return nil, fmt.Errorf("checksums list %s twice", name)
		}
		sums[name] = sum
	}
	return sums, scanner.Err()
}
