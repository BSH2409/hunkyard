package preferences

import (
	"maps"
	"path"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/BSH2409/hunkyard/internal/telemetry"
)

// packShadowFileTouch measures sending the rules for a file type when a
// context first reads or writes a file of that type, with any tool. Edit
// rules reach an agent with the edit they are for, and not at all for a file
// written through the shell. The arm only records what it would have sent.
const packShadowFileTouch = "file-touch"

const (
	// touchOtherType picks as file-touch does, but for a file type that was
	// not written: what rules of any type would cover.
	touchOtherType = "file-touch-other-type"
	touchStanding  = "file-touch-standing"
	// touchTokenLimit is the most file rules one context gets, and
	// touchLowerTokenLimit a tighter limit measured beside it.
	touchTokenLimit      = 2000
	touchLowerTokenLimit = 1000
	touchLowerLimit      = "file-touch-1000"
)

// fileTypeState is what a context has seen of a file type: the rules its
// first touch would have sent, how many of them fit the lower limit, and
// whether a file of it has been written.
type fileTypeState struct {
	Rules            []string `json:"rules,omitempty"`
	WithinLowerLimit int      `json:"within_lower_limit,omitempty"`
	Written          bool     `json:"written,omitempty"`
}

func fileTouchObserved() bool {
	_, shadowModes := packPromptDeliveryConfig()
	return slices.Contains(shadowModes, packShadowFileTouch)
}

// touchRules picks the rules a touch of file brings, among those neither the
// context nor an earlier touch holds.
type touchRules struct {
	store  *Store
	rules  []rule
	repo   string
	root   string
	placed map[string]packPlacement
	state  sessionState
}

func (s *Store) touchRulesIn(root string, state sessionState) *touchRules {
	current, err := s.loadCurrent()
	if err != nil || current == nil {
		return nil
	}
	repo, _ := RepositoryKey(root)
	return &touchRules{store: s, rules: s.deliverableRules(current.Rules.rules, root, repo), repo: repo, root: root, placed: s.loadPackRegistry().placements(), state: state}
}

func (t *touchRules) matching(name string) []rule {
	return editRules(t.rules, t.repo, t.placed, []editedFile{editedFileFor(name, t.root)}, pathSurfacesFor([]string{name}, t.root))
}

func (t *touchRules) pick(name, code string, offered []string) []rule {
	candidates := slices.DeleteFunc(t.matching(name), func(r rule) bool {
		return t.state.isPresent(r) || slices.Contains(offered, textField(r["id"]))
	})
	return selectEditRules(candidates, t.placed, pathSurfacesFor([]string{name}, t.root), t.store.editRank(t.placed, languageOf(name), code))
}

func withinTokens(rules []rule, room int) (kept []rule, tokens int) {
	for _, r := range rules {
		cost := estimatedTokens(personaBullet(r))
		if tokens+cost > room {
			break
		}
		kept, tokens = append(kept, r), tokens+cost
	}
	return kept, tokens
}

// offeredByTouch are the rules every touch so far would have sent.
func (state sessionState) offeredByTouch() []string {
	var offered []string
	for _, kind := range slices.Sorted(maps.Keys(state.FileTypes)) {
		offered = append(offered, state.FileTypes[kind].Rules...)
	}
	return offered
}

func (state sessionState) offeredWithinLowerLimit() []string {
	var offered []string
	for _, seen := range state.FileTypes {
		offered = append(offered, seen.Rules[:seen.WithinLowerLimit]...)
	}
	return offered
}

