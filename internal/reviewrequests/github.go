// Package reviewrequests reviews a pull request when someone asks for the user's
// review on GitHub. A poller finds the requests, a worker answers them.
package reviewrequests

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
)

var (
	errSignedOut = errors.New("signed out")
	errOffline   = errors.New("offline")
)

type Kind string

const (
	Requested Kind = "requested"
	Mentioned Kind = "mentioned"
)

// Request is one time that someone asked for a review. ID is GitHub's.
type Request struct {
	ID         string    `json:"id"`
	Kind       Kind      `json:"kind"`
	Repository string    `json:"repository"`
	Number     int       `json:"number"`
	Title      string    `json:"title"`
	URL        string    `json:"url"`
	Head       string    `json:"head"`
	Author     string    `json:"author"`
	Account    string    `json:"account"`
	By         string    `json:"by"`
	Text       string    `json:"text,omitempty"`
	At         time.Time `json:"at"`
}

// isOwn is true when the account asked itself, which is on purpose.
func (r Request) isOwn() bool { return strings.EqualFold(r.By, r.Account) }

type pullRequest struct {
	Title, Description, URL, Author, Head, MergeBase string
	IsOpen                                           bool
	ClosedAt                                         time.Time
	ChangedLines                                     int
	FailingChecks                                    []string
	Comments                                         []remark
}

type account struct{ login, token string }

const (
	mentionLimit  = 500
	gitHubTimeout = 2 * time.Minute
)

var (
	signedOutFailure = regexp.MustCompile(`(?i)no oauth token|HTTP 401|bad credentials|gh auth login`)
	offlineFailure   = regexp.MustCompile(`(?i)error connecting to|no such host|network is unreachable|no route to host|connection refused|connection reset|i/o timeout|could not resolve host|TLS handshake timeout`)
	repositoryName   = regexp.MustCompile(`^[A-Za-z0-9_-][A-Za-z0-9._-]*/[A-Za-z0-9_-][A-Za-z0-9._-]*$`)
	loginName        = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9_-]*[A-Za-z0-9])?(?:\[bot\])?$`)
	hiddenText       = regexp.MustCompile(`(?s)<!--.*?-->`)
	codeOrQuote      = regexp.MustCompile("(?s)```.*?(?:```|$)|`[^`\n]*`|(?m:^[ \t]*>[^\n]*$)")
)

// signIn reads the login's token without making it the active account of gh.
func signIn(ctx context.Context, login string) (account, error) {
	token, err := runGH(ctx, "", nil, "auth", "token", "--hostname", "github.com", "--user", login)
	if err != nil {
		return account{}, err
	}
	return account{login, strings.TrimSpace(string(token))}, nil
}

func runGH(ctx context.Context, token string, input []byte, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, gitHubTimeout)
	defer cancel()
	command := exec.CommandContext(ctx, "gh", args...)
	command.Env = slices.DeleteFunc(os.Environ(), func(entry string) bool {
		return strings.HasPrefix(entry, "GH_TOKEN=") || strings.HasPrefix(entry, "GITHUB_TOKEN=")
	})
	command.Env = append(command.Env, "GH_PROMPT_DISABLED=1", "GH_NO_UPDATE_NOTIFIER=1")
	if token != "" {
		command.Env = append(command.Env, "GH_TOKEN="+token)
	}
	command.Stdin = bytes.NewReader(input)
	return outputOf(command, "gh "+args[0], signedOutFailure)
}

// outputOf runs a command that talks to GitHub, and tells a lost connection and a
// missing login from its other failures.
func outputOf(command *exec.Cmd, name string, signedOut *regexp.Regexp) ([]byte, error) {
	var stderr bytes.Buffer
	command.Stderr = &stderr
	output, err := command.Output()
	if err == nil {
		return output, nil
	}
	reason := strings.TrimSpace(stderr.String())
	switch {
	case offlineFailure.MatchString(reason):
		return nil, fmt.Errorf("%w: %s", errOffline, reason)
	case signedOut.MatchString(reason):
		return nil, fmt.Errorf("%w: %s", errSignedOut, reason)
	}
	return nil, fmt.Errorf("%s: %w: %s", name, err, reason)
}

