package buildinfo

import "testing"

func TestInstallationSourceForPath(t *testing.T) {
	tests := []struct {
		name         string
		path         string
		goBin        string
		goPath       string
		home         string
		distribution string
		want         string
	}{
		{"nix store", "/nix/store/hash-hunkyard-0.20.2/bin/hunkyard", "", "", "/home/me", "", SourceNix},
		{"nix path containing opt/hunkyard", "/nix/store/hash/opt/hunkyard/bin/hunkyard", "", "", "/home/me", "", SourceNix},
		{"default Go bin", "/Users/me/go/bin/hunkyard", "", "", "/Users/me", "", SourceGoInstall},
		{"configured Go bin", "/tools/bin/hunkyard", "/tools/bin", "", "/Users/me", "", SourceGoInstall},
		{"GOPATH bin", "/workspace/bin/hunkyard", "", "/workspace", "/Users/me", "", SourceGoInstall},
		{"release binary", "/usr/local/bin/hunkyard", "", "", "/Users/me", "release", SourceRelease},
		{"release binary copied into a Go bin", "/Users/me/go/bin/hunkyard", "", "", "/Users/me", "release", SourceRelease},
		{"built from a checkout", "/home/me/.local/bin/hunkyard", "", "", "/home/me", "", SourceCheckout},
		{"checkout build in an FHS path", "/opt/hunkyard/bin/hunkyard", "", "", "/Users/me", "", SourceCheckout},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := SourceForPath(tt.path, tt.goBin, tt.goPath, tt.home, tt.distribution); got != tt.want {
				t.Errorf("SourceForPath() = %q, want %q", got, tt.want)
			}
		})
	}
}
