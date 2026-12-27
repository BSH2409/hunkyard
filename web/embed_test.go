package webassets

import (
	"io/fs"
	"os"
	"path"
	"strings"
	"testing"
)

// The //go:embed directive in embed.go uses an explicit extension allowlist;
// adding a new asset type without extending that glob compiles fine but 404s at
// runtime.
func TestEmbedCoversAllAssets(t *testing.T) {
	srcFS := os.DirFS(".")

	err := fs.WalkDir(srcFS, ".", func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if skipDir(p) {
				return fs.SkipDir
			}
			return nil
		}
		if skipFile(p) {
			return nil
		}

		if _, err := FS.Open(p); err != nil {
			t.Errorf("asset %q exists on disk but is not in the embedded FS: %v\n"+
				"add its extension to the //go:embed directive in embed.go", p, err)
		}
		return nil
	})
	if err != nil {
		t.Fatalf("walking web source dir: %v", err)
	}
}

func skipDir(p string) bool {
	return path.Base(p) == "__tests__"
}

func skipFile(p string) bool {
	switch {
	case strings.HasSuffix(p, ".go"):
		return true
	case strings.HasSuffix(p, ".mjs"):
		return true
	default:
		return false
	}
}
