package preferences

import (
	"path/filepath"
	"slices"
	"strings"
)

const (
	// editRuleLimit is how many rules one edit brings into the context.
	editRuleLimit = 8
	// editPackShare is how many of those are kept for pack rules when the
	// user's own rules alone would fill the limit.
	editPackShare = 3
)

// packPlacement is where a pack rule sits: its file's loading declaration
// and its position in the author's order.
type packPlacement struct {
	file     packFile
	position int
}

// placements indexes every pack rule by ID.
func (registry packRegistry) placements() map[string]packPlacement {
	placed := map[string]packPlacement{}
	for _, entry := range registry.Packs {
		for _, file := range entry.Files {
			for position, id := range file.Rules {
				placed[id] = packPlacement{file: file, position: position}
			}
		}
	}
	return placed
}

// editedFile is an edited path as rules match it: relative to the
// repository when it is inside it, matched by suffix otherwise.
type editedFile struct {
	name   string
	inside bool
}

func editedFileFor(name, cwd string) editedFile {
	if rel, err := filepath.Rel(cwd, name); cwd != "" && filepath.IsAbs(name) && err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return editedFile{name: filepath.ToSlash(rel), inside: true}
	}
	return editedFile{name: name, inside: !filepath.IsAbs(name)}
}

func (f editedFile) matches(pattern string) bool {
	if f.inside {
		return matchGuardPattern(pattern, f.name)
	}
	return matchPathSuffix(pattern, f.name)
}

// editCandidate reports whether r loads for an edit of files: a pack rule
// whose file declares when it loads follows that declaration, and every
// other rule follows the surfaces of the edited paths.
func editCandidate(r rule, placed map[string]packPlacement, files []editedFile, surfaces []string) bool {
	placement, declared := placed[textField(r["id"])]
	if !declared || placement.file.Tier == "" {
		return overlapCount(stringValues(r["surfaces"]), surfaces) > 0
	}
	if placement.file.Tier != packTierEdit {
		return false
	}
	return slices.ContainsFunc(files, func(f editedFile) bool {
		return placement.file.appliesToEdit(f.name, func(pattern, _ string) bool { return f.matches(pattern) })
	})
}

// selectEditRules picks at most editRuleLimit of the candidates. The user's
// own rules come first, in precedence order, but leave editPackShare places
// to pack rules when there are any. Pack rules are taken a file at a time
// in turn, the files most specific to the edit first, each in its author's
// order, so one long file cannot crowd out the others. Source-pack rules
// fill what is left.
func selectEditRules(candidates []rule, placed map[string]packPlacement, surfaces []string) []rule {
	var personal, source []rule
	packFiles := map[string][]rule{}
	for _, r := range candidates {
		switch r["origin"] {
		case "team_pack":
			name := textField(r["pack"]) + "\x00" + placed[textField(r["id"])].file.Name
			packFiles[name] = append(packFiles[name], r)
		case "source_pack":
			source = append(source, r)
		default:
			personal = append(personal, r)
		}
	}
	byPrecedence := func(a, b rule) int {
		if d := selectionGroup(a) - selectionGroup(b); d != 0 {
			return d
		}
		if d := slices.Compare(removalRank(a, surfaces), removalRank(b, surfaces)); d != 0 {
			return d
		}
		return strings.Compare(textField(a["id"]), textField(b["id"]))
	}
	slices.SortFunc(personal, byPrecedence)
	slices.SortFunc(source, byPrecedence)
	packs := interleavePackFiles(packFiles, placed)

	reserved := min(editPackShare, len(packs))
	selected := slices.Clone(personal[:min(len(personal), editRuleLimit-reserved)])
	selected = append(selected, packs[:min(len(packs), editRuleLimit-len(selected))]...)
	if rest := editRuleLimit - len(selected); rest > 0 {
		selected = append(selected, source[:min(len(source), rest)]...)
	}
	return selected
}

// interleavePackFiles orders pack rules for an edit: files limited to
// paths, then files limited to languages, then the rest; one rule from
// each file in turn, each file in its author's order.
func interleavePackFiles(files map[string][]rule, placed map[string]packPlacement) []rule {
	names := make([]string, 0, len(files))
	for name, rules := range files {
		slices.SortFunc(rules, func(a, b rule) int {
			return placed[textField(a["id"])].position - placed[textField(b["id"])].position
		})
		names = append(names, name)
	}
	specificity := func(name string) int {
		file := placed[textField(files[name][0]["id"])].file
		switch {
		case len(file.Paths) > 0:
			return 0
		case len(file.Languages) > 0:
			return 1
		}
		return 2
	}
	slices.SortFunc(names, func(a, b string) int {
		if d := specificity(a) - specificity(b); d != 0 {
			return d
		}
		return strings.Compare(a, b)
	})
	var ordered []rule
	for turn := 0; ; turn++ {
		took := false
		for _, name := range names {
			if turn < len(files[name]) {
				ordered = append(ordered, files[name][turn])
				took = true
			}
		}
		if !took {
			return ordered
		}
	}
}
