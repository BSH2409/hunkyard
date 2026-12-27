package selfupdate

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/BSH2409/hunkyard/internal/buildinfo"
	"github.com/BSH2409/hunkyard/internal/testutil"
)

type updateRun struct {
	code           int
	stdout, stderr string
}

func setRunningVersion(t *testing.T, version string) {
	t.Helper()
	previous := buildinfo.Version
	buildinfo.Version = version
	t.Cleanup(func() { buildinfo.Version = previous })
}

func testEnvironment(t *testing.T, binary string) updateEnvironment {
	t.Helper()
	testutil.SetHome(t, t.TempDir())
	return updateEnvironment{installSource: buildinfo.SourceRelease, binaryPath: binary, lockDir: t.TempDir(), preferencesRoot: t.TempDir()}
}

func writeStoreFormat(t *testing.T, root string, format int) {
	t.Helper()
	dir := filepath.Join(root, "preferences")
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	marker, _ := json.Marshal(map[string]any{"format": format, "written_by": "v2.0.0"})
	if err := os.WriteFile(filepath.Join(dir, "store.json"), marker, 0600); err != nil {
		t.Fatal(err)
	}
}

func runTestUpdate(t *testing.T, r releaseServer, opts UpdateOptions, env updateEnvironment, stdin string) updateRun {
	t.Helper()
	var stdout, stderr bytes.Buffer
	code := r.runUpdate(context.Background(), opts, env, strings.NewReader(stdin), &stdout, &stderr)
	return updateRun{code, stdout.String(), stderr.String()}
}

func TestUpdateRefusesNonRelease(t *testing.T) {
	for source, want := range map[string]string{
		buildinfo.SourceGoInstall: "go install github.com/BSH2409/hunkyard/cmd/hunkyard@latest",
		buildinfo.SourceNix:       "Nix profile or flake",
		buildinfo.SourceCheckout:  `git pull && go build -o "$(command -v hunkyard)" ./cmd/hunkyard`,
	} {
		env := updateEnvironment{installSource: source}
		got := runTestUpdate(t, releaseServer{}, UpdateOptions{}, env, "")
		if got.code != 2 || !strings.Contains(got.stderr, want) {
			t.Errorf("%s: %+v", source, got)
		}
	}
}

func TestUpdateAlreadyCurrent(t *testing.T) {
	setRunningVersion(t, "v2.1.0")
	binary := installedBinary(t, "old")
	r := newFakeRelease(t, "v2.1.0", "v2.1.0", 2, []int{1, 2}).serve(t)
	got := runTestUpdate(t, r, UpdateOptions{}, testEnvironment(t, binary), "")
	if got.code != 0 || !strings.Contains(got.stdout, "Hunkyard v2.1.0 is up to date.") {
		t.Fatalf("%+v", got)
	}
	if data, _ := os.ReadFile(binary); string(data) != "old" {
		t.Fatal("binary replaced")
	}
}

func TestUpdateCheckJSON(t *testing.T) {
	setRunningVersion(t, "v2.0.0")
	binary := installedBinary(t, "old")
	r := newFakeRelease(t, "v2.1.0", "v2.1.0", 2, []int{1, 2}).serve(t)
	got := runTestUpdate(t, r, UpdateOptions{CheckOnly: true, JSON: true}, testEnvironment(t, binary), "")
	var report map[string]any
	if got.code != 0 || json.Unmarshal([]byte(got.stdout), &report) != nil {
		t.Fatalf("%+v", got)
	}
	if report["current"] != "v2.0.0" || report["latest"] != "v2.1.0" || report["update_available"] != true || report["store_format"] != float64(2) || report["notes_url"] != "https://example.invalid/v2.1.0" {
		t.Fatalf("report = %v", report)
	}
	if data, _ := os.ReadFile(binary); string(data) != "old" {
		t.Fatal("--check replaced the binary")
	}
}

func TestUpdateHappyPath(t *testing.T) {
	setRunningVersion(t, "v2.0.0")
	binary := installedBinary(t, "old")
	r := newFakeRelease(t, "v2.1.0", "v2.1.0", 2, []int{1, 2}).serve(t)
	env := testEnvironment(t, binary)
	writeStoreFormat(t, env.preferencesRoot, 2)
	got := runTestUpdate(t, r, UpdateOptions{}, env, "")
	if got.code != 0 || !strings.Contains(got.stdout, "Updating Hunkyard v2.0.0 → v2.1.0") {
		t.Fatalf("%+v", got)
	}
	if data, _ := os.ReadFile(binary); string(data) != string(fakeBinary("v2.1.0")) {
		t.Fatal("binary not replaced")
	}
}

