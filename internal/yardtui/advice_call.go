package yardtui

import (
	"context"
	"errors"
	"os/exec"
	"slices"
	"sync"
	"time"

	"github.com/BSH2409/hunkyard/internal/config"
	"github.com/BSH2409/hunkyard/internal/preferences"
)

const (
	// progressCapacity is how many events wait for the loop before a new
	// note joins the last queued one.
	progressCapacity = 64
	// quitWait is how long quitting waits for a cancelled call to stop its
	// CLI process.
	quitWait = time.Second
)

// advisingStore is the store with the adviser auto resolve runs, as the
// Curator the loop takes. Run resolves the adviser from the global config
// and PATH; SwitchAdviser saves another and replaces it. Polish runs the
// same setting's adviser for its own job, resolved at each run. The lock is
// for Advise and Polish, which read on the call's goroutine.
type advisingStore struct {
	*preferences.Store
	installed []string                                                      // the adviser CLIs on PATH
	save      func(use config.AdviserUse, host, model, effort string) error // writes the setting
	// advise, proposeCheck and polish are the Store's methods, except in tests.
	advise       func(context.Context, preferences.Adviser, string, func(preferences.AdviceEvent)) (preferences.Advice, error)
	proposeCheck func(ctx context.Context, adviser preferences.Adviser, ruleID, dir string, progress func(preferences.AdviceEvent)) (preferences.Advice, error)
	polish       func(context.Context, preferences.Adviser, preferences.PolishScope, func(preferences.AdviceEvent)) (preferences.PolishResult, error)

	mu      sync.Mutex
	adviser preferences.Adviser
	problem error                     // why there is no adviser
	setting config.PreferencesAdviser // preferences_adviser as last read or saved
	// maintenance is preferences_maintenance as last read, which says
	// whether auto polish runs and how often.
	maintenance config.PreferencesMaintenance
}

