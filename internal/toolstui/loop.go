package toolstui

import (
	"os"
	"slices"
	"time"

	"github.com/BSH2409/hunkyard/internal/statusline"
	"github.com/BSH2409/hunkyard/internal/termui"
	"github.com/BSH2409/hunkyard/internal/tools"
)

func Run(setup Setup, in, out *os.File, mouse, color bool) error {
	return termui.RunScreen(in, out, mouse, func(s *termui.Screen) error {
		return s.Hold("hunkyard tools", func() error { return show(s, setup, color) })
	})
}

// result brings what ran beside the loop back into the model.
type result func(Model) (Model, *effect)

func show(on *termui.Screen, setup Setup, color bool) error {
	model := Model{host: tools.Claude, terminal: statusline.Terminal{HasTrueColor: statusline.TerminalOf(os.LookupEnv).HasTrueColor}}.loaded(setup.Tools())
	finished := make(chan result, 1)
	beat := time.NewTicker(statusline.FrameTime)
	defer beat.Stop()
	var shown []string
	for {
		if command := model.commandToRun(); command != "" {
			model.preview.command, model.preview.commandText = command, "…"
			go func() { finished <- commandPrinted(command, setup.CommandText(command)) }()
		}
		width, height := on.Size()
		if lines := model.frame(width, height).Rendered(color); !slices.Equal(lines, shown) {
			if err := termui.WriteChanges(on.Out, shown, lines); err != nil {
				return err
			}
			shown = lines
		}
		var asked *effect
		var moves <-chan time.Time
		if len(model.motions()) > 0 {
			moves = beat.C
		}
		select {
		case <-moves:
			model.preview.frame++
		case <-on.Stop:
			return nil
		case <-on.Resized:
			shown = nil
		case apply := <-finished:
			model, asked = apply(model)
		case key, ok := <-on.Keys:
			if !ok {
				return nil
			}
			model, asked = model.handled(key, width, height)
		}
		if asked == nil {
			continue
		}
		if asked.quits {
			return nil
		}
		change := *asked
		go func() { finished <- change.carriedOut(setup) }()
	}
}

func commandPrinted(command, text string) result {
	return func(m Model) (Model, *effect) {
		if m.preview.command == command {
			m.preview.commandText = text
		}
		return m, nil
	}
}

func (e effect) carriedOut(setup Setup) result {
	if e.choicesFor != "" {
		choices, err := setup.Choices(e.choicesFor)
		return func(m Model) (Model, *effect) { return m.listed(choices, err), nil }
	}
	err := e.apply(setup)
	rows, readErr := setup.Tools()
	if err == nil {
		err = readErr
	}
	return func(m Model) (Model, *effect) { return m.loaded(rows, err).applied(e, err) }
}
