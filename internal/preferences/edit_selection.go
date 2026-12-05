package preferences

import (
	"cmp"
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
// to pack rules when there are any. Pack rules go by rank, the score that
// starts from each file's author order and follows graded edits; equal
// ranks go to the file most specific to the edit, so every matching file
// gets a turn. Source-pack rules fill what is left.
func selectEditRules(candidates []rule, placed map[string]packPlacement, surfaces []string, rank func(rule) float64) []rule {
	var personal, source, packs []rule
	for _, r := range candidates {
		switch r["origin"] {
		case "team_pack":
			packs = append(packs, r)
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
	specificity := func(r rule) int {
		file := placed[textField(r["id"])].file
		switch {
		case len(file.Paths) > 0:
			return 0
		case len(file.Languages) > 0:
			return 1
		}
		return 2
	}
	ranks := map[string]float64{}
	for _, r := range packs {
		ranks[textField(r["id"])] = rank(r)
	}
	slices.SortFunc(packs, func(a, b rule) int {
		idA, idB := textField(a["id"]), textField(b["id"])
		if ranks[idA] != ranks[idB] {
			return cmp.Compare(ranks[idB], ranks[idA])
		}
		if d := selectionGroup(a) - selectionGroup(b); d != 0 {
			return d
		}
		if d := specificity(a) - specificity(b); d != 0 {
			return d
		}
		if d := strings.Compare(textField(a["pack"])+placed[idA].file.Name, textField(b["pack"])+placed[idB].file.Name); d != 0 {
			return d
		}
		return placed[idA].position - placed[idB].position
	})

	reserved := min(editPackShare, len(packs))
	selected := slices.Clone(personal[:min(len(personal), editRuleLimit-reserved)])
	selected = append(selected, packs[:min(len(packs), editRuleLimit-len(selected))]...)
	if rest := editRuleLimit - len(selected); rest > 0 {
		selected = append(selected, source[:min(len(source), rest)]...)
	}
	return selected
}
