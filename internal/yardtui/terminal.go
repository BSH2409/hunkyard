package yardtui

import (
	"cmp"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"os/exec"
	"slices"
	"strings"
	"time"

	"golang.org/x/term"

	"github.com/BSH2409/hunkyard/internal/config"
	"github.com/BSH2409/hunkyard/internal/preferences"
	"github.com/BSH2409/hunkyard/internal/termui"
)

const (
	usageLine       = "Usage: hunkyard %s [--root PATH] [--no-mouse]\n"
	storeErrorLines = "%v\nRun hunkyard doctor to see what is wrong with the setup.\n"
	notTerminalLine = "hunkyard %s needs an interactive terminal; use: hunkyard %s\n"
)

// Command is the command that opened the Yard, as typed after hunkyard.
type Command string

const (
	HomeCommand        Command = "yard"             // opens on Today
	PreferencesCommand Command = "preferences yard" // opens on Suggestions
)

func (c Command) opensOn() tab {
	if c == HomeCommand {
		return tabToday
	}
	return tabSuggestions
}

// jsonCommand prints without a terminal what the command opens on.
func (c Command) jsonCommand() string {
	if c == HomeCommand {
		return "inbox --json"
	}
	return "preferences list --json"
}

// Run is `hunkyard COMMAND [--root PATH] [--no-mouse]`. Exit codes: 0 quit,
// 2 not a terminal or unsupported, 3 store error.
func Run(command Command, args []string, reviews Reviews, doctor Doctor, in, out *os.File, errOut io.Writer) int {
	parser := flag.NewFlagSet("yard", flag.ContinueOnError)
	parser.SetOutput(io.Discard)
	root := parser.String("root", "", "Canonical preference root")
	parser.Bool("json", false, "Ignored; the Yard has no JSON output")
	noMouse := parser.Bool("no-mouse", false, "Leave mouse reporting off, so the terminal selects text")
	if parser.Parse(args) != nil || parser.NArg() != 0 {
		fmt.Fprintf(errOut, usageLine, command)
		return 2
	}
	if !preferences.SupportedPlatform || !term.IsTerminal(int(in.Fd())) || !term.IsTerminal(int(out.Fd())) {
		fmt.Fprintf(errOut, notTerminalLine, command, command.jsonCommand())
		return 2
	}
	if err := preferences.UpgradeStoreWithNotice(*root, errOut); err != nil {
		fmt.Fprintf(errOut, storeErrorLines, err)
		return 3
	}
	store, err := preferences.Open(preferences.Config{Root: *root})
	if err != nil {
		fmt.Fprintf(errOut, storeErrorLines, err)
		return 3
	}
	curator := &advisingStore{Store: store, save: config.SavePreferencesAdviser, advise: store.Advise, polish: store.Polish}
	curator.readConfig()
	err = termui.RunScreen(in, out, !*noMouse, func(s *termui.Screen) error {
		return loop(curator, reviews, command.opensOn(), s, termui.ColorEnabled(os.LookupEnv), func() error { return logInWith(s, curator.loginCommand) }, func() (bool, error) {
			hasLeft, err := doctor(s)
			curator.readConfig()
			return hasLeft, err
		})
	})
	if err != nil {
		fmt.Fprintln(errOut, err)
		return 3
	}
	return 0
}

// Doctor shows hunkyard doctor on a screen the Yard holds, and reports whether
// the user left Hunkyard from it rather than coming back.
type Doctor func(*termui.Screen) (hasLeft bool, err error)

// logInWith runs the current adviser CLI's login on s; login gives its
// command, or nil without a CLI.
func logInWith(s *termui.Screen, login func() *exec.Cmd) error {
	command := login()
	if command == nil {
		return errors.New("there is no claude or codex CLI to log in")
	}
	err := s.Lend(fmt.Sprintf("Logging in with %s; the Yard comes back when it finishes.\n\n", strings.Join(command.Args, " ")), command)
	var exited *exec.ExitError
	if errors.As(err, &exited) {
		return errors.New("it was cancelled or failed")
	}
	return err
}

// loop draws the model, opened on start and in colour when color is on, and
// applies keys and mouse events until quit, a closed keys channel or stop.
// It also owns the auto-resolve call: its goroutine, its cancel func and its
// one-second ticker; leaving cancels a call still running. Between two
// items of a batch it takes a key already waiting (esc stops the batch) and
// otherwise runs the next item, drawing each frame in between.
func loop(c Curator, reviews Reviews, start tab, on *termui.Screen, color bool, logIn func() error, doctor func() (bool, error)) error {
	return on.Hold("the Yard", func() error { return browse(c, reviews, start, on, color, logIn, doctor) })
}

