package selfupdate

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"testing"
)

type fakeRelease struct {
	version string
	files   map[string][]byte
	// truncate names a file whose response stops halfway through.
	truncate string
	// interruptDuring names a file whose response sends this process SIGINT
	// halfway through, then waits for the request to be cancelled.
	interruptDuring string
}

func fakeBinary(version string) []byte {
	return []byte("#!/bin/sh\necho \"hunkyard " + version + " (2026-12-05, abc1234)\"\n")
}

// newFakeRelease builds a release whose binary prints binaryVersion.
func newFakeRelease(t *testing.T, version, binaryVersion string, storeFormat int, reads []int) *fakeRelease {
	t.Helper()
	return newFakeReleaseWithBinary(t, version, fakeBinary(binaryVersion), storeFormat, reads)
}

func newFakeReleaseWithBinary(t *testing.T, version string, binary []byte, storeFormat int, reads []int) *fakeRelease {
	t.Helper()
	asset := binaryAssetName(runtime.GOOS, runtime.GOARCH)
	manifest, _ := json.Marshal(ReleaseManifest{Version: version, StoreFormat: storeFormat, ReadsStoreFormats: reads, NotesURL: "https://example.invalid/" + version})
	files := map[string][]byte{asset: binary, "release.json": manifest}
	var sums strings.Builder
	for name, data := range files {
		sums.WriteString(sha256Hex(data) + "  " + name + "\n")
	}
	files["checksums.txt"] = []byte(sums.String())
	return &fakeRelease{version: version, files: files}
}

func (f *fakeRelease) serve(t *testing.T) releaseServer {
	t.Helper()
	mux := http.NewServeMux()
	mux.HandleFunc("/latest", func(w http.ResponseWriter, r *http.Request) {
		http.Redirect(w, r, "/tag/"+f.version, http.StatusFound)
	})
	mux.HandleFunc("/tag/", func(w http.ResponseWriter, r *http.Request) {})
	mux.HandleFunc("/download/", func(w http.ResponseWriter, r *http.Request) {
		version, name, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, "/download/"), "/")
		data, ok := f.files[name]
		if version != f.version || !ok {
			http.NotFound(w, r)
			return
		}
		if name == f.interruptDuring {
			w.Header().Set("Content-Length", strconv.Itoa(len(data)))
			_, _ = w.Write(data[:len(data)/2])
			w.(http.Flusher).Flush()
			interruptSelf(t)
			<-r.Context().Done()
			return
		}
		if name == f.truncate {
			w.Header().Set("Content-Length", strconv.Itoa(len(data)))
			_, _ = w.Write(data[:len(data)/2])
			if hijacker, ok := w.(http.Hijacker); ok {
				conn, _, _ := hijacker.Hijack()
				conn.Close()
			}
			return
		}
		_, _ = w.Write(data)
	})
	r, _ := testReleaseServer(t, mux)
	return r
}

func installedBinary(t *testing.T, content string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("fake release binaries are shell scripts")
	}
	binary := filepath.Join(t.TempDir(), "hunkyard")
	if err := os.WriteFile(binary, []byte(content), 0755); err != nil {
		t.Fatal(err)
	}
	return binary
}

func stagingLeft(t *testing.T, dir string) []string {
	t.Helper()
	matches, _ := filepath.Glob(filepath.Join(dir, ".hunkyard-update-*"))
	return matches
}

func prepareAndInstall(t *testing.T, release *fakeRelease, binary string) (func() error, error) {
	t.Helper()
	r := release.serve(t)
	target, err := r.prepareUpdate(context.Background(), release.version, binary)
	if err != nil {
		return nil, err
	}
	return r.installBinary(context.Background(), target)
}

