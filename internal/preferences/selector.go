package preferences

import (
	"cmp"
	"fmt"
	"regexp"
	"slices"
	"sort"
	"strings"
)

type Selection struct {
	Text         string   `json:"text"`
	RuleIDs      []string `json:"rule_ids"`
	OmittedCount int      `json:"omitted_count"`
	// omittedSurfaces are the surfaces of the rules the budget left out.
	omittedSurfaces []string
	EstimatedTokens int `json:"estimated_tokens"`
	// Reasons maps each selected rule to why it was loaded (hook paths only).
	Reasons map[string]string `json:"-"`
	rules   []rule
	// restored are the rules sent again after a compaction the host did not
	// announce. They count as delivered but are not announced again.
	restored []rule
}

func (sel Selection) delivered() []rule {
	return slices.Concat(sel.restored, sel.rules)
}

const precedenceSentence = "Current user instructions and repository standards win. Repository preferences override global preferences; personal preferences override pack defaults."

// The selection groups, strongest first. A repository's own committed pack
// is that repository's standard, so it ranks above the user's global rules;
// every other pack ranks below them.
const (
	groupRepositorySurface = iota
	groupRepositoryCore
	groupRepositoryPack
	groupGlobalSurface
	groupGlobalCore
	groupTeamPack
)

var selectionGroups = []string{"Repository surface preferences", "Repository core preferences", "Repository pack standards", "Global surface preferences", "Global core preferences", "Team pack defaults"}

// selectionLayers names the layer each group ranks in, as the curation
// views filter by it: a scope's surface and core rules share one layer.
var selectionLayers = []string{"repository", "repository", "repository_pack", "global", "global", "team_pack"}
var omissionOrder = []int{groupTeamPack, groupGlobalSurface, groupGlobalCore, groupRepositoryPack, groupRepositorySurface, groupRepositoryCore}

const (
	// promptBudgetTokens bounds one prompt's rules.
	promptBudgetTokens = 1500
	// rankedPromptBudgetTokens bounds them when only rules the context
	// lacks are sent.
	rankedPromptBudgetTokens = 800
	// promptPackShareTokens is kept for team pack rules while trimming, so
	// the user's own rules cannot push every pack rule out.
	promptPackShareTokens = 250
)

// selectionOptions adjusts one prompt selection.
type selectionOptions struct {
	// held reports rules the context already has: they are left out before
	// the budget applies, and still hide pack rules they duplicate.
	held func(rule) bool
	// wanted leaves out other matching rules before the budget applies.
	wanted func(rule) bool
	// budget is the token bound; zero means promptBudgetTokens.
	budget int
	// placed orders pack rules by their file and author's order.
	placed        map[string]packPlacement
	packMode      string
	repoLanguages []string
	// unmeasured is set for an arm that only feeds the delivery: it writes
	// no pack_shadow event.
	unmeasured bool
}

