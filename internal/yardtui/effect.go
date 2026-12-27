package yardtui

import (
	"context"
	"fmt"
	"slices"

	"github.com/BSH2409/hunkyard/internal/config"
	"github.com/BSH2409/hunkyard/internal/preferences"
)

type Curator interface {
	Inventory(cwd string) (preferences.Inventory, error)
	Advise(ctx context.Context, suggestionKey string, progress func(preferences.AdviceEvent)) (preferences.Advice, error)
	Polish(ctx context.Context, scope preferences.PolishScope, progress func(preferences.AdviceEvent)) (preferences.PolishResult, error)
	ProposeCheck(ctx context.Context, ruleID string, progress func(preferences.AdviceEvent)) (preferences.Advice, error)
	AddCheck(ruleID string, check preferences.CheckProposal) (guardID string, err error)
	AdviserLabel() (string, error)
	PolishAdviserLabel() (string, error)
	AutoPolishLabel() string
	AutoPolishTip(rules []preferences.InventoryRule) string
	MaintenanceLabel(pending int) string
	RunNow(job string) error
	AdviserSetup() (resolve, polish preferences.Adviser, installed []string)
	SwitchAdviser(use config.AdviserUse, adviser preferences.Adviser) error
	AcceptRule(id string) (preferences.CurationResult, error)
	PinRule(id string) (preferences.CurationResult, error)
	UnpinRule(id string) (preferences.CurationResult, error)
	RestoreRule(id string) (preferences.CurationResult, error)
	YardRetire(id string) error
	EditRule(id string, edit preferences.RuleEdit) (preferences.CurationResult, error)
	RescopeRule(id, scopeKind, repoKey string) (preferences.CurationResult, error)
	MergeRules(merge preferences.RuleMerge) (preferences.CurationResult, error)
	ResolveConflict(keptID string) (preferences.CurationResult, error)
	SeparateRules(ids []string) (preferences.CurationResult, error)
	IgnoreObservation(id string) (preferences.CurationResult, error)
	CreateRuleFromObservation(input preferences.ObservationRule) (preferences.CurationResult, error)
	CreateRuleByHand(directive, scopeKind, repoKey string, surfaces []string) (preferences.CurationResult, error)
	MutePackRule(pack, key string, mute bool) (map[string]any, error)
	SetPackEnabled(name string, enabled bool) (map[string]any, error)
}

type EffectKind string

const (
	effectQuit          EffectKind = "quit"
	effectReload        EffectKind = "reload"
	effectAccept        EffectKind = "accept"
	effectPin           EffectKind = "pin"
	effectUnpin         EffectKind = "unpin"
	effectRetire        EffectKind = "retire"
	effectRestore       EffectKind = "restore"
	effectEdit          EffectKind = "edit"
	effectRescope       EffectKind = "rescope"
	effectMerge         EffectKind = "merge"
	effectResolve       EffectKind = "resolve"
	effectSeparate      EffectKind = "separate"
	effectIgnore        EffectKind = "ignore"
	effectCreate        EffectKind = "create"
	effectMute          EffectKind = "mute"
	effectUnmute        EffectKind = "unmute"
	effectEnablePack    EffectKind = "enable pack"
	effectDisablePack   EffectKind = "disable pack"
	effectPolish        EffectKind = "polish"
	effectAdvise        EffectKind = "advise"
	effectStopAdvice    EffectKind = "stop advice"
	effectProposeCheck  EffectKind = "propose check"
	effectAddCheck      EffectKind = "add check"
	effectLogin         EffectKind = "log in"
	effectChooseAdviser EffectKind = "choose adviser"
	effectMaintainNow   EffectKind = "maintain now"
	effectPolishNow     EffectKind = "polish now"
	effectOpenReview    EffectKind = "open review"
	effectDoctor        EffectKind = "doctor"
)

type Effect struct {
	Kind          EffectKind
	RuleID        string
	RuleIDs       []string
	Pack          string
	ObservationID string
	Edit          preferences.RuleEdit
	ScopeKind     string
	RepoKey       string
	Merge         preferences.RuleMerge
	NewRule       preferences.ObservationRule
	SuggestionKey string
	Check         *preferences.CheckProposal
	Adviser       preferences.Adviser
	AdviserFor    config.AdviserUse
	Review        Review
}

