package preferences

import (
	"fmt"
	"slices"
	"testing"
	"time"
)

const (
	activeRepo = "milo-a1b2c3d4e5f6"
	quietRepo  = "orion-0123456789ab"
)

// performanceStore is a store whose clock is packNow and whose rules and
// packs were created 20 days before it.
type performanceStore struct {
	*Store
	t     *testing.T
	rules []rule
	packs map[string]packEntry
	sends map[string][]string // session to the IDs it was sent
}

func newPerformanceStore(t *testing.T) *performanceStore {
	s := testStore(t)
	s.config.Clock = func() time.Time { return packNow }
	return &performanceStore{Store: s, t: t, packs: map[string]packEntry{}, sends: map[string][]string{}}
}

func daysAgo(days int) string { return packNow.AddDate(0, 0, -days).Format(time.RFC3339) }

func (p *performanceStore) add(r rule) rule {
	r["created_at"] = daysAgo(20)
	observations, _ := mapArray(r["observations"])
	for _, observation := range observations {
		observation["captured_at"] = daysAgo(20)
	}
	p.rules = append(p.rules, r)
	return r
}

func (p *performanceStore) personal(directive, repo string) rule {
	r := personalRule(p.t, directive, "testing")
	if repo != "" {
		r["scope"] = map[string]any{"kind": "repository", "repo_key": repo}
	}
	return p.add(r)
}

func (p *performanceStore) packRule(directive, pack string) rule {
	r := teamRule(p.t, directive, "api")
	r["pack"] = pack
	return p.add(r)
}

func (p *performanceStore) pack(name string, tier string, change func(*packEntry), rules ...rule) {
	file := packFile{Name: "reference/topic.md", Tier: tier}
	for _, r := range rules {
		file.Rules = append(file.Rules, textField(r["id"]))
	}
	entry := packEntry{Name: name, Kind: "shared", Scope: "global", ImportedAt: daysAgo(20), Rules: len(rules), Files: []packFile{file}}
	if change != nil {
		change(&entry)
	}
	p.packs[name] = entry
}

func (p *performanceStore) send(session string, rules ...rule) {
	for _, r := range rules {
		p.sends[session] = append(p.sends[session], textField(r["id"]))
	}
}

func (p *performanceStore) grade(r rule, score ruleScore) {
	p.t.Helper()
	scores := p.loadRuleScores()
	scores[textField(r["id"])] = map[string]ruleScore{"go": score}
	if err := p.saveRuleScores(scores); err != nil {
		p.t.Fatal(err)
	}
}

func (p *performanceStore) sayAgain(r rule, id, session string, days int) {
	p.t.Helper()
	observation := map[string]any{"id": id, "captured_at": daysAgo(days), "session_key": digest(session), "repo_key": nil}
	if err := addObservation(r, observation, true, packNow); err != nil {
		p.t.Fatal(err)
	}
}

func (p *performanceStore) inventory() Inventory {
	p.t.Helper()
	for _, r := range p.rules {
		if err := recomputeRule(r, packNow); err != nil {
			p.t.Fatal(err)
		}
	}
	seedRules(p.t, p.Store, p.rules...)
	registry := p.loadPackRegistry()
	registry.Packs = p.packs
	if err := p.savePackRegistry(registry); err != nil {
		p.t.Fatal(err)
	}
	for session, ids := range p.sends {
		if err := p.updateSession(session, func(state *sessionState) { state.InjectedRuleIDs = ids }); err != nil {
			p.t.Fatal(err)
		}
	}
	return inventoryOf(p.t, p.Store)
}

// listed is the performance rows as "list directive" or "list pack".
func listed(inventory Inventory) []string {
	rows := []string{}
	for _, item := range inventory.Performance {
		name := item.Pack
		for _, r := range inventory.Rules {
			if r.ID == item.RuleID {
				name = r.Directive
			}
		}
		rows = append(rows, item.List+" "+name)
	}
	return rows
}

func assertListed(t *testing.T, inventory Inventory, want ...string) {
	t.Helper()
	if got := listed(inventory); !slices.Equal(got, want) {
		t.Fatalf("performance = %q, want %q", got, want)
	}
}

