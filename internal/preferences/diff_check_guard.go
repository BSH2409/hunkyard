package preferences

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"fmt"
	"io"
	"os/exec"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"
)

const (
	previewCommits       = 200
	previewScriptCommits = 40 // a script starts once per commit
	previewSamples       = 5
	previewTimeout       = 30 * time.Second
)

// CheckProposal is a check of the user's own before it is saved: its
// definition, the examples that prove it, and what it would have flagged.
type CheckProposal struct {
	DiffCheck
	Match    []string      `json:"match"`     // "path:content" the check must flag
	NotMatch []string      `json:"not_match"` // "path:content" it must allow
	Preview  *CheckPreview `json:"preview,omitempty"`
}

// CheckPreview is what a check flags among the lines the latest commits
// that touch its files added.
type CheckPreview struct {
	Commits  int           `json:"commits"`
	Lines    int           `json:"lines"`
	Findings int           `json:"findings"`
	Samples  []CheckSample `json:"samples"`
}

// CheckSample is one flagged line of a preview.
type CheckSample struct {
	Commit string `json:"commit"`
	Path   string `json:"path"`
	Line   int    `json:"line"`
	Text   string `json:"text"`
}

func (p CheckProposal) guard(ruleID string) guard {
	return guard{Kind: "diff_check", RuleID: ruleID, Patterns: []string{p.Name}, Match: p.Match, NotMatch: p.NotMatch, Check: &p.DiffCheck}
}

// tested refuses a check that is invalid, has no example of each kind or
// fails one.
func (s *Store) tested(p CheckProposal) error {
	if err := p.validate(); err != nil {
		return err
	}
	if len(p.Match) == 0 || len(p.NotMatch) == 0 {
		return fmt.Errorf("a check needs an example it flags and one it allows, each as path:content")
	}
	if failure := s.exampleFailure(p.guard("")); failure != "" {
		return fmt.Errorf("%s", failure)
	}
	return nil
}

// AddCheck guards ruleID with a check of the user's own.
func (s *Store) AddCheck(ruleID string, p CheckProposal) (guardID string, err error) {
	if err := s.tested(p); err != nil {
		return "", err
	}
	added, err := s.saveGuard(p.guard(ruleID))
	return added.ID, err
}

// withCheckScript stores the script at source, when there is one, for the
// time use needs it; a script no guard names afterwards is dropped.
func (s *Store) withCheckScript(p *CheckProposal, source string, use func() error) error {
	if source == "" {
		return use()
	}
	stored, err := s.storeCheckScript(source)
	if err != nil {
		return err
	}
	defer func() { s.removeUnusedCheckScripts(s.loadGuards()) }()
	p.Script = stored
	return use()
}

// previewGuard is previewCheck for the check of a saved guard.
func (s *Store) previewGuard(id, dir string) (*CheckPreview, error) {
	guards := s.loadGuards()
	index := slices.IndexFunc(guards, func(g guard) bool { return g.ID == id })
	if index < 0 {
		return nil, fmt.Errorf("unknown guard")
	}
	check, known := guards[index].diffCheck()
	if !known {
		return nil, fmt.Errorf("only a diff_check guard has a preview")
	}
	return s.previewCheck(check, dir)
}

// previewCheck runs c over the history of the repository at dir.
func (s *Store) previewCheck(c DiffCheck, dir string) (*CheckPreview, error) {
	ctx, cancel := context.WithTimeout(context.Background(), previewTimeout)
	defer cancel()
	log := historyOf(ctx, c, dir)
	patch, err := log.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := log.Start(); err != nil {
		return nil, err
	}
	history := historyCheck{store: s, check: c, dir: dir, preview: CheckPreview{Samples: []CheckSample{}}}
	readErr := readPatch(patch, history.add, func(line string) {
		if commit, isCommit := strings.CutPrefix(line, "\x01"); isCommit {
			history.finishCommit(ctx)
			history.commit = commit
			history.preview.Commits++
		}
	})
	history.finishCommit(ctx)
	if readErr != nil {
		cancel()
	}
	if logErr := log.Wait(); logErr != nil && readErr == nil {
		readErr = fmt.Errorf("the history of this folder cannot be read: %w", logErr)
	}
	if err := cmp.Or(history.err, readErr); err != nil {
		return nil, err
	}
	return &history.preview, nil
}

// historyOf prints the latest commits that touch c's files as patches, each
// after a line of \x01 and its hash.
func historyOf(ctx context.Context, c DiffCheck, dir string) *exec.Cmd {
	commits := previewCommits
	if c.Script != "" {
		commits = previewScriptCommits
	}
	args := append([]string{"-C", dir, "-c", "core.quotepath=off", "log", "-p", "--no-merges", "--format=%x01%h", "-n", strconv.Itoa(commits)}, plainDiff...)
	args = append(args, "--")
	for _, glob := range c.Files {
		if !strings.Contains(glob, "/") {
			glob = "**/" + glob
		}
		args = append(args, ":(top,glob)"+glob)
	}
	return exec.CommandContext(ctx, "git", args...)
}

// historyCheck runs a check commit by commit; files are what the commit
// being read adds.
type historyCheck struct {
	store   *Store
	check   DiffCheck
	dir     string
	commit  string
	files   []ChangedFile
	preview CheckPreview
	err     error
}

func (h *historyCheck) add(line AddedLine) {
	if len(h.files) == 0 || h.files[len(h.files)-1].Path != line.Path {
		h.files = append(h.files, ChangedFile{Path: line.Path})
	}
	last := &h.files[len(h.files)-1]
	last.Added = append(last.Added, line)
	h.preview.Lines++
}

func (h *historyCheck) finishCommit(ctx context.Context) {
	if len(h.files) == 0 || h.err != nil {
		return
	}
	if h.check.Script != "" {
		if h.err = readCommitted(ctx, h.dir, h.commit, h.files); h.err != nil {
			return
		}
	}
	var findings []lineFinding
	findings, h.err = h.store.runCheck(h.check, h.files)
	h.preview.Findings += len(findings)
	for _, finding := range findings[:min(len(findings), previewSamples-len(h.preview.Samples))] {
		h.preview.Samples = append(h.preview.Samples, CheckSample{Commit: h.commit, Path: finding.line.Path, Line: finding.line.Number, Text: truncate(strings.TrimSpace(finding.line.Text), 160)})
	}
	h.files = nil
}

// readCommitted fills in the content files had at commit.
func readCommitted(ctx context.Context, dir, commit string, files []ChangedFile) error {
	var names bytes.Buffer
	for _, file := range files {
		fmt.Fprintf(&names, "%s:%s\n", commit, path.Clean(file.Path))
	}
	command := exec.CommandContext(ctx, "git", "-C", dir, "cat-file", "--batch")
	command.Stdin = &names
	output, err := command.Output()
	if err != nil {
		return err
	}
	reader := bufio.NewReader(bytes.NewReader(output))
	for i := range files {
		header, err := reader.ReadString('\n')
		if err != nil {
			return err
		}
		fields := strings.Fields(header)
		size, err := strconv.Atoi(fields[len(fields)-1])
		if err != nil {
			return fmt.Errorf("%s has no %s", commit, files[i].Path)
		}
		content := make([]byte, size+1)
		if _, err := io.ReadFull(reader, content); err != nil {
			return err
		}
		files[i].Content = string(content[:size])
	}
	return nil
}