// recordFileTouches notes the file types a tool call is the first in its
// context to touch, and the ones it is the first to write.
func (s *Store) recordFileTouches(payload map[string]any, toolName string) {
	started, session := time.Now(), hookContextID(payload)
	if session == "" || !telemetry.Enabled() || !fileTouchObserved() {
		return
	}
	work := toolFileWork(toolName, record(payload["tool_input"]), textField(payload["cwd"]))
	touched, written := firstOfEachType(slices.Concat(work.named, work.writtenNames())), firstOfEachType(work.writtenNames())
	before := s.loadSession(session)
	maps.DeleteFunc(touched, func(kind string, _ repositoryFile) bool { _, seen := before.FileTypes[kind]; return seen })
	maps.DeleteFunc(written, func(kind string, _ repositoryFile) bool { return before.FileTypes[kind].Written })
	if len(touched)+len(written) == 0 {
		return
	}
	picks, tokens := s.pickForTouches(touched, before)
	var firstTouches, firstWrites []string
	if s.updateSession(session, func(state *sessionState) {
		if state.FileTypes == nil {
			state.FileTypes = map[string]fileTypeState{}
		}
		for _, kind := range slices.Sorted(maps.Keys(touched)) {
			if _, seen := state.FileTypes[kind]; !seen {
				fitting, _ := withinTokens(picks[kind], touchLowerTokenLimit-state.TouchTokens)
				state.FileTypes[kind] = fileTypeState{Rules: idsOf(picks[kind]), WithinLowerLimit: len(fitting)}
				state.TouchTokens += tokens[kind]
				firstTouches = append(firstTouches, kind)
			}
		}
		for _, kind := range slices.Sorted(maps.Keys(written)) {
			if seen := state.FileTypes[kind]; !seen.Written {
				seen.Written = true
				state.FileTypes[kind] = seen
				firstWrites = append(firstWrites, kind)
			}
		}
	}) != nil {
		return
	}
	s.traceIdentity(session, "")
	event := func(moment, kind string, fields map[string]any) {
		maps.Copy(fields, map[string]any{
			"shadow_mode": packShadowFileTouch, "moment": moment, "file_type": kind, "context_epoch": before.Epoch,
			"subagent": textField(payload["agent_id"]) != "", "edit_tool": editTools[toolName], "duration_ms": telemetry.Since(started),
		})
		telemetry.Record("touch_shadow", fields)
	}
	for _, kind := range firstTouches {
		event("touch", kind, map[string]any{"rule_count": len(picks[kind]), "rule_tokens": tokens[kind]})
	}
	for _, kind := range firstWrites {
		_, inTime := before.FileTypes[kind]
		event("write", kind, map[string]any{"in_time": inTime})
		s.logFirstWrite(session, kind, written[kind], work.written[written[kind].name], before)
	}
}

func (s *Store) pickForTouches(touched map[string]repositoryFile, state sessionState) (picks map[string][]rule, tokens map[string]int) {
	picks, tokens = map[string][]rule{}, map[string]int{}
	offered, room := state.offeredByTouch(), touchTokenLimit-state.TouchTokens
	for _, kind := range slices.Sorted(maps.Keys(touched)) {
		file := touched[kind]
		rules := s.touchRulesIn(file.root, state)
		if rules == nil {
			continue
		}
		picks[kind], tokens[kind] = withinTokens(rules.pick(file.name, nearbyCode(file.name), offered), room)
		offered = append(offered, idsOf(picks[kind])...)
		room -= tokens[kind]
	}
	return picks, tokens
}

// logFirstWrite keeps a write for the judge with the rules each arm would
// have had in the context by then. held is the context before the write.
func (s *Store) logFirstWrite(session, kind string, file repositoryFile, text string, held sessionState) {
	rules := s.touchRulesIn(file.root, held)
	if rules == nil {
		return
	}
	standing, touch, touchLower := []string{}, []string{}, []string{}
	for _, r := range rules.rules {
		if id := textField(r["id"]); held.isPresent(r) && held.Exposures[id].Via == exposedStanding {
			standing = append(standing, id)
		}
	}
	offered, offeredLower := held.offeredByTouch(), held.offeredWithinLowerLimit()
	for _, id := range idsOf(rules.matching(file.name)) {
		if slices.Contains(offered, id) {
			touch = append(touch, id)
		}
		if slices.Contains(offeredLower, id) {
			touchLower = append(touchLower, id)
		}
	}
	other := rules.pick(path.Join(file.root, "file"+otherTypeExtension(session, kind, rules.placed)), "", nil)
	s.logShadowEdit(rules.repo, session, []editedFile{editedFileFor(file.name, file.root)}, text, map[string][]string{
		touchStanding: standing, packShadowFileTouch: touch, touchLowerLimit: touchLower, touchOtherType: idsOf(other),
	})
}

// otherTypeExtension is the extension of a language that installed packs have
// edit rules for and that is not kind. A session always gets the same one.
func otherTypeExtension(session, kind string, placed map[string]packPlacement) string {
	extensionOf := map[string]string{}
	for _, extension := range slices.Sorted(maps.Keys(languageExtensions)) {
		if language := languageExtensions[extension]; strings.HasPrefix(extension, ".") && language != kind && extensionOf[language] == "" {
			extensionOf[language] = extension
		}
	}
	var extensions []string
	for _, placement := range placed {
		for _, language := range placement.file.Languages {
			if placement.file.Tier == packTierEdit && extensionOf[language] != "" {
				extensions = append(extensions, extensionOf[language])
			}
		}
	}
	extensions = sortedUnique(extensions)
	if len(extensions) == 0 {
		return ""
	}
	pick, _ := strconv.ParseUint(digest(session + kind)[:8], 16, 64)
	return extensions[pick%uint64(len(extensions))]
}
