package preferences

import (
	"context"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// packReach limits an installed pack to some repositories: those under a
// directory, or those whose origin remote matches a pattern such as
// "github.com/acme/*". A pack with no reach applies everywhere.
type packReach struct {
	PathPrefix string `json:"path_prefix,omitempty"`
	Remote     string `json:"remote,omitempty"`
}

func (r packReach) validate() error {
	switch {
	case (r.PathPrefix == "") == (r.Remote == ""):
		return fmt.Errorf("a pack reach names a directory or a remote pattern")
	case r.PathPrefix != "" && !filepath.IsAbs(r.PathPrefix):
		return fmt.Errorf("a pack reach directory must be absolute: %s", r.PathPrefix)
	case r.Remote != "":
		if _, err := path.Match(r.Remote, "host/owner/name"); err != nil || strings.Count(r.Remote, "/") != 2 || len(r.Remote) > 200 {
			return fmt.Errorf("a pack reach remote is host/owner/name with * wildcards: %s", r.Remote)
		}
	}
	return nil
}

// workingPlace is where a session works, as pack reaches match it.
type workingPlace struct {
	dir    string // the repository's top level, or the working directory
	remote string // host/owner/name of origin, or ""
}

// workingPlace looks a directory up once for each hook call, which asks for
// it from several places; outside a hook call it looks it up every time.
func (s *Store) workingPlace(cwd string) workingPlace {
	if s.workingPlaces == nil {
		return workingPlaceFor(cwd)
	}
	if place, ok := s.workingPlaces.Load(cwd); ok {
		return place.(workingPlace)
	}
	place := workingPlaceFor(cwd)
	s.workingPlaces.Store(cwd, place)
	return place
}

func workingPlaceFor(cwd string) workingPlace {
	dir := cwd
	if top := strings.TrimSpace(gitOutput(cwd, "rev-parse", "--show-toplevel")); top != "" {
		dir = top
	}
	if resolved, err := filepath.EvalSymlinks(dir); err == nil {
		dir = resolved
	}
	return workingPlace{dir: dir, remote: remoteIdentity(strings.TrimSpace(gitOutput(cwd, "remote", "get-url", "origin")), sshHostName)}
}

// remoteIdentity reduces a git remote URL to host/owner/name. resolveHost
// maps an ssh host alias to the host it stands for.
func remoteIdentity(remote string, resolveHost func(string) string) string {
	if remote == "" {
		return ""
	}
	host, repository := "", ""
	if parsed, err := url.Parse(remote); err == nil && parsed.Host != "" {
		host, repository = parsed.Hostname(), parsed.Path
		if parsed.Scheme == "ssh" {
			host = resolveHost(host)
		}
	} else if at := strings.Index(remote, "@"); at >= 0 && strings.Contains(remote[at:], ":") {
		rest := remote[at+1:]
		colon := strings.Index(rest, ":")
		host, repository = resolveHost(rest[:colon]), rest[colon+1:]
	} else {
		return ""
	}
	repository = strings.TrimSuffix(strings.Trim(repository, "/"), ".git")
	if host == "" || strings.Count(repository, "/") != 1 {
		return ""
	}
	return strings.ToLower(host) + "/" + repository
}

// sshHostName resolves an ssh host alias through the user's ssh config.
func sshHostName(alias string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "ssh", "-G", alias).Output()
	if err != nil {
		return alias
	}
	for _, line := range strings.Split(string(out), "\n") {
		if name, ok := strings.CutPrefix(line, "hostname "); ok {
			return strings.TrimSpace(name)
		}
	}
	return alias
}

func (r packReach) covers(place workingPlace) bool {
	if r.Remote != "" {
		matched, _ := path.Match(strings.ToLower(r.Remote), strings.ToLower(place.remote))
		return matched && place.remote != ""
	}
	prefix := r.PathPrefix
	if resolved, err := filepath.EvalSymlinks(prefix); err == nil {
		prefix = resolved
	}
	rel, err := filepath.Rel(prefix, place.dir)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// reachableRules leaves out the rules of packs whose reach does not cover
// the working directory.
func (s *Store) reachableRules(rules []rule, cwd string) []rule {
	registry := s.loadPackRegistry()
	limited := false
	for _, entry := range registry.Packs {
		limited = limited || len(entry.Reach) > 0
	}
	if !limited {
		return s.reworded(rules)
	}
	if cwd == "" {
		cwd, _ = os.Getwd()
	}
	place := s.workingPlace(cwd)
	return s.reworded(slices.DeleteFunc(slices.Clone(rules), func(r rule) bool {
		reach := registry.Packs[textField(r["pack"])].Reach
		return len(reach) > 0 && !slices.ContainsFunc(reach, func(one packReach) bool { return one.covers(place) })
	}))
}

// deliverableRules are the rules a session in cwd can be sent: the reachable
// ones without the pack rules a personal rule overrules.
func (s *Store) deliverableRules(rules []rule, cwd, repo string) []rule {
	return withoutOverruled(s.reachableRules(rules, cwd), repo)
}

// setPackReach replaces where an installed pack applies; no reaches means
// everywhere.
func (s *Store) setPackReach(name string, reach []packReach) (map[string]any, error) {
	for _, one := range reach {
		if err := one.validate(); err != nil {
			return nil, err
		}
	}
	err := s.withGenerationLock(func() error {
		registry := s.loadPackRegistry()
		entry, known := registry.Packs[name]
		if !known || entry.Kind != "shared" || entry.Scope != "global" {
			return fmt.Errorf("no globally installed shared pack named %s", name)
		}
		entry.Reach = reach
		registry.Packs[name] = entry
		return s.savePackRegistry(registry)
	})
	return map[string]any{"status": "success", "pack": name, "reach": reach}, err
}
