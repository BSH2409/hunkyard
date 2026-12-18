package preferences

import (
	"cmp"
	"encoding/json"
	"math"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"

	"github.com/BSH2409/hunkyard/internal/telemetry"
	"github.com/BSH2409/hunkyard/internal/vectors"
)

const (
	packShadowVectorPush = "vector-push"
	packShadowVectorKNN  = "vector-knn"
	packShadowVectorEdit = "vector-edit"
	packShadowVectorPull = "vector-pull"

	// Tuned offline; the candidates each event records allow retuning without
	// new data.
	vectorPushThreshold = 0.45
	vectorPushLimit     = 3
	vectorCandidateRefs = 12
	vectorNeighbours    = 10
	vectorMinExamples   = 20
)

func ruleVectorText(r rule) string {
	return personaBullet(r) + strings.Join(stringValues(r["surfaces"]), " ")
}

// The cache keeps the vectors of rules outside the call, so arms asking for
// different subsets do not overwrite each other's entries.
func (s *Store) ruleVectors(rules []rule) map[string][]float32 {
	path := s.dataPath("vectors", "rules.bin")
	var entries []vectorEntry
	if data, err := regularFile(path); err == nil {
		entries, _ = decodeVectorFile(data)
	}
	index := make(map[string]int, len(entries))
	for i, e := range entries {
		index[e.key] = i
	}
	out := make(map[string][]float32, len(rules))
	changed := false
	for _, r := range rules {
		id := textField(r["id"])
		text := ruleVectorText(r)
		tag := digest(text)[:16]
		if i, ok := index[id]; ok && entries[i].tag == tag && len(entries[i].vector) == vectors.Dimensions() {
			out[id] = entries[i].vector
			continue
		}
		e := vectorEntry{key: id, tag: tag, vector: vectors.Encode(text)}
		if i, ok := index[id]; ok {
			entries[i] = e
		} else {
			index[id] = len(entries)
			entries = append(entries, e)
		}
		out[id] = e.vector
		changed = true
	}
	if changed && ensureDirectory(s.dataPath("vectors")) == nil {
		_ = atomicReplace(path, encodeVectorFile(entries, vectors.Dimensions()))
	}
	return out
}

type scoredRule struct {
	rule
	cosine float64
}

func rankByVector(rules []rule, ruleVecs map[string][]float32, query []float32) []scoredRule {
	scored := make([]scoredRule, 0, len(rules))
	for _, r := range rules {
		scored = append(scored, scoredRule{rule: r, cosine: vectors.Cosine(ruleVecs[textField(r["id"])], query)})
	}
	sort.SliceStable(scored, func(i, j int) bool {
		if scored[i].cosine != scored[j].cosine {
			return scored[i].cosine > scored[j].cosine
		}
		return textField(scored[i].rule["id"]) < textField(scored[j].rule["id"])
	})
	return scored
}

// Core rules are left out: they already load at session start.
func vectorPool(rules []rule, placed map[string]packPlacement, repo string, languages []string) []rule {
	var pool []rule
	for _, r := range rules {
		if !inScope(r, repo) || r["status"] != "active" && r["status"] != "core" || isCoreRule(r) || !matchesLanguage(r, languages) {
			continue
		}
		if placed[textField(r["id"])].file.Tier == packTierEdit {
			continue
		}
		pool = append(pool, r)
	}
	return pool
}

func vectorCandidates(scored []scoredRule) []map[string]any {
	var out []map[string]any
	for _, c := range scored[:min(vectorCandidateRefs, len(scored))] {
		out = append(out, map[string]any{
			"ref":    digest(textField(c.rule["id"]))[:12],
			"cosine": float64(int(c.cosine*1000)) / 1000,
			"pack":   c.rule["origin"] == "team_pack",
		})
	}
	return out
}

func neighbourType(examples []vectorEntry, query []float32) (kind string, agreement float64) {
	if len(examples) < vectorMinExamples {
		return "", 0
	}
	type near struct {
		tag    string
		cosine float64
	}
	nearest := make([]near, 0, len(examples))
	for _, e := range examples {
		nearest = append(nearest, near{e.tag, vectors.Cosine(e.vector, query)})
	}
	sort.SliceStable(nearest, func(i, j int) bool { return nearest[i].cosine > nearest[j].cosine })
	votes := map[string]float64{}
	total := 0.0
	for _, n := range nearest[:min(vectorNeighbours, len(nearest))] {
		weight := max(n.cosine, 0)
		votes[n.tag] += weight
		total += weight
	}
	for tag, weight := range votes {
		if weight > votes[kind] || weight == votes[kind] && tag < kind {
			kind = tag
		}
	}
	if total == 0 {
		return "", 0
	}
	return kind, votes[kind] / total
}

