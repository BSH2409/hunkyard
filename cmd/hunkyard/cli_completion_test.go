package main

import (
	"slices"
	"testing"
)

func TestCompletionCandidates(t *testing.T) {
	for _, test := range []struct {
		args []string
		want []string
	}{
		{[]string{""}, []string{"doctor", "preferences", "resume", "tools", "yard"}},
		{[]string{"pref"}, []string{"preferences"}},
		{[]string{"stat"}, nil},
		{[]string{"--"}, nil},
		{[]string{"help", ""}, nil},
		{[]string{"preferences", ""}, []string{"yard"}},
		{[]string{"preferences", "pack", ""}, nil},
		{[]string{"preferences", "yard", "--"}, []string{"--no-mouse", "--root"}},
		{[]string{"yard", "--root", "/tmp", "--n"}, []string{"--no-mouse"}},
		{[]string{"resume", "--"}, []string{"--list", "--no-open"}},
		{[]string{"yard", "--", "--n"}, nil},
	} {
		if got := completionCandidates(test.args); !slices.Equal(got, test.want) {
			t.Errorf("completionCandidates(%q) = %q, want %q", test.args, got, test.want)
		}
	}
}
