package selfupdate

import (
	"testing"
)

func TestBinaryAssetName(t *testing.T) {
	tests := map[[2]string]string{
		{"darwin", "arm64"}:  "hunkyard-darwin-arm64",
		{"darwin", "amd64"}:  "hunkyard-darwin-amd64",
		{"linux", "amd64"}:   "hunkyard-linux-amd64",
		{"linux", "arm64"}:   "hunkyard-linux-arm64",
		{"windows", "amd64"}: "hunkyard-windows-amd64.exe",
		{"windows", "arm64"}: "hunkyard-windows-arm64.exe",
	}
	for platform, want := range tests {
		if got := binaryAssetName(platform[0], platform[1]); got != want {
			t.Errorf("binaryAssetName(%s, %s) = %q, want %q", platform[0], platform[1], got, want)
		}
	}
}

func TestParseChecksums(t *testing.T) {
	sum := "0123456789abcdef0123456789abcdef0123456789abcdef0123456789abcdef"
	got, err := parseChecksums([]byte(sum + "  hunkyard-linux-amd64\n" + sum + " *hunkyard-windows-amd64.exe\n\n"))
	if err != nil {
		t.Fatal(err)
	}
	if got["hunkyard-linux-amd64"] != sum || got["hunkyard-windows-amd64.exe"] != sum || len(got) != 2 {
		t.Fatalf("parseChecksums = %v", got)
	}
	for _, bad := range []string{
		"XYZ  hunkyard-linux-amd64\n",
		sum[:63] + "  hunkyard-linux-amd64\n",
		sum + "\n",
		sum + "  a\n" + sum + "  a\n",
	} {
		if _, err := parseChecksums([]byte(bad)); err == nil {
			t.Errorf("parseChecksums(%q) accepted", bad)
		}
	}
}