func (s *Store) intentNeighbours(key string) []vectorEntry {
	if data, err := regularFile(s.intentProjectPath(key, "neighbours.bin")); err == nil {
		if entries, err := decodeVectorFile(data); err == nil {
			return entries
		}
	}
	prompts := readJSONLines[loggedPrompt](s.intentProjectPath(key, "prompts.jsonl"))
	labels := readJSONLines[promptLabel](s.intentProjectPath(key, "labels.jsonl"))
	if len(labels) == 0 {
		return nil
	}
	return s.writeIntentNeighbours(key, prompts, labels)
}

func (s *Store) writeIntentNeighbours(key string, prompts []loggedPrompt, labels []promptLabel) []vectorEntry {
	intents := map[string]string{}
	for _, label := range labels {
		intents[label.ID] = label.Intent
	}
	var entries []vectorEntry
	for _, prompt := range prompts {
		if intent, ok := intents[prompt.ID]; ok {
			entries = append(entries, vectorEntry{key: prompt.ID, tag: intent, vector: vectors.Encode(prompt.Prompt)})
		}
	}
	if ensureDirectory(s.intentProjectPath(key)) == nil {
		_ = atomicReplace(s.intentProjectPath(key, "neighbours.bin"), encodeVectorFile(entries, vectors.Dimensions()))
	}
	return entries
}

func (s *Store) recordVectorShadow(arm, repo, cwd, turnID, prompt string, state sessionState, options selectionOptions, rules []rule, live Selection) []string {
	start := time.Now()
	if rules == nil {
		current, err := s.loadCurrent()
		if err != nil || current == nil {
			return nil
		}
		rules = s.reachableRules(current.Rules.rules, cwd)
	}
	query := vectors.Encode(prompt)
	if query == nil {
		return nil
	}
	fields := map[string]any{"live_mode": options.packMode, "shadow_mode": arm, "control": false, "turn": state.Turn, "context_epoch": state.Epoch, "selection_evaluated": true}
	var picked []rule
	switch arm {
	case packShadowVectorPush:
		picked = s.vectorPushPick(repo, prompt, query, state, options, rules, fields)
	case packShadowVectorKNN:
		picked = s.vectorKNNPick(repo, query, state, options, rules, fields)
	default:
		return nil
	}
	shadow := explainedSelection(picked, 0, prompt, nil)
	livePack, liveRefs, _ := shadowRefs(live, options.placed)
	shadowPack, shadowPackRefs, personalRefs := shadowRefs(shadow, options.placed)
	shared := 0
	for _, id := range shadow.RuleIDs {
		if slices.Contains(live.RuleIDs, id) {
			shared++
		}
	}
	fields["duration_ms"] = telemetry.Since(start)
	fields["live_rule_tokens"], fields["shadow_rule_tokens"] = live.EstimatedTokens, shadow.EstimatedTokens
	fields["live_pack_rules"], fields["shadow_pack_rules"] = livePack, shadowPack
	fields["live_rule_refs"], fields["shadow_rule_refs"], fields["shadow_personal_refs"] = liveRefs, shadowPackRefs, personalRefs
	fields["shared_rules"], fields["added_rules"], fields["removed_rules"] = shared, len(shadow.RuleIDs)-shared, len(live.RuleIDs)-shared
	if turnID != "" {
		fields["turn_id"] = telemetry.HashSession(turnID)
	}
	telemetry.Record("pack_shadow", fields)
	return shadow.RuleIDs
}