func (a account) query(ctx context.Context, query string, variables map[string]string, answer any) error {
	args := []string{"api", "graphql", "-f", "query=" + query}
	for name, value := range variables {
		// -F sends a number as a number.
		flag := "-f"
		if _, err := strconv.Atoi(value); err == nil && name == "number" {
			flag = "-F"
		}
		args = append(args, flag, name+"="+value)
	}
	output, err := runGH(ctx, a.token, nil, args...)
	if err != nil {
		return err
	}
	return json.Unmarshal(output, &struct{ Data any }{answer})
}

// everyPage reads every page of a REST address.
func everyPage[T any](ctx context.Context, a account, address string) ([]T, error) {
	output, err := runGH(ctx, a.token, nil, "api", "--paginate", address)
	if err != nil {
		return nil, err
	}
	var items []T
	for pages := json.NewDecoder(bytes.NewReader(output)); ; {
		var page []T
		if err := pages.Decode(&page); errors.Is(err, io.EOF) {
			return items, nil
		} else if err != nil {
			return nil, err
		}
		items = append(items, page...)
	}
}

type gitHubUser struct{ Login string }

type pullNode struct {
	ID, Title, Body, URL, HeadRefOid, BaseRefOid, State string
	Number, Additions, Deletions                        int
	CreatedAt                                           time.Time
	ClosedAt                                            *time.Time
	Author                                              gitHubUser
	Repository                                          struct{ NameWithOwner string }
	TimelineItems                                       struct {
		Nodes []struct {
			ID                string
			CreatedAt         time.Time
			Actor             gitHubUser
			RequestedReviewer gitHubUser
		}
	}
	Commits struct {
		Nodes []struct {
			Commit struct {
				StatusCheckRollup struct {
					Contexts struct {
						Nodes []struct{ Name, Conclusion, Context, State string }
					}
				}
			}
		}
	}
}

const searchQuery = `query($search: String!, $after: String) {
  search(query: $search, type: ISSUE, first: 50, after: $after) {
    pageInfo { hasNextPage endCursor }
    nodes { ... on PullRequest {
      id number title body url headRefOid createdAt
      author { login }
      repository { nameWithOwner }
      timelineItems(itemTypes: [REVIEW_REQUESTED_EVENT], last: 100) { nodes { ... on ReviewRequestedEvent {
        id createdAt actor { login } requestedReviewer { ... on User { login } }
      } } }
    } }
  }
}`

func (a account) search(ctx context.Context, words string) ([]pullNode, error) {
	var found []pullNode
	variables := map[string]string{"search": "is:pr is:open archived:false " + words}
	for {
		var answer struct {
			Search struct {
				Nodes    []pullNode
				PageInfo struct {
					HasNextPage bool
					EndCursor   string
				}
			}
		}
		if err := a.query(ctx, searchQuery, variables, &answer); err != nil {
			return nil, err
		}
		found = append(found, answer.Search.Nodes...)
		if !answer.Search.PageInfo.HasNextPage {
			return found, nil
		}
		variables["after"] = answer.Search.PageInfo.EndCursor
	}
}

// requests finds who asked for the account's review since then, in the repositories
// that match a pattern and by people who may write there. All logins are the same
// person, whose own pull requests do not count.
func (a account) requests(ctx context.Context, since time.Time, repositories, logins []string) ([]Request, error) {
	requested, err := a.search(ctx, "user-review-requested:"+a.login)
	if err != nil {
		return nil, err
	}
	mentioned, err := a.search(ctx, "mentions:"+a.login+" updated:>="+since.UTC().Format(time.RFC3339))
	if err != nil {
		return nil, err
	}
	isWatched := func(pull pullNode) bool {
		isOwn := slices.ContainsFunc(append([]string{a.login}, logins...), func(login string) bool { return strings.EqualFold(login, pull.Author.Login) })
		return !isOwn && matchesAny(repositories, pull.Repository.NameWithOwner)
	}
	var found []Request
	add := func(pull pullNode, kind Kind, id, by, text string, at time.Time) {
		if at.Before(since) {
			return
		}
		found = append(found, Request{ID: id, Kind: kind, Repository: pull.Repository.NameWithOwner, Number: pull.Number, Title: pull.Title, URL: pull.URL,
			Head: pull.HeadRefOid, Author: pull.Author.Login, Account: a.login, By: by, Text: shortened(text, mentionLimit), At: at})
	}
	for _, pull := range requested {
		for _, event := range pull.TimelineItems.Nodes {
			if isWatched(pull) && strings.EqualFold(event.RequestedReviewer.Login, a.login) {
				add(pull, Requested, event.ID, event.Actor.Login, "", event.CreatedAt)
			}
		}
	}
	for _, pull := range mentioned {
		if !isWatched(pull) {
			continue
		}
		texts, err := a.remarksOn(ctx, pull, since)
		if err != nil {
			return nil, err
		}
		for _, text := range texts {
			// Unlike a request, a comment can name its own author without asking.
			if mentions(text.Body, a.login) && !strings.EqualFold(text.User.Login, a.login) {
				add(pull, Mentioned, text.ID, text.User.Login, text.Body, text.writtenAt())
			}
		}
	}
	return a.byWriters(ctx, found)
}

