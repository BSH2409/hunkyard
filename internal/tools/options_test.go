package tools

import (
	"slices"
	"strings"
	"testing"
)

func TestEveryOptionHasAUsableDefaultAndBelongsToItsTool(t *testing.T) {
	seen := map[string]bool{}
	for _, tool := range Catalog {
		for _, option := range tool.Options {
			if owner, _, _ := strings.Cut(option.Key, "."); owner != tool.ID || seen[option.Key] {
				t.Errorf("%s is an option of %s", option.Key, tool.ID)
			}
			seen[option.Key] = true
			if option.Default == "" {
				continue
			}
			if _, err := option.normalized(option.Default); err != nil {
				t.Errorf("the default of %s: %v", option.Key, err)
			}
		}
	}
}

func TestOptionsAreSavedCheckedAndReset(t *testing.T) {
	path := switchesFile(t, `{"format":1,"claude":{"undo":true}}`)
	for _, change := range []struct{ key, text, want, problem string }{
		{UndoKeepDays, " 14 ", "14", ""},
		{UndoKeepDays, "0", "14", "from 1 to 90"},
		{UndoKeepDays, "two", "14", "from 1 to 90"},
		{UndoKeepDays, "", "7", ""},
		{UsageCost, "off", "off", ""},
		{UsageCost, "no", "off", "on or off"},
		{SecretGuardProtect, "config/prod.yml ,, *.tfvars,", "config/prod.yml, *.tfvars", ""},
		{SecretGuardProtect, "keys[", "config/prod.yml, *.tfvars", "not a file pattern"},
		{ReviewAccounts, "octocat,octocat-work", "octocat, octocat-work", ""},
		{ReviewAgent, "gemini", "codex", "codex or claude"},
		{ReviewAgent, "claude", "claude", ""},
		{ReviewEffort, "max", "medium", "low, medium or high"},
		{"undo.nothing", "1", "", "no option"},
	} {
		err := SetOption(path, change.key, change.text)
		if (err == nil) != (change.problem == "") || err != nil && !strings.Contains(err.Error(), change.problem) {
			t.Errorf("%s = %q: %v, want %q", change.key, change.text, err, change.problem)
		}
		switches, err := Read(path)
		if err != nil || !switches.IsOn(Claude, Undo) {
			t.Fatalf("%+v, %v", switches, err)
		}
		if got := switches.Option(change.key); got != change.want {
			t.Errorf("%s = %q, want %q", change.key, got, change.want)
		}
	}
}

func TestAnUnusableStoredOptionIsTheDefault(t *testing.T) {
	switches, err := Read(switchesFile(t, `{"format":1,"options":{"undo.keep-days":"-3","usage.week":"maybe","from.later":"x"}}`))
	if err != nil {
		t.Fatal(err)
	}
	if switches.Number(UndoKeepDays) != 7 || !switches.IsOptionOn(UsageWeek) || switches.IsOptionSet(UndoKeepDays) {
		t.Errorf("%+v", switches)
	}
	if list := switches.List(SecretGuardProtect); len(list) != 0 {
		t.Errorf("protected = %q", list)
	}
}

func TestAnOptionAtItsDefaultIsNotStored(t *testing.T) {
	path := switchesFile(t, "")
	for _, text := range []string{"30", "7"} {
		if err := SetOption(path, UndoKeepDays, text); err != nil {
			t.Fatal(err)
		}
	}
	if switches, err := Read(path); err != nil || len(switches.Options) != 0 {
		t.Errorf("%+v, %v", switches, err)
	}
}

func TestListsAreReadAsItems(t *testing.T) {
	switches := Switches{Options: map[string]string{SecretGuardAllow: "a.pem, b/*.key"}}
	if got := switches.List(SecretGuardAllow); !slices.Equal(got, []string{"a.pem", "b/*.key"}) {
		t.Errorf("%q", got)
	}
}
