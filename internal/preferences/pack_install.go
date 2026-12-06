package preferences

import (
	"cmp"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"
)

// packSource is where an installed pack came from, so it can be updated.
// A git source is pinned to the commit that was installed.
type packSource struct {
	Path   string `json:"path,omitempty"`   // a local folder
	Git    string `json:"git,omitempty"`    // a repository URL or path
	Ref    string `json:"ref,omitempty"`    // the branch, tag or commit asked for
	Subdir string `json:"subdir,omitempty"` // the pack folder inside the repository
	Commit string `json:"commit,omitempty"` // the commit installed
}

// parsePackSource reads "DIR", "URL", "URL#ref" or "URL#ref//subdir"
// ("URL//subdir" for the default branch).
func parsePackSource(text string) (packSource, error) {
	if text == "" || strings.HasPrefix(text, "-") {
		return packSource{}, fmt.Errorf("a pack source is a folder or a git URL")
	}
	isGit := strings.Contains(text, "://") || strings.HasPrefix(text, "git@") || strings.Contains(text, ".git")
	if !isGit {
		absolute, err := filepath.Abs(text)
		return packSource{Path: absolute}, err
	}
	source := packSource{Git: text}
	if at := strings.LastIndex(text, ".git//"); at >= 0 {
		source.Git, source.Subdir = text[:at+4], text[at+6:]
	}
	if url, rest, found := strings.Cut(source.Git, "#"); found {
		source.Git = url
		source.Ref, source.Subdir, _ = strings.Cut(rest, "//")
	}
	source.Subdir = filepath.ToSlash(filepath.Clean("/" + source.Subdir))[1:]
	if strings.HasPrefix(source.Ref, "-") || strings.HasPrefix(source.Git, "-") {
		return packSource{}, fmt.Errorf("invalid pack source %q", text)
	}
	return source, nil
}

func gitRun(dir string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	command := exec.CommandContext(ctx, "git", args...)
	command.Dir = dir
	command.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0")
	out, err := command.CombinedOutput()
	if err != nil {
		return "", fmt.Errorf("git %s: %s", args[0], strings.TrimSpace(string(out)))
	}
	return strings.TrimSpace(string(out)), nil
}

// fetch brings the source's files to a local folder and returns the
// repository root, the pack folder in it and the commit (for git).
func (source packSource) fetch(into string) (root, pack, commit string, err error) {
	if source.Git == "" {
		return source.Path, source.Path, "", nil
	}
	if source.Ref == "" {
		_, err = gitRun("", "clone", "--quiet", "--depth", "1", "--no-tags", "--", source.Git, into)
	} else if _, err = gitRun("", "clone", "--quiet", "--depth", "1", "--branch", source.Ref, "--", source.Git, into); err != nil {
		_ = os.RemoveAll(into)
		if _, err = gitRun("", "clone", "--quiet", "--", source.Git, into); err == nil {
			_, err = gitRun(into, "checkout", "--quiet", "--detach", source.Ref)
		}
	}
	if err != nil {
		return "", "", "", err
	}
	if commit, err = gitRun(into, "rev-parse", "HEAD"); err != nil {
		return "", "", "", err
	}
	return into, filepath.Join(into, filepath.FromSlash(source.Subdir)), commit, nil
}

// installPack copies the pack at source into the store and imports the
// copy, so the pack no longer depends on where it came from. Without
// apply it reports what would be imported and lists the rules.
func (s *Store) installPack(source packSource, reach []packReach, apply bool) (map[string]any, error) {
	for _, one := range reach {
		if err := one.validate(); err != nil {
			return nil, err
		}
	}
	work, err := os.MkdirTemp("", "hunkyard-pack-")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(work) }()
	_, folder, commit, err := source.fetch(filepath.Join(work, "source"))
	if err != nil {
		return nil, err
	}
	source.Commit = commit
	return s.installPackFolder(folder, source, reach, apply)
}

func (s *Store) installPackFolder(folder string, source packSource, reach []packReach, apply bool) (map[string]any, error) {
	content, err := readPackDir(folder)
	if err != nil {
		return nil, err
	}
	manifest, found, err := readPackManifest(folder)
	if err != nil || !found {
		return nil, cmp.Or(err, fmt.Errorf("a pack to install needs pack.json"))
	}
	name := "shared-" + manifest.Name
	preview, err := s.importPack(folder, packTarget{scope: "global"}, true)
	if err != nil {
		return nil, err
	}
	rules := []map[string]any{}
	for _, d := range content.directives {
		rules = append(rules, map[string]any{"file": content.files[d.file].Name, "tier": content.files[d.file].Tier, "key": d.key, "directive": d.directive})
	}
	result := map[string]any{"status": "preview", "pack": name, "version": manifest.Version, "title": manifest.Title, "source": source, "added": preview.Added, "changed": preview.Changed, "removed": preview.Removed, "kept": preview.Kept, "rules": rules}
	if !apply {
		return result, nil
	}
	stored, err := s.storePackCopy(folder, manifest.Name, content)
	if err != nil {
		return nil, err
	}
	imported, err := s.importPack(stored, packTarget{scope: "global"}, false)
	if err != nil {
		return nil, err
	}
	err = s.withGenerationLock(func() error {
		registry := s.loadPackRegistry()
		entry := registry.Packs[name]
		entry.Source, entry.Disabled = &source, false
		if len(reach) > 0 {
			entry.Reach = reach
		}
		registry.Packs[name] = entry
		return s.savePackRegistry(registry)
	})
	result["status"], result["generation_id"] = imported.Status, imported.GenerationID
	if err == nil {
		switch imported.Status {
		case "imported":
			s.recordPack("install", name, source.Git, imported.Added+imported.Changed)
		case "updated":
			s.recordPack("update", name, source.Git, imported.Added+imported.Changed)
		}
	}
	delete(result, "rules")
	return result, err
}

