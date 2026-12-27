package github

import (
	"bufio"
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log"
	"os"
	"os/exec"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/BSH2409/hunkyard/internal/config"
	"github.com/BSH2409/hunkyard/internal/session"
	"github.com/BSH2409/hunkyard/internal/vcs"
)

type (
	Comment          = session.Comment
	Reply            = session.Reply
	HunkyardJSON     = session.HunkyardJSON
	HunkyardJSONFile = session.HunkyardJSONFile
	inheritedScope   = session.InheritedScope
	bodyRewriter     = func(string) string
)

func shortSHAString(sha string) string {
	if len(sha) <= 7 {
		return sha
	}
	return sha[:7]
}

// We use the first 16 hex chars (64 bits) of SHA-256 — collision risk is
// negligible at single-PR scale and it keeps review files small.
func bodyHashAtPush(body string) string {
	sum := sha256.Sum256([]byte(body))
	return hex.EncodeToString(sum[:8])
}

type ghComment struct {
	ID        int64  `json:"id"`
	Path      string `json:"path"`
	Line      int    `json:"line"`
	StartLine int    `json:"start_line"`
	Side      string `json:"side"`
	Body      string `json:"body"`
	User      struct {
		Login string `json:"login"`
	} `json:"user"`
	CreatedAt   string `json:"created_at"`
	InReplyToID int64  `json:"in_reply_to_id"`
}

var errGHAuthFailed = errors.New("gh auth failed (HTTP 401)")

// We deliberately do NOT match bare "HTTP 401" or "Bad credentials"
// substrings: they false-trigger when an echoed request body or quoted
// error text happens to mention either phrase (e.g. a comment body that
// contains "got HTTP 401 from upstream"). Anchoring to line start keeps
// detection tied to gh's own framing.
func isGHAuthFailure(out []byte) bool {
	scanner := bufio.NewScanner(bytes.NewReader(out))
	scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	for scanner.Scan() {
		line := scanner.Text()
		if strings.HasPrefix(line, "gh: HTTP 401") {
			return true
		}
		if strings.HasPrefix(line, "HTTP/1.1 401") ||
			strings.HasPrefix(line, "HTTP/2 401") ||
			strings.HasPrefix(line, "HTTP/2.0 401") {
			return true
		}
	}
	return false
}

func requireGH() error {
	if _, err := exec.LookPath("gh"); err != nil {
		return fmt.Errorf("gh CLI not found. Install it: https://cli.github.com")
	}
	cmd := exec.Command("gh", "auth", "status")
	cmd.Stdout = nil
	cmd.Stderr = nil
	if err := cmd.Run(); err != nil {
		return fmt.Errorf("gh is not authenticated. Run: gh auth login")
	}
	return nil
}

func DetectPR(prFlag int) (int, error) {
	if prFlag > 0 {
		return prFlag, nil
	}
	out, err := exec.Command("gh", "pr", "view", "--json", "number", "--jq", ".number").Output()
	if err != nil {
		return 0, fmt.Errorf("no PR found for current branch (try: hunkyard pull <pr-number>)")
	}
	n, err := strconv.Atoi(strings.TrimSpace(string(out)))
	if err != nil {
		return 0, fmt.Errorf("unexpected PR number: %s", string(out))
	}
	return n, nil
}

type PRInfo struct {
	URL          string `json:"url"`
	Number       int    `json:"number"`
	Title        string `json:"title"`
	IsDraft      bool   `json:"isDraft"`
	State        string `json:"state"`
	Body         string `json:"body"`
	BaseRefName  string `json:"baseRefName"`
	HeadRefName  string `json:"headRefName"`
	Additions    int    `json:"additions"`
	Deletions    int    `json:"deletions"`
	ChangedFiles int    `json:"changedFiles"`
	AuthorName   string `json:"authorLogin"`
	CreatedAt    string `json:"createdAt"`

	BaseRefOid        string `json:"baseRefOid,omitempty"`
	HeadRefOid        string `json:"headRefOid,omitempty"`
	HeadRepoURL       string `json:"headRepoURL,omitempty"`
	IsCrossRepository bool   `json:"isCrossRepository,omitempty"`
}

type prAuthor struct {
	Login string `json:"login"`
	Name  string `json:"name"`
}

type prHeadRepo struct {
	URL string `json:"url"`
}

func displayName(login, name string) string {
	if strings.TrimSpace(name) != "" {
		return name
	}
	return login
}

// The /pulls/.../comments REST payload only returns `login`, so we hit
// /users/{login} once per unique commenter.
type userNameCache map[string]string

var fetchGHUserName = ghAPIUserName

func ghAPIUserName(login string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "gh", "api", "users/"+login, "--jq", ".name // \"\"").Output()
	if err != nil {
		return "", err
	}
	return strings.TrimSpace(string(out)), nil
}

func (c userNameCache) lookup(login string) string {
	if login == "" {
		return ""
	}
	if cached, ok := c[login]; ok {
		return cached
	}
	name, err := fetchGHUserName(login)
	if err != nil {
		log.Printf("warning: gh api users/%s: %v", login, err)
		c[login] = login
		return login
	}
	resolved := displayName(login, name)
	c[login] = resolved
	return resolved
}