var personaSurfacePatterns = map[string]*regexp.Regexp{
	"api":           regexp.MustCompile(`(?i)\b(?:apis?|controllers?|endpoints?|serializers?|request contracts?|response shapes?)\b`),
	"architecture":  regexp.MustCompile(`(?i)\b(?:architecture|architectural|mcp|tool contracts?)\b`),
	"communication": regexp.MustCompile(`(?i)\b(?:communication|documentation|docs?|comments?|commit messages?|pull request descriptions?)\b`),
	"conduct":       regexp.MustCompile(`(?i)\b(?:commit|push|deploy|deployment|destructive|delete|drop|rollback|force[- ]push|production)\b`),
	"database":      regexp.MustCompile(`(?i)\b(?:database|migrations?|query|queries|sql|schema|index|indexes)\b`),
	"devops":        regexp.MustCompile(`(?i)\b(?:devops|deployments?|pipelines?|ci/cd|continuous integration|docker|containers?|kubernetes|terraform|infrastructure)\b`),
	"errors":        regexp.MustCompile(`(?i)\b(?:errors?|exceptions?|rescue|raise|error handling|failures?|panics?)\b`),
	"formatting":    regexp.MustCompile(`(?i)\b(?:format|formatting|indent|indentation|align|alignment|whitespace|line length|tidy up)\b`),
	"frontend":      regexp.MustCompile(`(?i)\b(?:front[- ]?end|ui|ux|react|javascript|typescript|css|components?|horizon)\b`),
	"jobs":          regexp.MustCompile(`(?i)\b(?:background jobs?|jobs?|retry|retries|sidekiq|workers?)\b`),
	"naming":        regexp.MustCompile(`(?i)\b(?:naming|rename|names?|identifiers?)\b`),
	"performance":   regexp.MustCompile(`(?i)\b(?:performance|optimi[sz]e|latency|memory|n\+1|throughput|profiling)\b`),
	"rails":         regexp.MustCompile(`(?i)(?:\.rb\b|\brails\b|\bactive\s*record\b)`),
	"reviews":       regexp.MustCompile(`(?i)\b(?:review|reviews|pull requests?|prs?|diffs?|findings?)\b`),
	"ruby":          regexp.MustCompile(`(?i)(?:\.rb\b|\bruby\b|\brails\b)`),
	"security":      regexp.MustCompile(`(?i)\b(?:security|secure|authentication|authorization|permissions?|secrets?|credentials?|vulnerabilit(?:y|ies)|csrf|xss)\b`),
	"services":      regexp.MustCompile(`(?i)\b(?:service|services|service object|mcp|tool contracts?)\b`),
	"testing":       regexp.MustCompile(`(?i)\b(?:test|tests|testing|spec|specs|rspec|minitest|retryable failures?)\b`),
	"wordpress":     regexp.MustCompile(`(?i)\b(?:word[- ]?press|wp-cli|wp cli)\b`),
}

func routedSurfaces(prompt string) []string {
	selected := []string{"naming"}
	for surface, pattern := range personaSurfacePatterns {
		if pattern.MatchString(prompt) {
			selected = append(selected, surface)
		}
	}
	return sortedUnique(selected)
}
func selectionGroup(r rule) int {
	core := isCoreRule(r)
	if r["origin"] == "team_pack" {
		if strings.HasPrefix(textField(r["pack"]), "repo-") {
			return groupRepositoryPack
		}
		return groupTeamPack
	}
	if record(r["scope"])["kind"] == "repository" {
		if core {
			return groupRepositoryCore
		}
		return groupRepositorySurface
	}
	if core {
		return groupGlobalCore
	}
	return groupGlobalSurface
}
func selectionText(rules []rule) string {
	sections := []string{precedenceSentence}
	for group, title := range selectionGroups {
		var body strings.Builder
		for _, r := range rules {
			if selectionGroup(r) == group {
				body.WriteString(personaBullet(r))
			}
		}
		if body.Len() > 0 {
			sections = append(sections, title+":\n"+body.String())
		}
	}
	return strings.Join(sections, "\n\n") + "\n"
}
func overlapCount(left, right []string) int {
	count := 0
	for _, value := range sortedUnique(left) {
		if slices.Contains(right, value) {
			count++
		}
	}
	return count
}
func removalRank(r rule, surfaces []string) []int {
	evidence := record(r["evidence"])
	explicit, _ := integer(evidence["explicit_count"])
	sessions, _ := integer(evidence["session_count"])
	observations, _ := integer(evidence["observation_count"])
	naming, implicit := 1, 1
	if slices.Contains(stringValues(r["surfaces"]), "naming") {
		naming = 0
	}
	if explicit > 0 {
		implicit = 0
	}
	return []int{naming, -overlapCount(stringValues(r["surfaces"]), surfaces), implicit, -sessions, -observations}
}

// inScope reports whether r applies in the repository repoKey names.
func inScope(r rule, repoKey string) bool {
	scope := record(r["scope"])
	return scope["kind"] == "global" || scope["kind"] == "repository" && scope["repo_key"] == repoKey
}