// storePackCopy replaces the store's copy of a pack with the files of
// folder that the pack reads, and returns the copy's folder.
func (s *Store) storePackCopy(folder, name string, content packContent) (string, error) {
	stored := s.dataPath("packs", name)
	staged := stored + ".new"
	_ = os.RemoveAll(staged)
	names := []string{"SKILL.md", "pack.json"}
	for _, file := range content.files {
		names = append(names, file.Name)
	}
	for _, name := range names {
		data, err := os.ReadFile(filepath.Join(folder, filepath.FromSlash(name)))
		if err != nil {
			return "", err
		}
		target := filepath.Join(staged, filepath.FromSlash(name))
		if err := ensureDirectory(filepath.Dir(target)); err != nil {
			return "", err
		}
		if err := os.WriteFile(target, data, 0o644); err != nil {
			return "", err
		}
	}
	if err := os.RemoveAll(stored); err != nil {
		return "", err
	}
	if err := os.Rename(staged, stored); err != nil {
		return "", err
	}
	return stored, nil
}

// updatePacks installs the current content of the named packs' sources
// (every pack with a source when names is empty).
func (s *Store) updatePacks(names []string, apply bool) ([]map[string]any, error) {
	registry := s.loadPackRegistry()
	if len(names) == 0 {
		for name, entry := range registry.Packs {
			if entry.Source != nil && !entry.Disabled {
				names = append(names, name)
			}
		}
		sort.Strings(names)
	}
	results := []map[string]any{}
	for _, name := range names {
		entry, known := registry.Packs[name]
		if !known || entry.Source == nil {
			return results, fmt.Errorf("pack %s was not installed from a source; import its folder again", name)
		}
		source := *entry.Source
		previous := source.Commit
		source.Commit = ""
		result, err := s.installPack(source, nil, apply)
		if err != nil {
			return results, fmt.Errorf("%s: %w", name, err)
		}
		result["previous_commit"] = previous
		results = append(results, result)
	}
	return results, nil
}

// SetPackEnabled turns a whole installed pack off, keeping its copy, its
// reach and its muted rules, or back on.
func (s *Store) SetPackEnabled(name string, enabled bool) (map[string]any, error) {
	registry := s.loadPackRegistry()
	entry, known := registry.Packs[name]
	if !known || entry.Source == nil {
		return nil, fmt.Errorf("no installed pack named %s", name)
	}
	if enabled == !entry.Disabled {
		return map[string]any{"status": "unchanged", "pack": name, "enabled": enabled}, nil
	}
	rules := 0
	if enabled {
		imported, err := s.importPack(s.dataPath("packs", strings.TrimPrefix(name, "shared-")), packTarget{scope: "global"}, false)
		if err != nil {
			return nil, err
		}
		rules = imported.Added + imported.Changed + imported.Kept
	} else {
		err := s.withGenerationLock(func() error {
			current, err := s.loadCurrent()
			if err != nil || current == nil {
				return err
			}
			removed := map[string]bool{}
			for _, r := range current.Rules.rules {
				if r["pack"] == name {
					removed[textField(r["id"])] = true
				}
			}
			rules = len(removed)
			_, err = s.commitPackRules(current, withoutRules(current.Rules.rules, removed), map[string]any{"pack": name, "action": "disable"})
			return err
		})
		if err != nil {
			return nil, err
		}
	}
	err := s.withGenerationLock(func() error {
		registry := s.loadPackRegistry()
		kept := registry.Packs[name]
		kept.Disabled, kept.Source, kept.Reach = !enabled, entry.Source, entry.Reach
		if !enabled {
			kept.Muted, kept.Rules = entry.Muted, 0
		}
		registry.Packs[name] = kept
		return s.savePackRegistry(registry)
	})
	if err == nil {
		s.recordPack(map[bool]string{true: "enable", false: "disable"}[enabled], name, gitOf(entry.Source), rules)
	}
	return map[string]any{"status": map[bool]string{true: "enabled", false: "disabled"}[enabled], "pack": name, "enabled": enabled}, err
}

// forgetPackCopy removes the store's copy of a removed pack.
func (s *Store) forgetPackCopy(name string) {
	if short, ok := strings.CutPrefix(name, "shared-"); ok && !slices.Contains([]string{"", ".", ".."}, short) {
		_ = os.RemoveAll(s.dataPath("packs", short))
	}
}