func TestUpdateRefusesStoreDowngrade(t *testing.T) {
	setRunningVersion(t, "v2.1.0")
	binary := installedBinary(t, "old")
	r := newFakeRelease(t, "v1.2.0", "v1.2.0", 1, []int{1}).serve(t)
	env := testEnvironment(t, binary)
	writeStoreFormat(t, env.preferencesRoot, 2)
	backup := filepath.Join(env.preferencesRoot, "preferences", "backups", "20261205T000000Z-format-1")
	if err := os.MkdirAll(backup, 0700); err != nil {
		t.Fatal(err)
	}
	got := runTestUpdate(t, r, UpdateOptions{ToVersion: "v1.2.0", AssumeYes: true}, env, "")
	olderPlace := filepath.Join(env.preferencesRoot, "hunkyard-preferences")
	if got.code != 1 || !strings.Contains(got.stderr, "restore "+backup+" over "+olderPlace) || !strings.Contains(got.stderr, "HUNKYARD_VERSION=v1.2.0") {
		t.Fatalf("%+v", got)
	}
	if data, _ := os.ReadFile(binary); string(data) != "old" {
		t.Fatal("binary replaced")
	}
}

func TestUpdateNeedsYesWithoutTerminal(t *testing.T) {
	setRunningVersion(t, "v2.1.0")
	binary := installedBinary(t, "old")
	r := newFakeRelease(t, "v2.2.0", "v2.2.0", 5, []int{4, 5}).serve(t)
	env := testEnvironment(t, binary)
	writeStoreFormat(t, env.preferencesRoot, 4)
	got := runTestUpdate(t, r, UpdateOptions{}, env, "")
	if got.code != 1 || !strings.Contains(got.stderr, "v2.1.0 cannot read it afterwards") || !strings.Contains(got.stderr, "--yes") {
		t.Fatalf("%+v", got)
	}
	if data, _ := os.ReadFile(binary); string(data) != "old" {
		t.Fatal("binary replaced")
	}
}

func TestUpdateAsksOnTerminal(t *testing.T) {
	setRunningVersion(t, "v2.1.0")
	binary := installedBinary(t, "old")
	r := newFakeRelease(t, "v2.2.0", "v2.2.0", 5, []int{4, 5}).serve(t)
	env := testEnvironment(t, binary)
	env.interactive = true
	writeStoreFormat(t, env.preferencesRoot, 4)
	if got := runTestUpdate(t, r, UpdateOptions{}, env, "n\n"); got.code != 1 {
		t.Fatalf("declined: %+v", got)
	}
	if got := runTestUpdate(t, r, UpdateOptions{}, env, "y\n"); got.code != 0 {
		t.Fatalf("accepted: %+v", got)
	}
}

func TestUpdatePostUpdateFailureRestores(t *testing.T) {
	setRunningVersion(t, "v2.0.0")
	binary := installedBinary(t, "old")
	release := newFakeReleaseWithBinary(t, "v2.1.0", []byte("#!/bin/sh\ncase \"$1\" in --version) echo 'hunkyard v2.1.0';; _post-update) exit 1;; esac\n"), 2, []int{1, 2})
	got := runTestUpdate(t, release.serve(t), UpdateOptions{}, testEnvironment(t, binary), "")
	if got.code != 1 || !strings.Contains(got.stderr, "restored v2.0.0") {
		t.Fatalf("%+v", got)
	}
	if data, _ := os.ReadFile(binary); string(data) != "old" {
		t.Fatalf("binary after failed post-update = %q", data)
	}
}

func TestUpdateNoPromptWhenRunningBinaryReadsTarget(t *testing.T) {
	setRunningVersion(t, "v2.0.0")
	binary := installedBinary(t, "old")
	r := newFakeRelease(t, "v2.1.0", "v2.1.0", 2, []int{1, 2}).serve(t)
	env := testEnvironment(t, binary)
	writeStoreFormat(t, env.preferencesRoot, 1)
	got := runTestUpdate(t, r, UpdateOptions{}, env, "")
	if got.code != 0 || strings.Contains(got.stderr, "cannot read it afterwards") {
		t.Fatalf("%+v", got)
	}
}

func TestUpdateRollbackAfterStoreUpgradeNamesBackup(t *testing.T) {
	setRunningVersion(t, "v2.1.0")
	binary := installedBinary(t, "old")
	env := testEnvironment(t, binary)
	writeStoreFormat(t, env.preferencesRoot, 4)
	store := filepath.Join(env.preferencesRoot, "preferences")
	backup := filepath.Join(store, "backups", "20261205T000000Z-format-4")
	script := "#!/bin/sh\ncase \"$1\" in --version) echo 'hunkyard v2.2.0';;\n_post-update) mkdir -p '" + backup + "'; printf '{\"format\":5,\"written_by\":\"v2.2.0\"}' > '" + store + "/store.json'; exit 1;; esac\n"
	release := newFakeReleaseWithBinary(t, "v2.2.0", []byte(script), 5, []int{4, 5})
	got := runTestUpdate(t, release.serve(t), UpdateOptions{AssumeYes: true}, env, "")
	if got.code != 1 || !strings.Contains(got.stderr, "restored v2.1.0") || !strings.Contains(got.stderr, backup) {
		t.Fatalf("%+v", got)
	}
}

