package preferences

import (
	"cmp"
	"fmt"
	"maps"
	"path"
	"path/filepath"
	"slices"
	"strings"

	"github.com/BSH2409/hunkyard/internal/telemetry"
)

var editTools = map[string]bool{"Edit": true, "Write": true, "MultiEdit": true, "apply_patch": true}

// pathSurfaces maps edited files to the rule surfaces that apply to them, so
// rules load when the agent edits a matching file, not only when a prompt
// happens to mention the topic.
var pathSurfaces = []struct {
	pattern  string
	surfaces []string
}{
	{"*.rb", []string{"ruby"}},
	{"app/**", []string{"rails"}}, {"config/**", []string{"rails"}}, {"db/**", []string{"rails"}}, {"*.rake", []string{"rails"}},
	{"db/migrate/**", []string{"database"}}, {"*.sql", []string{"database"}},
	{"*.js", []string{"frontend"}}, {"*.ts", []string{"frontend"}}, {"*.tsx", []string{"frontend"}}, {"*.jsx", []string{"frontend"}}, {"*.css", []string{"frontend"}}, {"*.html", []string{"frontend"}},
	{"*_spec.rb", []string{"testing"}}, {"*_test.go", []string{"testing"}}, {"spec/**", []string{"testing"}}, {"test/**", []string{"testing"}},
	{"app/jobs/**", []string{"jobs"}}, {"*_job.rb", []string{"jobs"}},
	{"app/services/**", []string{"services"}},
	{"app/controllers/**", []string{"api"}}, {"*_controller.rb", []string{"api"}},
	{"*.md", []string{"communication"}},
	{"Dockerfile", []string{"devops"}}, {"*.yml", []string{"devops"}}, {"*.yaml", []string{"devops"}}, {".github/**", []string{"devops"}},
	{"wp-content/**", []string{"wordpress"}}, {"*.php", []string{"wordpress"}},
}

// editedPaths returns the files an edit tool call will change: Claude's
// file_path, or the files named in a Codex apply_patch patch.
func editedPaths(toolName string, input map[string]any) []string {
	if !editTools[toolName] {
		return nil
	}
	if name := textField(input["file_path"]); name != "" {
		return []string{name}
	}
	var texts []string
	for _, value := range input {
		switch v := value.(type) {
		case string:
			texts = append(texts, v)
		case []any:
			texts = append(texts, stringValues(v)...)
		}
	}
	var paths []string
	for _, text := range texts {
		for _, line := range strings.Split(text, "\n") {
			for _, prefix := range []string{"*** Update File: ", "*** Add File: "} {
				if name, ok := strings.CutPrefix(line, prefix); ok && strings.TrimSpace(name) != "" {
					paths = append(paths, strings.TrimSpace(name))
				}
			}
		}
	}
	return paths
}

// matchPathSuffix matches a repository-relative glob against any trailing
// part of a path, so absolute editor paths match patterns like "app/**".
func matchPathSuffix(pattern, name string) bool {
	parts := strings.Split(path.Clean(strings.ReplaceAll(name, "\\", "/")), "/")
	for i := range parts {
		if matchGuardPattern(pattern, strings.Join(parts[i:], "/")) {
			return true
		}
	}
	return false
}

// pathSurfacesFor maps edited files to surfaces. Paths inside cwd match on
// their repository-relative form, so parent folders named test/ or app/ do
// not pick surfaces; other paths fall back to suffix matching.
func pathSurfacesFor(paths []string, cwd string) []string {
	var found []string
	for _, name := range paths {
		file := editedFileFor(name, cwd)
		for _, mapping := range pathSurfaces {
			if file.matches(mapping.pattern) {
				found = append(found, mapping.surfaces...)
			}
		}
	}
	return sortedUnique(found)
}

