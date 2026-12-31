//go:build !windows

package reviewrequests

import (
	"encoding/json"
	"fmt"
	"io"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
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
	case "crontab":
		os.Exit(answerAsCrontab(folder, os.Args[1:]))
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
	LineComments                                                  []fakeLineComment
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

type fakeLineComment struct {
	fakeComment
	Path string
	Line int
}

type fakeReview struct {
	By, Text, Payload, State string
	At                       time.Time
}

// fakeGitHub is read and written by every gh process of a test.
type fakeGitHub struct {
	Tokens      map[string]string // by login
	Permissions map[string]string // by login; write when missing
	Pulls       []*fakePull
	Viewers     map[string]fakeViewer // by login
	Failure     string                // what every call prints before it fails
	// LosesReviews makes GitHub keep a review and then fail to answer.
	LosesReviews bool
	// RefusesLines makes GitHub refuse comments on lines, as it does for a diff that
	// it does not show.
	RefusesLines bool
}

type fakeViewer struct{ Organizations, Repositories []string }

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

func answerAsCrontab(folder string, args []string) int {
	table := filepath.Join(folder, "table")
	if args[0] == "-" {
		text, _ := io.ReadAll(os.Stdin)
		_ = os.WriteFile(table, text, 0o600)
		return 0
	}
	text, err := os.ReadFile(table)
	if err != nil {
		fmt.Fprintln(os.Stderr, "no crontab for octocat")
		return 1
	}
	fmt.Print(string(text))
	return 0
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
			switch {
			case token != "":
				problem = "GH_TOKEN was set"
			case state.Tokens[login] == "":
				problem = "no oauth token found for github.com account " + login
			default:
				fmt.Println(state.Tokens[login])
				return
			}
		case args[0] == "auth" && args[1] == "status":
			accounts := []any{}
			for _, login := range slices.Sorted(maps.Keys(state.Tokens)) {
				status := map[bool]string{true: "success", false: "error"}[state.Tokens[login] != ""]
				accounts = append(accounts, map[string]any{"login": login, "state": status})
			}
			answer = map[string]any{"hosts": map[string]any{"github.com": accounts}}
		case args[0] != "api":
			problem = "unexpected command"
		case !slices.ContainsFunc(slices.Collect(mapValues(state.Tokens)), func(known string) bool { return known == token }):
			problem = "gh: Bad credentials (HTTP 401)"
		case args[1] == "graphql":
			answer, problem = state.query(args, token)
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

func (state *fakeGitHub) query(args []string, token string) (any, string) {
	if strings.Contains(fieldOf(args, "query"), "organizations(") {
		return state.viewer(args, token), ""
	}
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
		info := map[string]any{"hasNextPage": page+1 < len(nodes), "endCursor": strconv.Itoa(page + 1)}
		if page < len(nodes) {
			nodes = nodes[page : page+1]
		}
		return map[string]any{"data": map[string]any{"search": map[string]any{"nodes": nodes, "pageInfo": info}}}, ""
	}
	for _, pull := range state.Pulls {
		if pull.Repository == fieldOf(args, "owner")+"/"+fieldOf(args, "name") && strconv.Itoa(pull.Number) == fieldOf(args, "number") {
			return map[string]any{"data": map[string]any{"repository": map[string]any{"pullRequest": pull.node()}}}, ""
		}
	}
	return nil, "gh: Could not resolve to a PullRequest"
}

// viewer gives one repository to a page.
func (state *fakeGitHub) viewer(args []string, token string) any {
	for login, known := range state.Tokens {
		if known != token {
			continue
		}
		viewer, page := state.Viewers[login], 0
		_, _ = fmt.Sscan(fieldOf(args, "after"), &page)
		organizations, repositories := []any{}, []any{}
		for _, organization := range viewer.Organizations {
			organizations = append(organizations, map[string]any{"login": organization})
		}
		if page < len(viewer.Repositories) {
			repositories = append(repositories, map[string]any{"nameWithOwner": viewer.Repositories[page]})
		}
		info := map[string]any{"hasNextPage": page+1 < len(viewer.Repositories), "endCursor": strconv.Itoa(page + 1)}
		return map[string]any{"data": map[string]any{"viewer": map[string]any{"organizations": map[string]any{"nodes": organizations},
			"repositories": map[string]any{"nodes": repositories, "pageInfo": info}}}}
	}
	return nil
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
				comments = append(comments, fakeLineComment{fakeComment: comment}.answer())
			}
			return comments, ""
		case kind == fmt.Sprintf("pulls/%d/comments", pull.Number):
			comments := []any{}
			for _, comment := range pull.LineComments {
				comments = append(comments, comment.answer())
			}
			return comments, ""
		case kind == fmt.Sprintf("pulls/%d/reviews", pull.Number) && !isWrite:
			reviews := []any{}
			for i, review := range pull.Reviews {
				reviews = append(reviews, map[string]any{"node_id": fmt.Sprintf("R_%d", i), "body": review.Text, "submitted_at": review.At, "state": review.State, "user": map[string]any{"login": review.By}})
			}
			return reviews, ""
		case kind == fmt.Sprintf("pulls/%d/reviews", pull.Number):
			var payload struct {
				Body, Event string
				Comments    []any
			}
			if err := json.Unmarshal(input, &payload); err != nil || payload.Event != "REQUEST_CHANGES" {
				return nil, "unexpected review"
			}
			if state.RefusesLines && len(payload.Comments) > 0 {
				return nil, "gh: Unprocessable Entity (HTTP 422)"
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

func (c fakeLineComment) answer() map[string]any {
	return map[string]any{"node_id": c.ID, "html_url": "https://github.com/example/shop/pull/101#" + c.ID, "body": c.Text, "created_at": c.At,
		"path": c.Path, "line": nil, "original_line": c.Line, "user": map[string]any{"login": c.By}}
}

// fakeAgent stands in for Codex and Claude. It answers each kind of question with
// the JSON in the file of that name.
type fakeAgent struct {
	t      *testing.T
	folder string
}

func startAgent(t *testing.T, host string) fakeAgent {
	t.Helper()
	agent := fakeAgent{t, fakeCommand(t, host)}
	agent.answer("scope", `{"packs":[],"guides":[]}`)
	agent.answer("findings", `{"findings":[]}`)
	agent.answer("intents", `{"intents":["asks"]}`)
	verdicts := []map[string]any{}
	for number := range 20 {
		verdicts = append(verdicts, map[string]any{"number": number + 1, "is_confirmed": true, "stops_deployment": true})
	}
	all, _ := json.Marshal(map[string]any{"verdicts": verdicts})
	agent.answer("verdicts", string(all))
	return agent
}

func (f fakeAgent) answer(question, text string) {
	f.t.Helper()
	if err := os.WriteFile(filepath.Join(f.folder, question), []byte(text), 0o600); err != nil {
		f.t.Fatal(err)
	}
}

func (f fakeAgent) read(name string) string {
	data, _ := os.ReadFile(filepath.Join(f.folder, name))
	return string(data)
}

func (f fakeAgent) questions() []string { return strings.Fields(f.read("asked")) }

func answerAsAgent(folder string, args []string) int {
	if args[0] == "debug" {
		models, err := os.ReadFile(filepath.Join(folder, "models"))
		if err != nil {
			return 1
		}
		fmt.Print(string(models))
		return 0
	}
	if args[0] == "sandbox" {
		// The last argument is a file that the profile must hide.
		if _, err := os.Stat(filepath.Join(folder, "leaky")); err != nil && args[len(args)-2] == "cat" {
			return 1
		}
		return 0
	}
	appendTo := func(name, text string) {
		file, _ := os.OpenFile(filepath.Join(folder, name), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		defer file.Close()
		fmt.Fprint(file, text)
	}
	if failure, err := os.ReadFile(filepath.Join(folder, "failure")); err == nil {
		appendTo("asked", "failure ")
		fmt.Fprint(os.Stderr, string(failure))
		return 1
	}
	schema := ""
	if at := slices.Index(args, "--json-schema"); at >= 0 {
		schema = args[at+1]
	} else {
		data, _ := os.ReadFile(args[slices.Index(args, "--output-schema")+1])
		schema = string(data)
	}
	prompt, _ := io.ReadAll(os.Stdin)
	if at := slices.Index(args, "--settings"); at >= 0 {
		settings, _ := os.ReadFile(args[at+1])
		here, _ := os.Getwd()
		_ = os.WriteFile(filepath.Join(folder, "settings"), settings, 0o600)
		_ = os.WriteFile(filepath.Join(folder, "folder"), []byte(here), 0o600)
	}
	if strings.Contains(schema, `"second"`) {
		answer := map[string]string{}
		for _, name := range []string{"first", "second"} {
			_, path, _ := strings.Cut(string(prompt), "- "+name+": ")
			path, _, _ = strings.Cut(path, "\n")
			if _, err := os.Stat(filepath.Join(folder, "leaky")); err != nil && name == "second" {
				path = ""
			}
			text, _ := os.ReadFile(path)
			answer[name] = string(text)
		}
		_ = json.NewEncoder(os.Stdout).Encode(map[string]any{"is_error": false, "structured_output": answer})
		return 0
	}
	question := map[bool]string{true: "scope"}[strings.Contains(schema, `"packs"`)]
	for _, name := range []string{"findings", "verdicts", "intents"} {
		if strings.Contains(schema, `"`+name+`"`) {
			question = name
		}
	}
	appendTo("asked", question+" ")
	appendTo("prompts", string(prompt))
	_ = os.WriteFile(filepath.Join(folder, "prompt-"+question), prompt, 0o600)
	_ = os.WriteFile(filepath.Join(folder, "args-"+question), []byte(strings.Join(args, "\n")), 0o600)
	_ = os.WriteFile(filepath.Join(folder, "environment"), []byte(strings.Join(os.Environ(), "\n")), 0o600)
	if question == "findings" && duringReview[os.Getenv("FAKE_DURING_REVIEW")] != nil {
		if err := duringReview[os.Getenv("FAKE_DURING_REVIEW")](os.Getenv("FAKE_GITHUB"), os.Getenv("FAKE_HOME")); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
	}
	answer, _ := os.ReadFile(filepath.Join(folder, question))
	if at := slices.Index(args, "--output-last-message"); at >= 0 {
		_ = os.WriteFile(args[at+1], answer, 0o600)
		return 0
	}
	_ = json.NewEncoder(os.Stdout).Encode(map[string]any{"is_error": false, "structured_output": json.RawMessage(answer)})
	return 0
}

// duringReview is what can happen on GitHub while the agent reviews.
var duringReview = map[string]func(gitHub, home string) error{
	"push": func(gitHub, _ string) error {
		return changeGitHub(gitHub, func(state *fakeGitHub) { state.Pulls[0].Head = os.Getenv("FAKE_NEW_HEAD") })
	},
	"close": func(gitHub, _ string) error {
		return changeGitHub(gitHub, func(state *fakeGitHub) { state.Pulls[0].ClosedAt = time.Now() })
	},
	"ask": func(_, home string) error {
		return store{home}.update("example/shop", 101, func(record *Record) {
			for i := range 5 {
				record.add(Request{ID: fmt.Sprintf("later-%d", i), Kind: Requested, Repository: "example/shop", Number: 101, Head: record.Head, Account: "octocat", By: "hubot", At: time.Now()}, time.Now())
			}
		})
	},
	"hold": func(_, home string) error {
		return store{home}.update("example/shop", 101, func(record *Record) {
			record.add(Request{ID: "hold", Kind: Mentioned, Repository: "example/shop", Number: 101, Head: record.Head, Account: "octocat", By: "hubot", Text: "@octocat please wait", At: time.Now()}, time.Now())
		})
	},
}