// readConfig resolves the adviser from the global config: the CLI
// preferences_adviser names, or the first installed. Without one the Yard
// still works, and A says what to install.
func (s *advisingStore) readConfig() {
	global, _, _ := config.LoadConfigFile(config.GlobalConfigPath())
	adviser, problem := preferences.ResolveAdviser(global.PreferencesAdviser, config.AdviserResolve, exec.LookPath)
	installed := []string{}
	for _, host := range config.AdviserHosts {
		if _, err := exec.LookPath(host); err == nil {
			installed = append(installed, host)
		}
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.adviser, s.problem, s.installed = adviser, problem, installed
	s.setting, s.maintenance = global.PreferencesAdviser, global.PreferencesMaintenance
}

func (s *advisingStore) current() (preferences.Adviser, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.adviser, s.problem
}

func (s *advisingStore) Advise(ctx context.Context, suggestionKey string, progress func(preferences.AdviceEvent)) (preferences.Advice, error) {
	adviser, problem := s.current()
	if problem != nil {
		return preferences.Advice{}, problem
	}
	return s.advise(ctx, adviser, suggestionKey, progress)
}

// ProposeCheck runs the adviser auto resolve does: both weigh one item.
func (s *advisingStore) ProposeCheck(ctx context.Context, ruleID string, progress func(preferences.AdviceEvent)) (preferences.Advice, error) {
	adviser, problem := s.current()
	if problem != nil {
		return preferences.Advice{}, problem
	}
	return s.proposeCheck(ctx, adviser, ruleID, ".", progress)
}

func (s *advisingStore) AdviserLabel() (string, error) {
	adviser, problem := s.current()
	if problem != nil {
		return "", problem
	}
	return adviser.Label(), nil
}

func (s *advisingStore) AdviserSetup() (resolve, polish preferences.Adviser, installed []string) {
	resolve, _ = s.current()
	polish, _ = s.polishAdviser()
	return resolve, polish, slices.Clone(s.installed)
}

func (s *advisingStore) SwitchAdviser(use config.AdviserUse, adviser preferences.Adviser) error {
	if !slices.Contains(s.installed, adviser.Host) {
		return errors.New(adviser.Host + " is not installed")
	}
	if err := s.save(use, adviser.Host, adviser.Model, adviser.Effort); err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if use != config.AdviserForPolish {
		s.adviser, s.problem = adviser, nil
	}
	s.setting = s.setting.Switched(use, adviser.Host, adviser.Model, adviser.Effort)
	return nil
}

// polishAdviser is the adviser Polish runs: the setting's CLI, or the
// first installed, with the setting's polish model and effort or their
// defaults.
func (s *advisingStore) polishAdviser() (preferences.Adviser, error) {
	s.mu.Lock()
	setting := s.setting
	s.mu.Unlock()
	return preferences.ResolveAdviser(setting, config.AdviserPolish, func(host string) (string, error) {
		if !slices.Contains(s.installed, host) {
			return "", exec.ErrNotFound
		}
		return host, nil
	})
}

func (s *advisingStore) Polish(ctx context.Context, scope preferences.PolishScope, progress func(preferences.AdviceEvent)) (preferences.PolishResult, error) {
	adviser, problem := s.polishAdviser()
	if problem != nil {
		return preferences.PolishResult{}, problem
	}
	return s.polish(ctx, adviser, scope, progress)
}

func (s *advisingStore) PolishAdviserLabel() (string, error) {
	adviser, problem := s.polishAdviser()
	if problem != nil {
		return "", problem
	}
	return adviser.Label(), nil
}

func (s *advisingStore) AutoPolishLabel() string {
	return s.AutoPolishSummary(s.maintenance)
}

func (s *advisingStore) AutoPolishTip(rules []preferences.InventoryRule) string {
	return s.Store.AutoPolishTip(s.maintenance, rules)
}

func (s *advisingStore) MaintenanceLabel(pending int) string {
	return s.MaintenanceSummary(s.maintenance, pending)
}

func (s *advisingStore) RunNow(job string) error {
	switch s.StartAutoRun(s.maintenance, job)["status"] {
	case preferences.RunStarted:
		return nil
	case preferences.RunDisabled:
		return &preferences.CurationError{Code: preferences.RunDisabled, Message: "Running it needs preferences_maintenance.host in the global config."}
	case preferences.RunAlreadyRunning:
		return &preferences.CurationError{Code: preferences.RunAlreadyRunning, Message: "A maintenance or polish run is already going."}
	}
	return &preferences.CurationError{Code: "start_failed", Message: "The run could not start."}
}

// loginCommand is the login of the adviser's CLI, or nil without one.
func (s *advisingStore) loginCommand() *exec.Cmd {
	adviser, problem := s.current()
	if problem != nil {
		return nil
	}
	return adviser.LoginCommand()
}

// adviceResult is how a call ended: with the decision on a suggestion or,
// when polish is set, with a polish run's proposals.
type adviceResult struct {
	advice preferences.Advice
	polish *preferences.PolishResult
	err    error
}

// deliver hands the model the result of the call it asked for.
func (r adviceResult) deliver(m Model) (Model, *Effect) {
	if r.polish != nil {
		return m.PolishFinished(*r.polish, r.err)
	}
	return m.AdviceFinished(r.advice, r.err)
}

// adviceCall is one Advise, ProposeCheck or Polish running on its own goroutine. Its events wait
// in a queue the loop drains, so a slow terminal never stalls the CLI's
// stream. A nil call has no channels to wait on.
type adviceCall struct {
	cancel   context.CancelFunc
	started  time.Time
	ticker   *time.Ticker
	notify   chan struct{}
	finished chan adviceResult

	mu     sync.Mutex
	queued []preferences.AdviceEvent
}

func startAdviceCall(c Curator, suggestionKey string) *adviceCall {
	return startCall(func(ctx context.Context, progress func(preferences.AdviceEvent)) adviceResult {
		advice, err := c.Advise(ctx, suggestionKey, progress)
		return adviceResult{advice: advice, err: err}
	})
}

// startCallFor starts the model CLI on what effect asks for.
func startCallFor(c Curator, effect Effect) *adviceCall {
	switch effect.Kind {
	case effectProposeCheck:
		return startCheckCall(c, effect.RuleID)
	case effectPolish:
		return startPolishCall(c, preferences.PolishScope{ScopeKind: effect.ScopeKind, RepoKey: effect.RepoKey})
	}
	return startAdviceCall(c, effect.SuggestionKey)
}

func startCheckCall(c Curator, ruleID string) *adviceCall {
	return startCall(func(ctx context.Context, progress func(preferences.AdviceEvent)) adviceResult {
		advice, err := c.ProposeCheck(ctx, ruleID, progress)
		return adviceResult{advice: advice, err: err}
	})
}

func startPolishCall(c Curator, scope preferences.PolishScope) *adviceCall {
	return startCall(func(ctx context.Context, progress func(preferences.AdviceEvent)) adviceResult {
		result, err := c.Polish(ctx, scope, progress)
		return adviceResult{polish: &result, err: err}
	})
}

// startCall runs ask on a new goroutine, with the call's queue as its
// progress.
func startCall(ask func(ctx context.Context, progress func(preferences.AdviceEvent)) adviceResult) *adviceCall {
	ctx, cancel := context.WithCancel(context.Background())
	call := &adviceCall{
		cancel:   cancel,
		started:  time.Now(),
		ticker:   time.NewTicker(time.Second),
		notify:   make(chan struct{}, 1),
		finished: make(chan adviceResult, 1),
	}
	go func() { call.finished <- ask(ctx, call.push) }()
	return call
}

// push queues event and wakes the loop without waiting for it.
func (call *adviceCall) push(event preferences.AdviceEvent) {
	call.mu.Lock()
	call.queued = queuedEvent(call.queued, event, progressCapacity)
	call.mu.Unlock()
	select {
	case call.notify <- struct{}{}:
	default:
	}
}

// queuedEvent adds event to queue. A full queue loses no note text: a note
// joins the last queued note, and a thinking total replaces the last queued
// one. A note with no note queued takes the newest total's place, and a
// total with none queued is dropped, since the queued notes hide it.
func queuedEvent(queue []preferences.AdviceEvent, event preferences.AdviceEvent, capacity int) []preferences.AdviceEvent {
	if len(queue) < capacity {
		return append(queue, event)
	}
	for i := len(queue) - 1; i >= 0; i-- {
		if queue[i].Kind == event.Kind {
			queue[i].Text += event.Text
			queue[i].Tokens = event.Tokens
			return queue
		}
	}
	if event.Kind == "note" {
		queue[len(queue)-1] = event
	}
	return queue
}

// drain takes every queued event, oldest first.
func (call *adviceCall) drain() []preferences.AdviceEvent {
	call.mu.Lock()
	defer call.mu.Unlock()
	events := call.queued
	call.queued = nil
	return events
}

func (call *adviceCall) notified() <-chan struct{} {
	if call == nil {
		return nil
	}
	return call.notify
}

func (call *adviceCall) done() <-chan adviceResult {
	if call == nil {
		return nil
	}
	return call.finished
}

func (call *adviceCall) ticks() <-chan time.Time {
	if call == nil {
		return nil
	}
	return call.ticker.C
}

func (call *adviceCall) seconds() int {
	return int(time.Since(call.started) / time.Second)
}

// stop cancels the call, which kills its CLI process, and stops its ticker.
// Its goroutine ends on its own; nothing waits for what it sends.
func (call *adviceCall) stop() {
	if call == nil {
		return
	}
	call.cancel()
	call.ticker.Stop()
}

// abandon stops the call and gives it a moment to end its CLI process, so
// quitting the Yard does not leave the process running.
func (call *adviceCall) abandon() {
	if call == nil {
		return
	}
	call.stop()
	timer := time.NewTimer(quitWait)
	defer timer.Stop()
	select {
	case <-call.finished:
	case <-timer.C:
	}
}
