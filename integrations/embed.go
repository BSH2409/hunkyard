package integrationassets

import (
	"bytes"
	"embed"
	"io/fs"
	"strings"
)

//go:embed claude-code/skills codex/skills all:codex/plugin/hunkyard
//go:embed claude-code-tools/.claude-plugin/plugin.json claude-code-tools/hooks
//go:embed claude-code-yard/hooks claude-code-yard/types/index.d.ts
//go:embed prompts/*.md
var embedded embed.FS

type prefixFS struct {
	prefix string
	inner  fs.FS
}

func (p prefixFS) Open(name string) (fs.File, error) {
	rest, ok := strings.CutPrefix(name, p.prefix)
	if !ok {
		return nil, &fs.PathError{Op: "open", Path: name, Err: fs.ErrNotExist}
	}
	return p.inner.Open(rest)
}

func (p prefixFS) ReadFile(name string) ([]byte, error) {
	rest, ok := strings.CutPrefix(name, p.prefix)
	if !ok {
		return nil, &fs.PathError{Op: "read", Path: name, Err: fs.ErrNotExist}
	}
	return fs.ReadFile(p.inner, rest)
}

// Paths are prefixed with "integrations/", matching integrationMap source
// paths.
var FS = prefixFS{prefix: "integrations/", inner: embedded}

// ClaudeTools returns the files of the hunkyard-tools plugin by path. The Yard
// inside it takes that plugin's name: Claude Code lets a plugin write only state
// kept under its own name, which must be a literal in the source.
func ClaudeTools() (map[string][]byte, error) {
	files := map[string][]byte{}
	for source, target := range map[string]string{"claude-code-tools": "", "claude-code-yard": "yard/"} {
		err := fs.WalkDir(embedded, source, func(name string, entry fs.DirEntry, err error) error {
			if err != nil || entry.IsDir() {
				return err
			}
			data, err := embedded.ReadFile(name)
			files[target+strings.TrimPrefix(name, source+"/")] = bytes.ReplaceAll(data, []byte("hunkyard-yard"), []byte("hunkyard-tools"))
			return err
		})
		if err != nil {
			return nil, err
		}
	}
	return files, nil
}