type curation struct {
	status string
	run    func(Curator, Effect) error
}

func ignoringResult(_ preferences.CurationResult, err error) error { return err }

func ignoringReport(_ map[string]any, err error) error { return err }

var curations = map[EffectKind]curation{
	effectQuit:         {},
	effectReload:       {},
	effectPolish:       {},
	effectAdvise:       {},
	effectStopAdvice:   {},
	effectLogin:        {},
	effectProposeCheck: {},
	effectAddCheck: {"Check added. To see or remove it: hunkyard preferences guard list, guard remove ID.", func(c Curator, e Effect) error {
		_, err := c.AddCheck(e.RuleID, *e.Check)
		return err
	}},
	effectAccept: {"Rule accepted.", func(c Curator, e Effect) error { return ignoringResult(c.AcceptRule(e.RuleID)) }},
	effectPin:    {"Rule pinned.", func(c Curator, e Effect) error { return ignoringResult(c.PinRule(e.RuleID)) }},
	effectUnpin:  {"Rule unpinned.", func(c Curator, e Effect) error { return ignoringResult(c.UnpinRule(e.RuleID)) }},
	effectRetire: {"Rule retired.", func(c Curator, e Effect) error { return c.YardRetire(e.RuleID) }},
	effectRestore: {"Rule restored.", func(c Curator, e Effect) error {
		return ignoringResult(c.RestoreRule(e.RuleID))
	}},
	effectEdit: {"Rule edited.", func(c Curator, e Effect) error {
		return ignoringResult(c.EditRule(e.RuleID, e.Edit))
	}},
	effectRescope: {"Rule rescoped.", func(c Curator, e Effect) error {
		return ignoringResult(c.RescopeRule(e.RuleID, e.ScopeKind, e.RepoKey))
	}},
	effectMerge: {"Rules merged.", func(c Curator, e Effect) error { return ignoringResult(c.MergeRules(e.Merge)) }},
	effectResolve: {"Conflict resolved.", func(c Curator, e Effect) error {
		return ignoringResult(c.ResolveConflict(e.RuleID))
	}},
	effectSeparate: {"Rules kept separate.", func(c Curator, e Effect) error {
		return ignoringResult(c.SeparateRules(e.RuleIDs))
	}},
	effectIgnore: {"Observation ignored.", func(c Curator, e Effect) error {
		return ignoringResult(c.IgnoreObservation(e.ObservationID))
	}},
	effectCreate: {"Rule created.", func(c Curator, e Effect) error {
		if e.NewRule.ObservationID == "" {
			return ignoringResult(c.CreateRuleByHand(e.NewRule.Directive, e.NewRule.ScopeKind, e.NewRule.RepoKey, e.NewRule.Surfaces))
		}
		return ignoringResult(c.CreateRuleFromObservation(e.NewRule))
	}},
	effectMute: {"Pack rule muted.", func(c Curator, e Effect) error {
		return ignoringReport(c.MutePackRule(e.Pack, e.RuleID, true))
	}},
	effectUnmute: {"Pack rule unmuted.", func(c Curator, e Effect) error {
		return ignoringReport(c.MutePackRule(e.Pack, e.RuleID, false))
	}},
	effectEnablePack: {"Pack enabled.", func(c Curator, e Effect) error {
		return ignoringReport(c.SetPackEnabled(e.Pack, true))
	}},
	effectDisablePack: {"Pack disabled.", func(c Curator, e Effect) error {
		return ignoringReport(c.SetPackEnabled(e.Pack, false))
	}},
	effectChooseAdviser: {},
	effectOpenReview:    {},
	effectDoctor:        {},
	effectMaintainNow: {"Maintenance started in the background.", func(c Curator, _ Effect) error {
		return c.RunNow(preferences.JobMaintenance)
	}},
	effectPolishNow: {"Auto polish started in the background.", func(c Curator, _ Effect) error {
		return c.RunNow(preferences.JobPolish)
	}},
}