func TestInstallBinaryHappyPath(t *testing.T) {
	binary := installedBinary(t, "old")
	if _, err := prepareAndInstall(t, newFakeRelease(t, "v2.1.0", "v2.1.0", 2, []int{1, 2}), binary); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(binary); string(got) != string(fakeBinary("v2.1.0")) {
		t.Fatalf("binary = %q", got)
	}
	if got, _ := os.ReadFile(previousBinaryPath(binary)); string(got) != "old" {
		t.Fatalf("previous binary = %q", got)
	}
	if info, _ := os.Stat(binary); info.Mode().Perm() != 0755 {
		t.Fatalf("mode = %v", info.Mode())
	}
	if left := stagingLeft(t, filepath.Dir(binary)); len(left) != 0 {
		t.Fatalf("staging left: %v", left)
	}
}

func assertUnchanged(t *testing.T, binary string, err error) {
	t.Helper()
	if err == nil {
		t.Fatal("install succeeded")
	}
	if got, _ := os.ReadFile(binary); string(got) != "old" {
		t.Fatalf("binary changed: %q", got)
	}
	if _, err := os.Lstat(previousBinaryPath(binary)); !os.IsNotExist(err) {
		t.Fatal("previous binary written")
	}
	if left := stagingLeft(t, filepath.Dir(binary)); len(left) != 0 {
		t.Fatalf("staging left: %v", left)
	}
}

func TestInstallBinaryBadChecksum(t *testing.T) {
	binary := installedBinary(t, "old")
	release := newFakeRelease(t, "v2.1.0", "v2.1.0", 2, []int{1, 2})
	release.files[binaryAssetName(runtime.GOOS, runtime.GOARCH)] = fakeBinary("v6.6.6")
	_, err := prepareAndInstall(t, release, binary)
	assertUnchanged(t, binary, err)
	if !strings.Contains(err.Error(), "checksum") {
		t.Fatalf("error = %v", err)
	}
}

func TestInstallBinaryWrongVersion(t *testing.T) {
	binary := installedBinary(t, "old")
	_, err := prepareAndInstall(t, newFakeRelease(t, "v2.1.0", "v2.1.0-rc.1", 2, []int{1, 2}), binary)
	assertUnchanged(t, binary, err)
	if !strings.Contains(err.Error(), "reports") {
		t.Fatalf("error = %v", err)
	}
}

func TestInstallBinaryInterruptedDownload(t *testing.T) {
	binary := installedBinary(t, "old")
	release := newFakeRelease(t, "v2.1.0", "v2.1.0", 2, []int{1, 2})
	release.truncate = binaryAssetName(runtime.GOOS, runtime.GOARCH)
	_, err := prepareAndInstall(t, release, binary)
	assertUnchanged(t, binary, err)
}

func TestInstallBinaryUnwritableDirectory(t *testing.T) {
	binary := installedBinary(t, "old")
	if os.Getuid() == 0 {
		t.Skip("root writes to read-only directories")
	}
	dir := filepath.Dir(binary)
	if err := os.Chmod(dir, 0555); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0755) })
	_, err := prepareAndInstall(t, newFakeRelease(t, "v2.1.0", "v2.1.0", 2, []int{1, 2}), binary)
	assertUnchanged(t, binary, err)
	if !strings.Contains(err.Error(), "cannot write to "+dir) {
		t.Fatalf("error = %v", err)
	}
}

func TestInstallBinaryThroughSymlink(t *testing.T) {
	binary := installedBinary(t, "old")
	link := filepath.Join(t.TempDir(), "hunkyard")
	if err := os.Symlink(binary, link); err != nil {
		t.Fatal(err)
	}
	if _, err := prepareAndInstall(t, newFakeRelease(t, "v2.1.0", "v2.1.0", 2, []int{1, 2}), link); err != nil {
		t.Fatal(err)
	}
	if target, err := os.Readlink(link); err != nil || target != binary {
		t.Fatalf("symlink = %q, %v", target, err)
	}
	if got, _ := os.ReadFile(binary); string(got) != string(fakeBinary("v2.1.0")) {
		t.Fatalf("resolved binary not replaced: %q", got)
	}
}

