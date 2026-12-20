package preferences

import (
	"slices"
	"testing"
)

func TestPersonalRateKeepsLivePersonalRulesOftenJudgedRelevant(t *testing.T) {
	rules := []rule{{"id": "often"}, {"id": "sometimes"}, {"id": "rarely"}, {"id": "new"}, {"id": "in-reviews"}, {"id": "pack-rule", "pack": "shared-ops"}, {"id": "not-sent"}}
	model := rerankModel{
		Rules: map[string][2]int{"often": {4, 10}, "sometimes": {2, 12}, "rarely": {0, 40}, "in-reviews": {1, 30}, "pack-rule": {30, 30}, "not-sent": {2, 40}, "retired": {40, 40}},
		Kinds: map[string][2]int{rerankKindKey("in-reviews", "review"): {3, 4}},
	}
	live := []string{"often", "sometimes", "rarely", "new", "in-reviews", "pack-rule"}
	for _, tc := range []struct {
		name, kind string
		want       []string
	}{
		{"without a request type", "", []string{"often", "sometimes"}},
		{"within a request type the rule applies to", "review", []string{"often", "sometimes", "in-reviews"}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			if got := model.personalRatePicks(live, rules, tc.kind); !slices.Equal(got, tc.want) {
				t.Fatalf("picked %v, want %v", got, tc.want)
			}
		})
	}
	if got := (&rerankModel{Rules: map[string][2]int{"pack-rule": {3, 3}}}).personalRatePicks(live, rules, ""); got == nil || len(got) != 0 {
		t.Fatalf("picked %v with no personal verdicts", got)
	}
}
