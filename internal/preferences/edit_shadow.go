package preferences

import (
	"cmp"
	"math"
	"path"
	"regexp"
	"slices"
	"strings"
	"time"

	"github.com/BSH2409/hunkyard/internal/telemetry"
)

// packShadowEdit is the shadow arm for edit rules: the same candidates,
// with pack files gated on what the edit shows and the order reranked by
// how the code's names match each rule's text. It is measured only.
const packShadowEdit = "edit"

// editLexicalWeight scales the lexical match against the learned rank; it
// was chosen on 158 real edits labelled by two models.
const editLexicalWeight = 0.25

// packFileGate says what an edit must show before a pack file's rules can
// load: a path, or code that uses what the file is about. It stands in for
// a pack header the format does not have yet.
type packFileGate struct {
	path *regexp.Regexp
	code *regexp.Regexp
}

var packFileGates = map[string]packFileGate{
	"shared-python\x00reference/tests.md":            {path: regexp.MustCompile(`(?:^|/)(?:test_[^/]*\.py|[^/]*_test\.py|conftest\.py)$|(?:^|/)tests?/`)},
	"shared-python\x00reference/fastapi.md":          {code: regexp.MustCompile(`\bfastapi\b|\bAPIRouter\b|\bDepends\(|@(?:app|router)\.(?:get|post|put|patch|delete)\(`)},
	"shared-web\x00reference/performance.md":         {code: regexp.MustCompile(`<img\b|<link\b|<script\b|@font-face|font-family|<video\b|<iframe\b|loading=`)},
	"shared-web\x00reference/state.md":               {code: regexp.MustCompile(`\buse(?:State|Effect|Reducer|Memo)\b|\bsetState\b|\bref\(|\breactive\(`)},
	"shared-wordpress\x00reference/data-handling.md": {code: regexp.MustCompile(`\$wpdb\b|\bwp_[a-z_]+\(|\bget_option\(|\bupdate_option\(|\bsanitize_[a-z_]+\(|\besc_[a-z_]+\(`)},
	"shared-wordpress\x00reference/handlers.md":      {code: regexp.MustCompile(`\badd_(?:action|filter)\(|\bregister_rest_route\(|\bwp_ajax_|\bcheck_ajax_referer\(|\bcurrent_user_can\(`)},
}

// proseExtensions name documents. Pack edit rules are written for code, so
// on a document only a file whose paths name it explicitly can load.
var proseExtensions = []string{".md", ".markdown", ".mdx", ".txt", ".rst", ".adoc"}

func isProseFile(name string) bool {
	return slices.Contains(proseExtensions, strings.ToLower(path.Ext(name)))
}

func packFileGateAllows(r rule, placement packPlacement, name, code string) bool {
	if isProseFile(name) && len(placement.file.Paths) == 0 {
		return false
	}
	gate, ok := packFileGates[textField(r["pack"])+"\x00"+placement.file.Name]
	if !ok {
		return true
	}
	if gate.path != nil && !gate.path.MatchString(name) {
		return false
	}
	return gate.code == nil || gate.code.MatchString(code)
}

var (
	codeIdentifier = regexp.MustCompile(`[A-Za-z_][A-Za-z0-9_]*`)
	camelBoundary  = regexp.MustCompile(`([a-z0-9])([A-Z])`)
	lexicalWord    = regexp.MustCompile(`[a-z0-9]+`)
	lexicalStop    = map[string]bool{}
)

func init() {
	for _, word := range strings.Fields("a an the of to in on for and or with by is are be it this that its as at from when before after each every one any not no do does into than then their they them you your use using while during") {
		lexicalStop[word] = true
	}
}

// lexicalTerms lowers, splits and crudely stems text for the lexical match.
func lexicalTerms(text string) []string {
	var terms []string
	for _, word := range lexicalWord.FindAllString(strings.ToLower(text), -1) {
		if len(word) < 2 || lexicalStop[word] {
			continue
		}
		for _, suffix := range []string{"ations", "ation", "ings", "ing", "ies", "ied", "es", "ed", "s"} {
			if strings.HasSuffix(word, suffix) && len(word)-len(suffix) >= 4 {
				word = word[:len(word)-len(suffix)]
				break
			}
		}
		terms = append(terms, word)
	}
	return terms
}

// codeTerms are the words of the code's identifiers, split at case changes
// and underscores.
func codeTerms(code string) []string {
	var parts []string
	for _, name := range codeIdentifier.FindAllString(code, -1) {
		parts = append(parts, strings.ReplaceAll(camelBoundary.ReplaceAllString(name, "$1 $2"), "_", " "))
	}
	return lexicalTerms(strings.Join(parts, " "))
}

