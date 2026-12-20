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
		{[]string{"pref"}, []string{"preferences"}},
		{[]string{"preferences", "pa"}, []string{"pack"}},
		{[]string{"preferences", "pack", "sh"}, []string{"show"}},
		{[]string{"preferences", "pack", "show", "shared-testing", "--t"}, []string{"--topic"}},
		{[]string{"preferences", "yard", "--"}, []string{"--no-mouse", "--root"}},
		{[]string{"help", "comp"}, []string{"completion"}},
		{[]string{"completion", "z"}, []string{"zsh"}},
		{[]string{"install", "--global", "prom"}, []string{"prompts"}},
		{[]string{"--", "--ho"}, nil},
		{[]string{"_serv"}, nil},
	} {
		if got := completionCandidates(test.args); !slices.Equal(got, test.want) {
			t.Errorf("completionCandidates(%q) = %q, want %q", test.args, got, test.want)
		}
	}
}
