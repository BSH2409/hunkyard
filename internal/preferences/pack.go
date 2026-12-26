package preferences

import (
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/BSH2409/hunkyard/internal/strictjson"
)

// A team pack is a folder a team shares (committed in a repository, or passed
// around as files): SKILL.md lists reference/<surface>.md files under
// "## References", and each "- directive" bullet in them becomes one rule of
// that surface. A bullet written "- [key] directive" names its rule: the key
// identifies the rule across pack versions, so rewording it or moving it to
// another surface changes the rule in place and what refers to it still does.
// A bullet may carry the rule's example as two indented lines under it,
// "prefer: …" and "avoid: …", the way a persona file shows one.
// pack.json names the pack and pins its content digest. Packs
// are text: importing one only adds rules; it never changes guards, hooks or
// configuration, and personal rules keep winning over pack rules.

const (
	packFileLimit  = 1 << 20
	packFilesLimit = 64
	// RepositoryPackDir is where a repository keeps its team pack.
	RepositoryPackDir = ".hunkyard/preferences-pack"
)

var referenceLink = regexp.MustCompile(`!?\[[^\]\n]*\]\(([^)\s]+)(?:\s+["'][^)]*["'])?\)`)
var referencePath = regexp.MustCompile(`^reference/[a-z0-9-]+\.md$`)
var sectionHeading = regexp.MustCompile(`^##\s+`)
var referencesHeading = regexp.MustCompile(`^## References\s*$`)

type packManifest struct {
	SchemaVersion int    `json:"schema_version"`
	Name          string `json:"name"`
	Version       string `json:"version"`
	Author        string `json:"author,omitempty"`
	CreatedAt     string `json:"created_at"`
	Digest        string `json:"digest"`
	// Title, Emoji and Lines are how the pack presents itself when its
	// rules load: a display name, one emoji, and short status lines in
	// which "{n}" stands for the number of rules.
	Title string   `json:"title,omitempty"`
	Emoji string   `json:"emoji,omitempty"`
	Lines []string `json:"lines,omitempty"`
}

type packDirective struct {
	surface, key, directive string
	example                 *RuleExample
	signals                 []string
	file                    int // index into packContent.files
}

// packBullet is one "- " bullet of a pack file with the example lines
// indented under it.
type packBullet struct {
	text, prefer, avoid string
	signals             []string
}

func packBullets(text string) []packBullet {
	var bullets []packBullet
	open := false
	for _, line := range strings.Split(text, "\n") {
		trimmed := strings.TrimSpace(line)
		if bullet, ok := strings.CutPrefix(trimmed, "- "); ok {
			bullets = append(bullets, packBullet{text: bullet})
			open = true
			continue
		}
		indented := line != strings.TrimLeft(line, " \t")
		switch side, isPrefer := strings.CutPrefix(trimmed, "prefer: "); {
		case !open || !indented:
			open = open && trimmed == ""
		case isPrefer:
			bullets[len(bullets)-1].prefer = side
		default:
			if side, ok := strings.CutPrefix(trimmed, "avoid: "); ok {
				bullets[len(bullets)-1].avoid = side
			}
			if pattern, ok := strings.CutPrefix(trimmed, "signal: "); ok {
				bullets[len(bullets)-1].signals = append(bullets[len(bullets)-1].signals, pattern)
			}
		}
	}
	return bullets
}

var keyedBullet = regexp.MustCompile(`^\[(` + packKeyExpression + `)\] (.+)$`)

type packContent struct {
	digest     string
	directives []packDirective
	files      []packFile
	invalid    int
}

// packTarget says where a pack's rules apply.
type packTarget struct {
	scope      string // global | repository
	repoKey    string
	repository bool // the repository's own pack (named repo-<key>, pack.json optional)
}

