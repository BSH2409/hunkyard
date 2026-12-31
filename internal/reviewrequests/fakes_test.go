package reviewrequests

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/BSH2409/hunkyard/internal/config"
)

// The test binary stands in for gh, codex and claude: a fake's folder is first on
// PATH and links to it, and holds what the fake answers.
func TestMain(m *testing.M) {
	command, _ := exec.LookPath(os.Args[0])
	folder := filepath.Dir(command)
	switch filepath.Base(os.Args[0]) {
	case "gh":
		os.Exit(answerAsGitHub(folder, os.Args[1:]))
	case "codex", "claude":
		os.Exit(answerAsAgent(folder, os.Args[1:]))
	}
	os.Exit(m.Run())
}

type fakePull struct {
	Repository, Title, Description, Author, Head, Base, MergeBase string
	Number, Additions                                             int
	CreatedAt, ClosedAt                                           time.Time
	Events                                                        []fakeEvent
	Comments                                                      []fakeComment
	Reviews                                                       []fakeReview
	FailingChecks                                                 []string
}

type fakeEvent struct {
	ID, By, Reviewer string
	At               time.Time
}

type fakeComment struct {
	ID, By, Text string
	At           time.Time
}

type fakeReview struct {
	By, Text, Payload string
	At                time.Time
}

// fakeGitHub is read and written by every gh process of a test.
type fakeGitHub struct {
	Tokens      map[string]string // by login
	Permissions map[string]string // by login; write when missing
	Pulls       []*fakePull
	Failure     string // what every call prints before it fails
	// LosesReviews makes GitHub keep a review and then fail to answer.
	LosesReviews bool
}

type gitHubFolder struct {
	t    *testing.T
	path string
}

func startGitHub(t *testing.T, state fakeGitHub) gitHubFolder {
	t.Helper()
	folder := gitHubFolder{t, fakeCommand(t, "gh")}
	if state.Tokens == nil {
		state.Tokens = map[string]string{"octocat": "token-octocat", "octocat-work": "token-work"}
	}
	folder.change(func(current *fakeGitHub) { *current = state })
	return folder
}

func fakeCommand(t *testing.T, name string) string {
	t.Helper()
	folder := t.TempDir()
	executable, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(executable, filepath.Join(folder, name)); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", folder+string(os.PathListSeparator)+os.Getenv("PATH"))
	return folder
}

func (f gitHubFolder) change(apply func(*fakeGitHub)) {
	f.t.Helper()
	if err := changeGitHub(f.path, apply); err != nil {
		f.t.Fatal(err)
	}
}

func (f gitHubFolder) calls() []string {
	log, _ := os.ReadFile(filepath.Join(f.path, "calls"))
	return strings.FieldsFunc(string(log), func(r rune) bool { return r == '\x00' })
}

func (f gitHubFolder) reviews() []fakeReview {
	var reviews []fakeReview
	f.change(func(state *fakeGitHub) {
		for _, pull := range state.Pulls {
			reviews = append(reviews, pull.Reviews...)
		}
	})
	return reviews
}

func changeGitHub(folder string, apply func(*fakeGitHub)) error {
	unlock, err := config.LockFile(filepath.Join(folder, "lock"))
	if err != nil {
		return err
	}
	defer unlock()
	var state fakeGitHub
	if data, err := os.ReadFile(filepath.Join(folder, "state")); err == nil {
		if err := json.Unmarshal(data, &state); err != nil {
			return err
		}
	}
	apply(&state)
	data, err := json.Marshal(state)
	if err != nil {
		return err
	}
	return os.WriteFile(filepath.Join(folder, "state"), data, 0o600)
}