func browse(c Curator, reviews Reviews, start tab, on *termui.Screen, color bool, logIn func() error, doctor func() (bool, error)) (err error) {
	s := &session{c: c, logIn: logIn, doctor: doctor, reviews: newReviewCalls(reviews)}
	defer func() { s.call.abandon() }()
	defer s.reviews.close()

	if s.inventory, err = c.Inventory(""); err != nil {
		return err
	}
	s.model = NewModel(s.inventory)
	s.model.color, s.model.tab, s.model.now = color, start, time.Now()
	if color {
		s.model.tints = tintsFor(os.LookupEnv)
	}
	s.readAdvisers()
	s.readSchedule()
	s.listOnToday()
	keys := on.Keys
	var shown []string
	for {
		// A click hits the frame it was made on: the one drawn at this size.
		width, height := on.Size()
		lines := s.model.View(width, height)
		if !s.refreshed || !slices.Equal(lines, shown) {
			if err := termui.WriteFrame(on.Out, lines); err != nil {
				return err
			}
		}
		shown, s.refreshed = lines, false
		var effect *Effect
		var done bool
		if keys, effect, done = s.next(keys, on.Resized, on.Stop, width, height); done {
			return nil
		}
		draw := func() { _ = termui.WriteFrame(on.Out, s.model.View(width, height)) }
		if s.apply(effect, draw) {
			return nil
		}
	}
}

// next waits for what the loop does next: a key, a click or the wheel, a
// resize, the reviews, or the model call's progress or result; between two items of a
// batch it does not wait. done is true on stop and once the keys close.
func (s *session) next(keys <-chan termui.Key, resized, stop <-chan struct{}, width, height int) (_ <-chan termui.Key, effect *Effect, done bool) {
	switch {
	case s.model.batching():
		return s.betweenItems(keys, stop, width, height)
	case keys == nil:
		return nil, nil, true
	case s.held != nil:
		key := *s.held
		s.held = nil
		effect = s.pressed(key, width, height)
		return keys, effect, false
	}
	select {
	case <-stop:
		return keys, nil, true
	case <-resized:
	case <-s.call.notified():
		s.model, effect = s.model.AdviceProgress(s.call.drain()...)
	case <-s.call.ticks():
		s.model, effect = s.model.Elapsed(s.call.seconds())
	case result := <-s.call.done():
		effect = s.finished(result)
	case apply := <-s.reviews.finished:
		s.refreshed = true
		apply(s)
	case <-s.reviews.due.C:
		s.refreshed = true
		s.listOnToday()
	case key, ok := <-keys:
		if !ok {
			return keys, nil, true
		}
		effect = s.pressed(s.mergedWheel(key, keys), width, height)
	}
	return keys, effect, false
}

// mergedWheel adds the wheel notches already queued behind key that turn
// the same way into it, so a fast scroll costs one frame and a click after
// it waits for that frame only. The first other key it reads is held for
// the next turn.
func (s *session) mergedWheel(key termui.Key, keys <-chan termui.Key) termui.Key {
	if key.Mouse == nil || key.Mouse.Wheel == 0 {
		return key
	}
	merged := *key.Mouse
	for {
		select {
		case next, ok := <-keys:
			if !ok {
				return termui.Key{Mouse: &merged}
			}
			if next.Mouse == nil || next.Mouse.Wheel == 0 || next.Mouse.Wheel*merged.Wheel < 0 {
				s.held = &next
				return termui.Key{Mouse: &merged}
			}
			merged.Wheel += next.Mouse.Wheel
		default:
			return termui.Key{Mouse: &merged}
		}
	}
}

// betweenItems takes what comes between two items of a batch: stop, or a
// key already waiting (esc stops the batch), or else the next item. Closed
// keys come back nil, so the Yard ends once the batch is done.
func (s *session) betweenItems(keys <-chan termui.Key, stop <-chan struct{}, width, height int) (<-chan termui.Key, *Effect, bool) {
	var effect *Effect
	select {
	case <-stop:
		return keys, nil, true
	case key, ok := <-keys:
		if !ok {
			return nil, nil, false
		}
		s.model, effect = keyed(s.model, key, width, height)
	default:
		s.model, effect = s.model.batchStep()
	}
	return keys, effect, false
}

// pressed applies key and lists the reviews when it opens Today.
func (s *session) pressed(key termui.Key, width, height int) (effect *Effect) {
	before := s.model.tab
	s.model, effect = keyed(s.model, key, width, height)
	if before != tabToday {
		s.listOnToday()
	}
	return effect
}

// keyed applies a key, a click or the wheel, at the size of the frame it
// was made on.
func keyed(model Model, key termui.Key, width, height int) (Model, *Effect) {
	switch {
	case key.Mouse == nil:
		return model.Update(key)
	case key.Mouse.Wheel == 0:
		return model.Clicked(key.Mouse.X, key.Mouse.Y, width, height)
	}
	return model.Scrolled(key.Mouse.X, key.Mouse.Y, key.Mouse.Wheel, width, height)
}