// packResult reports one import.
type packResult struct {
	Status          string `json:"status"` // imported | updated | unchanged | dry_run
	Pack            string `json:"pack"`
	Version         string `json:"version,omitempty"`
	Added           int    `json:"added"`
	Kept            int    `json:"kept"`
	Changed         int    `json:"changed"`
	Removed         int    `json:"removed"`
	SkippedPersonal int    `json:"skipped_personal"`
	SkippedInvalid  int    `json:"skipped_invalid"`
	GenerationID    string `json:"generation_id,omitempty"`
}

// packEntry is one imported pack in packs.json.
type packEntry struct {
	Name       string     `json:"name"`
	Kind       string     `json:"kind"` // shared | repository
	Scope      string     `json:"scope"`
	RepoKey    string     `json:"repo_key,omitempty"`
	Version    string     `json:"version,omitempty"`
	Author     string     `json:"author,omitempty"`
	Digest     string     `json:"digest"`
	ImportedAt string     `json:"imported_at"`
	Rules      int        `json:"rules"`
	Title      string     `json:"title,omitempty"`
	Emoji      string     `json:"emoji,omitempty"`
	Lines      []string   `json:"lines,omitempty"`
	Files      []packFile `json:"files,omitempty"`
	// Source is where an installed pack came from; the store keeps a copy.
	Source *packSource `json:"source,omitempty"`
	// Disabled marks an installed pack that is turned off: its rules are
	// gone, and its copy, reach and muted rules wait for it to be enabled.
	Disabled bool `json:"disabled,omitempty"`
	// Reach limits a globally installed pack to some repositories.
	Reach []packReach `json:"reach,omitempty"`
	// Muted lists the pack's rules the user turned off. It outlives pack
	// updates, so a muted rule that a new version brings back stays off.
	Muted []string `json:"muted,omitempty"`
	// Declined marks a repository pack the user removed: session start
	// leaves it out until the pack's content (its digest) changes.
	Declined bool `json:"declined,omitempty"`
}

type packRegistry struct {
	SchemaVersion int                  `json:"schema_version"`
	Packs         map[string]packEntry `json:"packs"`
	Kits          map[string]kitEntry  `json:"kits,omitempty"`
}

// readPackDir reads a pack folder: SKILL.md plus
// only the reference/*.md files its References section links, each a
// regular file inside the folder.
//
//nolint:gocyclo // Every file is confined, size-checked and allowlisted before it is read.
func readPackDir(dir string) (packContent, error) {
	root, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return packContent{}, err
	}
	read := func(name string) (string, error) {
		path, err := filepath.EvalSymlinks(filepath.Join(root, filepath.FromSlash(name)))
		if err != nil {
			return "", err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return "", fmt.Errorf("pack file escapes the pack folder: %s", name)
		}
		info, err := os.Stat(path)
		if err != nil {
			return "", err
		}
		if !info.Mode().IsRegular() || info.Size() > packFileLimit {
			return "", fmt.Errorf("pack file must be a regular file of at most 1 MiB: %s", name)
		}
		data, err := os.ReadFile(path)
		return string(data), err
	}
	main, err := read("SKILL.md")
	if err != nil {
		return packContent{}, err
	}
	refs := []string{}
	inReferences := false
	for _, line := range strings.Split(main, "\n") {
		if referencesHeading.MatchString(line) {
			inReferences = true
			continue
		}
		if sectionHeading.MatchString(line) {
			inReferences = false
		}
		if !inReferences {
			continue
		}
		for _, link := range referenceLink.FindAllStringSubmatch(line, -1) {
			if !referencePath.MatchString(link[1]) {
				return packContent{}, fmt.Errorf("pack reference is not allowlisted: %q", link[1])
			}
			if !slices.Contains(refs, link[1]) {
				refs = append(refs, link[1])
			}
		}
	}
	if len(refs) > packFilesLimit {
		return packContent{}, fmt.Errorf("a pack lists at most %d reference files", packFilesLimit)
	}
	sort.Strings(refs)
	var combined strings.Builder
	combined.WriteString("SKILL.md\x00" + digest(main))
	content := packContent{}
	keys := map[string]bool{}
	for _, name := range refs {
		text, err := read(name)
		if err != nil {
			return packContent{}, err
		}
		combined.WriteString(name + "\x00" + digest(text))
		file, body, err := parsePackFile(name, text)
		if err != nil {
			return packContent{}, err
		}
		surface := file.Surface
		content.files = append(content.files, file)
		for _, bullet := range packBullets(body) {
			directive, key := normalize(bullet.text), ""
			if keyed := keyedBullet.FindStringSubmatch(directive); keyed != nil {
				key, directive = keyed[1], keyed[2]
			}
			privacy := sanitize(directive)
			if !slices.Contains(surfaces, surface) || directive == "" || len([]rune(directive)) > 240 || !privacy.Accepted || privacy.Excerpt != directive || keys[key] {
				content.invalid++
				continue
			}
			var example *RuleExample
			if bullet.prefer != "" || bullet.avoid != "" {
				checked, err := checkExample(RuleExample{Prefer: bullet.prefer, Avoid: bullet.avoid}, "")
				if err != nil {
					content.invalid++
					continue
				}
				example = &checked
			}
			if checkSignals(bullet.signals) != nil {
				content.invalid++
				continue
			}
			keys[key] = key != ""
			content.directives = append(content.directives, packDirective{surface: surface, key: key, directive: directive, example: example, signals: bullet.signals, file: len(content.files) - 1})
		}
	}
	core := 0
	for _, d := range content.directives {
		if content.files[d.file].Tier == packTierCore {
			core++
		}
	}
	if core > packCoreRuleLimit {
		return packContent{}, fmt.Errorf("a pack has at most %d core rules; this one has %d", packCoreRuleLimit, core)
	}
	content.digest = digest(combined.String())
	return content, nil
}