// lexicalScores is BM25 between the code's terms and each rule's directive,
// examples and file name, over the given rules.
func lexicalScores(rules []rule, placed map[string]packPlacement, code string) map[string]float64 {
	const k1, b = 1.2, 0.75
	docs := map[string][]string{}
	df := map[string]int{}
	total := 0
	for _, r := range rules {
		id := textField(r["id"])
		text := []string{textField(r["directive"]), strings.TrimSuffix(strings.TrimPrefix(placed[id].file.Name, "reference/"), ".md")}
		if example := ruleExampleOf(r); example != nil {
			text = append(text, example.Prefer, example.Avoid)
		}
		terms := lexicalTerms(strings.Join(text, " "))
		docs[id] = terms
		total += len(terms)
		seen := map[string]bool{}
		for _, term := range terms {
			if !seen[term] {
				seen[term] = true
				df[term]++
			}
		}
	}
	scores := map[string]float64{}
	if len(docs) == 0 {
		return scores
	}
	average := float64(total) / float64(len(docs))
	query := map[string]bool{}
	for _, term := range codeTerms(code) {
		query[term] = true
	}
	for id, terms := range docs {
		tf := map[string]int{}
		for _, term := range terms {
			tf[term]++
		}
		score := 0.0
		for term := range query {
			if tf[term] == 0 {
				continue
			}
			idf := math.Log(1 + (float64(len(docs)-df[term])+0.5)/(float64(df[term])+0.5))
			f := float64(tf[term])
			score += idf * f * (k1 + 1) / (f + k1*(1-b+b*float64(len(terms))/average))
		}
		scores[id] = score
	}
	return scores
}

// shadowEditRules orders the pack candidates as the edit shadow arm would:
// gated pack files left out, then the learned rank plus the scaled lexical
// match, ties broken as the live selector breaks them. It returns as many as
// the live selector had room for, and how many candidates the gates removed.
func shadowEditRules(candidates []rule, placed map[string]packPlacement, name, code string, rank func(rule) float64) ([]rule, int) {
	var packs []rule
	personal := 0
	for _, r := range candidates {
		if r["origin"] == "team_pack" {
			packs = append(packs, r)
		} else {
			personal++
		}
	}
	slots := editRuleLimit - min(personal, editRuleLimit-editPackShare)
	lexical := lexicalScores(packs, placed, code)
	top := 0.0
	for _, score := range lexical {
		top = max(top, score)
	}
	if top == 0 {
		top = 1
	}
	gated := 0
	var kept []rule
	keys := map[string]float64{}
	for _, r := range packs {
		id := textField(r["id"])
		if !packFileGateAllows(r, placed[id], name, code) {
			gated++
			continue
		}
		keys[id] = rank(r) + editLexicalWeight*lexical[id]/top
		kept = append(kept, r)
	}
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
	slices.SortFunc(kept, func(a, b rule) int {
		idA, idB := textField(a["id"]), textField(b["id"])
		if keys[idA] != keys[idB] {
			return cmp.Compare(keys[idB], keys[idA])
		}
		if d := specificity(a) - specificity(b); d != 0 {
			return d
		}
		if d := strings.Compare(textField(a["pack"])+placed[idA].file.Name, textField(b["pack"])+placed[idB].file.Name); d != 0 {
			return d
		}
		return placed[idA].position - placed[idB].position
	})
	return kept[:min(len(kept), slots)], gated
}

// recordEditShadow measures the edit shadow arm beside the live selection.
func recordEditShadow(candidates, selected []rule, placed map[string]packPlacement, name, language, code string, rank func(rule) float64) {
	start := time.Now()
	shadow, gated := shadowEditRules(candidates, placed, name, code, rank)
	packRefs := func(rules []rule) []string {
		refs := []string{}
		for _, r := range rules {
			if r["origin"] == "team_pack" && len(refs) < maxShadowRuleRefs {
				refs = append(refs, digest(textField(r["id"]))[:12])
			}
		}
		return refs
	}
	live, proposed := packRefs(selected), packRefs(shadow)
	shared := 0
	for _, ref := range proposed {
		if slices.Contains(live, ref) {
			shared++
		}
	}
	telemetry.Record("edit_shadow", map[string]any{
		"shadow_mode": packShadowEdit, "language": language, "prose": isProseFile(name), "candidates": len(candidates), "gated_out": gated,
		"live_pack_rules": len(live), "shadow_pack_rules": len(proposed), "shared_rules": shared,
		"live_rule_refs": live, "shadow_rule_refs": proposed, "duration_ms": telemetry.Since(start),
	})
}