func TestUpdateRefusesSudo(t *testing.T) {
	setRunningVersion(t, "v2.0.0")
	binary := installedBinary(t, "old")
	r := newFakeRelease(t, "v2.1.0", "v2.1.0", 2, []int{1, 2}).serve(t)
	env := testEnvironment(t, binary)
	env.underSudo = true
	got := runTestUpdate(t, r, UpdateOptions{}, env, "")
	if got.code != 1 || !strings.Contains(got.stderr, "HUNKYARD_INSTALL_DIR") {
		t.Fatalf("%+v", got)
	}
	if data, _ := os.ReadFile(binary); string(data) != "old" {
		t.Fatal("binary replaced under sudo")
	}
}

func TestUpdateSurvivesInterrupt(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("sends SIGINT")
	}
	setRunningVersion(t, "v2.0.0")
	binary := installedBinary(t, "old")
	release := newFakeRelease(t, "v2.1.0", "v2.1.0", 2, []int{1, 2})
	release.interruptDuring = binaryAssetName(runtime.GOOS, runtime.GOARCH)
	r := release.serve(t)
	ctx, stop := newUpdateContext()
	defer stop()
	var stdout, stderr bytes.Buffer
	code := r.runUpdate(ctx, UpdateOptions{}, testEnvironment(t, binary), strings.NewReader(""), &stdout, &stderr)
	if code != 1 {
		t.Fatalf("exit %d: %s", code, stderr.String())
	}
	assertUnchanged(t, binary, errors.New("interrupted"))
}

func TestUpdateWithoutStoreSkipsConfirmation(t *testing.T) {
	setRunningVersion(t, "v2.1.0")
	binary := installedBinary(t, "old")
	r := newFakeRelease(t, "v2.2.0", "v2.2.0", 3, []int{2, 3}).serve(t)
	got := runTestUpdate(t, r, UpdateOptions{}, testEnvironment(t, binary), "")
	if got.code != 0 || strings.Contains(got.stderr, "cannot read it afterwards") {
		t.Fatalf("%+v", got)
	}
}

func TestUpdateCheckJSONWhenVersionInstalled(t *testing.T) {
	setRunningVersion(t, "v2.1.0")
	binary := installedBinary(t, "old")
	r := newFakeRelease(t, "v2.1.0", "v2.1.0", 2, []int{1, 2}).serve(t)
	got := runTestUpdate(t, r, UpdateOptions{CheckOnly: true, JSON: true, ToVersion: "v2.1.0"}, testEnvironment(t, binary), "")
	var report map[string]any
	if got.code != 0 || json.Unmarshal([]byte(got.stdout), &report) != nil || report["update_available"] != false || report["latest"] != "v2.1.0" {
		t.Fatalf("%+v", got)
	}
}

func TestUpdateToUnavailableRelease(t *testing.T) {
	setRunningVersion(t, "v2.0.0")
	binary := installedBinary(t, string(fakeBinary("v2.0.0")))
	predates := newFakeRelease(t, "v1.2.0", "v1.2.0", 1, []int{1})
	delete(predates.files, "release.json")
	for _, tc := range []struct {
		name, to string
		release  *fakeRelease
		want     []string
	}{
		{"released before hunkyard update", "v1.2.0", predates, []string{"Hunkyard v1.2.0 was released before hunkyard update", "HUNKYARD_VERSION=v1.2.0"}},
		{"no such release", "v9.9.9", predates, []string{"There is no Hunkyard release v9.9.9"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			run := runTestUpdate(t, tc.release.serve(t), UpdateOptions{ToVersion: tc.to, AssumeYes: true}, testEnvironment(t, binary), "")
			if run.code != 1 || strings.Contains(run.stderr, "404") {
				t.Fatalf("code %d, stderr %q", run.code, run.stderr)
			}
			for _, want := range tc.want {
				if !strings.Contains(run.stderr, want) {
					t.Fatalf("stderr %q lacks %q", run.stderr, want)
				}
			}
		})
	}
}

func TestUpdateToReleaseBeforeSelfUpdateNamesTheStoreBackup(t *testing.T) {
	setRunningVersion(t, "v2.0.0")
	binary := installedBinary(t, string(fakeBinary("v2.0.0")))
	release := newFakeRelease(t, "v1.2.0", "v1.2.0", 1, []int{1})
	delete(release.files, "release.json")
	env := testEnvironment(t, binary)
	writeStoreFormat(t, env.preferencesRoot, 2)
	backup := filepath.Join(env.preferencesRoot, "preferences", "backups", "20261205T000000Z-format-1")
	if err := os.MkdirAll(backup, 0700); err != nil {
		t.Fatal(err)
	}
	run := runTestUpdate(t, release.serve(t), UpdateOptions{ToVersion: "v1.2.0"}, env, "")
	if run.code != 1 || !strings.Contains(run.stderr, "cannot read this preference store") || !strings.Contains(run.stderr, backup) {
		t.Fatalf("code %d, stderr %q", run.code, run.stderr)
	}
}
