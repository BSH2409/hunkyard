// Package yardtui is the full-screen terminal UI behind
// `hunkyard preferences yard`.
package yardtui

import (
	"fmt"

	"github.com/BSH2409/hunkyard/internal/preferences"
)

// Curator is the part of *preferences.Store the Yard changes rules through.
type Curator interface {
	Inventory() (preferences.Inventory, error)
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
}

// EffectKind names what the loop must do after a key.
type EffectKind string

const (
	effectQuit     EffectKind = "quit"
	effectReload   EffectKind = "reload"
	effectAccept   EffectKind = "accept"
	effectPin      EffectKind = "pin"
	effectUnpin    EffectKind = "unpin"
	effectRetire   EffectKind = "retire"
	effectRestore  EffectKind = "restore"
	effectEdit     EffectKind = "edit"
	effectRescope  EffectKind = "rescope"
	effectMerge    EffectKind = "merge"
	effectResolve  EffectKind = "resolve"
	effectSeparate EffectKind = "separate"
	effectIgnore   EffectKind = "ignore"
	effectCreate   EffectKind = "create"
)

// Effect is a decision the model made; the fields its Kind needs are set.
type Effect struct {
	Kind          EffectKind
	RuleID        string
	RuleIDs       []string
	ObservationID string
	Edit          preferences.RuleEdit
	ScopeKind     string
	RepoKey       string
	Merge         preferences.RuleMerge
	NewRule       preferences.ObservationRule
}

type curation struct {
	status string
	run    func(Curator, Effect) error
}

func ignoringResult(_ preferences.CurationResult, err error) error { return err }

var curations = map[EffectKind]curation{
	effectQuit:   {},
	effectReload: {},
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
		return ignoringResult(c.CreateRuleFromObservation(e.NewRule))
	}},
}

// Execute makes the one Curator call e stands for and returns the footer
// sentence. Quit and reload make no call. A refusal comes back unchanged.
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
