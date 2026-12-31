package preferences

import (
	"os"
	"strings"
	"testing"

	"github.com/BSH2409/hunkyard/internal/config"
	"github.com/BSH2409/hunkyard/internal/testutil"
	"github.com/BSH2409/hunkyard/internal/tools"
)

// interviewed is a session with Dev-il's Advocate on and restate from 40 words.
func interviewed(t *testing.T, host tools.Host) (say func(prompt string) string, edit func()) {
	t.Helper()
	home := t.TempDir()
	testutil.SetHome(t, home)
	t.Setenv("CLAUDE_CODE_ENTRYPOINT", "cli")
	if err := os.WriteFile(config.GlobalConfigPath(), []byte(`{"restate_prompt_words":40}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := tools.Switch(tools.File(home), host, tools.DevilsAdvocate, true); err != nil {
		t.Fatal(err)
	}
	s, cwd := testStore(t), t.TempDir()
	s.hostKind = string(host)
	send := func(event string, payload map[string]any) string {
		payload["session_id"], payload["cwd"] = "s1", cwd
		return textField(record(hookResponse(t, s, event, payload)["hookSpecificOutput"])["additionalContext"])
	}
	say = func(prompt string) string {
		context := send("UserPromptSubmit", map[string]any{"prompt": prompt})
		var cues []string
		if strings.Contains(context, "wants to be interviewed") {
			cues = append(cues, "interview")
		}
		if strings.Contains(context, restateCueText) {
			cues = append(cues, "restate")
		}
		return strings.Join(cues, " and ")
	}
	edit = func() {
		send("PreToolUse", map[string]any{"tool_name": "Edit", "tool_input": map[string]any{"file_path": "main.go"}})
	}
	return say, edit
}

func long(opening string) string { return opening + strings.Repeat(" and one more detail", 30) }

func TestAnInterviewIsAskedForInWords(t *testing.T) {
	for prompt, want := range map[string]string{
		"grill me":                    "interview",
		"Grill me on the export plan": "interview",
		"Here is the plan for the export. Grill me.":             "interview",
		"I want a CSV export, so please grill me":                "interview",
		"can you grill me about this?":                           "interview",
		"don't grill me, just add the button":                    "",
		"add another tool from grill me":                         "",
		"what does \"grill me\" do?":                             "",
		"/grill-me the export":                                   "",
		"No need to grill me. Just add a CSV export.":            "",
		"I want you to grill me":                                 "interview",
		"Go ahead and grill me":                                  "interview",
		"dev-il's advocate: add a CSV export":                    "interview",
		"Interview me before you build the export":               "interview",
		"add a CSV export, but ask me questions first":           "interview",
		"Add a CSV export. Ask me any questions you have.":       "interview",
		"ask me one question at a time":                          "interview",
		"Add a CSV export and ask clarifying questions":          "interview",
		"Add a CSV export. Ask questions before you start.":      "interview",
		"please question me on this plan":                        "interview",
		"Pick my brain, then add the export":                     "interview",
		"add an export, don't ask me any questions":              "",
		"don't interview me, just add the button":                "",
		"add a page where users can log in and ask questions":    "",
		"build a bot to interview me":                            "",
		"ask me before you delete anything":                      "",
		"quiz me on what you changed":                            "",
		"poke holes in this design":                              "",
		"I have a question: where is the export?":                "",
		"Devil's advocate: why not skip the cache?":              "",
		"let's brainstorm the new billing page":                  "interview",
		"Lets discuss this first":                                "interview",
		"I want to add team accounts. Let's talk it through.":    "interview",
		"brainstorm this with me":                                "interview",
		"Add an export, but discuss it with me before you start": "interview",
		"Please think this through with me":                      "interview",
		"I'd like to discuss the export before we build it":      "interview",
		"let's hash out the details":                             "interview",
		"brainstorm some names for the export":                   "",
		"let's brainstorm a few names for it":                    "",
		"add the export as we discussed":                         "",
		"let's discuss why the test failed":                      "",
		"no need to discuss it first, just add the button":       "",
		"add a page where teams discuss orders":                  "",
		"let's add an export":                                    "",
		"rename the grill menu":                                  "",
		long("Grill me on this plan: add an export"):             "interview",
		"add a button\n\ngrill me before you start it":           "interview",
	} {
		say, _ := interviewed(t, tools.Claude)
		if got := say(prompt); got != want {
			t.Errorf("%.60q: %q, want %q", prompt, got, want)
		}
	}
}

func TestALongChangeRequestStartsAnInterviewOnce(t *testing.T) {
	for _, host := range []tools.Host{tools.Claude, tools.Codex} {
		say, _ := interviewed(t, host)
		for _, step := range []struct{ prompt, want string }{
			{"add a button", ""},
			{long("Add an export to the orders page"), "interview"},
			{long("Use CSV and add a header row"), ""},
			{"go", ""},
			{long("Add an import to the orders page"), "restate"},
			{"grill me", "interview"},
		} {
			if got := say(step.prompt); got != step.want {
				t.Errorf("%s: %.40q: %q, want %q", host, step.prompt, got, step.want)
			}
		}
	}
}

func TestLongPromptsThatAreNoChangeRequestAreLeftToRestate(t *testing.T) {
	for _, prompt := range []string{
		long("Why does the export add a blank row"),
		long("Fix the crash when I add an order"),
		long("Add an export, and don't ask me any questions"),
		long("Look at the log of last night"),
		long("Can you review the export plan before we add anything"),
	} {
		say, _ := interviewed(t, tools.Claude)
		if got := say(prompt); got != "restate" {
			t.Errorf("%.60q: %q", prompt, got)
		}
	}
}

func TestTheFirstEditEndsAnInterview(t *testing.T) {
	say, edit := interviewed(t, tools.Claude)
	if got := say("grill me") + say(long("Use CSV")); got != "interview" {
		t.Fatalf("during the interview: %q", got)
	}
	edit()
	if got := say(long("Now add an import")); got != "restate" {
		t.Errorf("after an edit: %q", got)
	}
}

func TestTheUserEndsAnInterview(t *testing.T) {
	for _, reply := range []string{"go", "Go ahead and build it", "ok, start", "Stop asking, just build it"} {
		say, _ := interviewed(t, tools.Claude)
		say("grill me")
		say(reply)
		if got := say(long("Now add an import")); got != "restate" {
			t.Errorf("after %q: %q", reply, got)
		}
	}
	say, _ := interviewed(t, tools.Claude)
	say("grill me")
	say("go with the second one")
	if got := say(long("Use CSV")); got != "" {
		t.Errorf("after an answer: %q", got)
	}
}

func TestInterviewOptions(t *testing.T) {
	home := func() string { home, _ := os.UserHomeDir(); return home }
	set := func(key, text string) {
		t.Helper()
		if err := tools.SetOption(tools.File(home()), key, text); err != nil {
			t.Fatal(err)
		}
	}
	say, _ := interviewed(t, tools.Claude)
	set(tools.DevilsAdvocateLongRequests, "off")
	if got := say(long("Add an export")); got != "restate" {
		t.Errorf("with long requests off: %q", got)
	}
	set(tools.DevilsAdvocateLongRequests, "")
	set(tools.DevilsAdvocateWords, "300")
	if got := say(long("Add an export")); got != "restate" {
		t.Errorf("below the length: %q", got)
	}
	if one, some := interviewText(1), interviewText(3); !strings.Contains(one, "one per message") || !strings.Contains(some, "up to 3 per message") {
		t.Errorf("%s\n%s", one, some)
	}
	if err := tools.Switch(tools.File(home()), tools.Claude, tools.DevilsAdvocate, false); err != nil {
		t.Fatal(err)
	}
	if got := say("grill me"); got != "" {
		t.Errorf("switched off: %q", got)
	}
}

func TestNoInterviewWithoutAUser(t *testing.T) {
	say, _ := interviewed(t, tools.Claude)
	t.Setenv("CLAUDE_CODE_ENTRYPOINT", "sdk-cli")
	if got := say("grill me"); got != "" {
		t.Errorf("scripted: %q", got)
	}
}
