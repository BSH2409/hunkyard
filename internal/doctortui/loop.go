package doctortui

import (
	"os"
	"slices"
	"time"

	"github.com/BSH2409/hunkyard/internal/config"
	"github.com/BSH2409/hunkyard/internal/termui"
)

// Run shows the doctor on a terminal until the user quits.
func Run(setup Setup, in, out *os.File, mouse, color bool) error {
	return termui.RunScreen(in, out, mouse, func(s *termui.Screen) error {
		return s.Hold("the doctor", func() error {
			_, err := Show(s, setup, color)
			return err
		})
	})
}

// session is what the loop keeps between frames: the model, and the one job
// that may run beside it.
type session struct {
	setup    Setup
	model    Model
	finished chan func() // applies a job's outcome to the model
	// isStale is set when something changed while the checks were running.
	isStale bool
}

// Show draws the doctor on a screen someone holds until the user quits.
// hasLeft reports that they left Hunkyard altogether, with ctrl+c or by
// ending the process.
func Show(on *termui.Screen, setup Setup, color bool) (hasLeft bool, err error) {
	config.SilenceWarnings()
	s := &session{setup: setup, model: Model{color: color}, finished: make(chan func(), 1)}
	s.model = s.model.SettingsRead(setup.Settings())
	s.check()
	second := time.NewTicker(time.Second)
	defer second.Stop()
	var shown []string
	for {
		width, height := on.Size()
		if lines := s.model.View(width, height); !slices.Equal(lines, shown) {
			if err := termui.WriteFrame(on.Out, lines); err != nil {
				return false, err
			}
			shown = lines
		}
		var effect *Effect
		select {
		case <-on.Stop:
			return true, nil
		case <-on.Resized:
			shown = nil
		case <-second.C:
			if s.model.busy != "" {
				s.model.seconds++
			}
		case apply := <-s.finished:
			apply()
		case key, ok := <-on.Keys:
			if !ok {
				return true, nil
			}
			s.model, effect = s.model.handled(key, width, height)
		}
		if effect == nil {
			continue
		}
		if effect.Kind == effectQuit || effect.Kind == effectLeave {
			return effect.Kind == effectLeave, nil
		}
		s.apply(*effect)
	}
}

func (s *session) apply(effect Effect) {
	switch effect.Kind {
	case effectCheck:
		s.readSettings()
		s.check()
	case effectFix:
		s.fix(effect.Fixes)
	case effectSave:
		offer, err := s.setup.Save(effect.Key, effect.Text)
		s.readSettings()
		s.model = s.model.Saved(effect.Key, offer, err)
		s.checkAgain(err)
	case effectReset:
		err := s.setup.Reset(effect.Key)
		s.readSettings()
		s.model = s.model.Saved(effect.Key, "", err)
		s.checkAgain(err)
	}
}

func (s *session) readSettings() { s.model = s.model.SettingsRead(s.setup.Settings()) }

// checkAgain checks after a setting was written: now, or once the running
// checks end. A running fix ends with a check of its own.
func (s *session) checkAgain(saveErr error) {
	switch {
	case saveErr != nil:
	case s.model.busy == "":
		s.check()
	case s.model.isChecking():
		s.isStale = true
	}
}

func (s *session) check() {
	s.model, s.isStale = s.model.started(checking), false
	go func() {
		report := s.setup.Checks()
		s.finished <- func() {
			if s.isStale {
				s.check()
				return
			}
			s.model = s.model.Checked(report)
		}
	}()
}

func (s *session) fix(checks []Check) {
	go func() {
		outcomes := map[string]string{}
		for _, check := range checks {
			outcomes[check.ID] = ""
			if err := s.setup.Fix(check.ID); err != nil {
				outcomes[check.ID] = err.Error()
			}
		}
		s.finished <- func() {
			s.model = s.model.Fixed(outcomes)
			s.readSettings()
			s.check()
		}
	}()
}
