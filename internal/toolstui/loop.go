package toolstui

import (
	"os"
	"slices"

	"github.com/BSH2409/hunkyard/internal/statusline"
	"github.com/BSH2409/hunkyard/internal/termui"
	"github.com/BSH2409/hunkyard/internal/tools"
)

func Run(setup Setup, in, out *os.File, mouse, color bool) error {
	return termui.RunScreen(in, out, mouse, func(s *termui.Screen) error {
		return s.Hold("hunkyard tools", func() error { return show(s, setup, color) })
	})
}

func show(on *termui.Screen, setup Setup, color bool) error {
	model := Model{host: tools.Claude, terminal: statusline.Terminal{HasTrueColor: statusline.TerminalOf(os.LookupEnv).HasTrueColor}}.loaded(setup.Tools())
	finished := make(chan func() *effect, 1)
	var shown []string
	for {
		width, height := on.Size()
		if lines := model.frame(width, height).Rendered(color); !slices.Equal(lines, shown) {
			if err := termui.WriteFrame(on.Out, lines); err != nil {
				return err
			}
			shown = lines
		}
		var asked *effect
		select {
		case <-on.Stop:
			return nil
		case <-on.Resized:
			shown = nil
		case apply := <-finished:
			asked = apply()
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
		go func() {
			if change.choicesFor != "" {
				choices, err := setup.Choices(change.choicesFor)
				finished <- func() *effect {
					model = model.listed(choices, err)
					return nil
				}
				return
			}
			err := change.apply(setup)
			rows, readErr := setup.Tools()
			finished <- func() *effect {
				if err == nil {
					err = readErr
				}
				var next *effect
				model, next = model.loaded(rows, err).applied(change, err)
				return next
			}
		}()
	}
}
