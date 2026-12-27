package integrationassets

import (
	"embed"
	"io/fs"
	"strings"
)

//go:embed claude-code/skills codex/skills all:codex/plugin/hunkyard
//go:embed all:claude-code-statusline/.claude-plugin claude-code-statusline/hooks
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

// FS serves the files the binary installs or reads, at paths prefixed with
// "integrations/" as in integrationMap. Plugins Claude Code loads from the
// repository are not embedded.
var FS = prefixFS{prefix: "integrations/", inner: embedded}