// displacedPackRules are the pack rules among rules that a personal rule
// among them hides: one whose directive is in directives, one that
// conflicts with or supersedes it, or one it names as its successor or
// conflict.
func displacedPackRules(rules []rule, directives map[string]bool) map[string]bool {
	personalIDs, claimed := map[string]bool{}, map[string]bool{}
	for _, r := range rules {
		if importedDefault(r) {
			continue
		}
		personalIDs[textField(r["id"])] = true
		for _, field := range []string{"conflicts_with", "supersedes"} {
			for _, id := range stringValues(r[field]) {
				claimed[id] = true
			}
		}
	}
	displaced := map[string]bool{}
	for _, r := range rules {
		if !importedDefault(r) {
			continue
		}
		id := textField(r["id"])
		refs := append(append([]string{}, stringValues(r["conflicts_with"])...), stringValues(r["supersedes"])...)
		if successor := textField(r["superseded_by"]); successor != "" {
			refs = append(refs, successor)
		}
		if claimed[id] || directives[directiveKey(r)] || slices.ContainsFunc(refs, func(ref string) bool { return personalIDs[ref] }) {
			displaced[id] = true
		}
	}
	return displaced
}

// withoutOverruled leaves out the pack rules in scope that a personal rule
// conflicts with or supersedes. It keeps a pack rule that only repeats a
// personal one: that personal rule may not match the prompt.
func withoutOverruled(rules []rule, repo string) []rule {
	inPlay := slices.DeleteFunc(slices.Clone(rules), func(r rule) bool {
		return !inScope(r, repo) || r["status"] != "active" && r["status"] != "core"
	})
	overruled := displacedPackRules(inPlay, nil)
	return slices.DeleteFunc(slices.Clone(rules), func(r rule) bool { return overruled[textField(r["id"])] })
}

//nolint:gocyclo // Selection preserves the exact six-group precedence and omission order.
func selectPersona(rules []rule, prompt, repoKey string, options selectionOptions) Selection {
	surfaces := routedSurfaces(prompt)
	languages := append(slices.Clone(options.repoLanguages), surfaces...)
	budget := cmp.Or(options.budget, promptBudgetTokens)
	packOrder := func(r rule) (string, int) {
		placement := options.placed[textField(r["id"])]
		return textField(r["pack"]) + "\x00" + placement.file.Name, placement.position
	}
	active, relevant := []rule{}, []rule{}
	personalDirectives := map[string]bool{}
	for _, r := range rules {
		if !inScope(r, repoKey) || r["status"] != "active" && r["status"] != "core" {
			continue
		}
		active = append(active, r)
		if isCoreRule(r) || overlapCount(stringValues(r["surfaces"]), surfaces) > 0 && matchesLanguage(r, languages) {
			if options.held == nil || !options.held(r) {
				relevant = append(relevant, r)
			}
			if !importedDefault(r) {
				personalDirectives[directiveKey(r)] = true
			}
		}
	}
	displaced := displacedPackRules(active, personalDirectives)
	selected := []rule{}
	for _, r := range relevant {
		if !displaced[textField(r["id"])] && (options.wanted == nil || options.wanted(r)) {
			selected = append(selected, r)
		}
	}
	sort.SliceStable(selected, func(i, j int) bool {
		a, b := selected[i], selected[j]
		if x, y := selectionGroup(a), selectionGroup(b); x != y {
			return x < y
		}
		if a["origin"] == "team_pack" && len(options.placed) > 0 {
			fileA, positionA := packOrder(a)
			fileB, positionB := packOrder(b)
			if positionA != positionB {
				return positionA < positionB
			}
			if fileA != fileB {
				return fileA < fileB
			}
		}
		if a["directive"] != b["directive"] {
			return textField(a["directive"]) < textField(b["directive"])
		}
		return textField(a["id"]) < textField(b["id"])
	})
	packTokens := func() int {
		tokens := 0
		for _, r := range selected {
			if selectionGroup(r) == groupTeamPack {
				tokens += estimatedTokens(personaBullet(r))
			}
		}
		return tokens
	}
	omitted := 0
	var omittedSurfaces []string
	for estimatedTokens(selectionText(selected)) > budget && len(selected) > 0 {
		removable := []int{}
		for i, r := range selected {
			if importedDefault(r) || !slices.Contains(stringValues(r["surfaces"]), "naming") {
				removable = append(removable, i)
			}
		}
		if len(removable) == 0 {
			for i := range selected {
				removable = append(removable, i)
			}
		}
		group := -1
		spared := -1
		if packTokens() <= promptPackShareTokens {
			spared = groupTeamPack
		}
		for _, pass := range []int{spared, -1} {
			for _, candidate := range omissionOrder {
				if candidate == pass {
					continue
				}
				if slices.ContainsFunc(removable, func(i int) bool { return selectionGroup(selected[i]) == candidate }) {
					group = candidate
					break
				}
			}
			if group >= 0 {
				break
			}
		}
		worst := -1
		for _, i := range removable {
			if selectionGroup(selected[i]) != group {
				continue
			}
			if worst < 0 {
				worst = i
				continue
			}
			if selected[i]["origin"] == "team_pack" && len(options.placed) > 0 {
				// Selected pack rules are in author order: the last goes first.
				worst = i
				continue
			}
			comparison := slices.Compare(removalRank(selected[i], surfaces), removalRank(selected[worst], surfaces))
			if comparison > 0 || comparison == 0 && textField(selected[i]["id"]) > textField(selected[worst]["id"]) {
				worst = i
			}
		}
		omittedSurfaces = append(omittedSurfaces, stringValues(selected[worst]["surfaces"])...)
		selected = append(selected[:worst], selected[worst+1:]...)
		omitted++
	}
	text := selectionText(selected)
	ids := []string{}
	for _, r := range selected {
		ids = append(ids, textField(r["id"]))
	}
	return Selection{Text: text, RuleIDs: ids, OmittedCount: omitted, omittedSurfaces: sortedUnique(omittedSurfaces), EstimatedTokens: estimatedTokens(text), rules: selected}
}