func TestRollbackPutsPreviousBack(t *testing.T) {
	binary := installedBinary(t, "old")
	rollback, err := prepareAndInstall(t, newFakeRelease(t, "v2.1.0", "v2.1.0", 2, []int{1, 2}), binary)
	if err != nil {
		t.Fatal(err)
	}
	if err := rollback(); err != nil {
		t.Fatal(err)
	}
	if got, _ := os.ReadFile(binary); string(got) != "old" {
		t.Fatalf("binary after rollback = %q", got)
	}
}

func TestPrepareUpdateRequiresManifestChecksum(t *testing.T) {
	binary := installedBinary(t, "old")
	release := newFakeRelease(t, "v2.1.0", "v2.1.0", 2, []int{1, 2})
	release.files["release.json"] = []byte(`{"version":"v2.1.0","store_format":1,"reads_store_formats":[1]}`)
	r := release.serve(t)
	if _, err := r.prepareUpdate(context.Background(), "v2.1.0", binary); err == nil || !strings.Contains(err.Error(), "release.json") {
		t.Fatalf("prepareUpdate = %v", err)
	}
}

func TestPrepareUpdateReadsManifest(t *testing.T) {
	binary := installedBinary(t, "old")
	r := newFakeRelease(t, "v2.1.0", "v2.1.0", 3, []int{2, 3}).serve(t)
	target, err := r.prepareUpdate(context.Background(), "v2.1.0", binary)
	if err != nil {
		t.Fatal(err)
	}
	if target.ToVersion != "v2.1.0" || target.Manifest.StoreFormat != 3 || target.BinaryPath != binary || target.AssetName != binaryAssetName(runtime.GOOS, runtime.GOARCH) {
		t.Fatalf("target = %+v", target)
	}
}

func TestUpdateLockRefusesSecond(t *testing.T) {
	dir := t.TempDir()
	err := withUpdateLock(dir, func() error {
		return withUpdateLock(dir, func() error { return nil })
	})
	lock := filepath.Join(dir, "update.lock")
	if err == nil || !strings.Contains(err.Error(), "Another hunkyard update is running") || !strings.Contains(err.Error(), lock) || !strings.Contains(err.Error(), "run hunkyard update again") {
		t.Fatalf("nested lock: %v", err)
	}
}

func TestRemovePreviousBinary(t *testing.T) {
	binary := installedBinary(t, "new")
	if err := os.WriteFile(previousBinaryPath(binary), []byte("old"), 0755); err != nil {
		t.Fatal(err)
	}
	RemovePreviousBinary(binary)
	if _, err := os.Lstat(previousBinaryPath(binary)); !os.IsNotExist(err) {
		t.Fatal("previous binary kept")
	}
}

func TestInstallSetsAsideAPreviousBinaryThatCannotBeRemoved(t *testing.T) {
	binary := installedBinary(t, string(fakeBinary("v2.0.0")))
	// A kept binary still running on Windows cannot be removed; a non-empty
	// directory in its place cannot be removed either.
	previous := previousBinaryPath(binary)
	if err := os.MkdirAll(filepath.Join(previous, "in-use"), 0700); err != nil {
		t.Fatal(err)
	}
	if _, err := prepareAndInstall(t, newFakeRelease(t, "v2.1.0", "v2.1.0", 2, []int{1, 2}), binary); err != nil {
		t.Fatalf("install with an undeletable kept binary: %v", err)
	}
	if kept, err := os.ReadFile(previous); err != nil || !strings.Contains(string(kept), "v2.0.0") {
		t.Fatalf("kept binary = %q, %v; want the replaced v2.0.0", kept, err)
	}
	retired := retiredBinaries(binary)
	if len(retired) != 1 {
		t.Fatalf("set-aside binaries = %v, want one", retired)
	}
	if err := os.RemoveAll(filepath.Join(retired[0], "in-use")); err != nil {
		t.Fatal(err)
	}
	RemovePreviousBinary(binary)
	if left := retiredBinaries(binary); len(left) != 0 {
		t.Fatalf("set-aside binaries after cleanup = %v", left)
	}
}
