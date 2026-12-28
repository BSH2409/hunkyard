package session

import (
	"errors"
	"log"
	"slices"
	"time"

	"github.com/BSH2409/hunkyard/internal/preferences"
)

type RuleChecker func(files []preferences.ChangedFile) []preferences.DiffFinding

var (
	ErrInvalidVerdict  = errors.New("verdict must be confirmed or dismissed")
	ErrCommentNotFound = errors.New("comment not found")
	ErrNotRuleFinding  = errors.New("comment is not a rule finding")
)

func (s *Session) SetRuleChecker(fn RuleChecker) {
	s.mu.Lock()
	s.ruleChecker = fn
	s.mu.Unlock()
}

func (s *Session) SetRuleVerdictRecorder(fn func(ruleID, verdict string) error) {
	s.mu.Lock()
	s.ruleVerdictRecorder = fn
	s.mu.Unlock()
}

func (s *Session) RunRuleChecks() ReplaceResult {
	s.mu.RLock()
	checker, listed := s.ruleChecker, slices.Clone(s.Files)
	s.mu.RUnlock()
	if checker == nil {
		return ReplaceResult{}
	}
	_ = s.loadWithOneDiff(listed)
	for _, f := range listed {
		if err := s.ensureFileLoaded(f); err != nil {
			log.Printf("Warning: rule checks skip %s: %v", f.Path, err)
		}
	}
	s.mu.RLock()
	var files []preferences.ChangedFile
	for _, f := range s.Files {
		changed := preferences.ChangedFile{Path: f.Path, Content: f.Content}
		for _, h := range f.DiffHunks {
			for _, l := range h.Lines {
				if l.Type == "add" && l.NewNum > 0 {
					changed.Added = append(changed.Added, preferences.AddedLine{Path: f.Path, Number: l.NewNum, Text: l.Content})
				}
			}
		}
		files = append(files, changed)
	}
	s.mu.RUnlock()
	findings := checker(files)
	incoming := make([]MachineComment, 0, len(findings))
	for _, f := range findings {
		incoming = append(incoming, MachineComment{Path: f.Path, Line: f.Line, EndLine: f.Line, Body: "Likely violates: " + f.Directive + "\n" + f.Message, Author: "hunkyard", SourceRef: f.RuleID})
	}
	return s.ReplaceMachineComments("rule", "", incoming)
}

func (s *Session) SetRuleVerdict(filePath, id, verdict string) (Comment, error) {
	if verdict != "confirmed" && verdict != "dismissed" {
		return Comment{}, ErrInvalidVerdict
	}
	s.mu.Lock()
	f, i := s.locateFileCommentLocked(filePath, id)
	if f == nil {
		s.mu.Unlock()
		return Comment{}, ErrCommentNotFound
	}
	c := &f.Comments[i]
	if c.Source != "rule" {
		s.mu.Unlock()
		return Comment{}, ErrNotRuleFinding
	}
	c.Verdict = verdict
	c.UpdatedAt = time.Now().UTC().Format(time.RFC3339)
	if verdict == "dismissed" {
		c.Resolved = true
		c.ResolvedRound = s.ReviewRound
	}
	updated := *c
	recorder := s.ruleVerdictRecorder
	s.scheduleWrite()
	s.mu.Unlock()
	if recorder != nil {
		if err := recorder(updated.SourceRef, verdict); err != nil {
			log.Printf("Warning: recording the rule verdict: %v", err)
		}
	}
	s.notify(SSEEvent{Type: "comments-changed"})
	return updated, nil
}