func answerAsGitHub(folder string, args []string) int {
	token := os.Getenv("GH_TOKEN")
	log, _ := os.OpenFile(filepath.Join(folder, "calls"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	fmt.Fprintf(log, "%s %s\x00", token, strings.Join(args, " "))
	log.Close()
	var input []byte
	if slices.Contains(args, "--input") {
		input, _ = io.ReadAll(os.Stdin)
	}
	code := 0
	err := changeGitHub(folder, func(state *fakeGitHub) {
		var answer any
		var problem string
		switch {
		case state.Failure != "":
			problem = state.Failure
		case args[0] == "auth" && args[1] == "token":
			login := args[slices.Index(args, "--user")+1]
			if token != "" {
				problem = "GH_TOKEN was set"
			} else if state.Tokens[login] == "" {
				problem = "no oauth token found for github.com account " + login
			} else {
				fmt.Println(state.Tokens[login])
				return
			}
		case args[0] != "api":
			problem = "unexpected command"
		case !slices.ContainsFunc(slices.Collect(mapValues(state.Tokens)), func(known string) bool { return known == token }):
			problem = "gh: Bad credentials (HTTP 401)"
		case args[1] == "graphql":
			answer, problem = state.query(args)
		default:
			answer, problem = state.rest(args, input)
		}
		if problem != "" {
			fmt.Fprintln(os.Stderr, problem)
			code = 1
			return
		}
		_ = json.NewEncoder(os.Stdout).Encode(answer)
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		return 1
	}
	return code
}

func mapValues(values map[string]string) func(func(string) bool) {
	return func(yield func(string) bool) {
		for _, value := range values {
			if !yield(value) {
				return
			}
		}
	}
}

func fieldOf(args []string, name string) string {
	for _, arg := range args {
		if value, found := strings.CutPrefix(arg, name+"="); found {
			return value
		}
	}
	return ""
}

func (state *fakeGitHub) query(args []string) (any, string) {
	if strings.Contains(fieldOf(args, "query"), "mutation") {
		return nil, "a mutation"
	}
	if search := fieldOf(args, "search"); search != "" {
		nodes := []any{}
		for _, pull := range state.Pulls {
			if pull.ClosedAt.IsZero() && pull.isFound(search) {
				nodes = append(nodes, pull.node())
			}
		}
		// One result to a page, so that every search needs several.
		page := 0
		_, _ = fmt.Sscan(fieldOf(args, "after"), &page)
		info := map[string]any{"hasNextPage": page+1 < len(nodes), "endCursor": fmt.Sprint(page + 1)}
		if page < len(nodes) {
			nodes = nodes[page : page+1]
		}
		return map[string]any{"data": map[string]any{"search": map[string]any{"nodes": nodes, "pageInfo": info}}}, ""
	}
	for _, pull := range state.Pulls {
		if pull.Repository == fieldOf(args, "owner")+"/"+fieldOf(args, "name") && fmt.Sprint(pull.Number) == fieldOf(args, "number") {
			return map[string]any{"data": map[string]any{"repository": map[string]any{"pullRequest": pull.node()}}}, ""
		}
	}
	return nil, "gh: Could not resolve to a PullRequest"
}

func (pull *fakePull) isFound(search string) bool {
	if login, found := wordAfter(search, "user-review-requested:"); found {
		return slices.ContainsFunc(pull.Events, func(event fakeEvent) bool { return event.Reviewer == login })
	}
	login, _ := wordAfter(search, "mentions:")
	texts := []string{pull.Description}
	for _, comment := range pull.Comments {
		texts = append(texts, comment.Text)
	}
	return strings.Contains(strings.ToLower(strings.Join(texts, "\n")), "@"+login)
}

func wordAfter(text, prefix string) (string, bool) {
	_, rest, found := strings.Cut(text, prefix)
	word, _, _ := strings.Cut(rest, " ")
	return word, found
}

func (pull *fakePull) node() map[string]any {
	events := []any{}
	for _, event := range pull.Events {
		events = append(events, map[string]any{"id": event.ID, "createdAt": event.At, "actor": map[string]any{"login": event.By}, "requestedReviewer": map[string]any{"login": event.Reviewer}})
	}
	checks := []any{map[string]any{"name": "lint", "conclusion": "SUCCESS"}}
	for _, check := range pull.FailingChecks {
		checks = append(checks, map[string]any{"name": check, "conclusion": "FAILURE"})
	}
	node := map[string]any{
		"id": fmt.Sprintf("PR_%d", pull.Number), "number": pull.Number, "title": pull.Title, "body": pull.Description,
		"url":        fmt.Sprintf("https://github.com/%s/pull/%d", pull.Repository, pull.Number),
		"headRefOid": pull.Head, "baseRefOid": pull.Base, "createdAt": pull.CreatedAt, "closedAt": nil, "state": "OPEN",
		"additions": pull.Additions, "deletions": 0,
		"author": map[string]any{"login": pull.Author}, "repository": map[string]any{"nameWithOwner": pull.Repository},
		"timelineItems": map[string]any{"nodes": events},
		"commits":       map[string]any{"nodes": []any{map[string]any{"commit": map[string]any{"statusCheckRollup": map[string]any{"contexts": map[string]any{"nodes": checks}}}}}},
	}
	if !pull.ClosedAt.IsZero() {
		node["closedAt"], node["state"] = pull.ClosedAt, "CLOSED"
	}
	return node
}

func (state *fakeGitHub) rest(args []string, input []byte) (any, string) {
	at := slices.IndexFunc(args, func(arg string) bool { return strings.HasPrefix(arg, "repos/") })
	if at < 0 {
		return nil, "unexpected call"
	}
	address, _, _ := strings.Cut(args[at], "?")
	parts := strings.Split(address, "/")
	repository, rest := parts[1]+"/"+parts[2], parts[3:]
	if rest[0] == "collaborators" {
		permission := state.Permissions[rest[1]]
		if permission == "" {
			permission = "write"
		}
		return map[string]any{"permission": permission}, ""
	}
	isWrite := slices.Contains(args, "--method") || slices.Contains(args, "-X")
	for _, pull := range state.Pulls {
		if pull.Repository != repository {
			continue
		}
		switch kind := strings.Join(rest, "/"); {
		case rest[0] == "compare" && strings.HasSuffix(rest[1], "..."+pull.Head):
			return map[string]any{"merge_base_commit": map[string]any{"sha": pull.MergeBase}}, ""
		case kind == fmt.Sprintf("issues/%d/comments", pull.Number):
			comments := []any{}
			for _, comment := range pull.Comments {
				comments = append(comments, map[string]any{"node_id": comment.ID, "body": comment.Text, "created_at": comment.At, "user": map[string]any{"login": comment.By}})
			}
			return comments, ""
		case kind == fmt.Sprintf("pulls/%d/comments", pull.Number):
			return []any{}, ""
		case kind == fmt.Sprintf("pulls/%d/reviews", pull.Number) && !isWrite:
			reviews := []any{}
			for i, review := range pull.Reviews {
				reviews = append(reviews, map[string]any{"node_id": fmt.Sprintf("R_%d", i), "body": review.Text, "submitted_at": review.At, "user": map[string]any{"login": review.By}})
			}
			return reviews, ""
		case kind == fmt.Sprintf("pulls/%d/reviews", pull.Number):
			var payload struct{ Body, Event string }
			if err := json.Unmarshal(input, &payload); err != nil || payload.Event != "REQUEST_CHANGES" {
				return nil, "unexpected review"
			}
			by := ""
			for login, token := range state.Tokens {
				if token == os.Getenv("GH_TOKEN") {
					by = login
				}
			}
			pull.Reviews = append(pull.Reviews, fakeReview{By: by, Text: payload.Body, Payload: string(input), At: time.Now()})
			if state.LosesReviews {
				return nil, "gh: Gateway Timeout (HTTP 504)"
			}
			return map[string]any{"id": 1}, ""
		}
	}
	return nil, "gh: Not Found (HTTP 404)"
}

func answerAsAgent(string, []string) int { return 1 }