// repositoryPackDir returns the team pack folder of the repository at cwd.
func repositoryPackDir(cwd string) (string, error) {
	if cwd == "" {
		cwd = "."
	}
	top := gitOutput(cwd, "rev-parse", "--show-toplevel")
	if strings.TrimSpace(top) == "" {
		return "", fmt.Errorf("not inside a git repository")
	}
	return filepath.Join(strings.TrimSpace(top), filepath.FromSlash(RepositoryPackDir)), nil
}

func readPackManifest(dir string) (packManifest, bool, error) {
	// pack.json comes from a repository: like the pack's other files it must
	// be a small regular file, never a symlink to something unbounded.
	path := filepath.Join(dir, "pack.json")
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return packManifest{}, false, nil
	}
	if err != nil {
		return packManifest{}, false, err
	}
	if !info.Mode().IsRegular() || info.Size() > packFileLimit {
		return packManifest{}, true, fmt.Errorf("pack.json must be a regular file of at most 1 MiB")
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return packManifest{}, false, err
	}
	var m packManifest
	if err := strictjson.Decode(data, &m); err != nil || m.SchemaVersion != 1 {
		return packManifest{}, true, fmt.Errorf("invalid pack.json")
	}
	if !packNamePattern.MatchString("shared-"+m.Name) || strings.TrimSpace(m.Version) == "" || len(m.Version) > 64 || len(m.Author) > 128 {
		return packManifest{}, true, fmt.Errorf("pack.json needs a lowercase name and a version")
	}
	if err := validatePackPresentation(m); err != nil {
		return packManifest{}, true, err
	}
	return m, true, nil
}

// validatePackPresentation keeps a pack's title, emoji and status lines
// short single-line text, since they are printed in the status line.
func validatePackPresentation(m packManifest) error {
	plain := func(text string, most int) bool {
		return utf8.RuneCountInString(text) <= most && !strings.ContainsFunc(text, unicode.IsControl)
	}
	if !plain(m.Title, 40) || !plain(m.Emoji, 8) || len(m.Lines) > 8 {
		return fmt.Errorf("pack.json title, emoji or lines are too long")
	}
	for _, line := range m.Lines {
		if strings.TrimSpace(line) == "" || !plain(line, 60) {
			return fmt.Errorf("pack.json lines must be 1 to 60 characters each")
		}
	}
	return nil
}

