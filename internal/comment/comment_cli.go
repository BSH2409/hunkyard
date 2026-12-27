package comment

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/BSH2409/hunkyard/internal/review"
	"github.com/BSH2409/hunkyard/internal/session"
)

// Checks both POSIX (/foo) and host (C:\\foo) notations,
// so the validator rejects /etc/passwd-style inputs on Windows where
// filepath.IsAbs("/foo") returns false. Run on the raw input — after
// filepath.Clean a leading "/" can be rewritten to "\\" on Windows and
// the prefix check would silently miss the attack.
func isAbsoluteOrTraversal(p string) bool {
	if filepath.IsAbs(p) {
		return true
	}
	if strings.HasPrefix(p, "/") || strings.HasPrefix(p, `\`) {
		return true
	}
	cleaned := filepath.Clean(p)
	return strings.HasPrefix(cleaned, "..")
}

func checkCommentCLIAllowed(hunkyardPath, form string) error {
	data, err := os.ReadFile(review.ReviewPathsFor(hunkyardPath).Review)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return err
	}
	var cj session.HunkyardJSON
	if err := json.Unmarshal(data, &cj); err != nil {
		return nil //nolint:nilerr // malformed review file: do not block CLI
	}
	if cj.ReviewType == "live" || cj.ReviewType == "preview" {
		return fmt.Errorf("%s is not supported for %s reviews; use: hunkyard comment --selector <css> [--route <path>] <body>", form, cj.ReviewType)
	}
	return nil
}

const (
	formReviewComment = "a review-level comment (hunkyard comment <body>)"
	formFileComment   = "a file comment (hunkyard comment <path> <body>)"
	formLineComment   = "a line comment (hunkyard comment <path>:<line> <body>)"
)

func commentFormFor(args []string) string {
	if len(args) == 1 {
		return formReviewComment
	}
	loc := args[0]
	if i := strings.LastIndex(loc, ":"); i > 0 && looksLikeLineSpec(loc[i+1:]) {
		return formLineComment
	}
	return formFileComment
}

func bulkEntryForm(e BulkCommentEntry) string {
	switch {
	case e.Line > 0 || e.LineSpec != "":
		return formLineComment
	case e.File != "" || e.Path != "":
		return formFileComment
	default:
		return formReviewComment
	}
}

func appendCommentScoped(cj *session.HunkyardJSON, filePath string, startLine, endLine int, body, author string, scope session.InheritedScope) {
	appendQuotedCommentScoped(cj, filePath, startLine, endLine, body, "", nil, author, scope)
}

func appendQuotedCommentScoped(cj *session.HunkyardJSON, filePath string, startLine, endLine int, body, quote string, quoteOffset *int, author string, scope session.InheritedScope) {
	now := time.Now().UTC().Format(time.RFC3339)
	cj.UpdatedAt = now

	cf, ok := cj.Files[filePath]
	if !ok {
		cf = session.HunkyardJSONFile{
			Status:   "modified",
			Comments: []session.Comment{},
		}
	}

	anchor := readAnchorFromDisk(reviewedFile(cj, filePath), startLine, endLine)

	c := session.StampWithFocus(session.Comment{
		AuthorKind:  "agent",
		ID:          session.RandomCommentID(),
		StartLine:   startLine,
		EndLine:     endLine,
		Body:        body,
		Quote:       quote,
		QuoteOffset: quoteOffset,
		Anchor:      anchor,
		Author:      author,
		CreatedAt:   now,
		UpdatedAt:   now,
		ReviewRound: currentRound(cj),
	}, scope.AsFocus())
	cf.Comments = append(cf.Comments, c)
	cj.Files[filePath] = cf
}

func currentRound(cj *session.HunkyardJSON) int {
	return max(cj.ReviewRound, 1)
}

// The command may run in another folder.
func reviewedFile(cj *session.HunkyardJSON, path string) string {
	if cj.Root == "" || filepath.IsAbs(path) {
		return path
	}
	// A plan review shows its latest version, current.md, under the plan's name.
	if plan, isMarkdown := strings.CutSuffix(path, ".md"); isMarkdown {
		if dir, err := session.PlanStorageDir(plan); err == nil && dir == cj.Root {
			return filepath.Join(dir, "current.md")
		}
	}
	return filepath.Join(cj.Root, path)
}

func checkLineRange(start, end int) error {
	if start < 1 {
		return fmt.Errorf("line must be > 0")
	}
	if end < start {
		return fmt.Errorf("line range %d-%d ends before it starts", start, end)
	}
	return nil
}

func readAnchorFromDisk(filePath string, startLine, endLine int) string {
	data, err := os.ReadFile(filePath)
	if err != nil {
		return ""
	}
	return session.ExtractAnchor(string(data), startLine, endLine)
}

func appendReply(cj *session.HunkyardJSON, commentID, body, author string, resolve bool, filterPath string) error {
	now := time.Now().UTC().Format(time.RFC3339)
	cj.UpdatedAt = now

	for i, c := range cj.ReviewComments {
		if c.ID == commentID {
			reply := session.Reply{
				AuthorKind:  "agent",
				ID:          session.RandomReplyID(),
				Body:        body,
				Author:      author,
				CreatedAt:   now,
				ReviewRound: cj.ReviewRound,
			}
			cj.ReviewComments[i].Replies = append(cj.ReviewComments[i].Replies, reply)
			cj.ReviewComments[i].UpdatedAt = now
			if resolve {
				cj.ReviewComments[i].Resolved = true
				cj.ReviewComments[i].ResolvedRound = cj.ReviewRound
			} else {
				// Match HTTP AddReviewCommentReply semantics: a non-resolving
				// reply unresolves a previously-resolved comment so the new
				// reply doesn't get hidden by the resolution filter.
				cj.ReviewComments[i].Resolved = false
				cj.ReviewComments[i].ResolvedRound = 0
			}
			return nil
		}
	}

	var found bool
	var foundPaths []string
	for filePath, cf := range cj.Files {
		if filterPath != "" && filePath != filterPath {
			continue
		}
		for i, c := range cf.Comments {
			if c.ID == commentID {
				foundPaths = append(foundPaths, filePath)
				if !found {
					found = true
					reply := session.Reply{
						AuthorKind:  "agent",
						ID:          session.RandomReplyID(),
						Body:        body,
						Author:      author,
						CreatedAt:   now,
						ReviewRound: cj.ReviewRound,
					}
					cf.Comments[i].Replies = append(cf.Comments[i].Replies, reply)
					cf.Comments[i].UpdatedAt = now
					if resolve {
						cf.Comments[i].Resolved = true
						cf.Comments[i].ResolvedRound = cj.ReviewRound
					} else {
						// Match HTTP AddReply semantics: a non-resolving reply
						// unresolves a previously-resolved comment so the new
						// reply doesn't get hidden by the resolution filter.
						cf.Comments[i].Resolved = false
						cf.Comments[i].ResolvedRound = 0
					}
					cj.Files[filePath] = cf
				}
			}
		}
	}

	if len(foundPaths) > 1 {
		return fmt.Errorf("comment %q found in multiple files (%s); use --path <file> to disambiguate",
			commentID, strings.Join(foundPaths, ", "))
	}
	if !found {
		if filterPath != "" {
			return fmt.Errorf("comment %q not found in file %q in review file", commentID, filterPath)
		}
		return fmt.Errorf("comment %q not found in review file", commentID)
	}
	return nil
}

func addCommentToHunkyardJSONScoped(filePath string, startLine, endLine int, body, author, outputDir string, scope session.InheritedScope) error {
	hunkyardPath, err := review.ResolveReviewPath(outputDir)
	if err != nil {
		return err
	}
	return addCommentToHunkyardJSONAtPath(filePath, startLine, endLine, body, author, hunkyardPath, scope)
}

func addCommentToHunkyardJSONAtPath(filePath string, startLine, endLine int, body, author, hunkyardPath string, scope session.InheritedScope) error {
	if isAbsoluteOrTraversal(filePath) {
		return fmt.Errorf("path %q must be relative and within the repository", filePath)
	}
	if err := checkLineRange(startLine, endLine); err != nil {
		return err
	}
	cleaned := filepath.Clean(filePath)
	// Review JSON is a cross-platform artefact (synced via GitHub),
	// so paths are stored with forward slashes regardless of host OS.
	cleaned = filepath.ToSlash(cleaned)

	return updateReviewFile(hunkyardPath, func(cj *session.HunkyardJSON) error {
		appendCommentScoped(cj, cleaned, startLine, endLine, body, author, scope)
		return nil
	})
}

// A review without comments is not stored,
// so its round and folders come from the daemon that serves it, if one runs:
// the command may run in another folder, and the daemon ignores a file from an
// earlier round. When it does not answer, the round stays unset, which the
// daemon accepts in every round.
func openReview(hunkyardPath string) (session.HunkyardJSON, error) {
	cj, err := review.LoadHunkyardJSON(hunkyardPath)
	if err != nil {
		return cj, err
	}
	if _, err := os.Stat(session.ReviewPathsFor(hunkyardPath).Review); !os.IsNotExist(err) {
		return cj, nil
	}
	if running := session.FindRunningReview(hunkyardPath); running != nil {
		cj.CWD, cj.CliArgs, cj.ReviewRound = running.CWD, running.Args, running.Round
		if running.Round > 0 {
			cj.Branch, cj.BaseRef, cj.Root = running.Branch, running.BaseRef, running.Root
		}
	}
	return cj, nil
}

// Runs under the review lock, so a running daemon's write cannot interleave with it.
func updateReviewFile(hunkyardPath string, change func(*session.HunkyardJSON) error) error {
	return session.WithReviewLock(hunkyardPath, func() error {
		cj, err := openReview(hunkyardPath)
		if err != nil {
			return err
		}
		if err := change(&cj); err != nil {
			return err
		}
		return review.SaveHunkyardJSON(hunkyardPath, cj)
	})
}

func addReplyToHunkyardJSON(commentID, body, author string, resolve bool, outputDir string, filterPath string) error {
	hunkyardPath, err := review.ResolveReviewPath(outputDir)
	if err != nil {
		return err
	}
	return addReplyToHunkyardJSONAtPath(commentID, body, author, resolve, hunkyardPath, filterPath)
}

func addReplyToHunkyardJSONAtPath(commentID, body, author string, resolve bool, hunkyardPath string, filterPath string) error {
	return addReplyToHunkyardJSONAtPathWithRedirect(commentID, body, author, resolve, hunkyardPath, filterPath, true)
}

func addReplyToHunkyardJSONAtPathWithRedirect(commentID, body, author string, resolve bool, hunkyardPath string, filterPath string, allowRedirect bool) error {
	err := updateReviewFile(hunkyardPath, func(cj *session.HunkyardJSON) error {
		return appendReply(cj, commentID, body, author, resolve, filterPath)
	})
	if err == nil || !allowRedirect || !strings.Contains(err.Error(), "not found") {
		return err
	}
	altPath, findErr := review.FindReviewFileByCommentID(commentID, hunkyardPath)
	if findErr != nil {
		return err
	}
	if altErr := updateReviewFile(altPath, func(cj *session.HunkyardJSON) error {
		return appendReply(cj, commentID, body, author, resolve, filterPath)
	}); altErr != nil {
		return err
	}
	fmt.Fprintf(os.Stderr, "Note: comment %s found in %s (not the resolved review file)\n", commentID, filepath.Base(altPath))
	return nil
}

type BulkCommentEntry struct {
	File     string `json:"file,omitempty"`
	Path     string `json:"path,omitempty"`
	Line     int    `json:"-"`
	LineSpec string `json:"-"`
	EndLine  int    `json:"end_line,omitempty"`
	Body     string `json:"body"`
	Author   string `json:"author,omitempty"`
	Scope    string `json:"scope,omitempty"`

	// CSSSelector and Pathname are aliases so a dom_anchor-shaped payload works.
	Selector    string `json:"selector,omitempty"`
	CSSSelector string `json:"css_selector,omitempty"`
	Route       string `json:"route,omitempty"`
	Pathname    string `json:"pathname,omitempty"`

	Quote       string `json:"quote,omitempty"`
	QuoteOffset *int   `json:"quote_offset,omitempty"`

	ReplyTo string `json:"reply_to,omitempty"`
	Resolve bool   `json:"resolve,omitempty"`
}

func (e *BulkCommentEntry) UnmarshalJSON(data []byte) error {
	// Use an alias to avoid infinite recursion
	type Alias BulkCommentEntry
	aux := &struct {
		Line json.RawMessage `json:"line,omitempty"`
		*Alias
	}{
		Alias: (*Alias)(e),
	}

	if err := json.Unmarshal(data, aux); err != nil {
		return err
	}

	if len(aux.Line) > 0 && string(aux.Line) != "null" {
		var lineInt int
		if err := json.Unmarshal(aux.Line, &lineInt); err == nil {
			e.Line = lineInt
			return nil
		}
		var lineStr string
		if err := json.Unmarshal(aux.Line, &lineStr); err == nil {
			e.LineSpec = lineStr
			return nil
		}
		return fmt.Errorf("line must be int or string, got %s", aux.Line)
	}
	return nil
}

func processBulkEntry(cj *session.HunkyardJSON, i int, e BulkCommentEntry, globalAuthor string, scope session.InheritedScope, pages livePageCache) error {
	if e.Body == "" {
		return fmt.Errorf("entry %d: body is required", i)
	}
	if e.Line < 0 {
		return fmt.Errorf("entry %d: line must be > 0", i)
	}

	author := e.Author
	if author == "" {
		author = globalAuthor
	}

	if e.ReplyTo != "" {
		return processBulkReply(cj, i, e, author)
	}

	if e.pinSelector() != "" || e.pinRoute() != "" || cj.ReviewType == "live" || cj.ReviewType == "preview" {
		return processBulkPinOrDOMReview(cj, i, e, author, pages)
	}

	if e.Scope == "review" || (e.File == "" && e.Path == "" && e.Line <= 0 && e.LineSpec == "") {
		if hasQuote(e) {
			return fmt.Errorf("entry %d: quote needs a line comment", i)
		}
		return processBulkReviewEntry(cj, i, e, author, scope)
	}

	return processBulkFileOrLineEntry(cj, i, e, author, scope)
}

func processBulkReply(cj *session.HunkyardJSON, i int, e BulkCommentEntry, author string) error {
	if e.pinSelector() != "" || e.pinRoute() != "" {
		return fmt.Errorf("entry %d: selector cannot be combined with reply_to", i)
	}
	if err := appendReply(cj, e.ReplyTo, e.Body, author, e.Resolve, e.File); err != nil {
		return fmt.Errorf("entry %d: %w", i, err)
	}
	return nil
}

func processBulkPinOrDOMReview(cj *session.HunkyardJSON, i int, e BulkCommentEntry, author string, pages livePageCache) error {
	if e.pinSelector() == "" && e.pinRoute() == "" {
		return fmt.Errorf("entry %d: %s is not supported for %s reviews; set \"selector\" on the entry (the JSON form of --selector)", i, bulkEntryForm(e), cj.ReviewType)
	}
	if e.File != "" || e.Path != "" || e.Line > 0 || e.LineSpec != "" {
		return fmt.Errorf("entry %d: selector cannot be combined with a file or line", i)
	}
	if hasQuote(e) {
		return fmt.Errorf("entry %d: quote is not valid on a pin", i)
	}
	if _, err := appendPin(cj, e.pinSelector(), e.pinRoute(), e.Body, author, pages); err != nil {
		return fmt.Errorf("entry %d: %w", i, err)
	}
	return nil
}

func processBulkReviewEntry(cj *session.HunkyardJSON, i int, e BulkCommentEntry, author string, scope session.InheritedScope) error {
	if e.Line > 0 || e.LineSpec != "" {
		return fmt.Errorf("entry %d: file is required for new comments", i)
	}
	if e.Scope != "review" && (e.File != "" || e.Path != "") {
		return fmt.Errorf("entry %d: file is required for new comments", i)
	}
	appendReviewCommentScoped(cj, e.Body, author, scope)
	return nil
}

func processBulkFileOrLineEntry(cj *session.HunkyardJSON, i int, e BulkCommentEntry, author string, scope session.InheritedScope) error {
	filePath := e.File
	if filePath == "" {
		filePath = e.Path
	}
	if filePath == "" {
		return fmt.Errorf("entry %d: file is required for new comments", i)
	}

	// Normalize backslashes before the traversal check — on Unix filepath.Clean
	// treats backslash as a literal character, so "subdir\..\..\etc\passwd" would
	// pass isAbsoluteOrTraversal and only reveal the traversal after conversion.
	normalizedPath := strings.ReplaceAll(filePath, `\`, "/")
	if isAbsoluteOrTraversal(normalizedPath) {
		return fmt.Errorf("entry %d: path %q must be relative and within the repository", i, filePath)
	}
	cleaned := filepath.ToSlash(filepath.Clean(normalizedPath))

	if e.Scope == "file" || (e.Line <= 0 && e.LineSpec == "" && e.Path != "" && e.File == "") {
		if hasQuote(e) {
			return fmt.Errorf("entry %d: quote needs a line comment", i)
		}
		appendFileCommentScoped(cj, cleaned, e.Body, author, scope)
		return nil
	}

	if e.Line <= 0 && e.LineSpec == "" {
		return fmt.Errorf("entry %d: line must be > 0", i)
	}

	return processBulkLineComment(cj, i, e, cleaned, author, scope)
}

func processBulkLineComment(cj *session.HunkyardJSON, i int, e BulkCommentEntry, cleaned, author string, scope session.InheritedScope) error {
	startLine := e.Line
	endLine := e.EndLine
	if endLine == 0 {
		endLine = startLine
	}

	if e.LineSpec != "" && startLine == 0 {
		var err error
		startLine, endLine, err = parseLineSpec(e.LineSpec)
		if err != nil {
			return fmt.Errorf("entry %d: invalid line spec %q", i, e.LineSpec)
		}
	}

	if err := checkLineRange(startLine, endLine); err != nil {
		return fmt.Errorf("entry %d: %w", i, err)
	}

	if e.QuoteOffset != nil && (*e.QuoteOffset < 0 || e.Quote == "") {
		return fmt.Errorf("entry %d: quote_offset needs a quote and must be >= 0", i)
	}

	appendQuotedCommentScoped(cj, cleaned, startLine, endLine, e.Body, e.Quote, e.QuoteOffset, author, scope)
	return nil
}

func hasQuote(e BulkCommentEntry) bool {
	return e.Quote != "" || e.QuoteOffset != nil
}

func parseLineSpec(spec string) (start, end int, err error) {
	if dashIdx := strings.Index(spec, "-"); dashIdx >= 0 {
		s, err1 := strconv.Atoi(spec[:dashIdx])
		e, err2 := strconv.Atoi(spec[dashIdx+1:])
		if err1 != nil || err2 != nil {
			if err1 != nil {
				return 0, 0, err1
			}
			return 0, 0, err2
		}
		return s, e, nil
	}
	n, err := strconv.Atoi(spec)
	if err != nil {
		return 0, 0, err
	}
	return n, n, nil
}

func bulkAddCommentsToHunkyardJSONScoped(entries []BulkCommentEntry, globalAuthor string, outputDir string, scope session.InheritedScope) error {
	primaryPath, err := review.ResolveReviewPath(outputDir)
	if err != nil {
		return err
	}
	return bulkAddCommentsToHunkyardJSONAtPath(entries, globalAuthor, primaryPath, scope)
}

func bulkAddCommentsToHunkyardJSONAtPath(entries []BulkCommentEntry, globalAuthor, primaryPath string, scope session.InheritedScope) error {
	return bulkAddCommentsToHunkyardJSONAtPathWithRedirect(entries, globalAuthor, primaryPath, scope, true)
}

func bulkAddCommentsToHunkyardJSONAtPathWithRedirect(entries []BulkCommentEntry, globalAuthor, primaryPath string, scope session.InheritedScope, allowRedirect bool) error {
	if len(entries) == 0 {
		return fmt.Errorf("no comment entries provided")
	}
	apply := func(cj *session.HunkyardJSON) error {
		pages := livePageCache{}
		for i, e := range entries {
			if err := processBulkEntry(cj, i, e, globalAuthor, scope, pages); err != nil {
				return err
			}
		}
		return nil
	}
	var targetPath string
	var redirected bool
	err := session.WithReviewLock(primaryPath, func() error {
		primary, err := openReview(primaryPath)
		if err != nil {
			return err
		}
		targetPath, _, redirected, err = resolveBulkTargetWithRedirect(entries, primaryPath, primary, allowRedirect)
		if err != nil || redirected {
			return err
		}
		if err := apply(&primary); err != nil {
			return err
		}
		return review.SaveHunkyardJSON(primaryPath, primary)
	})
	if err != nil {
		return err
	}
	// Replies routed to another review are written under that review's lock,
	// from a copy read while holding it.
	if redirected {
		if err := updateReviewFile(targetPath, apply); err != nil {
			return err
		}
	}
	if redirected {
		fmt.Fprintf(os.Stderr, "Note: replies routed to %s (not the cwd-resolved review file)\n", filepath.Base(targetPath))
	}
	return nil
}

func resolveBulkTargetWithRedirect(entries []BulkCommentEntry, primaryPath string, primary session.HunkyardJSON, allowRedirect bool) (string, session.HunkyardJSON, bool, error) {
	var replyIDs []string
	seen := map[string]bool{}
	for _, e := range entries {
		if e.ReplyTo == "" || seen[e.ReplyTo] {
			continue
		}
		seen[e.ReplyTo] = true
		replyIDs = append(replyIDs, e.ReplyTo)
	}

	if len(replyIDs) == 0 {
		return primaryPath, primary, false, nil
	}

	var inPrimary, missing []string
	for _, id := range replyIDs {
		if review.CJContainsCommentID(&primary, id) {
			inPrimary = append(inPrimary, id)
		} else {
			missing = append(missing, id)
		}
	}

	if len(missing) == 0 {
		return primaryPath, primary, false, nil
	}
	if len(inPrimary) > 0 {
		return "", session.HunkyardJSON{}, false, fmt.Errorf(
			"bulk targets multiple review files: %v exist in %s, but %v do not — split into per-file bulks",
			inPrimary, filepath.Base(primaryPath), missing,
		)
	}
	if !allowRedirect {
		return "", session.HunkyardJSON{}, false, fmt.Errorf("reply targets %v not found in selected review file", missing)
	}

	var altPath string
	for _, id := range missing {
		path, err := review.FindReviewFileByCommentID(id, primaryPath)
		if err != nil {
			return "", session.HunkyardJSON{}, false, fmt.Errorf("reply target %s: %w", id, err)
		}
		if altPath == "" {
			altPath = path
			continue
		}
		if path != altPath {
			return "", session.HunkyardJSON{}, false, fmt.Errorf(
				"bulk targets multiple review files: %s in %s, %s in %s — split into per-file bulks",
				missing[0], filepath.Base(altPath), id, filepath.Base(path),
			)
		}
	}

	altCJ, err := review.LoadHunkyardJSON(altPath)
	if err != nil {
		return "", session.HunkyardJSON{}, false, fmt.Errorf("load %s: %w", filepath.Base(altPath), err)
	}
	return altPath, altCJ, true, nil
}

func addReviewCommentToHunkyardJSONScoped(body, author, outputDir string, scope session.InheritedScope) error {
	hunkyardPath, err := review.ResolveReviewPath(outputDir)
	if err != nil {
		return err
	}
	return addReviewCommentToHunkyardJSONAtPath(body, author, hunkyardPath, scope)
}

func addReviewCommentToHunkyardJSONAtPath(body, author, hunkyardPath string, scope session.InheritedScope) error {
	return updateReviewFile(hunkyardPath, func(cj *session.HunkyardJSON) error {
		appendReviewCommentScoped(cj, body, author, scope)
		return nil
	})
}

func addFileCommentToHunkyardJSONScoped(filePath, body, author, outputDir string, scope session.InheritedScope) error {
	hunkyardPath, err := review.ResolveReviewPath(outputDir)
	if err != nil {
		return err
	}
	return addFileCommentToHunkyardJSONAtPath(filePath, body, author, hunkyardPath, scope)
}

func addFileCommentToHunkyardJSONAtPath(filePath, body, author, hunkyardPath string, scope session.InheritedScope) error {
	if isAbsoluteOrTraversal(filePath) {
		return fmt.Errorf("path %q must be relative and within the repository", filePath)
	}
	cleaned := filepath.Clean(filePath)
	// Review JSON is a cross-platform artefact (synced via GitHub),
	// so paths are stored with forward slashes regardless of host OS.
	cleaned = filepath.ToSlash(cleaned)

	return updateReviewFile(hunkyardPath, func(cj *session.HunkyardJSON) error {
		appendFileCommentScoped(cj, cleaned, body, author, scope)
		return nil
	})
}

func appendReviewCommentScoped(cj *session.HunkyardJSON, body, author string, scope session.InheritedScope) {
	now := time.Now().UTC().Format(time.RFC3339)
	cj.UpdatedAt = now

	c := session.StampWithFocus(session.Comment{
		AuthorKind:  "agent",
		ID:          session.RandomReviewCommentID(),
		Body:        body,
		Author:      author,
		Scope:       "review",
		CreatedAt:   now,
		UpdatedAt:   now,
		ReviewRound: currentRound(cj),
	}, scope.AsFocus())
	cj.ReviewComments = append(cj.ReviewComments, c)
}

func appendFileCommentScoped(cj *session.HunkyardJSON, filePath, body, author string, scope session.InheritedScope) {
	now := time.Now().UTC().Format(time.RFC3339)
	cj.UpdatedAt = now

	cf, ok := cj.Files[filePath]
	if !ok {
		cf = session.HunkyardJSONFile{
			Status:   "modified",
			Comments: []session.Comment{},
		}
	}

	c := session.StampWithFocus(session.Comment{
		AuthorKind:  "agent",
		ID:          session.RandomCommentID(),
		Body:        body,
		Author:      author,
		Scope:       "file",
		CreatedAt:   now,
		UpdatedAt:   now,
		ReviewRound: currentRound(cj),
	}, scope.AsFocus())
	cf.Comments = append(cf.Comments, c)
	cj.Files[filePath] = cf
}
