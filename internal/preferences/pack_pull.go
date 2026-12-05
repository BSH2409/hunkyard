package preferences

import (
	"fmt"
	"os"
	"slices"
	"sort"
	"strings"

	"github.com/BSH2409/hunkyard/internal/config"
)

// Prompt-time pack rules reach the agent one of two ways. Pulled (the
// default), they are not sent with prompts: at session start, and again
// after a compaction, the agent gets a short index of the packs and their
// topics, and reads a pack's rules with `pack show` when its work turns to
// that topic. Pushed, they are matched to each prompt and sent with it.
// Edit-time and core rules are pushed either way. The global setting
// preferences_pack_delivery chooses; HUNKYARD_PACK_PROMPT_DELIVERY
// overrides it.

const (
	packPromptPull = "pull"
	packPromptPush = "push"
)

func packPromptDelivery() string {
	if mode := os.Getenv("HUNKYARD_PACK_PROMPT_DELIVERY"); slices.Contains(config.PreferencesPackDeliveryModes, mode) {
		return mode
	}
	if global, _, _ := config.LoadConfigFile(config.GlobalConfigPath()); global.PreferencesPackDelivery != "" {
		return global.PreferencesPackDelivery
	}
	return packPromptPull
}

// pulledByAgent reports whether a rule waits for the agent to read it.
func pulledByAgent(r rule, placed map[string]packPlacement) bool {
	return packPromptDelivery() == packPromptPull && r["origin"] == "team_pack" && placed[textField(r["id"])].file.Tier == packTierPrompt
}

// packIndex is the session-start text that lists the packs whose
// prompt-time rules the agent reads on demand, with the command to read
// them. It is empty when rules are pushed.
func (s *Store) packIndex() string {
	if packPromptDelivery() != packPromptPull {
		return ""
	}
	registry := s.loadPackRegistry()
	names := make([]string, 0, len(registry.Packs))
	for name := range registry.Packs {
		names = append(names, name)
	}
	sort.Strings(names)
	var lines []string
	for _, name := range names {
		entry := registry.Packs[name]
		topics := []string{}
		for _, file := range entry.Files {
			if file.Tier == packTierPrompt && len(file.Rules) > 0 {
				topics = append(topics, strings.TrimSuffix(strings.TrimPrefix(file.Name, "reference/"), ".md"))
			}
		}
		if len(topics) == 0 || entry.Disabled {
			continue
		}
		lines = append(lines, fmt.Sprintf("- %s (%s): %s", name, strings.TrimSpace(entry.Emoji+" "+entry.Title), strings.Join(topics, ", ")))
	}
	if len(lines) == 0 {
		return ""
	}
	command := "hunkyard preferences pack show NAME [--topic TOPIC]"
	if binary, err := s.binaryCommand(); err == nil {
		command = binary + " preferences pack show NAME [--topic TOPIC]"
		if s.config.explicitRoot {
			command += " --root " + shellQuote(s.config.Root)
		}
	}
	return "Rule packs to consult before planning or changing code in their area. When your work touches one, read its rules first with `" + command + "`:\n" + strings.Join(lines, "\n") + "\n"
}

// showPack is the text of a pack's prompt-time rules, optionally one
// topic, as the agent reads them. Muted rules are left out.
func (s *Store) showPack(name, topic string) (string, error) {
	entry, known := s.loadPackRegistry().Packs[name]
	if !known && !strings.HasPrefix(name, "shared-") {
		name = "shared-" + name
		entry, known = s.loadPackRegistry().Packs[name]
	}
	if !known {
		return "", fmt.Errorf("no installed pack named %s", name)
	}
	current, err := s.loadCurrent()
	if err != nil || current == nil {
		return "", err
	}
	byID := map[string]rule{}
	for _, r := range current.Rules.rules {
		byID[textField(r["id"])] = r
	}
	var text strings.Builder
	var shown []rule
	for _, file := range entry.Files {
		short := strings.TrimSuffix(strings.TrimPrefix(file.Name, "reference/"), ".md")
		if file.Tier != packTierPrompt || topic != "" && short != topic {
			continue
		}
		fmt.Fprintf(&text, "%s · %s:\n", strings.TrimSpace(entry.Emoji+" "+entry.Title), short)
		for _, id := range file.Rules {
			if r, ok := byID[id]; ok && r["status"] == "active" {
				text.WriteString(personaBullet(r))
				shown = append(shown, r)
			}
		}
	}
	if text.Len() == 0 {
		return "", fmt.Errorf("pack %s has no topic %q", name, topic)
	}
	s.recordDelivery("pack_show", Selection{rules: shown, EstimatedTokens: estimatedTokens(text.String())}, packPromptDelivery())
	return text.String(), nil
}
