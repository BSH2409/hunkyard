package session

import (
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/BSH2409/hunkyard/internal/atomicfile"
	"github.com/BSH2409/hunkyard/internal/clicmd"
	"github.com/BSH2409/hunkyard/internal/daemon"
	"github.com/BSH2409/hunkyard/internal/picker"

	"golang.org/x/term"
)

// Production wiring for the interactive path; tests replace these.
var (
	selectResumeTarget = picker.Select
	runReviewForResume = RunReview
	// The picker reads keys from stdin and draws on stderr, so both have to be
	// a terminal — `hunkyard resume 2>log` would otherwise type blind.
	canShowPicker = func() bool {
		return term.IsTerminal(int(os.Stdin.Fd())) && term.IsTerminal(int(os.Stderr.Fd()))
	}
	readReviewsDir = os.ReadDir
)

// resumableReview is one review folder under ~/.hunkyard/reviews, whether or not a
// daemon is still serving it.
type resumableReview struct {
	key        string
	cwd        string
	branch     string
	cliArgs    []string
	reviewType string
	origin     string
	unresolved int
	updatedAt  time.Time
	running    bool
	paused     bool   // the daemon paused after idle_pause_minutes (paused.json)
	note       string // why it cannot be resumed; empty when it can
}

// RunResume lists stored reviews and hands the chosen one to RunReview, which
// connects to its daemon or restarts it.
func RunResume(args []string) error {
	listOnly, id, passthrough, err := parseResumeArgs(args)
	if err != nil {
		return err
	}
	if id != "" {
		return runReviewForResume(append(passthrough, "--session", id))
	}

	reviews, err := listResumableReviews()
	if err != nil {
		return err
	}
	if len(reviews) == 0 {
		fmt.Println("No reviews to resume. Run hunkyard in a repository to start one.")
		return nil
	}
	if listOnly {
		printResumableReviews(os.Stdout, reviews)
		return nil
	}
	if !canShowPicker() {
		printResumableReviews(os.Stderr, reviews)
		return clicmd.ExitError{Code: 1, Err: errors.New("hunkyard resume needs a terminal to show the picker; pass a session ID or use --list")}
	}

	// The picker draws on stderr so stdout stays clean for the review output
	// that follows.
	index, err := selectResumeTarget(os.Stdin, os.Stderr, "Resume a review", resumeItems(reviews))
	if err != nil {
		if errors.Is(err, picker.ErrCancelled) {
			return nil
		}
		return err
	}
	return runReviewForResume(append(passthrough, "--session", reviews[index].key))
}

// parseResumeArgs splits out the flags resume handles itself. Everything else
// is forwarded to RunReview, so `hunkyard resume --no-open` works.
func parseResumeArgs(args []string) (listOnly bool, id string, passthrough []string, err error) {
	for _, arg := range args {
		switch {
		case arg == "--list" || arg == "-l":
			listOnly = true
		case daemon.ValidSessionKey(arg):
			if id != "" {
				return false, "", nil, clicmd.Usage("hunkyard resume accepts at most one session ID")
			}
			id = arg
		default:
			passthrough = append(passthrough, arg)
		}
	}
	if listOnly && id != "" {
		return false, "", nil, clicmd.Usage("hunkyard resume --list does not take a session ID")
	}
	return listOnly, id, passthrough, nil
}

// listResumableReviews reads every review folder under ~/.hunkyard/reviews, newest
// first, with the ones that cannot be resumed at the end. Reviews stored
// elsewhere (hunkyard plan, or --output) are not listed: their identity path
// cannot be discovered from the reviews directory.
func listResumableReviews() ([]resumableReview, error) {
	dir, err := daemon.ReviewsDir()
	if err != nil {
		return nil, err
	}
	entries, err := readReviewsDir(dir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil, nil
		}
		return nil, fmt.Errorf("reading reviews directory: %w", err)
	}

	running := runningSessionKeys()
	var reviews []resumableReview
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		key := strings.TrimSuffix(entry.Name(), ".json")
		if !daemon.ValidSessionKey(key) {
			continue
		}
		review, ok := readResumableReview(filepath.Join(dir, entry.Name()), key)
		if !ok {
			continue
		}
		review.running = running[key]
		_, review.paused = ReadPausedMarker(filepath.Join(dir, entry.Name()))
		reviews = append(reviews, review)
	}
	for i := range reviews {
		reviews[i].note = reviews[i].unavailable()
	}
	sort.Slice(reviews, func(i, j int) bool {
		if gone := reviews[j].note != ""; gone != (reviews[i].note != "") {
			return gone
		}
		return reviews[i].updatedAt.After(reviews[j].updatedAt)
	})
	return reviews, nil
}

func runningSessionKeys() map[string]bool {
	_, keys := daemon.ListAllSessions()
	running := make(map[string]bool, len(keys))
	for _, key := range keys {
		running[key] = true
	}
	return running
}