type prInfoRaw struct {
	URL               string     `json:"url"`
	Number            int        `json:"number"`
	Title             string     `json:"title"`
	IsDraft           bool       `json:"isDraft"`
	State             string     `json:"state"`
	Body              string     `json:"body"`
	BaseRefName       string     `json:"baseRefName"`
	HeadRefName       string     `json:"headRefName"`
	BaseRefOid        string     `json:"baseRefOid"`
	HeadRefOid        string     `json:"headRefOid"`
	IsCrossRepository bool       `json:"isCrossRepository"`
	HeadRepository    prHeadRepo `json:"headRepository"`
	Additions         int        `json:"additions"`
	Deletions         int        `json:"deletions"`
	ChangedFiles      int        `json:"changedFiles"`
	Author            prAuthor   `json:"author"`
	CreatedAt         string     `json:"createdAt"`
}

const prJSONFields = "number,url,title,isDraft,state,body,baseRefName,headRefName,baseRefOid,headRefOid,isCrossRepository,headRepository,additions,deletions,changedFiles,author,createdAt"

// Returns nil if the PR is merged/closed, to avoid associating a new local
// branch with a stale PR that had the same name.
func DetectPRInfo() *PRInfo {
	if err := requireGH(); err != nil {
		return nil
	}
	out, err := exec.Command("gh", "pr", "view", "--json", prJSONFields).Output()
	if err != nil {
		return nil
	}
	info, err := parsePRViewJSON(out)
	if err != nil {
		return nil
	}
	if info.URL == "" || info.State == "MERGED" || info.State == "CLOSED" {
		return nil
	}
	return info
}

func parsePRViewJSON(b []byte) (*PRInfo, error) {
	var raw prInfoRaw
	if err := json.Unmarshal(b, &raw); err != nil {
		return nil, fmt.Errorf("parsing gh pr view: %w", err)
	}
	return &PRInfo{
		URL:               raw.URL,
		Number:            raw.Number,
		Title:             raw.Title,
		IsDraft:           raw.IsDraft,
		State:             raw.State,
		Body:              raw.Body,
		BaseRefName:       raw.BaseRefName,
		HeadRefName:       raw.HeadRefName,
		BaseRefOid:        raw.BaseRefOid,
		HeadRefOid:        raw.HeadRefOid,
		HeadRepoURL:       raw.HeadRepository.URL,
		IsCrossRepository: raw.IsCrossRepository,
		Additions:         raw.Additions,
		Deletions:         raw.Deletions,
		ChangedFiles:      raw.ChangedFiles,
		AuthorName:        displayName(raw.Author.Login, raw.Author.Name),
		CreatedAt:         raw.CreatedAt,
	}, nil
}

// Tests that swap this should also reset prMetaCache or the new stub will be
// shadowed by a previous test's cached PRInfo.
var fetchPRFn = fetchPRReal

// Unlike DetectPRInfo, this does not filter MERGED/CLOSED — a user explicitly
// asking to review --pr <num> can review a merged PR.
func FetchPR(id ChangeID) (*PRInfo, error) {
	if id.Number <= 0 {
		return nil, fmt.Errorf("invalid PR number %d", id.Number)
	}
	return prMetaCache.get(id)
}

func FetchPRByNumber(num int) (*PRInfo, error) {
	return FetchPR(ChangeID{Number: num})
}

func fetchPRReal(id ChangeID) (*PRInfo, error) {
	if err := requireGH(); err != nil {
		return nil, err
	}
	out, err := exec.Command("gh", prViewArgs(id)...).Output()
	if err != nil {
		if id.Project != "" {
			return nil, fmt.Errorf("gh pr view %d -R %s: %w", id.Number, id.Project, err)
		}
		return nil, fmt.Errorf("gh pr view %d: %w", id.Number, err)
	}
	return parsePRViewJSON(out)
}

type PRSummary struct {
	Number      int    `json:"number"`
	Title       string `json:"title"`
	URL         string `json:"url"`
	HeadRefName string `json:"headRefName"`
	HeadRefOid  string `json:"headRefOid"`
	BaseRefName string `json:"baseRefName"`
	IsDraft     bool   `json:"isDraft"`
}

func fetchOpenPRs() ([]PRSummary, error) {
	return fetchOpenPRsCtx(context.Background())
}

func fetchOpenPRsCtx(ctx context.Context) ([]PRSummary, error) {
	if err := requireGH(); err != nil {
		return nil, err
	}
	out, err := exec.CommandContext(ctx, "gh", "pr", "list",
		"--state", "open",
		"--limit", "100",
		"--json", "number,title,url,headRefName,headRefOid,baseRefName,isDraft",
	).Output()
	if err != nil {
		return nil, fmt.Errorf("gh pr list: %w", err)
	}
	return parsePRListJSON(out)
}

func parsePRListJSON(b []byte) ([]PRSummary, error) {
	var prs []PRSummary
	if err := json.Unmarshal(b, &prs); err != nil {
		return nil, fmt.Errorf("parsing gh pr list: %w", err)
	}
	return prs, nil
}

type PRListCache struct {
	mu      sync.Mutex
	fetched time.Time
	data    []PRSummary
}

func (c *PRListCache) Get() ([]PRSummary, error) {
	return c.GetCtx(context.Background())
}

func (c *PRListCache) GetCtx(ctx context.Context) ([]PRSummary, error) {
	return c.getCtx(ctx)
}

func (c *PRListCache) SeedForTest(data []PRSummary) {
	c.mu.Lock()
	c.data = data
	c.fetched = time.Now()
	c.mu.Unlock()
}

