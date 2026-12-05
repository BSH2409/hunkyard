// Package buildinfo holds the values the build stamps into the binary and
// how the running binary was installed.
package buildinfo

import (
	"os"
	"path/filepath"
	"strings"
)

// Stamped by ldflags: -X github.com/BSH2409/hunkyard/internal/buildinfo.Version=…
// Distribution is "release" only in official release binaries
// (`make build-all DISTRIBUTION=release`).
var (
	Version      = "dev"
	Commit       = "unknown"
	Date         = "unknown"
	Distribution string
)

// Install sources. The values are part of the /api/config contract.
const (
	SourceUnknown   = "unknown"
	SourceGoInstall = "go"
	SourceNix       = "nix"
	SourceRelease   = "release"
	SourceCheckout  = "source"
)

var executablePath = os.Executable

// InstallSource reports how the running binary was installed.
func InstallSource() string {
	path, err := executablePath()
	if err != nil {
		return SourceUnknown
	}
	if resolved, err := filepath.EvalSymlinks(path); err == nil {
		path = resolved
	}
	home, _ := os.UserHomeDir()
	return SourceForPath(path, os.Getenv("GOBIN"), os.Getenv("GOPATH"), home, Distribution)
}

// SourceForPath prefers the Nix store, then the release stamp, then a Go bin
// directory (`go install` builds carry no stamp); any other unstamped binary
// was built from a checkout.
func SourceForPath(path, goBin, goPath, home, distribution string) string {
	cleanPath := filepath.Clean(path)
	if strings.HasPrefix(filepath.ToSlash(cleanPath), "/nix/store/") {
		return SourceNix
	}
	if distribution == "release" {
		return SourceRelease
	}
	goBins := []string{goBin}
	if goPath != "" {
		for _, root := range filepath.SplitList(goPath) {
			goBins = append(goBins, filepath.Join(root, "bin"))
		}
	}
	if home != "" {
		goBins = append(goBins, filepath.Join(home, "go", "bin"))
	}
	for _, bin := range goBins {
		if bin != "" && filepath.Dir(cleanPath) == filepath.Clean(bin) {
			return SourceGoInstall
		}
	}
	return SourceCheckout
}