func matchesAny(patterns []string, repository string) bool {
	return slices.ContainsFunc(patterns, func(pattern string) bool {
		isMatch, _ := path.Match(strings.ToLower(pattern), strings.ToLower(repository))
		return isMatch
	})
}

type remark struct {
	ID           string `json:"node_id"`
	Address      string `json:"html_url"`
	Body         string
	State        string // of a review
	Path         string
	Line         int
	OriginalLine int `json:"original_line"`
	User         gitHubUser
	CreatedAt    time.Time `json:"created_at"`
	SubmittedAt  time.Time `json:"submitted_at"`
}

func (w remark) writtenAt() time.Time {
	if w.SubmittedAt.IsZero() {
		return w.CreatedAt
	}
	return w.SubmittedAt
}

func (a account) remarksOn(ctx context.Context, pull pullNode, since time.Time) ([]remark, error) {
	written, err := a.writtenOn(ctx, pull.Repository.NameWithOwner, pull.Number, "&since="+since.UTC().Format(time.RFC3339))
	return append([]remark{{ID: pull.ID, Body: pull.Body, User: pull.Author, CreatedAt: pull.CreatedAt}}, written...), err
}

// comments are what a colleague can read on the pull request now, the oldest first.
func (a account) comments(ctx context.Context, repository string, number int) ([]remark, error) {
	written, err := a.writtenOn(ctx, repository, number, "")
	written = slices.DeleteFunc(written, func(text remark) bool {
		return strings.TrimSpace(hiddenText.ReplaceAllString(text.Body, "")) == "" || text.State == "DISMISSED" || text.State == "PENDING"
	})
	slices.SortStableFunc(written, func(a, b remark) int { return a.writtenAt().Compare(b.writtenAt()) })
	return written, err
}

func (a account) writtenOn(ctx context.Context, repository string, number int, filter string) ([]remark, error) {
	address, err := repositoryAddress(repository)
	if err != nil {
		return nil, err
	}
	var texts []remark
	for _, part := range []string{
		fmt.Sprintf("/issues/%d/comments?per_page=100%s", number, filter),
		fmt.Sprintf("/pulls/%d/comments?per_page=100%s", number, filter),
		fmt.Sprintf("/pulls/%d/reviews?per_page=100", number),
	} {
		written, err := everyPage[remark](ctx, a, address+part)
		if err != nil {
			return nil, err
		}
		texts = append(texts, written...)
	}
	return texts, nil
}

func repositoryAddress(repository string) (string, error) {
	if !repositoryName.MatchString(repository) {
		return "", fmt.Errorf("%q is not a repository on GitHub", repository)
	}
	return "repos/" + repository, nil
}

func (a account) byWriters(ctx context.Context, requests []Request) ([]Request, error) {
	mayWrite := map[string]bool{}
	var allowed []Request
	for _, request := range requests {
		key := strings.ToLower(request.Repository + " " + request.By)
		isAllowed, isKnown := mayWrite[key]
		if !isKnown {
			var err error
			if isAllowed, err = a.isWriter(ctx, request.Repository, request.By); err != nil {
				return nil, err
			}
			mayWrite[key] = isAllowed
		}
		if isAllowed {
			allowed = append(allowed, request)
		}
	}
	return allowed, nil
}