func (s *Store) vectorPushPick(repo, prompt string, query []float32, state sessionState, options selectionOptions, rules []rule, fields map[string]any) []rule {
	languages := append(slices.Clone(options.repoLanguages), routedSurfaces(prompt)...)
	pool := vectorPool(rules, options.placed, repo, languages)
	scored := rankByVector(pool, s.ruleVectors(pool), query)
	var picked []rule
	for _, c := range scored {
		if len(picked) == vectorPushLimit || c.cosine < vectorPushThreshold {
			break
		}
		if options.held == nil || !state.isPresent(c.rule) {
			picked = append(picked, c.rule)
		}
	}
	for len(picked) > 0 && estimatedTokens(selectionText(picked)) > cmp.Or(options.budget, rankedPromptBudgetTokens) {
		picked = picked[:len(picked)-1]
	}
	fields["vector_candidates"] = vectorCandidates(scored)
	fields["threshold"], fields["limit"] = vectorPushThreshold, vectorPushLimit
	return picked
}

func (s *Store) vectorKNNPick(repo string, query []float32, state sessionState, options selectionOptions, rules []rule, fields map[string]any) []rule {
	examples := s.intentNeighbours(intentProjectKey(repo))
	kind, agreement := neighbourType(examples, query)
	picked := requestTypeSelection(rules, kind, repo)
	if options.held != nil {
		picked = absentRules(picked, state)
	}
	fields["request_type"], fields["request_type_source"] = kind, "vector"
	fields["knn_examples"], fields["knn_agreement"] = len(examples), float64(int(agreement*1000))/1000
	return picked
}

func shadowRefs(selection Selection, placed map[string]packPlacement) (packRules int, packRefs, otherRefs []string) {
	for _, r := range selection.rules {
		ref := digest(textField(r["id"]))[:12]
		if r["origin"] == "team_pack" && placed[textField(r["id"])].file.Tier == packTierPrompt {
			packRules++
			if len(packRefs) < maxShadowRuleRefs {
				packRefs = append(packRefs, ref)
			}
			continue
		}
		if len(otherRefs) < maxShadowRuleRefs {
			otherRefs = append(otherRefs, ref)
		}
	}
	return packRules, packRefs, otherRefs
}

const vectorEditThreshold = 0.45

func vectorEditPool(rules []rule, placed map[string]packPlacement, repo string, languages []string, held func(rule) bool) []rule {
	var pool []rule
	for _, r := range rules {
		if !inScope(r, repo) || r["status"] != "active" && r["status"] != "core" || isCoreRule(r) || !matchesLanguage(r, languages) || held(r) {
			continue
		}
		if placement, declared := placed[textField(r["id"])]; declared && placement.file.Tier != "" && placement.file.Tier != packTierEdit {
			continue
		}
		pool = append(pool, r)
	}
	return pool
}

// Capped at the live edit limit so the arms compare at the same size.
func (s *Store) recordVectorEditShadow(rules, selected []rule, placed map[string]packPlacement, files []editedFile, surfaces []string, cwd, repo, language, editText string, held func(rule) bool) []string {
	start := time.Now()
	query := vectors.Encode(editText)
	if query == nil {
		return nil
	}
	pool := vectorEditPool(rules, placed, repo, append(repositoryLanguages(cwd), surfaces...), held)
	scored := rankByVector(pool, s.ruleVectors(pool), query)
	var picked, pickedIDs []string
	for _, c := range scored {
		if len(picked) == editRuleLimit || c.cosine < vectorEditThreshold {
			break
		}
		picked = append(picked, digest(textField(c.rule["id"]))[:12])
		pickedIDs = append(pickedIDs, textField(c.rule["id"]))
	}
	live := []string{}
	for _, r := range selected {
		live = append(live, digest(textField(r["id"]))[:12])
	}
	shared := 0
	for _, ref := range picked {
		if slices.Contains(live, ref) {
			shared++
		}
	}
	telemetry.Record("edit_shadow", map[string]any{
		"shadow_mode": packShadowVectorEdit, "language": language, "prose": isProseFile(files[0].name), "candidates": len(pool),
		"live_rules": len(live), "shadow_rules": len(picked), "shared_rules": shared,
		"live_rule_refs": live, "shadow_rule_refs": picked, "vector_candidates": vectorCandidates(scored),
		"threshold": vectorEditThreshold, "limit": editRuleLimit, "duration_ms": telemetry.Since(start),
	})
	return pickedIDs
}

const vectorPullRetention = 7 * 24 * time.Hour

// Keyed by the hashed session id so no raw session id is written.
func (s *Store) vectorPullPath(hashedSession string) string {
	return s.dataPath("vectors", "pull", hashedSession+".json")
}

