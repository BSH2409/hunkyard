package preferences

import (
	"path/filepath"
	"slices"
	"testing"
)

func directives(rules []ReviewRule) []string {
	var found []string
	for _, r := range rules {
		found = append(found, r.Directive)
	}
	slices.Sort(found)
	return found
}

func TestReviewRulesAreTheUsersOwnForTheChange(t *testing.T) {
	s := testStore(t)
	for _, r := range []struct {
		directive, scope, repoKey string
		surfaces                  []string
	}{
		{"Keep handlers thin.", "global", "", []string{"architecture"}},
		{"Name predicates with a verb.", "global", "", []string{"naming", "ruby"}},
		{"Put orders behind the cart.", "repository", "shop-0123456789ab", []string{"services"}},
		{"Only for another repository.", "repository", "blog-0123456789ab", []string{"services"}},
		{"Report findings with their cause.", "global", "", []string{"reviews"}},
		{"Answer in short sentences.", "global", "", []string{"communication"}},
	} {
		if _, err := s.CreateRuleByHand(r.directive, r.scope, r.repoKey, r.surfaces); err != nil {
			t.Fatal(err)
		}
	}
	for file, want := range map[string][]string{
		"cart/order.go": {"Keep handlers thin.", "Put orders behind the cart.", "Report findings with their cause."},
		"lib/order.rb":  {"Keep handlers thin.", "Name predicates with a verb.", "Put orders behind the cart.", "Report findings with their cause."},
	} {
		rules, err := s.ReviewRules("example/shop", []string{file})
		if err != nil || !slices.Equal(directives(rules), want) {
			t.Errorf("%s: %q, %v", file, directives(rules), err)
		}
		for _, r := range rules {
			if r.IsMethod != (r.Directive == "Report findings with their cause.") {
				t.Errorf("%+v", r)
			}
		}
	}
}

func TestReviewTopicsFollowThePacksReachAndMutedRules(t *testing.T) {
	s := testStore(t)
	repo := packRepository(t, s)
	if _, err := s.installPack(packSource{Path: filepath.Join(repo, "packs", "tidy")}, []packReach{{Remote: "github.com/example/*"}}, true); err != nil {
		t.Fatal(err)
	}
	files := []string{"cart/order.go"}
	topics := s.ReviewTopics("Example/shop", files)
	if len(topics) == 0 {
		t.Fatal("no topics")
	}
	if elsewhere := s.ReviewTopics("elsewhere/shop", files); len(elsewhere) != 0 {
		t.Errorf("out of reach: %+v", elsewhere)
	}
	if ruby := s.ReviewTopics("example/shop", []string{"app/models/order.rb"}); len(ruby) != 0 {
		t.Errorf("a pack for Go files offered for Ruby: %+v", ruby)
	}
	before, err := s.TopicRules(topics)
	if err != nil || len(before) == 0 {
		t.Fatalf("%+v, %v", before, err)
	}
	if _, err := s.MutePackRule("shared-tidy", "place-constructor", true); err != nil {
		t.Fatal(err)
	}
	after, err := s.TopicRules(topics)
	if err != nil || len(after) != len(before)-1 {
		t.Errorf("%d rules before muting one, %d after", len(before), len(after))
	}
	if own, _ := s.ReviewRules("example/shop", files); len(own) != 0 {
		t.Errorf("pack rules among the user's own: %+v", own)
	}
	if unknown, err := s.TopicRules([]ReviewTopic{{Pack: "shared-nothing", Topic: "x"}}); err != nil || len(unknown) != 0 {
		t.Errorf("%+v, %v", unknown, err)
	}
}