func TestPerformanceListsRulesSaidAgain(t *testing.T) {
	p := newPerformanceStore(t)
	once, twice := p.personal("Prefer small functions.", ""), p.personal("Run changed tests only.", "")
	old, changed := p.personal("Keep commits small.", ""), p.personal("Name jobs by verb.", "")
	p.send("holding", once, twice, old, changed)
	p.sayAgain(once, "obs_once", "another", 1)
	p.sayAgain(twice, "obs_two", "holding", 1)
	p.sayAgain(twice, "obs_three", "another", 2)
	p.sayAgain(old, "obs_old", "holding", 8)
	p.sayAgain(changed, "obs_changed", "holding", 2)
	if err := p.recordActivity(ActivityEvent{At: daysAgo(1), Kind: activityCurated, RuleID: textField(changed["id"]), Detail: "edited"}); err != nil {
		t.Fatal(err)
	}
	inventory := p.inventory()
	assertListed(t, inventory, "said_again Run changed tests only.", "said_again Prefer small functions.")
	for _, r := range inventory.Rules {
		if r.ID == textField(twice["id"]) && (r.SaidAgain != 2 || r.SaidAgainSent != 1 || r.SentSessions != 1 || r.SentTokens != estimatedTokens(personaBullet(twice))) {
			t.Errorf("counts = %+v", r)
		}
	}
}

func TestPerformanceListsIgnoredRulesUntilTheyChange(t *testing.T) {
	p := newPerformanceStore(t)
	pack, personal := p.packRule("Return early from handlers.", "shared-api"), p.personal("Keep commits small.", "")
	changed, stale := p.personal("Name jobs by verb.", ""), p.packRule("Log every retry.", "shared-api")
	once := p.packRule("Close every file.", "shared-api")
	p.pack("shared-api", packTierEdit, nil, pack, stale, once)
	p.send("holding", pack, personal, changed, stale, once)
	p.grade(pack, ruleScore{Useful: 3, Ignored: 3, UpdatedAt: daysAgo(1)})
	p.grade(personal, ruleScore{Useful: 2, Ignored: 2, UpdatedAt: daysAgo(9)})
	p.grade(changed, ruleScore{Useful: 2, Ignored: 2, UpdatedAt: daysAgo(3)})
	p.grade(stale, ruleScore{Useful: 2, Ignored: 2, UpdatedAt: daysAgo(31)})
	p.grade(once, ruleScore{Useful: 1, Ignored: 1, UpdatedAt: daysAgo(1)})
	if err := p.recordActivity(ActivityEvent{At: daysAgo(2), Kind: activityCurated, RuleID: textField(changed["id"]), Detail: "edited"}); err != nil {
		t.Fatal(err)
	}
	assertListed(t, p.inventory(), "ignored Return early from handlers.", "ignored Keep commits small.")
}

func TestPerformanceListsCostlyRulesThatRarelyHelp(t *testing.T) {
	p := newPerformanceStore(t)
	costly, useful := p.packRule("Return early from handlers.", "shared-api"), p.packRule("Log every retry.", "shared-api")
	ungraded, barelyGraded := p.packRule("Close every file.", "shared-api"), p.packRule("Wrap every error.", "shared-api")
	seldomSent := p.packRule("Name every lock.", "shared-api")
	p.pack("shared-api", packTierEdit, nil, costly, useful, ungraded, barelyGraded, seldomSent)
	for i := range 200 {
		p.send(fmt.Sprint("session ", i), costly, useful, ungraded, barelyGraded)
	}
	p.send("session 0", seldomSent)
	p.grade(costly, ruleScore{Useful: 1, NotUseful: 9, UpdatedAt: daysAgo(1)})
	p.grade(useful, ruleScore{Useful: 5, NotUseful: 5, UpdatedAt: daysAgo(1)})
	p.grade(barelyGraded, ruleScore{NotUseful: 2, UpdatedAt: daysAgo(1)})
	p.grade(seldomSent, ruleScore{NotUseful: 9, UpdatedAt: daysAgo(1)})
	assertListed(t, p.inventory(), "rarely_useful Return early from handlers.")
}