// workingTexts is what the footer says while an effect runs, drawn before
// it starts so a slow store write or inventory read never looks like a
// stall.
var workingTexts = map[EffectKind]string{
	effectReload:      "Reloading…",
	effectAccept:      "Accepting the rule…",
	effectPin:         "Pinning the rule…",
	effectUnpin:       "Unpinning the rule…",
	effectRetire:      "Retiring the rule…",
	effectRestore:     "Restoring the rule…",
	effectEdit:        "Saving the rule…",
	effectRescope:     "Rescoping the rule…",
	effectMerge:       "Merging the rules…",
	effectResolve:     "Resolving the conflict…",
	effectSeparate:    "Keeping the rules separate…",
	effectIgnore:      "Ignoring the observation…",
	effectCreate:      "Creating the rule…",
	effectMute:        "Muting the pack rule…",
	effectUnmute:      "Unmuting the pack rule…",
	effectEnablePack:  "Enabling the pack…",
	effectDisablePack: "Disabling the pack…",
	effectMaintainNow: "Starting maintenance…",
	effectPolishNow:   "Starting auto polish…",
}

func Execute(c Curator, e Effect) (status string, err error) {
	curation, ok := curations[e.Kind]
	if !ok {
		return "", fmt.Errorf("unknown effect %q", e.Kind)
	}
	if curation.run == nil {
		return "", nil
	}
	if err := curation.run(c, e); err != nil {
		return "", err
	}
	return curation.status, nil
}

func adviceEffect(advice preferences.Advice, inventory preferences.Inventory) *Effect {
	if advice.Check != nil {
		return &Effect{Kind: effectAddCheck, RuleID: advice.RuleID, Check: advice.Check}
	}
	if advice.SuggestionKey == "" {
		return polishEffect(advice, inventory.Rules)
	}
	index := slices.IndexFunc(inventory.Suggestions, func(s preferences.Suggestion) bool { return s.Key == advice.SuggestionKey })
	if index < 0 {
		return nil
	}
	suggestion := inventory.Suggestions[index]
	switch advice.Action {
	case "merge":
		return mergeEffect(advice, suggestion.RuleIDs, inventory.Rules)
	case "separate":
		return &Effect{Kind: effectSeparate, RuleIDs: slices.Clone(suggestion.RuleIDs)}
	case "resolve":
		return &Effect{Kind: effectResolve, RuleID: advice.RuleID}
	case "accept":
		return &Effect{Kind: effectAccept, RuleID: advice.RuleID}
	case "retire":
		return &Effect{Kind: effectRetire, RuleID: advice.RuleID}
	case "ignore":
		return &Effect{Kind: effectIgnore, ObservationID: suggestion.ObservationID}
	case "create":
		return &Effect{Kind: effectCreate, ObservationID: suggestion.ObservationID, NewRule: preferences.ObservationRule{
			ObservationID: suggestion.ObservationID,
			Directive:     advice.Directive,
			ScopeKind:     advice.ScopeKind,
			RepoKey:       advice.RepoKey,
			Surfaces:      slices.Clone(advice.Surfaces),
			Example:       advice.Example,
		}}
	}
	return nil
}

func mergeEffect(advice preferences.Advice, members []string, rules []preferences.InventoryRule) *Effect {
	kept := slices.IndexFunc(rules, func(r preferences.InventoryRule) bool { return r.ID == advice.RuleID })
	if kept < 0 {
		return nil
	}
	retained := rules[kept]
	merge := preferences.RuleMerge{RetainedID: retained.ID, Example: advice.Example}
	for _, id := range members {
		if id != retained.ID {
			merge.MergedIDs = append(merge.MergedIDs, id)
		}
	}
	if advice.Directive != "" && advice.Directive != retained.Directive {
		merge.Directive = advice.Directive
	}
	if advice.ScopeKind != "" && (scope{advice.ScopeKind, advice.RepoKey}) != scopeOf(retained) {
		merge.ScopeKind, merge.RepoKey = advice.ScopeKind, advice.RepoKey
	}
	return &Effect{Kind: effectMerge, Merge: merge}
}