// injectEditRules adds rules for the edited files that this session has
// not seen yet, and returns the line announcing the packs among them. It
// never denies an edit.
//
//nolint:gocyclo // Scope, status, session and limit filters apply together to each rule.
func (s *Store) injectEditRules(payload map[string]any) (map[string]any, string) {
	session := hookContextID(payload)
	cwd := textField(payload["cwd"])
	repo, _ := RepositoryKey(cwd)
	s.traceIdentity(session, repo)
	s.joinWordingTrial(textField(payload["session_id"]))
	ranked := s.deliveryMode() == deliveryRanked
	restored := ""
	var delivery Selection
	if ranked && textField(payload["agent_id"]) == "" {
		if delivery.restored = s.recoverCompaction(payload, session, repo); len(delivery.restored) > 0 {
			restored = selectionText(delivery.restored)
			delivery.EstimatedTokens = estimatedTokens(restored)
			if index := s.packIndex(repo, cwd); index != "" {
				restored += "\n" + index
			}
		}
	}
	paths := editedPaths(textField(payload["tool_name"]), record(payload["tool_input"]))
	if len(paths) == 0 {
		if len(delivery.restored) > 0 {
			s.recordDelivery("edit", delivery, s.deliveryMode())
		}
		return editContextOutput(restored, ""), ""
	}
	surfaces := pathSurfacesFor(paths, cwd)
	files := make([]editedFile, 0, len(paths))
	for _, name := range paths {
		files = append(files, editedFileFor(name, cwd))
	}
	// An edit outside the repository takes global rules only.
	if !slices.ContainsFunc(files, func(f editedFile) bool { return f.inside }) {
		repo = ""
	}
	current, err := s.loadCurrent()
	if err != nil || current == nil {
		return editContextOutput(restored, ""), ""
	}
	placed := s.loadPackRegistry().placements()
	state := s.loadSession(session)
	seen := map[string]bool{}
	for _, id := range state.InjectedRuleIDs {
		seen[id] = true
	}
	var candidates []rule
	var heldPackRules []string
	for _, r := range s.deliverableRules(current.Rules.rules, cwd, repo) {
		scope := record(r["scope"])
		inScope := scope["kind"] == "global" || scope["kind"] == "repository" && scope["repo_key"] == repo
		active := r["status"] == "active" || r["status"] == "core"
		id := textField(r["id"])
		held := seen[id]
		if ranked {
			held = state.isPresent(r)
		}
		if !inScope || !active || !editCandidate(r, placed, files, surfaces) {
			continue
		}
		if held {
			if r["origin"] == "team_pack" && len(heldPackRules) < editRuleLimit {
				heldPackRules = append(heldPackRules, id)
			}
			continue
		}
		candidates = append(candidates, r)
	}
	language, now := languageOf(files[0].name), s.config.Clock()
	sample := gradingSample{Language: language, Path: files[0].name, Text: editedText(record(payload["tool_input"])), Held: heldPackRules}
	sample.Arm, sample.Session = s.wordingArm(), s.wordingSessionRef()
	if len(candidates)+len(heldPackRules) > 0 {
		absolute := paths[0]
		if !filepath.IsAbs(absolute) {
			absolute = filepath.Join(cwd, absolute)
		}
		sample.Nearby = nearbyCode(absolute)
	}
	code := editCode(sample.Text, sample.Nearby)
	scores := s.loadRuleScores()
	rank := func(r rule) float64 {
		id := textField(r["id"])
		fit := signalFit(placed[id].file.Signals[id], code)
		return scores.rank(id, cmp.Or(language, anyBucket), placed[id], now) + signalBoost*float64(fit)
	}
	selected := selectEditRules(candidates, placed, surfaces, rank)
	if telemetry.Enabled() {
		_, shadowModes := packPromptDeliveryConfig()
		picks := map[string][]string{}
		if slices.Contains(shadowModes, packShadowEdit) {
			picks[packShadowEdit] = []string{}
			if len(candidates) > 0 {
				picks[packShadowEdit] = recordEditShadow(candidates, selected, placed, files[0].name, language, code, rank)
			}
		}
		if slices.Contains(shadowModes, packShadowVectorEdit) {
			picks[packShadowVectorEdit] = s.recordVectorEditShadow(s.deliverableRules(current.Rules.rules, cwd, repo), selected, placed, files, surfaces, cwd, repo, language, files[0].name+"\n"+code, func(r rule) bool {
				if ranked {
					return state.isPresent(r)
				}
				return seen[textField(r["id"])]
			})
		}
		editArms := slices.Contains(shadowModes, packShadowEdit) || slices.Contains(shadowModes, packShadowVectorEdit)
		if editArms && slices.Contains(shadowModes, packShadowIntentModel) {
			picks[ruleJudgeLiveArm] = idsOf(selected)
			if len(delivery.restored) > 0 {
				picks[ruleJudgeRestored] = idsOf(delivery.restored)
			}
			if slices.ContainsFunc(slices.Collect(maps.Values(picks)), func(ids []string) bool { return len(ids) > 0 }) {
				s.logShadowEdit(repo, session, files, sample.Text, picks)
			}
		}
	}
	for _, r := range selected {
		if r["origin"] == "team_pack" {
			sample.Fresh = append(sample.Fresh, textField(r["id"]))
		}
	}
	sample, sampled := s.prepareGradingSample(sample, len(state.Exposures))
	toolUseID := textField(payload["tool_use_id"])
	awaitResult := sampled && s.confirmEdits && session != "" && toolUseID != ""
	if sampled && !awaitResult {
		s.queueGradingSample(sample)
	}
	reasons := map[string]string{}
	for _, r := range selected {
		reasons[textField(r["id"])] = "editing " + editedPathFor(r, paths, cwd)
	}
	if awaitResult || len(selected) > 0 {
		_ = s.updateSession(session, func(state *sessionState) {
			state.noteExposures(selected, "edit")
			state.noteLoads(reasons)
			if awaitResult {
				state.stageGradingSample(digest(toolUseID), sample)
			}
		})
	}
	if len(selected) == 0 {
		s.recordDelivery("edit", delivery, s.deliveryMode())
		return editContextOutput(restored, ""), ""
	}
	var text strings.Builder
	fmt.Fprintf(&text, "Preferences for %s:\n", strings.Join(slices.Compact(paths), ", "))
	for _, r := range selected {
		text.WriteString(personaBullet(r))
	}
	if waiting := len(candidates) - len(selected); waiting > 0 {
		fmt.Fprintf(&text, "%d more preferences for these files load with the next edits.\n", waiting)
	}
	delivery.rules, delivery.OmittedCount = selected, len(candidates)-len(selected)
	delivery.EstimatedTokens += estimatedTokens(text.String())
	s.recordDelivery("edit", delivery, s.deliveryMode())
	return editContextOutput(restored, text.String()), s.announcePacks(selected, session+strings.Join(paths, ","))
}

// editContextOutput is the PreToolUse context: rules restored after a
// compaction, then the rules for the edited files; nil when both are empty.
func editContextOutput(restored, editRules string) map[string]any {
	text := restored + editRules
	if restored != "" && editRules != "" {
		text = restored + "\n" + editRules
	}
	if text == "" {
		return nil
	}
	return map[string]any{"hookEventName": "PreToolUse", "additionalContext": text}
}

// editedPathFor names the first edited path whose surfaces the rule covers.
func editedPathFor(r rule, paths []string, cwd string) string {
	for _, path := range paths {
		if overlapCount(stringValues(r["surfaces"]), pathSurfacesFor([]string{path}, cwd)) > 0 {
			return path
		}
	}
	return paths[0]
}