func (s *Store) loadPackRegistry() packRegistry {
	registry := packRegistry{SchemaVersion: 1, Packs: map[string]packEntry{}}
	data, err := os.ReadFile(s.dataPath("packs.json"))
	if err == nil {
		_ = json.Unmarshal(data, &registry)
	}
	if registry.Packs == nil {
		registry.Packs = map[string]packEntry{}
	}
	return registry
}

func (s *Store) savePackRegistry(registry packRegistry) error {
	data, err := json.MarshalIndent(registry, "", "  ")
	if err != nil {
		return err
	}
	if err := ensureDirectory(s.dataPath()); err != nil {
		return err
	}
	return atomicReplace(s.dataPath("packs.json"), append(data, '\n'))
}

// importPack makes the rules of pack dir match its content: new directives
// become rules, dropped ones are removed, a keyed rule whose text or surface
// changed is updated in place, and an unkeyed directive a personal or source
// rule already holds is left to that rule.
//
//nolint:gocyclo // One locked pass computes, applies and records the pack's rule set.
func (s *Store) importPack(dir string, target packTarget, dryRun bool) (packResult, error) {
	content, err := readPackDir(dir)
	if err != nil {
		return packResult{}, err
	}
	manifest, hasManifest, err := readPackManifest(dir)
	if err != nil {
		return packResult{}, err
	}
	result := packResult{SkippedInvalid: content.invalid}
	entry := packEntry{Kind: "shared", Scope: target.scope, RepoKey: target.repoKey, Digest: content.digest}
	switch {
	case target.repository:
		if !repositoryKeyPattern.MatchString(target.repoKey) {
			return result, fmt.Errorf("a repository pack needs the repository's key")
		}
		entry.Name, entry.Kind, entry.Scope = "repo-"+target.repoKey, "repository", "repository"
	case !hasManifest:
		return result, fmt.Errorf("a shared pack needs pack.json")
	default:
		entry.Name = "shared-" + manifest.Name
	}
	if hasManifest {
		if manifest.Digest != content.digest {
			return result, fmt.Errorf("pack content does not match the digest in pack.json")
		}
		entry.Version, entry.Author = manifest.Version, manifest.Author
		entry.Title, entry.Emoji, entry.Lines = manifest.Title, manifest.Emoji, manifest.Lines
	}
	if entry.Scope != "global" && entry.Scope != "repository" || entry.Scope == "repository" && !repositoryKeyPattern.MatchString(target.repoKey) {
		return result, fmt.Errorf("pack scope must be global, or repository with a repository key")
	}
	scope := map[string]any{"kind": entry.Scope, "repo_key": nil}
	if entry.Scope == "repository" {
		scope["repo_key"] = target.repoKey
	} else {
		entry.RepoKey = ""
	}
	result.Pack, result.Version = entry.Name, entry.Version
	err = s.withGenerationLock(func() error {
		current, err := s.loadCurrent()
		if err != nil {
			return err
		}
		registry := s.loadPackRegistry()
		// One installation per pack name: its rules carry only the name, so
		// importing it for another scope or repository would replace the
		// first installation's rules.
		if have, ok := registry.Packs[entry.Name]; ok && (have.Scope != entry.Scope || have.RepoKey != entry.RepoKey) {
			where := have.Scope
			if have.RepoKey != "" {
				where = "repository " + have.RepoKey
			}
			return fmt.Errorf("pack %s is already installed for %s; remove it first (preferences pack remove %s)", entry.Name, where, entry.Name)
		}
		catalog, err := s.catalogFromGeneration(current)
		if err != nil {
			return err
		}
		existing := map[string]rule{}
		for _, r := range catalog.rules {
			existing[textField(r["id"])] = r
		}
		now := s.config.Clock()
		wanted := map[string]bool{}
		files := slices.Clone(content.files)
		changed := map[string]rule{}
		var next []rule
		for _, d := range content.directives {
			id := ruleID(d.directive, scope, []string{d.surface})
			if d.key != "" {
				id = packRuleID(entry.Name, d.key)
			}
			if wanted[id] {
				continue
			}
			files[d.file].Rules = append(files[d.file].Rules, id)
			if len(d.signals) > 0 {
				if files[d.file].Signals == nil {
					files[d.file].Signals = map[string][]string{}
				}
				files[d.file].Signals[id] = d.signals
			}
			core := files[d.file].Tier == packTierCore
			if have, ok := existing[id]; ok {
				switch {
				case have["pack"] != entry.Name:
					result.SkippedPersonal++
					files[d.file].Rules = files[d.file].Rules[:len(files[d.file].Rules)-1]
					continue
				case have["directive"] == d.directive && slices.Equal(stringValues(have["surfaces"]), []string{d.surface}) && sameExample(ruleExampleOf(have), d.example) && (have["load_tier"] == "core") == core:
					result.Kept++
				default:
					r := rule(cloneMap(have))
					r["directive"], r["surfaces"], r["updated_at"] = d.directive, []string{d.surface}, now.UTC().Format(time.RFC3339)
					setPackExample(r, d.example)
					setPackTier(r, core)
					changed[id] = r
					result.Changed++
				}
				wanted[id] = true
				continue
			}
			wanted[id] = true
			r := newRule(d.directive, scope, []string{d.surface}, "team_pack", now)
			r["pack"] = entry.Name
			if d.key != "" {
				r["id"], r["pack_key"] = id, d.key
			}
			setPackExample(r, d.example)
			setPackTier(r, core)
			if slices.Contains(registry.Packs[entry.Name].Muted, id) {
				r["retired_at"] = now.UTC().Format(time.RFC3339)
			}
			if err := recomputeRule(r, now); err != nil {
				return err
			}
			next = append(next, r)
			result.Added++
		}
		removed := map[string]bool{}
		for id, r := range existing {
			if r["pack"] == entry.Name && !wanted[id] {
				removed[id] = true
			}
		}
		result.Removed = len(removed)
		previous, known := registry.Packs[entry.Name]
		if result.Added == 0 && result.Removed == 0 && result.Changed == 0 && known && previous.Digest == entry.Digest {
			result.Status = "unchanged"
			return nil
		}
		result.Status = "imported"
		if known {
			result.Status = "updated"
		}
		if dryRun {
			result.Status = "dry_run"
			return nil
		}
		rules := withoutRules(catalog.rules, removed)
		for i, r := range rules {
			if reworded, ok := changed[textField(r["id"])]; ok {
				rules[i] = reworded
			}
		}
		rules = append(rules, next...)
		id, err := s.commitPackRules(current, rules, map[string]any{"pack": entry.Name, "action": "import"})
		if err != nil {
			return err
		}
		result.GenerationID = id
		entry.ImportedAt = now.UTC().Format(time.RFC3339)
		entry.Rules = result.Added + result.Kept + result.Changed
		entry.Files = files
		entry.Muted = slices.DeleteFunc(slices.Clone(previous.Muted), func(id string) bool { return !wanted[id] })
		entry.Reach, entry.Source = previous.Reach, previous.Source
		registry.Packs[entry.Name] = entry
		return s.savePackRegistry(registry)
	})
	return result, err
}

