package preferences

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestRuleWritingIsTheCopyThePolishSkillCarries(t *testing.T) {
	carried, err := os.ReadFile(filepath.Join("..", "..", "integrations", "preferences-polish", "references", "rule-writing.md"))
	if err != nil {
		t.Fatal(err)
	}
	if string(carried) != ruleWriting {
		t.Fatal("integrations/preferences-polish/references/rule-writing.md differs from assets/rule-writing.md; run go generate ./...")
	}
	if link := "(references/rule-writing.md)"; !strings.Contains(polishSkill, link) {
		t.Errorf("the polish skill does not link %s", link)
	}
}

func TestRuleWritingSection(t *testing.T) {
	section := ruleWritingSection()
	for _, heading := range []string{"## How a preference rule is written\n", "\n### The directive\n", "\n### The example\n", "\n### Illustrations\n"} {
		if !strings.Contains(section, heading) {
			t.Errorf("section lacks the heading %q", heading)
		}
	}
	if strings.HasPrefix(section, "# ") || strings.Contains(section, "\n# ") || strings.Contains(section, "\n## The directive") {
		t.Error("the section keeps a heading at the level of a prompt's title or sections")
	}
	if !strings.HasSuffix(section, "\n\n"+exampleGuidance+"\n") {
		t.Errorf("section ends %q", section[max(0, len(section)-80):])
	}
}

func TestPromptsCarryTheRuleWritingConvention(t *testing.T) {
	inventory, suggestions := adviceInventory()
	prompts := map[string]string{"polish": polishPrompt(PolishBatch{numberedRules("g", "", 2)})}
	for kind, suggestion := range suggestions {
		prompts["auto resolve of a "+kind] = advicePrompt(inventory, suggestion)
	}
	pinned := []string{
		ruleWritingSection(),
		"**One imperative sentence, one behaviour.** Start with a verb",
		"A prohibition names its replacement: `Use X instead of Y`, not `Don't use Y`.",
		"State an action or outcome a reviewer can check in the diff, the test results or the commands that were run.",
		"What the developer originally said is evidence for the rule, kept as it was said.",
		exampleGuidance,
	}
	for name, prompt := range prompts {
		for _, part := range pinned {
			if !strings.Contains(prompt, part) {
				t.Errorf("the %s prompt lacks %q", name, part[:min(len(part), 80)])
			}
		}
		if count := strings.Count(prompt, "How a preference rule is written\n"); count != 1 {
			t.Errorf("the %s prompt has the convention %d times", name, count)
		}
		if at, rules := strings.Index(prompt, "## How a preference rule is written"), max(strings.Index(prompt, "\n## The rules\n"), strings.Index(prompt, "\n## The item\n")); at < 0 || at > rules {
			t.Errorf("the %s prompt has the convention at %d, after the rules at %d", name, at, rules)
		}
	}
}