// session is what the loop changes between frames: the model, the last
// inventory read and the auto-resolve call running, if any.
type session struct {
	c         Curator
	model     Model
	inventory preferences.Inventory
	call      *adviceCall
	reviews   *reviewCalls
	// refreshed is true when only the reviews woke the loop. A frame that
	// did not change is then not drawn, as drawing clears selected text.
	refreshed bool
	logIn     func() error                     // runs the adviser CLI's login in this terminal; nil when it cannot
	doctor    func() (hasLeft bool, err error) // shows hunkyard doctor on this screen
	held      *termui.Key                      // read while merging wheel notches; handled before the next read
}

// apply carries out effect and each effect the model asks for after it,
// and reports whether one of them was quit. A curation can take seconds,
// so while one settles an auto-resolve decision, draw shows the decision
// first, and before a batch item, the batch's progress. A batch item reads
// no inventory: the batch reads it once at its end.
func (s *session) apply(effect *Effect, draw func()) (quit bool) {
	for effect != nil {
		switch effect.Kind {
		case effectQuit:
			return true
		case effectAdvise:
			s.call.stop()
			s.call, effect = startAdviceCall(s.c, effect.SuggestionKey), nil
		case effectPolish:
			s.call.stop()
			s.call, effect = startPolishCall(s.c, preferences.PolishScope{ScopeKind: effect.ScopeKind, RepoKey: effect.RepoKey}), nil
		case effectStopAdvice:
			s.call.stop()
			s.call, effect = nil, nil
		case effectLogin:
			err := errors.New("logging in here is not available; log in from another terminal")
			if s.logIn != nil {
				err = s.logIn()
			}
			s.model, effect = s.model.LoggedIn(err)
		case effectOpenReview:
			s.reviews.open(effect.Review)
			effect = nil
		case effectDoctor:
			if effect, quit = s.openDoctor(); quit {
				return true
			}
		case effectChooseAdviser:
			err := s.c.SwitchAdviser(effect.AdviserFor, effect.Adviser)
			resolve, polish, _ := s.c.AdviserSetup()
			s.model, effect = s.model.AdviserChosen(effect.AdviserFor, resolve, polish, err)
		default:
			if s.model.batchRunning() {
				draw()
				_, err := Execute(s.c, *effect)
				s.model, effect = s.model.batchItemDone(err), nil
				continue
			}
			if s.model.resolve.phase == resolveSettling {
				draw()
			}
			if text, ok := workingTexts[effect.Kind]; ok {
				s.model.message = text
				draw()
			}
			effect = s.executed(*effect)
		}
	}
	return false
}

// openDoctor shows hunkyard doctor and, unless the user left Hunkyard from
// it, reads again what it may have changed: the settings and the store.
func (s *session) openDoctor() (next *Effect, hasLeft bool) {
	hasLeft, err := s.doctor()
	if hasLeft {
		return nil, true
	}
	s.readAdvisers()
	next = s.executed(Effect{Kind: effectReload})
	if err != nil {
		s.model.message = err.Error()
	}
	return next, false
}

// finished hands the model the call's last notes and its result.
func (s *session) finished(result adviceResult) *Effect {
	// Advise reports progress before it returns, so the queue holds its
	// last notes; progress never asks for an effect.
	s.model, _ = s.model.AdviceProgress(s.call.drain()...)
	s.call.stop()
	s.call = nil
	var effect *Effect
	s.model, effect = result.deliver(s.model)
	return effect
}

// executed applies effect through the curator, reads the inventory again
// and hands the model the outcome, which may ask for a next effect; a
// failed read keeps the inventory.
func (s *session) executed(effect Effect) *Effect {
	status, err := Execute(s.c, effect)
	if reloaded, readErr := s.c.Inventory(""); readErr != nil {
		err = cmp.Or(err, readErr)
	} else {
		s.inventory = reloaded
	}
	s.readSchedule()
	if effect.Kind == effectReload {
		s.reviews.list()
	}
	s.model.now = time.Now()
	var next *Effect
	s.model, next = s.model.Loaded(s.inventory, status, err)
	return next
}

// readAdvisers reads which AI and models the Yard runs.
func (s *session) readAdvisers() {
	s.model.adviserLabel, s.model.adviserProblem = "", ""
	if label, err := s.c.AdviserLabel(); err != nil {
		s.model.adviserProblem = err.Error()
	} else {
		s.model.adviserLabel = label
	}
	s.model.adviser, s.model.polishAdviser, s.model.installedHosts = s.c.AdviserSetup()
	s.model.polishAdviserLabel, _ = s.c.PolishAdviserLabel()
	s.model.autoPolishTip = s.c.AutoPolishTip(s.inventory.Rules)
}

// readSchedule reads when automatic maintenance and auto polish run next.
func (s *session) readSchedule() {
	s.model.maintenanceLabel, s.model.autoPolishLabel = s.c.MaintenanceLabel(len(s.inventory.Observations)), s.c.AutoPolishLabel()
}