func (c *PRListCache) getCtx(ctx context.Context) ([]PRSummary, error) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if time.Since(c.fetched) < 60*time.Second && c.data != nil {
		return c.data, nil
	}
	data, err := fetchOpenPRsCtx(ctx)
	if err != nil {
		return nil, err
	}
	c.data = data
	c.fetched = time.Now()
	return data, nil
}

// Returns false when defaultBranch is empty (e.g. detached HEAD, missing
// remote): without a known default we can't classify, so degrade safely
// to "not stacked" rather than reporting every PR as stacked.
func IsStackedPR(info *PRInfo, vcs vcs.VCS) bool {
	if info == nil || vcs == nil {
		return false
	}
	def := vcs.DefaultBranch()
	if def == "" {
		return false
	}
	return info.BaseRefName != def
}

func EnsureSHAFetched(vcsInst vcs.VCS, sha, repoRoot, forkURL string) error {
	return vcs.EnsureSHAFetched(vcsInst, sha, repoRoot, forkURL)
}

func fetchPRComments(id ChangeID) ([]ghComment, error) {
	if ghSupportsAPISlurp() {
		return fetchPRCommentsWithSlurp(id)
	}
	// TODO: Remove this compatibility path once Hunkyard requires gh v2.48.0+,
	// which added `gh api --slurp`.
	return fetchPRCommentsWithoutSlurp(id)
}

func ghSupportsAPISlurp() bool {
	out, err := exec.Command("gh", "version").Output()
	if err != nil {
		return false
	}
	return ghVersionSupportsSlurp(string(out))
}

func ghVersionSupportsSlurp(versionOutput string) bool {
	fields := strings.Fields(versionOutput)
	if len(fields) < 3 || fields[0] != "gh" || fields[1] != "version" {
		return false
	}
	return versionAtLeast(fields[2], 2, 48, 0)
}

func versionAtLeast(version string, wantMajor, wantMinor, wantPatch int) bool {
	core := strings.SplitN(strings.TrimPrefix(version, "v"), "-", 2)[0]
	parts := strings.Split(core, ".")
	if len(parts) < 3 {
		return false
	}
	major, err := strconv.Atoi(parts[0])
	if err != nil {
		return false
	}
	minor, err := strconv.Atoi(parts[1])
	if err != nil {
		return false
	}
	patch, err := strconv.Atoi(parts[2])
	if err != nil {
		return false
	}
	if major != wantMajor {
		return major > wantMajor
	}
	if minor != wantMinor {
		return minor > wantMinor
	}
	return patch >= wantPatch
}

func fetchPRCommentsWithSlurp(id ChangeID) ([]ghComment, error) {
	out, err := exec.Command("gh", ghAPIArgs(id,
		fmt.Sprintf("repos/{owner}/{repo}/pulls/%d/comments", id.Number),
		"--paginate",
		"--slurp",
	)...).Output()
	if err != nil {
		return nil, fmt.Errorf("fetching PR comments: %w", err)
	}

	var pages [][]ghComment
	if err := json.Unmarshal(out, &pages); err != nil {
		return nil, fmt.Errorf("parsing PR comments: %w", err)
	}

	var comments []ghComment
	for _, page := range pages {
		comments = append(comments, page...)
	}
	return comments, nil
}

func fetchPRCommentsWithoutSlurp(id ChangeID) ([]ghComment, error) {
	out, err := exec.Command("gh", ghAPIArgs(id,
		fmt.Sprintf("repos/{owner}/{repo}/pulls/%d/comments", id.Number),
		"--paginate",
		"--jq",
		".[]",
	)...).Output()
	if err != nil {
		return nil, fmt.Errorf("fetching PR comments: %w", err)
	}

	dec := json.NewDecoder(bytes.NewReader(out))
	var comments []ghComment
	for {
		var c ghComment
		if err := dec.Decode(&c); err != nil {
			if errors.Is(err, io.EOF) {
				return comments, nil
			}
			return nil, fmt.Errorf("parsing PR comments: %w", err)
		}
		comments = append(comments, c)
	}
}

// GraphQL queries, unlike REST, don't honor the `{owner}/{repo}` placeholder
// substitution that gh applies to REST endpoints.
func fetchCurrentRepoOwnerName() (string, string, error) {
	out, err := exec.Command("gh", "repo", "view", "--json", "owner,name").Output()
	if err != nil {
		return "", "", fmt.Errorf("resolving current repo: %w", err)
	}
	var resp struct {
		Owner struct {
			Login string `json:"login"`
		} `json:"owner"`
		Name string `json:"name"`
	}
	if err := json.Unmarshal(out, &resp); err != nil {
		return "", "", fmt.Errorf("parsing current repo: %w", err)
	}
	if resp.Owner.Login == "" || resp.Name == "" {
		return "", "", fmt.Errorf("gh repo view returned empty owner/name: %s", string(out))
	}
	return resp.Owner.Login, resp.Name, nil
}

// Threads carry the resolved bit only at the thread level, not on the
// individual REST /pulls/{n}/comments rows, so it has to come from GraphQL.
//
// GitHub caps reviewThreads and comments-per-thread at 100. We page only on
// the outer connection: past the inner cap only the unseen replies miss the
// resolved bit, the root still gets it.
func fetchPRThreadResolved(id ChangeID) (map[int64]bool, error) {
	owner, name, err := resolveRepoOwnerName(id)
	if err != nil {
		return nil, err
	}
	resolved := make(map[int64]bool)
	cursor := ""
	for {
		page, nextCursor, err := fetchPRThreadResolvedPage(owner, name, id.Number, cursor)
		if err != nil {
			return nil, err
		}
		for id, r := range page {
			resolved[id] = r
		}
		if nextCursor == "" {
			return resolved, nil
		}
		cursor = nextCursor
	}
}

