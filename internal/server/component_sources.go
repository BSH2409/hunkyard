package server

import (
	"bytes"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"unicode/utf8"

	"github.com/BSH2409/hunkyard/internal/feedback"
	"github.com/BSH2409/hunkyard/internal/session"
	"github.com/BSH2409/hunkyard/internal/strictjson"
)

const componentSourceManifest = ".hunkyard/component-sources.json"
const maxComponentManifestBytes = 256 << 10
const maxComponentSourceBytes = 1 << 20
const componentSourceContextLines = 6

var componentKeyPattern = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,127}$`)

type componentSources struct {
	root    *os.Root
	entries map[string]struct {
		Path string `json:"path"`
		Line int    `json:"line"`
	}
}

func componentSourcesForReview(sess *session.Session) *componentSources {
	if sess.ReviewType == "live" || sess.ReviewType == "preview" {
		return openComponentSources(sess.RepoRoot)
	}
	return nil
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

type commentWithSourceTargets struct {
	session.Comment
	SourceTargets []string `json:"source_targets,omitempty"`
}

func writeCommentsWithSourceTargets(w http.ResponseWriter, sess *session.Session, comments []session.Comment) {
	sources := componentSourcesForReview(sess)
	if sources == nil {
		writeJSON(w, comments)
		return
	}
	defer sources.root.Close()
	result := make([]commentWithSourceTargets, 0, len(comments))
	for _, c := range comments {
		row := commentWithSourceTargets{Comment: c}
		if c.DOMAnchor != nil && c.DOMAnchor.Area == nil && sources.resolve(c.DOMAnchor.ComponentKey).Path != "" {
			row.SourceTargets = append(row.SourceTargets, "")
		}
		for _, target := range c.AdditionalTargets {
			if sources.resolve(target.DOMAnchor.ComponentKey).Path != "" {
				row.SourceTargets = append(row.SourceTargets, target.ID)
			}
		}
		result = append(result, row)
	}
	writeJSON(w, result)
}

type componentSourceExcerpt struct {
	feedback.ComponentSource
	StartLine int      `json:"start_line"`
	Lines     []string `json:"lines"`
}

func (s *componentSources) excerpt(key string) (componentSourceExcerpt, bool) {
	source := s.resolve(key)
	if source.Path == "" {
		return componentSourceExcerpt{}, false
	}
	file, err := s.root.Open(filepath.FromSlash(source.Path))
	if err != nil {
		return componentSourceExcerpt{}, false
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > maxComponentSourceBytes {
		return componentSourceExcerpt{}, false
	}
	data, err := io.ReadAll(io.LimitReader(file, maxComponentSourceBytes+1))
	if err != nil || len(data) > maxComponentSourceBytes || bytes.IndexByte(data, 0) >= 0 || !utf8.Valid(data) {
		return componentSourceExcerpt{}, false
	}
	excerpt := componentSourceExcerpt{ComponentSource: source, StartLine: max(1, source.Line-componentSourceContextLines)}
	lineNumber := 0
	for line := range bytes.Lines(data) {
		lineNumber++
		if lineNumber-excerpt.Line > componentSourceContextLines {
			break
		}
		if lineNumber >= excerpt.StartLine {
			excerpt.Lines = append(excerpt.Lines, string(bytes.TrimRight(line, "\r\n")))
		}
	}
	return excerpt, lineNumber >= source.Line
}

func (s *Server) handlePinSource(w http.ResponseWriter, r *http.Request, path, id string) {
	if r.Method != http.MethodGet {
		http.Error(w, "Method not allowed", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
	if site := r.Header.Get("Sec-Fetch-Site"); site != "" && site != "same-origin" {
		http.Error(w, "Source is only served to the review origin", http.StatusForbidden)
		return
	}
	sess := s.session.Load()
	key := componentKeyForPin(sess.GetComments(path), id, r.URL.Query().Get("target"))
	if key != "" {
		sources := componentSourcesForReview(sess)
		if sources != nil {
			defer sources.root.Close()
			if excerpt, ok := sources.excerpt(key); ok {
				writeJSON(w, excerpt)
				return
			}
		}
	}
	http.Error(w, "Source is unavailable", http.StatusNotFound)
}

func componentKeyForPin(comments []session.Comment, id, targetID string) string {
	for _, c := range comments {
		if c.ID != id || c.DOMAnchor == nil || c.DOMAnchor.Area != nil {
			continue
		}
		if targetID == "" {
			return c.DOMAnchor.ComponentKey
		}
		for _, target := range c.AdditionalTargets {
			if target.ID == targetID {
				return target.DOMAnchor.ComponentKey
			}
		}
		break
	}
	return ""
}