func sameExample(a, b *RuleExample) bool {
	return a == nil && b == nil || a != nil && b != nil && *a == *b
}

// setPackExample makes r's example the one its pack bullet carries, or none.
func setPackExample(r rule, example *RuleExample) {
	if example == nil {
		example = &RuleExample{}
	}
	applyExampleChange(r, example)
}

// setPackTier marks r as loaded in every session when its pack file is
// core.
func setPackTier(r rule, core bool) {
	if core {
		r["load_tier"] = "core"
	} else {
		delete(r, "load_tier")
	}
}

// syncRepositoryPack keeps the repository's committed team pack applied: a
// new or changed pack is imported, and a pack whose folder was deleted is
// removed. Failures are advisory: the session starts with what it has.
func (s *Store) syncRepositoryPack(cwd, repoKey string) {
	if repoKey == "" {
		return
	}
	name := "repo-" + repoKey
	known, imported := s.loadPackRegistry().Packs[name]
	dir, err := repositoryPackDir(cwd)
	if err != nil {
		return
	}
	if _, err := os.Stat(filepath.Join(dir, "SKILL.md")); err != nil {
		if imported {
			s.forgetPack(name)
		}
		return
	}
	content, err := readPackDir(dir)
	if err != nil || imported && known.Digest == content.digest {
		return // unchanged, or declined at this digest
	}
	_, _ = s.importPack(dir, packTarget{scope: "repository", repoKey: repoKey, repository: true}, false)
}