type graphqlThreadResp struct {
	Data struct {
		Repository struct {
			PullRequest struct {
				ReviewThreads struct {
					PageInfo struct {
						HasNextPage bool   `json:"hasNextPage"`
						EndCursor   string `json:"endCursor"`
					} `json:"pageInfo"`
					Nodes []struct {
						IsResolved bool `json:"isResolved"`
						Comments   struct {
							Nodes []struct {
								DatabaseID int64 `json:"databaseId"`
							} `json:"nodes"`
						} `json:"comments"`
					} `json:"nodes"`
				} `json:"reviewThreads"`
			} `json:"pullRequest"`
		} `json:"repository"`
	} `json:"data"`
}

func fetchPRThreadResolvedPage(owner, name string, prNumber int, cursor string) (map[int64]bool, string, error) {
	const query = `query($owner:String!,$name:String!,$pr:Int!,$after:String){
  repository(owner:$owner, name:$name){
    pullRequest(number:$pr){
      reviewThreads(first:100, after:$after){
        pageInfo{ hasNextPage endCursor }
        nodes{
          isResolved
          comments(first:100){ nodes{ databaseId } }
        }
      }
    }
  }
}`
	args := []string{"api", "graphql",
		"-f", "owner=" + owner,
		"-f", "name=" + name,
		"-F", fmt.Sprintf("pr=%d", prNumber),
		"-f", "query=" + query,
	}
	if cursor != "" {
		args = append(args, "-f", "after="+cursor)
	}
	out, err := exec.Command("gh", args...).Output()
	if err != nil {
		return nil, "", fmt.Errorf("fetching PR review threads: %w", err)
	}
	var resp graphqlThreadResp
	if err := json.Unmarshal(out, &resp); err != nil {
		return nil, "", fmt.Errorf("parsing PR review threads: %w", err)
	}
	page := make(map[int64]bool)
	for _, n := range resp.Data.Repository.PullRequest.ReviewThreads.Nodes {
		for _, c := range n.Comments.Nodes {
			if c.DatabaseID == 0 {
				continue
			}
			page[c.DatabaseID] = n.IsResolved
		}
	}
	next := ""
	if resp.Data.Repository.PullRequest.ReviewThreads.PageInfo.HasNextPage {
		next = resp.Data.Repository.PullRequest.ReviewThreads.PageInfo.EndCursor
	}
	return page, next, nil
}

func isDuplicateGHComment(comments []session.Comment, ghID int64, author string, startLine, endLine int, body string) bool {
	for _, c := range comments {
		if c.DOMAnchor != nil {
			continue
		}
		if ghID != 0 && c.GitHubID == ghID {
			return true
		}
		if c.Author == author && c.StartLine == startLine && c.EndLine == endLine && c.Body == body {
			return true
		}
	}
	return false
}

func isDuplicateGHReply(replies []session.Reply, ghID int64) bool {
	for _, r := range replies {
		if r.GitHubID == ghID {
			return true
		}
	}
	return false
}

func findCommentByGitHubID(cj *session.HunkyardJSON, ghID int64) (string, int, bool) {
	for path, cf := range cj.Files {
		for i, c := range cf.Comments {
			if c.GitHubID == ghID {
				return path, i, true
			}
		}
	}
	return "", 0, false
}

func separateRootsAndReplies(ghComments []ghComment) ([]ghComment, map[int64][]ghComment) {
	var roots []ghComment
	replyMap := make(map[int64][]ghComment)
	for _, gc := range ghComments {
		if gc.Line == 0 || gc.Side == "LEFT" {
			continue
		}
		if gc.InReplyToID == 0 {
			roots = append(roots, gc)
		} else {
			replyMap[gc.InReplyToID] = append(replyMap[gc.InReplyToID], gc)
		}
	}
	for parentID := range replyMap {
		sort.Slice(replyMap[parentID], func(i, j int) bool {
			return replyMap[parentID][i].CreatedAt < replyMap[parentID][j].CreatedAt
		})
	}
	return roots, replyMap
}

func appendNewGHReplies(comments []session.Comment, ci int, childReplies []ghComment, names userNameCache, pendingDeletes map[int64]bool) int {
	added := 0
	for _, r := range childReplies {
		if isDuplicateGHReply(comments[ci].Replies, r.ID) {
			continue
		}
		if pendingDeletes[r.ID] {
			continue
		}
		comments[ci].Replies = append(comments[ci].Replies, session.Reply{
			ID:                 session.RandomReplyID(),
			Body:               r.Body,
			Author:             names.lookup(r.User.Login),
			CreatedAt:          r.CreatedAt,
			GitHubID:           r.ID,
			LastPushedBodyHash: bodyHashAtPush(r.Body),
		})
		added++
	}
	return added
}

