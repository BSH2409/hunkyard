package github

import (
	"fmt"
	"net"
	"net/url"
	"strconv"
	"strings"
)

type ChangeID struct {
	Number  int
	Project string
	Host    string
}

func ParsePRSpec(spec string) (ChangeID, error) {
	if n, err := strconv.Atoi(spec); err == nil && n > 0 {
		return ChangeID{Number: n}, nil
	}
	u, err := url.Parse(spec)
	if err != nil || u.Hostname() == "" {
		return ChangeID{}, invalidPRSpec(spec)
	}
	parts := strings.Split(strings.Trim(u.Path, "/"), "/")
	// owner/repo/pull/N — optionally followed by tab suffixes (files, commits, …).
	if len(parts) < 4 || parts[2] != "pull" {
		return ChangeID{}, invalidPRSpec(spec)
	}
	n, err := strconv.Atoi(parts[3])
	if err != nil || n <= 0 {
		return ChangeID{}, invalidPRSpec(spec)
	}
	return ChangeID{
		Number:  n,
		Project: parts[0] + "/" + parts[1],
		Host:    normalizeGitHubHost(u.Host),
	}, nil
}

func invalidPRSpec(spec string) error {
	return fmt.Errorf("invalid --pr value %q (expected number or https://host/owner/repo/pull/N URL)", spec)
}

func normalizeGitHubHost(host string) string {
	host = strings.TrimSpace(host)
	if h, _, err := net.SplitHostPort(host); err == nil {
		host = h
	}
	if strings.EqualFold(host, "github.com") || strings.EqualFold(host, "www.github.com") {
		return "github.com"
	}
	return strings.ToLower(host)
}

func prRepoRef(id ChangeID) string {
	if id.Project == "" {
		return ""
	}
	if id.Host != "" && !strings.EqualFold(id.Host, "github.com") {
		return id.Host + "/" + id.Project
	}
	return id.Project
}

// When Project is set (from a full PR URL), pin the lookup with -R so the
// current checkout's remote cannot shadow a different owner/repo.
func prViewArgs(id ChangeID) []string {
	args := []string{"pr", "view", strconv.Itoa(id.Number)}
	if repo := prRepoRef(id); repo != "" {
		args = append(args, "-R", repo)
	}
	return append(args, "--json", prJSONFields)
}

func prCacheKey(id ChangeID) string {
	if repo := prRepoRef(id); repo != "" {
		return repo + "#" + strconv.Itoa(id.Number)
	}
	return strconv.Itoa(id.Number)
}

func ghAPIArgs(id ChangeID, endpointAndFlags ...string) []string {
	args := []string{"api"}
	if repo := prRepoRef(id); repo != "" {
		args = append(args, "-R", repo)
	}
	return append(args, endpointAndFlags...)
}

func resolveRepoOwnerName(id ChangeID) (string, string, error) {
	if id.Project != "" {
		parts := strings.SplitN(id.Project, "/", 2)
		if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
			return "", "", fmt.Errorf("invalid GitHub project %q", id.Project)
		}
		return parts[0], parts[1], nil
	}
	return fetchCurrentRepoOwnerName()
}

func ProjectFromRemoteURL(raw string) string {
	if raw == "" {
		return ""
	}
	// HTML PR URLs must yield owner/repo, not owner/repo/pull/N.
	if id, err := ParsePRSpec(raw); err == nil && id.Project != "" {
		return id.Project
	}
	if u, err := url.Parse(raw); err == nil && u.Host != "" {
		path := strings.TrimSuffix(strings.Trim(u.Path, "/"), ".git")
		parts := strings.Split(path, "/")
		if len(parts) >= 2 {
			return parts[0] + "/" + parts[1]
		}
		return path
	}
	return strings.TrimSuffix(strings.Trim(raw, "/"), ".git")
}