func (s *Store) recordVectorPull(session, repo, cwd, prompt string, rules []rule) {
	start := time.Now()
	query := vectors.Encode(prompt)
	if query == nil || session == "" {
		return
	}
	topics := s.rankPackTopics(repo, cwd, rules, query)
	ranks := map[string]int{}
	for i, key := range topics {
		ranks[key] = i + 1
	}
	hashed := telemetry.HashSession(session)
	if encoded, err := json.Marshal(ranks); err == nil && ensureDirectory(s.dataPath("vectors", "pull")) == nil {
		_ = atomicReplace(s.vectorPullPath(hashed), encoded)
		s.pruneVectorPull()
	}
	telemetry.Record("pack_shadow", map[string]any{
		"shadow_mode": packShadowVectorPull, "control": false, "selection_evaluated": true,
		"ranked_topics": len(topics), "duration_ms": telemetry.Since(start),
	})
}

func (s *Store) rankPackTopics(repo, cwd string, rules []rule, query []float32) []string {
	byID := map[string]rule{}
	for _, r := range rules {
		byID[textField(r["id"])] = r
	}
	type topic struct {
		key     string
		members []rule
		cosine  float64
	}
	var topics []topic
	var all []rule
	place := workingPlaceFor(cwd)
	for name, entry := range s.loadPackRegistry().Packs {
		if entry.packScopeBlock(repo, func() workingPlace { return place }) != "" {
			continue
		}
		for _, file := range entry.Files {
			members := topicRules(file, entry.Muted, byID)
			if file.Tier != packTierPrompt || len(members) == 0 {
				continue
			}
			short := strings.TrimSuffix(strings.TrimPrefix(file.Name, "reference/"), ".md")
			topics = append(topics, topic{key: name + "/" + short, members: members})
			all = append(all, members...)
		}
	}
	ruleVecs := s.ruleVectors(all)
	for i := range topics {
		centroid := make([]float32, vectors.Dimensions())
		for _, r := range topics[i].members {
			for j, x := range ruleVecs[textField(r["id"])] {
				centroid[j] += x
			}
		}
		topics[i].cosine = vectors.Cosine(normalized(centroid), query)
	}
	sort.SliceStable(topics, func(i, j int) bool {
		if topics[i].cosine != topics[j].cosine {
			return topics[i].cosine > topics[j].cosine
		}
		return topics[i].key < topics[j].key
	})
	keys := make([]string, 0, len(topics))
	for _, t := range topics {
		keys = append(keys, t.key)
	}
	return keys
}

func topicRules(file packFile, muted []string, byID map[string]rule) []rule {
	var members []rule
	for _, id := range file.Rules {
		if r, ok := byID[id]; ok && r["status"] == "active" && !slices.Contains(muted, id) {
			members = append(members, r)
		}
	}
	return members
}

// A whole-pack read counts as the pack's best-ranked topic.
func (s *Store) vectorPullRank(hashedSession, pack, topic string) (rank, ranked int) {
	data, err := regularFile(s.vectorPullPath(hashedSession))
	if err != nil {
		return 0, 0
	}
	var ranks map[string]int
	if json.Unmarshal(data, &ranks) != nil {
		return 0, 0
	}
	for key, r := range ranks {
		name, short, _ := strings.Cut(key, "/")
		if name == pack && (topic == "" || short == topic) && (rank == 0 || r < rank) {
			rank = r
		}
	}
	return rank, len(ranks)
}

func (s *Store) pruneVectorPull() {
	entries, err := os.ReadDir(s.dataPath("vectors", "pull"))
	if err != nil {
		return
	}
	cutoff := s.config.Clock().Add(-vectorPullRetention)
	for _, e := range entries {
		if info, err := e.Info(); err == nil && info.ModTime().Before(cutoff) {
			_ = os.Remove(filepath.Join(s.dataPath("vectors", "pull"), e.Name()))
		}
	}
}

func normalized(v []float32) []float32 {
	norm := 0.0
	for _, x := range v {
		norm += float64(x) * float64(x)
	}
	if norm == 0 {
		return v
	}
	scale := float32(1 / math.Sqrt(norm))
	out := make([]float32, len(v))
	for i, x := range v {
		out[i] = x * scale
	}
	return out
}