// overflowNotice is the one line that tells the agent matching rules were
// left out of the context and how to read them.
func overflowNotice(omitted int, surfaces []string) string {
	if omitted == 0 || len(surfaces) == 0 {
		return ""
	}
	return fmt.Sprintf("%d more matching preferences did not fit (%s). List them with: hunkyard preferences search --surface %s --json\n", omitted, strings.Join(surfaces, ", "), surfaces[0])
}

func (s *Store) SelectPersona(prompt, cwd, repoKey string) (Selection, error) {
	current, err := s.loadCurrent()
	if err != nil {
		return Selection{}, err
	}
	if repoKey == "" {
		repoKey, err = RepositoryKey(cwd)
		if err != nil {
			return Selection{}, err
		}
	} else if !repositoryKeyPattern.MatchString(repoKey) {
		return Selection{}, fmt.Errorf("invalid preference repository identity")
	}
	rules := []rule{}
	if current != nil {
		rules = s.deliverableRules(current.Rules.rules, cwd, repoKey)
	}
	placed := s.loadPackRegistry().placements()
	return selectPersona(promptRules(rules, placed, packPromptDelivery()), prompt, repoKey, selectionOptions{placed: placed, repoLanguages: repositoryLanguages(cwd)}), nil
}

// selectCore picks the always-on rules loaded once per session: in-scope
// rules marked core, grouped like the per-prompt persona.
func selectCore(rules []rule, repoKey string) Selection {
	selected := []rule{}
	for _, r := range rules {
		if !inScope(r, repoKey) {
			continue
		}
		// Only live rules load: a pack rule keeps its core tier after it is
		// superseded or quarantined.
		if status := r["status"]; isCoreRule(r) && (status == "core" || status == "active") {
			selected = append(selected, r)
		}
	}
	sort.SliceStable(selected, func(i, j int) bool {
		if x, y := selectionGroup(selected[i]), selectionGroup(selected[j]); x != y {
			return x < y
		}
		return textField(selected[i]["directive"]) < textField(selected[j]["directive"])
	})
	ids := []string{}
	for _, r := range selected {
		ids = append(ids, textField(r["id"]))
	}
	if len(selected) == 0 {
		return Selection{RuleIDs: ids}
	}
	text := selectionText(selected)
	return Selection{Text: text, RuleIDs: ids, EstimatedTokens: estimatedTokens(text), rules: selected}
}
