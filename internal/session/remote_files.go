package session

import (
	"encoding/base64"
	"encoding/json"
	"fmt"
	"os/exec"
	"regexp"
	"strings"
)

var fetchPRFileContentFn = fetchPRFileContentReal

func fetchPRFileContent(repoOwner, repoName, sha, path string) ([]byte, error) {
	return fetchPRFileContentFn(repoOwner, repoName, sha, path)
}

func fetchPRFileContentReal(repoOwner, repoName, sha, path string) ([]byte, error) {
	endpoint := fmt.Sprintf("repos/%s/%s/contents/%s?ref=%s",
		repoOwner, repoName, path, sha)
	out, err := exec.Command("gh", "api", endpoint).Output()
	if err != nil {
		return nil, fmt.Errorf("gh api %s: %w", endpoint, err)
	}
	return decodePRFileContent(out)
}

type prFileContentResp struct {
	Content  string `json:"content"`
	Encoding string `json:"encoding"`
}

func decodePRFileContent(raw []byte) ([]byte, error) {
	var resp prFileContentResp
	if err := json.Unmarshal(raw, &resp); err != nil {
		return nil, fmt.Errorf("decoding contents API response: %w", err)
	}
	if resp.Encoding != "base64" {
		return nil, fmt.Errorf("unexpected contents encoding %q (want base64)", resp.Encoding)
	}
	// GitHub wraps the base64 payload at 60-char lines; the std base64
	// decoder rejects newlines, so collapse whitespace first.
	cleaned := strings.Map(func(r rune) rune {
		switch r {
		case '\n', '\r', '\t', ' ':
			return -1
		}
		return r
	}, resp.Content)
	data, err := base64.StdEncoding.DecodeString(cleaned)
	if err != nil {
		return nil, fmt.Errorf("base64-decoding contents: %w", err)
	}
	return data, nil
}

var prURLRepoRe = regexp.MustCompile(`^https?://[^/]+/([^/]+)/([^/]+)/pull/\d+(?:[/?#].*)?$`)

func parseRepoFromPRURL(u string) (owner, name string, ok bool) {
	m := prURLRepoRe.FindStringSubmatch(u)
	if m == nil {
		return "", "", false
	}
	return m[1], m[2], true
}
