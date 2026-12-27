package hooks

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/BSH2409/hunkyard/internal/prompt"
)

const Subdir = ".hunkyard/hooks"

// Hook script filenames use a leading dot (not colon) for the mode separator,
// mirroring prompt filenames.
const (
	PrefixInline = "inline:"
	PrefixFile   = "file:"
	fileSuffix   = ".sh"
)

type Layer = prompt.Layer

const (
	LayerGlobal  = prompt.LayerGlobal
	LayerProject = prompt.LayerProject
)

type ExecutableCommand struct {
	Kind   string
	Arg    string
	Hook   string
	Source string
	Layer  Layer
}

func Filenames(hook, mode string) []string {
	specific, generic := prompt.ResolveHookKey(hook, mode)
	var out []string
	if specific != generic {
		out = append(out, hookKeyToFilename(specific))
	}
	out = append(out, hookKeyToFilename(generic))
	return out
}

func hookKeyToFilename(key string) string {
	return strings.ReplaceAll(key, ":", ".") + fileSuffix
}

func DiscoverFile(baseDir, hook, mode string, layer Layer) (cmd ExecutableCommand, ok bool) {
	dir := filepath.Join(baseDir, Subdir)
	for _, name := range Filenames(hook, mode) {
		path := filepath.Join(dir, name)
		abs := path
		if a, err := filepath.Abs(path); err == nil {
			abs = a
		}
		if _, err := os.Stat(abs); err != nil {
			continue
		}
		source := string(layer) + ":" + filepath.ToSlash(filepath.Join(Subdir, name))
		return ExecutableCommand{
			Kind:   "file",
			Arg:    abs,
			Hook:   modeSpecificKey(hook, mode),
			Source: source,
			Layer:  layer,
		}, true
	}
	return ExecutableCommand{}, false
}

func modeSpecificKey(hook, mode string) string {
	specific, _ := prompt.ResolveHookKey(hook, mode)
	return specific
}

func LoadCommand(value, baseDir string) (ExecutableCommand, error) {
	switch {
	case strings.HasPrefix(value, PrefixInline):
		return ExecutableCommand{Kind: "inline", Arg: strings.TrimPrefix(value, PrefixInline)}, nil
	case strings.HasPrefix(value, PrefixFile):
		path := strings.TrimPrefix(value, PrefixFile)
		if !filepath.IsAbs(path) {
			path = filepath.Join(baseDir, path)
		}
		abs := path
		if a, err := filepath.Abs(path); err == nil {
			abs = a
		}
		if _, err := os.Stat(abs); err != nil {
			return ExecutableCommand{}, fmt.Errorf("hook script %s: %w", abs, err)
		}
		return ExecutableCommand{Kind: "file", Arg: abs}, nil
	default:
		return ExecutableCommand{}, fmt.Errorf("hook value must start with %q or %q", PrefixInline, PrefixFile)
	}
}

func ResolveFinishCommand(globalHooks, projectHooks map[string]string, projectDir, homeDir, hook, mode string, useProject bool) (*ExecutableCommand, error) {
	if v, key := prompt.LookupPrompt(projectHooks, hook, mode); v != "" && useProject {
		ec, err := LoadCommand(v, projectDir)
		if err != nil {
			return nil, fmt.Errorf("loading project hook %s: %w", key, err)
		}
		ec.Hook = key
		ec.Source = commandSource(string(LayerProject), v)
		ec.Layer = LayerProject
		return &ec, nil
	}
	if v, key := prompt.LookupPrompt(globalHooks, hook, mode); v != "" {
		ec, err := LoadCommand(v, homeDir)
		if err != nil {
			return nil, fmt.Errorf("loading global hook %s: %w", key, err)
		}
		ec.Hook = key
		ec.Source = commandSource(string(LayerGlobal), v)
		ec.Layer = LayerGlobal
		return &ec, nil
	}
	if useProject {
		if ec, ok := DiscoverFile(projectDir, hook, mode, LayerProject); ok {
			return &ec, nil
		}
	}
	if ec, ok := DiscoverFile(homeDir, hook, mode, LayerGlobal); ok {
		return &ec, nil
	}
	return nil, nil
}

func commandSource(layer, value string) string {
	if strings.HasPrefix(value, PrefixFile) {
		return layer + ":" + strings.TrimPrefix(value, PrefixFile)
	}
	return layer + ":inline"
}

// Discovered project hook files and source labels are enumerated by the prompt
// package's trust gate (internal/prompt/trust.go) so that the trust hash
// covers both prompts and hooks without an import cycle (internal/hooks
// imports internal/prompt for resolution helpers).