// A resolution flip counts as a change so runPull's added==0 short-circuit
// correctly persists it.
func updateDuplicateRoot(
	cj *session.HunkyardJSON, cf *session.HunkyardJSONFile, gc ghComment, replyMap map[int64][]ghComment,
	names userNameCache, pendingDeletes map[int64]bool,
	hasRemote, remoteResolved bool, now string,
) int {
	added := 0
	for ci, c := range cf.Comments {
		if c.GitHubID != gc.ID {
			continue
		}
		if hasRemote && remoteResolved && !c.Resolved {
			cf.Comments[ci].Resolved = true
			cf.Comments[ci].ResolvedRound = cj.ReviewRound
			cf.Comments[ci].UpdatedAt = now
			added++
		}
		if childReplies, hasReplies := replyMap[gc.ID]; hasReplies {
			added += appendNewGHReplies(cf.Comments, ci, childReplies, names, pendingDeletes)
		}
		break
	}
	return added
}

// A remote resolution is applied, but a thread that is unresolved on
// github.com keeps a local Resolved: a local user may have resolved it via
// hunkyard independently, and `hunkyard pull` should not undo that.
func mergeRootComment(cj *session.HunkyardJSON, gc ghComment, replyMap map[int64][]ghComment, now string, names userNameCache, scope inheritedScope, pendingDeletes map[int64]bool, threadResolved map[int64]bool) int {
	cf, ok := cj.Files[gc.Path]
	if !ok {
		cf = session.HunkyardJSONFile{Status: "modified", Comments: []session.Comment{}}
	}

	startLine := gc.StartLine
	if startLine == 0 {
		startLine = gc.Line
	}

	authorName := names.lookup(gc.User.Login)

	// Pending-delete-locally takes priority over import: the user has signaled
	// intent to DELETE this remote comment on the next push. Re-importing
	// would resurrect it under a fresh local ID and mask the pending intent.
	if pendingDeletes[gc.ID] {
		return 0
	}

	remoteResolved, hasRemote := threadResolvedForRoot(gc.ID, replyMap[gc.ID], threadResolved)

	if isDuplicateGHComment(cf.Comments, gc.ID, authorName, startLine, gc.Line, gc.Body) {
		added := updateDuplicateRoot(cj, &cf, gc, replyMap, names, pendingDeletes, hasRemote, remoteResolved, now)
		cj.Files[gc.Path] = cf
		return added
	}

	commentID := session.RandomCommentID()
	comment := session.StampWithFocus(session.Comment{
		ID: commentID, StartLine: startLine, EndLine: gc.Line,
		Body: gc.Body, Author: authorName, CreatedAt: gc.CreatedAt,
		UpdatedAt: now, GitHubID: gc.ID, LastPushedBodyHash: bodyHashAtPush(gc.Body),
	}, scope.AsFocus())
	if hasRemote && remoteResolved {
		comment.Resolved = true
		comment.ResolvedRound = cj.ReviewRound
	}

	added := 0
	if childReplies, hasReplies := replyMap[gc.ID]; hasReplies {
		for _, r := range childReplies {
			if pendingDeletes[r.ID] {
				continue
			}
			comment.Replies = append(comment.Replies, session.Reply{
				ID:                 session.RandomReplyID(),
				Body:               r.Body,
				Author:             names.lookup(r.User.Login),
				CreatedAt:          r.CreatedAt,
				GitHubID:           r.ID,
				LastPushedBodyHash: bodyHashAtPush(r.Body),
			})
			added++
		}
	}

	cf.Comments = append(cf.Comments, comment)
	cj.Files[gc.Path] = cf
	return added + 1
}

func mergeOrphanReplies(cj *session.HunkyardJSON, roots []ghComment, replyMap map[int64][]ghComment, names userNameCache, pendingDeletes map[int64]bool) int {
	rootIDs := make(map[int64]struct{}, len(roots))
	for _, gc := range roots {
		rootIDs[gc.ID] = struct{}{}
	}

	added := 0
	for parentID, childReplies := range replyMap {
		if _, handled := rootIDs[parentID]; handled {
			continue
		}
		filePath, ci, found := findCommentByGitHubID(cj, parentID)
		if !found {
			continue
		}
		cf := cj.Files[filePath]
		added += appendNewGHReplies(cf.Comments, ci, childReplies, names, pendingDeletes)
		cj.Files[filePath] = cf
	}
	return added
}

func mergeGHComments(cj *session.HunkyardJSON, ghComments []ghComment) int {
	return mergeGHCommentsScoped(cj, ghComments, inheritedScope{}, nil)
}

func mergeGHCommentsScoped(cj *session.HunkyardJSON, ghComments []ghComment, scope inheritedScope, threadResolved map[int64]bool) int {
	return mergeGHCommentsWithNames(cj, ghComments, make(userNameCache), scope, threadResolved)
}

func mergeGHCommentsWithNames(cj *session.HunkyardJSON, ghComments []ghComment, names userNameCache, scope inheritedScope, threadResolved map[int64]bool) int {
	now := time.Now().UTC().Format(time.RFC3339)
	cj.UpdatedAt = now

	roots, replyMap := separateRootsAndReplies(ghComments)

	remoteDeletes := session.GitHubRemoteDeletes(*cj)
	pendingDeletes := make(map[int64]bool, len(remoteDeletes))
	for _, ref := range remoteDeletes {
		pendingDeletes[ref.CommentID] = true
	}

	added := 0
	for _, gc := range roots {
		added += mergeRootComment(cj, gc, replyMap, now, names, scope, pendingDeletes, threadResolved)
	}
	added += mergeOrphanReplies(cj, roots, replyMap, names, pendingDeletes)

	return added
}