func TestPerformanceListsWhatWasNotSent(t *testing.T) {
	p := newPerformanceStore(t)
	sent := p.personal("Prefer small functions.", activeRepo)
	p.send("holding", sent)
	p.personal("Keep commits small.", activeRepo)
	p.personal("Name jobs by verb.", quietRepo)
	p.personal("Say what failed.", activeRepo)["created_at"] = daysAgo(2)
	candidate := candidateRule("Maybe sort imports.", "repository", activeRepo, "ruby")
	p.add(candidate)
	unused, pulled := p.packRule("Return early from handlers.", "shared-api"), p.packRule("Log every retry.", "shared-jobs")
	reached, fresh, off := p.packRule("Close every file.", "shared-reach"), p.packRule("Wrap every error.", "shared-new"), p.packRule("Name every lock.", "shared-off")
	p.pack("shared-api", packTierEdit, nil, unused)
	p.pack("shared-jobs", packTierPrompt, nil, pulled)
	p.pack("shared-reach", packTierEdit, func(entry *packEntry) { entry.Reach = []packReach{{PathPrefix: "/elsewhere"}} }, reached)
	p.pack("shared-new", packTierEdit, func(entry *packEntry) { entry.ImportedAt = daysAgo(2) }, fresh)
	p.pack("shared-off", packTierEdit, func(entry *packEntry) { entry.Disabled = true }, off)
	assertListed(t, p.inventory(), "not_sent Keep commits small.", "not_sent shared-api")
}

func TestPerformanceIsEmptyWithoutRecordedSends(t *testing.T) {
	p := newPerformanceStore(t)
	p.personal("Keep commits small.", "")
	p.pack("shared-api", packTierEdit, nil, p.packRule("Return early from handlers.", "shared-api"))
	assertListed(t, p.inventory())
}

func TestPerformanceListsARuleOnceAndLeavesOutRetiredOnes(t *testing.T) {
	p := newPerformanceStore(t)
	twoReasons, muted := p.personal("Keep commits small.", ""), p.packRule("Return early from handlers.", "shared-api")
	muted["retired_at"], muted["status"] = daysAgo(1), "superseded"
	p.pack("shared-api", packTierEdit, nil, muted)
	p.send("holding", twoReasons, muted)
	p.sayAgain(twoReasons, "obs_again", "holding", 1)
	p.grade(twoReasons, ruleScore{Useful: 2, Ignored: 2, UpdatedAt: daysAgo(1)})
	p.grade(muted, ruleScore{Useful: 2, Ignored: 2, UpdatedAt: daysAgo(1)})
	assertListed(t, p.inventory(), "said_again Keep commits small.")
}

func TestPerformanceDropsARuleOnceItIsEdited(t *testing.T) {
	p := newPerformanceStore(t)
	r := p.personal("Keep commits small.", "")
	p.send("holding", r)
	p.sayAgain(r, "obs_again", "holding", 1)
	assertListed(t, p.inventory(), "said_again Keep commits small.")
	if _, err := p.EditRule(textField(r["id"]), RuleEdit{Directive: "Keep each commit to one change."}); err != nil {
		t.Fatal(err)
	}
	assertListed(t, inventoryOf(t, p.Store))
}

func TestPerformanceListsAnIgnoredRuleAgainOnlyWhenIgnoredAgain(t *testing.T) {
	p := newPerformanceStore(t)
	r := p.personal("Keep commits small.", "")
	id := textField(r["id"])
	p.send("holding", r)
	p.grade(r, ruleScore{Useful: 2, Ignored: 2, UpdatedAt: daysAgo(3)})
	if err := p.recordActivity(ActivityEvent{At: daysAgo(2), Kind: activityCurated, RuleID: id, Detail: "edited"}); err != nil {
		t.Fatal(err)
	}
	assertListed(t, p.inventory())
	scores := p.loadRuleScores()
	for _, step := range []struct {
		outcome string
		want    []string
	}{{outcomeFollowed, nil}, {outcomeIgnored, []string{"ignored Keep commits small."}}, {outcomeFollowed, []string{"ignored Keep commits small."}}} {
		scores.record("go", map[string]string{id: step.outcome}, packNow)
		if err := p.saveRuleScores(scores); err != nil {
			t.Fatal(err)
		}
		assertListed(t, inventoryOf(t, p.Store), step.want...)
	}
}
