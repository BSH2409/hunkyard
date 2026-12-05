package selfupdate

import "testing"

func TestCompareVersions(t *testing.T) {
	tests := []struct {
		a, b string
		want int
	}{
		{"v2.0.0", "v2.1.0", -1},
		{"v2.1.0", "v2.1.0", 0},
		{"v2.1.0-rc.1", "v2.1.0", -1},
		{"v2.1.0-rc.2", "v2.1.0-rc.10", -1},
		{"v2.1.0-alpha", "v2.1.0-alpha.1", -1},
		{"v2.10.0", "v2.9.0", 1},
		{"v3.0.0", "v2.99.99", 1},
		{"v2.1.0+build.5", "v2.1.0", 0},
		{"2.1.0", "v2.1.0", 0},
		{"dev", "v0.0.1", -1},
		{"v0.0.1", "garbage", 1},
		{"dev", "dev", 0},
	}
	for _, tt := range tests {
		if got := compareVersions(tt.a, tt.b); got != tt.want {
			t.Errorf("compareVersions(%q, %q) = %d, want %d", tt.a, tt.b, got, tt.want)
		}
	}
}

func TestIsNewerVersion(t *testing.T) {
	if !IsNewerVersion("v2.1.0", "v2.0.0") || IsNewerVersion("v2.0.0", "v2.0.0") || IsNewerVersion("dev", "v1.0.0") {
		t.Fatal("IsNewerVersion")
	}
}