func threadResolvedForRoot(rootID int64, replies []ghComment, threadResolved map[int64]bool) (bool, bool) {
	if threadResolved == nil {
		return false, false
	}
	if r, ok := threadResolved[rootID]; ok {
		return r, true
	}
	for _, rc := range replies {
		if r, ok := threadResolved[rc.ID]; ok {
			return r, true
		}
	}
	return false, false
}

type ghReplyForPush struct {
	ParentGHID int64
	Body       string
}

func collectNewRepliesForPush(cf session.HunkyardJSONFile, rewrite bodyRewriter) []ghReplyForPush {
	if rewrite == nil {
		rewrite = session.StripBodyRewriter
	}
	var replies []ghReplyForPush
	for _, c := range cf.Comments {
		if c.GitHubID == 0 {
			continue
		}
		for _, r := range c.Replies {
			if r.GitHubID == 0 {
				replies = append(replies, ghReplyForPush{
					ParentGHID: c.GitHubID,
					Body:       rewrite(r.Body),
				})
			}
		}
	}
	return replies
}

type ghEditForPush struct {
	GitHubID int64
	Path     string
	Body     string
	IsReply  bool
}

// A record with GitHubID != 0 and empty LastPushedBodyHash is enqueued: the
// remote ID exists but we never recorded what we pushed, so the local body
// is canonical and should be PATCHed up.
func collectEditedForPush(cj session.HunkyardJSON) []ghEditForPush {
	var out []ghEditForPush
	paths := make([]string, 0, len(cj.Files))
	for p := range cj.Files {
		paths = append(paths, p)
	}
	sort.Strings(paths)
	for _, path := range paths {
		cf := cj.Files[path]
		for _, c := range cf.Comments {
			if c.Resolved {
				continue
			}
			if c.GitHubID != 0 && c.LastPushedBodyHash != bodyHashAtPush(c.Body) {
				out = append(out, ghEditForPush{
					GitHubID: c.GitHubID,
					Path:     path,
					Body:     c.Body,
				})
			}
			for _, r := range c.Replies {
				if r.GitHubID != 0 && r.LastPushedBodyHash != bodyHashAtPush(r.Body) {
					out = append(out, ghEditForPush{
						GitHubID: r.GitHubID,
						Body:     r.Body,
						IsReply:  true,
					})
				}
			}
		}
	}
	return out
}

func patchGHComment(ghID int64, body string) error {
	payload, err := json.Marshal(map[string]any{"body": body})
	if err != nil {
		return fmt.Errorf("marshal patch: %w", err)
	}
	cmd := exec.Command("gh", "api",
		fmt.Sprintf("repos/{owner}/{repo}/pulls/comments/%d", ghID),
		"--method", "PATCH",
		"--input", "-",
	)
	cmd.Stdin = bytes.NewReader(payload)
	output, err := cmd.CombinedOutput()
	if err != nil {
		if isGHAuthFailure(output) {
			return fmt.Errorf("gh api patch: %s: %w", strings.TrimSpace(string(output)), errGHAuthFailed)
		}
		return fmt.Errorf("gh api patch: %s: %w", string(output), err)
	}
	return nil
}

func updateHunkyardJSONWithEditedBodies(hunkyardPath string, succeeded []ghEditForPush) error {
	if len(succeeded) == 0 {
		return nil
	}
	successByID := make(map[int64]string, len(succeeded))
	for _, e := range succeeded {
		successByID[e.GitHubID] = e.Body
	}

	data, err := os.ReadFile(hunkyardPath)
	if err != nil {
		return err
	}
	var cj session.HunkyardJSON
	if err := json.Unmarshal(data, &cj); err != nil {
		return err
	}
	for path, cf := range cj.Files {
		for i, c := range cf.Comments {
			if body, ok := successByID[c.GitHubID]; ok && c.GitHubID != 0 {
				cf.Comments[i].Body = body
				cf.Comments[i].LastPushedBodyHash = bodyHashAtPush(body)
			}
			for j, r := range c.Replies {
				if body, ok := successByID[r.GitHubID]; ok && r.GitHubID != 0 {
					cf.Comments[i].Replies[j].Body = body
					cf.Comments[i].Replies[j].LastPushedBodyHash = bodyHashAtPush(body)
				}
			}
		}
		cj.Files[path] = cf
	}
	out, err := json.MarshalIndent(cj, "", "  ")
	if err != nil {
		return err
	}
	return config.AtomicWriteFile(hunkyardPath, append(out, '\n'), 0644)
}

func postGHReply(id ChangeID, parentGHID int64, body string) (int64, error) {
	payload, err := json.Marshal(map[string]any{
		"body":        body,
		"in_reply_to": parentGHID,
	})
	if err != nil {
		return 0, fmt.Errorf("marshal reply: %w", err)
	}
	cmd := exec.Command("gh", ghAPIArgs(id,
		fmt.Sprintf("repos/{owner}/{repo}/pulls/%d/comments", id.Number),
		"--method", "POST",
		"--input", "-",
	)...)
	cmd.Stdin = bytes.NewReader(payload)
	output, err := cmd.CombinedOutput()
	if err != nil {
		if isGHAuthFailure(output) {
			return 0, fmt.Errorf("gh api: %s: %w", strings.TrimSpace(string(output)), errGHAuthFailed)
		}
		return 0, fmt.Errorf("gh api: %s: %w", string(output), err)
	}
	var resp struct {
		ID int64 `json:"id"`
	}
	if err := json.Unmarshal(output, &resp); err != nil {
		return 0, fmt.Errorf("parsing reply response: %w", err)
	}
	return resp.ID, nil
}