// removePack deletes a team pack's rules and its registry entry.
func (s *Store) removePack(name string) (packResult, error) {
	result := packResult{Pack: name, Status: "removed"}
	if !packNamePattern.MatchString(name) {
		return result, fmt.Errorf("only team packs (shared-… or repo-…) can be removed")
	}
	err := s.withGenerationLock(func() error {
		current, err := s.loadCurrent()
		if err != nil {
			return err
		}
		registry := s.loadPackRegistry()
		removed := map[string]bool{}
		var rules []rule
		if current != nil {
			for _, r := range current.Rules.rules {
				if r["pack"] == name {
					removed[textField(r["id"])] = true
				}
			}
			rules = withoutRules(current.Rules.rules, removed)
		}
		entry, known := registry.Packs[name]
		if (!known || entry.Declined) && len(removed) == 0 {
			return fmt.Errorf("no team pack named %s", name)
		}
		result.Removed = len(removed)
		if len(removed) > 0 {
			id, err := s.commitPackRules(current, rules, map[string]any{"pack": name, "action": "remove"})
			if err != nil {
				return err
			}
			result.GenerationID = id
		}
		if entry.Kind == "repository" && known {
			// The repository still ships the pack: remember the decline at
			// this digest so session start does not bring it back.
			entry.Declined, entry.Rules = true, 0
			registry.Packs[name] = entry
		} else {
			delete(registry.Packs, name)
			s.forgetPackCopy(name)
		}
		if err := s.savePackRegistry(registry); err != nil {
			return err
		}
		s.recordPack("remove", name, gitOf(entry.Source), result.Removed)
		return nil
	})
	return result, err
}

// MutePackRule turns one rule of a pack off or back on. The rule is named
// by its key in the pack, or by its rule ID.
func (s *Store) MutePackRule(pack, key string, mute bool) (map[string]any, error) {
	var result map[string]any
	err := s.withGenerationLock(func() error {
		current, err := s.loadCurrent()
		if err != nil || current == nil {
			return cmp.Or(err, fmt.Errorf("no team pack named %s", pack))
		}
		registry := s.loadPackRegistry()
		entry, known := registry.Packs[pack]
		if !known {
			return fmt.Errorf("no team pack named %s", pack)
		}
		now := s.config.Clock()
		rules := cloneRules(current.Rules.rules)
		var target rule
		for _, r := range rules {
			if r["pack"] == pack && (r["pack_key"] == key || r["id"] == key) {
				target = r
			}
		}
		if target == nil {
			return fmt.Errorf("pack %s has no rule %s", pack, key)
		}
		id := textField(target["id"])
		_, muted := target["retired_at"]
		result = map[string]any{"status": "unchanged", "pack": pack, "rule_id": id, "muted": muted}
		if muted == mute {
			return nil
		}
		entry.Muted = slices.DeleteFunc(entry.Muted, func(have string) bool { return have == id })
		if mute {
			target["retired_at"] = now.UTC().Format(time.RFC3339)
			entry.Muted = append(entry.Muted, id)
		} else {
			delete(target, "retired_at")
		}
		target["updated_at"] = now.UTC().Format(time.RFC3339)
		action := map[bool]string{true: "mute", false: "unmute"}[mute]
		generationID, err := s.commitPackRules(current, rules, map[string]any{"pack": pack, "action": action})
		if err != nil {
			return err
		}
		registry.Packs[pack] = entry
		result = map[string]any{"status": action + "d", "pack": pack, "rule_id": id, "muted": mute, "generation_id": generationID}
		if err := s.savePackRegistry(registry); err != nil {
			return err
		}
		s.recordPack(action, pack, gitOf(entry.Source), 1)
		return nil
	})
	return result, err
}

