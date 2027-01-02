package tools

import (
	"strings"
	"testing"
)

func TestAPresetSetsTheLookAndKeepsWhatIsYours(t *testing.T) {
	path := switchesFile(t, `{"format":1,"options":{"statusline.text":"hi","statusline.colors":"model=cyan","statusline.icons":"emoji"}}`)
	preset := func() string {
		t.Helper()
		switches, err := Read(path)
		if err != nil || switches.Option(StatuslineText) != "hi" || switches.Option(StatuslineColors) != "model=cyan" {
			t.Fatalf("%+v, %v", switches, err)
		}
		return switches.Option(StatuslinePreset)
	}
	if got := preset(); got != CustomPreset {
		t.Errorf("with icons of its own: %s", got)
	}
	for _, choice := range statuslinePresetChoices() {
		if err := SetOption(path, StatuslinePreset, choice.Value); err != nil {
			t.Fatal(err)
		}
		if got := preset(); got != choice.Value {
			t.Errorf("after %s: %s", choice.Value, got)
		}
	}
	if err := SetOption(path, StatuslineItems, "model"); err != nil || preset() != CustomPreset {
		t.Errorf("after another item: %s, %v", preset(), err)
	}
	if err := SetOption(path, StatuslinePreset, ""); err != nil || preset() != "hunkyard" {
		t.Errorf("after the default: %s, %v", preset(), err)
	}
	if err := SetOption(path, StatuslinePreset, CustomPreset); err == nil {
		t.Error("custom was set")
	}
}

func TestPresetsHoldOnlyUsableOptions(t *testing.T) {
	for _, preset := range statuslinePresets {
		for key, text := range preset.options {
			option, _ := FindOption(key)
			if got, err := option.normalized(text); err != nil || got != text {
				t.Errorf("%s: %s = %q, %v", preset.Value, key, got, err)
			}
		}
	}
}

func TestStatuslineListsAreChecked(t *testing.T) {
	for _, test := range []struct{ key, text, problem string }{
		{StatuslineItems, "branch, model", ""},
		{StatuslineItems, "branch, weather", "no item weather"},
		{StatuslineItems, "branch, branch", "twice"},
		{StatuslineColors, "model=cyan, branch=#8ccf7e, week=gray", ""},
		{StatuslineColors, "model", "not a colour"},
		{StatuslineColors, "cyan", "does not start with an item"},
		{StatuslineColors, "model=#fff", "not a colour"},
	} {
		option, _ := FindOption(test.key)
		got, err := option.normalized(test.text)
		if (err == nil) != (test.problem == "") || err != nil && !strings.Contains(err.Error(), test.problem) || err == nil && got != test.text {
			t.Errorf("%s = %q: %q, %v", test.key, test.text, got, err)
		}
	}
}