func postPushReplies(id ChangeID, allReplies []ghReplyForPush) (map[replyKey]int64, int, bool) {
	replyCount := 0
	replyIDs := make(map[replyKey]int64)
	authFailed := false
	for _, reply := range allReplies {
		replyID, err := postGHReply(id, reply.ParentGHID, reply.Body)
		if err != nil {
			fmt.Fprintf(os.Stderr, "Warning: failed to post reply: %v\n", err)
			if errors.Is(err, errGHAuthFailed) {
				authFailed = true
				break
			}
			continue
		}
		replyCount++
		if replyID != 0 {
			replyIDs[replyKey{ParentGHID: reply.ParentGHID, BodyPrefix: truncateStr(reply.Body, 60)}] = replyID
		}
	}
	if replyCount > 0 {
		fmt.Printf("Posted %d replies\n", replyCount)
	}
	return replyIDs, replyCount, authFailed
}

func hunkyardJSONToGHComments(cj session.HunkyardJSON) []map[string]any {
	var result []map[string]any
	for path, cf := range cj.Files {
		for _, c := range cf.Comments {
			if c.Resolved {
				continue
			}
			if c.GitHubID != 0 {
				continue
			}
			comment := map[string]any{
				"path": path,
				"line": c.EndLine,
				"side": githubReviewSide(c.Side),
				"body": session.StripBodyRewriter(c.Body),
			}
			if c.StartLine != c.EndLine {
				comment["start_line"] = c.StartLine
				comment["start_side"] = githubReviewSide(c.Side)
			}
			result = append(result, comment)
		}
	}
	return result
}

func githubReviewSide(side string) string {
	switch strings.ToUpper(side) {
	case "LEFT", "OLD":
		return "LEFT"
	default:
		return "RIGHT"
	}
}

func parsePushEvent(flag string) (string, error) {
	switch flag {
	case "", "comment":
		return "COMMENT", nil
	case "approve":
		return "APPROVE", nil
	case "request-changes":
		return "REQUEST_CHANGES", nil
	default:
		return "", fmt.Errorf("invalid --event value %q (valid: comment, approve, request-changes)", flag)
	}
}

func buildReviewPayload(comments []map[string]any, message string, event string) ([]byte, error) {
	if comments == nil {
		comments = []map[string]any{}
	}
	review := map[string]any{
		"event":    event,
		"body":     message,
		"comments": comments,
	}
	return json.Marshal(review)
}

// gh's stderr only carries the status line (e.g. "gh: Unprocessable Entity
// (HTTP 422)"), so without this the reason GitHub gave (e.g. "Line could not
// be resolved") is lost.
func ghAPIErrorDetail(stdout []byte) string {
	var body struct {
		Errors []json.RawMessage `json:"errors"`
	}
	if err := json.Unmarshal(bytes.TrimSpace(stdout), &body); err != nil {
		return ""
	}
	details := make([]string, 0, len(body.Errors))
	for _, raw := range body.Errors {
		if d := ghAPIErrorEntry(raw); d != "" {
			details = append(details, d)
		}
	}
	return strings.Join(details, "; ")
}

func ghAPIErrorEntry(raw json.RawMessage) string {
	var str string
	if err := json.Unmarshal(raw, &str); err == nil {
		return str
	}
	var obj struct {
		Message string `json:"message"`
		Field   string `json:"field"`
		Code    string `json:"code"`
	}
	if err := json.Unmarshal(raw, &obj); err != nil {
		return ""
	}
	if obj.Message != "" {
		return obj.Message
	}
	return strings.TrimSpace(obj.Field + " " + obj.Code)
}

func createGHReview(id ChangeID, comments []map[string]any, message string, event string) (map[string]int64, error) {
	data, err := buildReviewPayload(comments, message, event)
	if err != nil {
		return nil, fmt.Errorf("marshaling review: %w", err)
	}

	var stdout, stderr bytes.Buffer
	cmd := exec.Command("gh", ghAPIArgs(id,
		fmt.Sprintf("repos/{owner}/{repo}/pulls/%d/reviews", id.Number),
		"--method", "POST",
		"--input", "-",
	)...)
	cmd.Stdin = bytes.NewReader(data)
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr
	if err := cmd.Run(); err != nil {
		combined := append(append([]byte{}, stdout.Bytes()...), stderr.Bytes()...)
		if isGHAuthFailure(combined) {
			return nil, fmt.Errorf("creating review: %s: %w", strings.TrimSpace(stderr.String()), errGHAuthFailed)
		}
		msg := strings.TrimSpace(stderr.String())
		if detail := ghAPIErrorDetail(stdout.Bytes()); detail != "" {
			msg = strings.TrimSpace(msg + ": " + detail)
		}
		if msg != "" {
			return nil, fmt.Errorf("creating review: %s", msg)
		}
		return nil, fmt.Errorf("creating review: %w", err)
	}

	// The create-review response does not include comment objects — only the review itself.
	var reviewResp struct {
		ID int64 `json:"id"`
	}
	idMap := make(map[string]int64)
	if err := json.Unmarshal(stdout.Bytes(), &reviewResp); err != nil || reviewResp.ID == 0 {
		return idMap, nil //nolint:nilerr // non-fatal: review was created, just can't map IDs
	}

	// The review-scoped endpoint only returns this review's comments, in order,
	// so they map to our input by position.
	commentOut, err := exec.Command("gh", ghAPIArgs(id,
		fmt.Sprintf("repos/{owner}/{repo}/pulls/%d/reviews/%d/comments", id.Number, reviewResp.ID),
	)...).Output()
	if err != nil {
		return idMap, nil //nolint:nilerr // non-fatal: review was created, comment ID mapping is best-effort
	}
	var reviewComments []struct {
		ID int64 `json:"id"`
	}
	if err := json.Unmarshal(commentOut, &reviewComments); err == nil {
		for i, rc := range reviewComments {
			if i < len(comments) {
				path, _ := comments[i]["path"].(string)
				line, _ := comments[i]["line"].(int)
				key := fmt.Sprintf("%s:%d", path, line)
				idMap[key] = rc.ID
			}
		}
	}
	return idMap, nil
}

