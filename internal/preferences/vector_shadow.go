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

// The vector arms measure rule delivery by meaning instead of keywords: a
// prompt, an edit or a session is turned into a vector with the embedded
// static model and compared with rule vectors (push, edit), with labelled
// prompts (knn) or with pack topics (pull). Like every shadow arm they only
// record what they would send.
const (
	packShadowVectorPush = "vector-push"
	packShadowVectorKNN  = "vector-knn"
	packShadowVectorEdit = "vector-edit"
	packShadowVectorPull = "vector-pull"

	// vectorPushThreshold and vectorPushLimit were tuned on the push-accuracy
	// study's prompts; the candidates recorded beside them let the end-of-week
	// review choose others.
	vectorPushThreshold = 0.45
	vectorPushLimit     = 3
	vectorCandidateRefs = 12
	vectorNeighbours    = 10
	// vectorMinExamples is the fewest labelled prompts a project needs before
	// the knn arm reads a request type from its neighbours.
	vectorMinExamples = 20
)

// ruleVectorText is what a rule's vector is made from: its bullet as the
// agent reads it and its surfaces.
func ruleVectorText(r rule) string {
	return personaBullet(r) + strings.Join(stringValues(r["surfaces"]), " ")
}

// ruleVectors returns a vector for each rule, from the cache when the
// rule's text is unchanged. New or changed rules are encoded and merged
// into the cache, which keeps the vectors of rules outside this call so
// arms asking for different subsets share one cache.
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

// rankByVector scores each rule against the query vector, best first.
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

// vectorPool is the rules a vector arm may pick from: in scope, live, not
// core (core rules load at session start), not edit-only pack rules, and
// through the language gate.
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

// vectorCandidates is the top candidates as hashed refs with their cosine,
// so the end-of-week review can pick another threshold or limit.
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

// neighbourType reads a request type from the project's labelled prompts
// nearest the query: the type with the most similarity among the nearest.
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

// intentNeighbours is the project's labelled prompts as vectors, built from
// its logs when the daily job has not written them yet.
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

// writeIntentNeighbours stores a vector for each labelled prompt, tagged
// with its request type.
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

// recordVectorShadow measures what a prompt-time vector arm would send
// beside what the live mode sent.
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

// vectorPushPick is the rules closest to the prompt above the threshold,
// at most vectorPushLimit, within the prompt budget; it records the top
// candidates in fields.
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

// vectorKNNPick is the rule set of the request type the nearest labelled
// prompts carry; it records the type and how strongly they agreed.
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

// shadowRefs counts a selection's prompt-tier pack rules and returns their
// hashed refs, and the refs of its other rules.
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

// vectorEditThreshold is the similarity an edit-time vector pick needs; the
// candidates recorded beside it let the review choose another.
const vectorEditThreshold = 0.45

// vectorEditPool is the rules the vector edit arm may pick: in scope, live,
// not core, through the language gate, not already in the context, and not
// pack rules whose file loads at another time.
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

// recordVectorEditShadow measures the vector edit arm: the edited file's
// path and code against every rule a prompt could not have loaded, in
// place of path-surface matching, with the live edit cap.
func (s *Store) recordVectorEditShadow(rules, selected []rule, placed map[string]packPlacement, files []editedFile, surfaces []string, cwd, repo, language, editText string, held func(rule) bool) {
	start := time.Now()
	query := vectors.Encode(editText)
	if query == nil {
		return
	}
	pool := vectorEditPool(rules, placed, repo, append(repositoryLanguages(cwd), surfaces...), held)
	scored := rankByVector(pool, s.ruleVectors(pool), query)
	var picked []string
	for _, c := range scored {
		if len(picked) == editRuleLimit || c.cosine < vectorEditThreshold {
			break
		}
		picked = append(picked, digest(textField(c.rule["id"]))[:12])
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
}

// vectorPullRetention is how long a session's topic ranking is kept for
// the pack reads that follow it.
const vectorPullRetention = 7 * 24 * time.Hour

// vectorPullPath is where a session's topic ranking waits for its pack
// reads, under the hashed session id.
func (s *Store) vectorPullPath(hashedSession string) string {
	return s.dataPath("vectors", "pull", hashedSession+".json")
}

// recordVectorPull ranks the pack topics the pull index lists by how close
// each topic's rules are to the session's first prompt, records the
// ranking's size, and keeps the ranks so later pack reads can say where
// the topic they read was ranked.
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

// rankPackTopics orders the prompt-tier topics the pull index lists by
// the similarity of each topic's rule centroid to the query, best first.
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

// topicRules is a pack file's live, unmuted rules.
func topicRules(file packFile, muted []string, byID map[string]rule) []rule {
	var members []rule
	for _, id := range file.Rules {
		if r, ok := byID[id]; ok && r["status"] == "active" && !slices.Contains(muted, id) {
			members = append(members, r)
		}
	}
	return members
}

// vectorPullRank is where the session's ranking put a pack read: the
// topic's rank, or the pack's best-ranked topic for a whole-pack read; 0
// when the session has no ranking or the topic is not in it.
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