// isWriter is false for somebody GitHub does not let the account look up.
func (a account) isWriter(ctx context.Context, repository, login string) (bool, error) {
	address, err := repositoryAddress(repository)
	if err != nil || !loginName.MatchString(login) {
		return false, err
	}
	output, err := runGH(ctx, a.token, nil, "api", address+"/collaborators/"+login+"/permission")
	if err != nil {
		if strings.Contains(err.Error(), "HTTP 404") || strings.Contains(err.Error(), "HTTP 403") && !strings.Contains(strings.ToLower(err.Error()), "rate limit") {
			return false, nil
		}
		return false, err
	}
	var answer struct{ Permission string }
	err = json.Unmarshal(output, &answer)
	return slices.Contains([]string{"admin", "maintain", "write"}, answer.Permission), err
}

// mentions leaves out quotes and code, which repeat what somebody else wrote.
func mentions(text, login string) bool {
	text = strings.ToLower(codeOrQuote.ReplaceAllString(text, " "))
	mark := "@" + strings.ToLower(login)
	for at := 0; ; {
		next := strings.Index(text[at:], mark)
		if next < 0 {
			return false
		}
		start, end := at+next, at+next+len(mark)
		if (start == 0 || !isNamePart(text[start-1])) && (end == len(text) || !isNamePart(text[end]) && !startsDomain(text[end:])) {
			return true
		}
		at = end
	}
}

func isNamePart(b byte) bool {
	return b == '-' || b == '_' || b == '/' || b >= '0' && b <= '9' || b >= 'a' && b <= 'z'
}

// startsDomain tells "@octocat.com" from a sentence that ends with "@octocat.".
func startsDomain(rest string) bool {
	return len(rest) > 1 && rest[0] == '.' && isNamePart(rest[1])
}

func oneLine(text string) string { return strings.Join(strings.Fields(text), " ") }

func shortened(text string, limit int) string {
	characters := []rune(text)
	if len(characters) <= limit {
		return text
	}
	return string(characters[:limit-1]) + "…"
}

const pullQuery = `query($owner: String!, $name: String!, $number: Int!) {
  repository(owner: $owner, name: $name) { pullRequest(number: $number) {
    title body url state closedAt headRefOid baseRefOid additions deletions
    author { login }
    commits(last: 1) { nodes { commit { statusCheckRollup { contexts(first: 100) { nodes {
      ... on CheckRun { name conclusion }
      ... on StatusContext { context state }
    } } } } } }
  } }
}`

func (a account) pull(ctx context.Context, repository string, number int) (pullRequest, error) {
	address, err := repositoryAddress(repository)
	if err != nil {
		return pullRequest{}, err
	}
	owner, name, _ := strings.Cut(repository, "/")
	var answer struct {
		Repository struct{ PullRequest pullNode }
	}
	if err := a.query(ctx, pullQuery, map[string]string{"owner": owner, "name": name, "number": strconv.Itoa(number)}, &answer); err != nil {
		return pullRequest{}, err
	}
	node := answer.Repository.PullRequest
	pull := pullRequest{Title: node.Title, Description: node.Body, URL: node.URL, Author: node.Author.Login, Head: node.HeadRefOid,
		IsOpen: node.State == "OPEN", ChangedLines: node.Additions + node.Deletions}
	if node.ClosedAt != nil {
		pull.ClosedAt = *node.ClosedAt
	}
	for _, commit := range node.Commits.Nodes {
		for _, check := range commit.Commit.StatusCheckRollup.Contexts.Nodes {
			if slices.Contains([]string{"FAILURE", "TIMED_OUT", "STARTUP_FAILURE", "ERROR"}, check.Conclusion+check.State) {
				pull.FailingChecks = append(pull.FailingChecks, check.Name+check.Context)
			}
		}
	}
	if !pull.IsOpen {
		return pull, nil
	}
	output, err := runGH(ctx, a.token, nil, "api", address+"/compare/"+node.BaseRefOid+"..."+node.HeadRefOid+"?per_page=1")
	if err != nil {
		return pullRequest{}, err
	}
	var comparison struct {
		MergeBase struct{ SHA string } `json:"merge_base_commit"`
	}
	err = json.Unmarshal(output, &comparison)
	pull.MergeBase = comparison.MergeBase.SHA
	return pull, err
}

// CheckLogin fails unless gh has the login, whichever account is active there.
func CheckLogin(ctx context.Context, login string) error {
	_, err := signIn(ctx, login)
	return err
}