type replyKey struct {
	ParentGHID int64
	BodyPrefix string
}

func updateHunkyardJSONWithGitHubIDs(hunkyardPath string, commentIDs map[string]int64, replyIDs map[replyKey]int64) error {
	data, err := os.ReadFile(session.ReviewPathsFor(hunkyardPath).Review)
	if err != nil {
		return err
	}
	var cj session.HunkyardJSON
	if err := json.Unmarshal(data, &cj); err != nil {
		return err
	}

	for path, cf := range cj.Files {
		for i, c := range cf.Comments {
			if c.GitHubID == 0 {
				key := fmt.Sprintf("%s:%d", path, c.EndLine)
				if id, ok := commentIDs[key]; ok {
					cf.Comments[i].GitHubID = id
					cf.Comments[i].LastPushedBodyHash = bodyHashAtPush(cf.Comments[i].Body)
				}
			}
			for j, r := range c.Replies {
				if r.GitHubID == 0 && cf.Comments[i].GitHubID != 0 {
					rk := replyKey{ParentGHID: cf.Comments[i].GitHubID, BodyPrefix: truncateStr(r.Body, 60)}
					if id, ok := replyIDs[rk]; ok {
						cf.Comments[i].Replies[j].GitHubID = id
						cf.Comments[i].Replies[j].LastPushedBodyHash = bodyHashAtPush(cf.Comments[i].Replies[j].Body)
					}
				}
			}
		}
		cj.Files[path] = cf
	}

	out, err := json.MarshalIndent(cj, "", "  ")
	if err != nil {
		return err
	}
	return config.AtomicWriteFile(session.ReviewPathsFor(hunkyardPath).Review, append(out, '\n'), 0644)
}

func collectDeletesForPush(cj session.HunkyardJSON) []int64 {
	refs := session.GitHubRemoteDeletes(cj)
	if len(refs) == 0 {
		return nil
	}
	out := make([]int64, len(refs))
	for i, ref := range refs {
		out[i] = ref.CommentID
	}
	return out
}

func deleteGHComment(ghID int64) (int, error) {
	// `gh api --include` writes the response headers (incl. status line) to
	// stdout so we can extract the status. On non-2xx gh exits non-zero, so
	// we read CombinedOutput and parse regardless.
	cmd := exec.Command("gh", "api",
		fmt.Sprintf("repos/{owner}/{repo}/pulls/comments/%d", ghID),
		"--method", "DELETE",
		"--include",
	)
	output, runErr := cmd.CombinedOutput()
	status := parseGHIncludeStatus(output)
	if status >= 200 && status < 300 {
		return status, nil
	}
	if status == 404 || status == 403 {
		return status, nil
	}
	if status == 401 || isGHAuthFailure(output) {
		return status, fmt.Errorf("gh api delete: %s: %w", strings.TrimSpace(string(output)), errGHAuthFailed)
	}
	if runErr != nil {
		return status, fmt.Errorf("gh api delete: %s: %w", strings.TrimSpace(string(output)), runErr)
	}
	return status, fmt.Errorf("gh api delete: unexpected status %d: %s", status, strings.TrimSpace(string(output)))
}

func parseGHIncludeStatus(out []byte) int {
	line := string(out)
	if i := strings.IndexByte(line, '\n'); i >= 0 {
		line = line[:i]
	}
	fields := strings.Fields(line)
	for _, f := range fields {
		if n, err := strconv.Atoi(f); err == nil && n >= 100 && n < 600 {
			return n
		}
	}
	return 0
}

func updateHunkyardJSONAfterDeletes(hunkyardPath string, drained []int64) error {
	if len(drained) == 0 {
		return nil
	}
	drainedSet := make(map[int64]struct{}, len(drained))
	for _, id := range drained {
		drainedSet[id] = struct{}{}
	}

	data, err := os.ReadFile(session.ReviewPathsFor(hunkyardPath).Review)
	if err != nil {
		return err
	}
	var cj session.HunkyardJSON
	if err := json.Unmarshal(data, &cj); err != nil {
		return err
	}

	refs := session.GitHubRemoteDeletes(cj)
	kept := make([]session.RemoteRef, 0, len(refs))
	for _, ref := range refs {
		if _, drained := drainedSet[ref.CommentID]; drained {
			continue
		}
		kept = append(kept, ref)
	}
	session.ReplaceGitHubRemoteDeletes(&cj, kept)

	out, err := json.MarshalIndent(cj, "", "  ")
	if err != nil {
		return err
	}
	return config.AtomicWriteFile(session.ReviewPathsFor(hunkyardPath).Review, append(out, '\n'), 0644)
}

func truncateStr(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n])
}
