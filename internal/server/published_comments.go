package server

import (
	"fmt"
	"sort"
	"strings"
	"unicode"

	"github.com/BSH2409/hunkyard/internal/feedback"
	"github.com/BSH2409/hunkyard/internal/session"
)

func (s *Server) publishedComments(reviewComments []session.Comment, fileComments map[string][]session.Comment, files map[string]session.ReviewSnapshotFile, round int, sources *componentSources) []feedback.Comment {
	published := []feedback.Comment{}
	for _, c := range reviewComments {
		published = append(published, s.publishedThread("", c, files, round, sources)...)
	}
	paths := make([]string, 0, len(fileComments))
	for path := range fileComments {
		paths = append(paths, path)
	}
	sort.Strings(paths)
	for _, path := range paths {
		for _, c := range fileComments[path] {
			published = append(published, s.publishedThread(path, c, files, round, sources)...)
		}
	}
	return published
}

func (s *Server) publishedThread(path string, c session.Comment, files map[string]session.ReviewSnapshotFile, round int, sources *componentSources) []feedback.Comment {
	var published []feedback.Comment
	file, exists := files[path]
	parent := feedback.Comment{ID: c.ID, Body: c.Body, Path: path, OldPath: file.OldPath, Scope: c.Scope, Side: c.Side, StartLine: c.StartLine, EndLine: c.EndLine, Quote: c.Quote, Anchor: c.Anchor, HeadSHA: c.HeadSHA, FocusKey: c.FocusKey, ContentID: c.ContentID, ViewID: c.ViewID, Outdated: path != "" && (!exists || (c.ContentID != "" && c.ContentID != file.ContentID)), Label: c.Label, Blocking: c.Blocking, ClaimUnchanged: c.ClaimUnchangedRound > 0 && !c.Resolved, Source: c.Source, SourceRef: c.SourceRef, Verdict: c.Verdict}
	if c.DOMAnchor != nil {
		parent.Path, parent.OldPath, parent.Outdated = "", "", false
		parent.Pin = s.pinContext(c, round, sources)
		parent.RelatedThreadIDs = c.RelatedThreadIDs
		parent.RecordedSteps = c.RecordedSteps
		parent.StepRecordings = c.StepRecordings
		parent.Outdated = parent.Pin.Status == session.PinOutdated
	}
	if c.AuthorKind != "agent" {
		published = append(published, parent)
	}
	for _, reply := range c.Replies {
		// Unmarked legacy replies have no reliable human provenance.
		if reply.AuthorKind != "human" {
			continue
		}
		child := parent
		if parent.Pin != nil && len(parent.Pin.Captures) > 0 {
			pin := *parent.Pin
			pin.Captures = nil
			child.Pin = &pin
		}
		child.ID = "reply:" + c.ID + ":" + reply.ID
		child.ParentID = c.ID
		child.Body = reply.Body
		child.RelatedThreadIDs = nil
		child.RecordedSteps = nil
		child.StepRecordings = nil
		// The reply is the reviewer's own words, even under a tool or
		// rule finding: keep its location, not the finding's provenance.
		child.Source, child.SourceRef, child.Verdict = "", "", ""
		published = append(published, child)
	}
	return published
}

const reviewerEditLineCap = 40

// The host classifies the reviewer's own on-disk edits like any other feedback.
func reviewerEditComments(edits []session.ReviewerEdit, files map[string]session.ReviewSnapshotFile) []feedback.Comment {
	var published []feedback.Comment
	seen := map[string]bool{}
	for _, edit := range edits {
		id := fmt.Sprintf("edit:%s:%d", edit.Path, edit.StartLine)
		if len(id) > 256 || seen[id] {
			continue
		}
		seen[id] = true
		file := files[edit.Path]
		published = append(published, feedback.Comment{ID: id, Body: reviewerEditBody(edit.After), Path: edit.Path, OldPath: file.OldPath, Scope: "edit", StartLine: edit.StartLine, EndLine: edit.EndLine, Quote: cappedLines(edit.Before), ContentID: file.ContentID})
	}
	return published
}

func reviewerEditBody(after []string) string {
	if len(after) == 0 {
		return "Reviewer deleted these lines."
	}
	return "Reviewer edited these lines:\n" + cappedLines(after)
}

// cappedLines joins lines without control characters, keeping the first
// reviewerEditLineCap and counting the rest.
func cappedLines(lines []string) string {
	kept := lines
	if len(kept) > reviewerEditLineCap {
		kept = kept[:reviewerEditLineCap]
	}
	clean := make([]string, len(kept))
	for i, line := range kept {
		clean[i] = strings.Map(func(r rune) rune {
			if r != '\t' && unicode.IsControl(r) {
				return -1
			}
			return r
		}, line)
	}
	text := strings.Join(clean, "\n")
	if more := len(lines) - len(kept); more > 0 {
		text += fmt.Sprintf("\n… %d more lines", more)
	}
	return text
}