// readResumableReview parses one review folder. Folders without a readable
// review.json (orphaned snapshots, partial writes) are skipped.
func readResumableReview(folder, key string) (resumableReview, bool) {
	reviewPath := ReviewPathsFor(folder).Review
	data, err := atomicfile.ReadFile(reviewPath)
	if err != nil {
		return resumableReview{}, false
	}
	var cj HunkyardJSON
	if err := json.Unmarshal(data, &cj); err != nil {
		return resumableReview{}, false
	}

	unresolved, _ := countComments(cj)
	review := resumableReview{
		key:        key,
		cwd:        cj.CWD,
		branch:     cj.Branch,
		cliArgs:    cj.CliArgs,
		reviewType: cj.ReviewType,
		origin:     cj.Origin,
		unresolved: unresolved,
	}
	if t, err := time.Parse(time.RFC3339, cj.UpdatedAt); err == nil {
		review.updatedAt = t
	} else if info, err := os.Stat(reviewPath); err == nil {
		review.updatedAt = info.ModTime()
	}
	return review, true
}

// label describes what the review covers: the live origin, the PR/range focus,
// the reviewed files, or the branch.
func (r resumableReview) label() string {
	if r.reviewType == "live" || r.reviewType == "preview" {
		if r.origin != "" {
			return r.reviewType + ": " + r.origin
		}
		return r.reviewType
	}
	if len(r.cliArgs) > 0 {
		return strings.Join(r.cliArgs, " ")
	}
	if r.branch != "" {
		return r.branch
	}
	return r.key
}

// title is the label as a person reads it, with commits and paths shortened.
func (r resumableReview) title() string {
	return ReviewTitle(r.label(), r.cwd)
}

// detail is the context after the title in the picker: the project, and what
// is waiting in the review.
func (r resumableReview) detail() string {
	return strings.Join(append([]string{filepath.Base(displayPath(r.cwd))}, r.activity()...), " · ")
}

// activity is how stale the review is, its open comments and its state.
func (r resumableReview) activity() []string {
	var parts []string
	if !r.updatedAt.IsZero() {
		parts = append(parts, HumanizeAge(time.Since(r.updatedAt)))
	}
	if r.unresolved > 0 {
		parts = append(parts, fmt.Sprintf("%d open comment%s", r.unresolved, clicmd.Plural(r.unresolved)))
	}
	if r.running {
		parts = append(parts, "running")
	} else if r.paused {
		parts = append(parts, "paused")
	}
	return parts
}

// unavailable reports why a review cannot be resumed, or "" when it can.
func (r resumableReview) unavailable() string {
	// A running review is reached over HTTP on its existing port, so its
	// directory never has to be re-entered — deleting a worktree out from
	// under a live daemon must not hide the one review guaranteed to work.
	if r.running || r.cwd == "" {
		return ""
	}
	if info, err := os.Stat(r.cwd); err != nil || !info.IsDir() {
		return "directory is gone · " + displayPath(r.cwd)
	}
	return ""
}

func resumeItems(reviews []resumableReview) []picker.Item {
	items := make([]picker.Item, len(reviews))
	for i, review := range reviews {
		items[i] = picker.Item{
			Label:  review.title(),
			Detail: review.detail(),
			Note:   review.note,
		}
	}
	return items
}

// titleColumn is the widest a title may push the next column of a printed list.
const titleColumn = 40

func printResumableReviews(w io.Writer, reviews []resumableReview) {
	available, width := 0, 0
	for _, review := range reviews {
		if review.note == "" {
			available++
		}
		width = max(width, utf8.RuneCountInString(review.title()))
	}
	width = min(width, titleColumn)
	fmt.Fprintf(w, "Reviews you can resume: %d\n", available)
	for i, review := range reviews {
		detail := strings.Join(append(review.activity(), displayPath(review.cwd)), " · ")
		if review.note != "" {
			detail = review.note
			if i == available {
				fmt.Fprintf(w, "\nReviews you cannot resume: %d\n", len(reviews)-available)
			}
		}
		fmt.Fprintf(w, "  %s  %-*s  %s\n", review.key, width, review.title(), detail)
	}
	fmt.Fprintln(w, "\nResume one with: hunkyard resume <id>")
}

// displayPath shortens a home-relative path to ~/… and names the directory a
// review without a recorded cwd will resume in.
func displayPath(path string) string {
	if path == "" {
		return "current directory"
	}
	home, err := os.UserHomeDir()
	if err != nil || home == "" {
		return path
	}
	if rel, err := filepath.Rel(home, path); err == nil && !strings.HasPrefix(rel, "..") {
		return filepath.Join("~", rel)
	}
	return path
}

// HumanizeAge is "3h ago", or "just now" under a minute.
func HumanizeAge(d time.Duration) string {
	switch {
	case d < time.Minute:
		return "just now"
	case d < time.Hour:
		return fmt.Sprintf("%dm ago", int(d.Minutes()))
	case d < 24*time.Hour:
		return fmt.Sprintf("%dh ago", int(d.Hours()))
	default:
		return fmt.Sprintf("%dd ago", int(d.Hours()/24))
	}
}