// forgetPack drops a pack's registry entry and rules (its folder is gone).
func (s *Store) forgetPack(name string) {
	_, _ = s.removePack(name)
	_ = s.withGenerationLock(func() error {
		registry := s.loadPackRegistry()
		delete(registry.Packs, name)
		return s.savePackRegistry(registry)
	})
}

// listPacks returns imported team packs with their current rule counts.
func (s *Store) listPacks() []packEntry {
	rules := []rule{}
	if current, err := s.loadCurrent(); err == nil && current != nil {
		rules = current.Rules.rules
	}
	return s.loadPackRegistry().entries(rules)
}

// entries lists the registry's packs by name, with how many of rules each
// has active.
func (registry packRegistry) entries(rules []rule) []packEntry {
	counts := map[string]int{}
	for _, r := range rules {
		if name := textField(r["pack"]); name != "" && r["status"] == "active" {
			counts[name]++
		}
	}
	out := []packEntry{}
	for name, e := range registry.Packs {
		e.Name, e.Rules = name, counts[name]
		out = append(out, e)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out
}

// withoutRules drops the removed rules and every reference other rules hold
// to them, so the rule graph stays valid.
func withoutRules(rules []rule, removed map[string]bool) []rule {
	kept := make([]rule, 0, len(rules))
	for _, r := range rules {
		if removed[textField(r["id"])] {
			continue
		}
		r = rule(cloneMap(r))
		for _, field := range []string{"conflicts_with", "supersedes"} {
			if refs := stringValues(r[field]); len(refs) > 0 {
				left := slices.DeleteFunc(slices.Clone(refs), func(id string) bool { return removed[id] })
				if len(left) == 0 {
					delete(r, field)
				} else {
					r[field] = left
				}
			}
		}
		if removed[textField(r["superseded_by"])] {
			delete(r, "superseded_by")
		}
		kept = append(kept, r)
	}
	return kept
}

// commitPackRules publishes rules as a new generation with fresh personas.
// Caller holds the generation lock.
func (s *Store) commitPackRules(current *generation, rules []rule, note map[string]any) (string, error) {
	normalized, err := normalizeRules(rules, s.config.Clock())
	if err != nil {
		return "", err
	}
	catalog := &catalog{store: s, rules: normalized}
	files, manifest := renderPersona(catalog.orderedActive())
	next := generation{Rules: catalog.ruleSet(), ProcessedIDs: []string{}, PersonaFiles: files, Manifest: baseManifest(current)}
	if current != nil {
		next.ProcessedIDs = current.ProcessedIDs
	}
	for key, value := range manifest {
		next.Manifest[key] = value
	}
	next.Manifest["team_pack"] = note
	return s.commitLocked(next)
}

// state fingerprints what the installed packs can deliver: any install,
// update, mute, reach or enablement change gives another.
func (registry packRegistry) state() string {
	encoded, _ := json.Marshal(registry.Packs)
	return digest(string(encoded))[:16]
}
