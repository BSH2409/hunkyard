package server

import (
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"github.com/BSH2409/hunkyard/internal/feedback"
	"github.com/BSH2409/hunkyard/internal/strictjson"
)

const componentSourceManifest = ".hunkyard/component-sources.json"
const maxComponentManifestBytes = 256 << 10

var componentKeyPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

type componentSources struct {
	root    *os.Root
	entries map[string]struct {
		Path string `json:"path"`
		Line int    `json:"line"`
	}
}

func openComponentSources(repoRoot string) *componentSources {
	root, err := os.OpenRoot(repoRoot)
	if err != nil {
		return nil
	}
	sources := &componentSources{root: root}
	if !sources.loadManifest() {
		_ = root.Close()
		return nil
	}
	return sources
}

func (s *componentSources) loadManifest() bool {
	info, err := s.root.Stat(componentSourceManifest)
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxComponentManifestBytes {
		return false
	}
	file, err := s.root.Open(componentSourceManifest)
	if err != nil {
		return false
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, maxComponentManifestBytes+1))
	return err == nil && len(data) <= maxComponentManifestBytes && strictjson.Decode(data, &s.entries) == nil
}

func (s *componentSources) resolve(key string) feedback.ComponentSource {
	if s == nil || len(key) > 128 || !componentKeyPattern.MatchString(key) {
		return feedback.ComponentSource{}
	}
	entry, ok := s.entries[key]
	if !ok || entry.Line <= 0 || strings.ContainsAny(entry.Path, "\\:\x00\r\n") {
		return feedback.ComponentSource{}
	}
	localPath, err := filepath.Localize(entry.Path)
	if err != nil {
		return feedback.ComponentSource{}
	}
	info, err := s.root.Stat(localPath)
	if err != nil || !info.Mode().IsRegular() {
		return feedback.ComponentSource{}
	}
	return feedback.ComponentSource{Component: key, Path: entry.Path, Line: entry.Line}
}
