package yardtui

import (
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"syscall"

	"golang.org/x/term"

	"github.com/BSH2409/hunkyard/internal/preferences"
)

const (
	enterScreen = "\033[?1049h\033[?25l\033[?2004h"
	leaveScreen = "\033[?2004l\033[?25h\033[?1049l"

	usageLine       = "Usage: hunkyard preferences yard [--root PATH]"
	notTerminalLine = "hunkyard preferences yard needs an interactive terminal; use: hunkyard preferences list --json"
)

// fallbackWidth and fallbackHeight are used when the terminal size is unavailable.
const (
	fallbackWidth  = 80
	fallbackHeight = 24
)

// Run is `hunkyard preferences yard [--root PATH]`. Exit codes: 0 quit, 2 not
// a terminal or unsupported, 3 store error.
func Run(args []string, in, out *os.File, errOut io.Writer) int {
	parser := flag.NewFlagSet("yard", flag.ContinueOnError)
	parser.SetOutput(io.Discard)
	root := parser.String("root", "", "Canonical preference root")
	parser.Bool("json", false, "Ignored; the Yard has no JSON output")
	if parser.Parse(args) != nil || parser.NArg() != 0 {
		fmt.Fprintln(errOut, usageLine)
		return 2
	}
	if !preferences.SupportedPlatform || !term.IsTerminal(int(in.Fd())) || !term.IsTerminal(int(out.Fd())) {
		fmt.Fprintln(errOut, notTerminalLine)
		return 2
	}
	store, err := preferences.Open(preferences.Config{Root: *root})
	if err != nil {
		fmt.Fprintln(errOut, err)
		return 3
	}
	if err := runInTerminal(store, in, out, colorEnabled(os.LookupEnv)); err != nil {
		fmt.Fprintln(errOut, err)
		return 3
	}
	return 0
}

// colorEnabled is false when NO_COLOR is set to anything or TERM is dumb;
// bold, dim and reverse are drawn either way.
func colorEnabled(lookupEnv func(string) (string, bool)) bool {
	_, noColor := lookupEnv("NO_COLOR")
	termName, _ := lookupEnv("TERM")
	return !noColor && termName != "dumb"
}

// runInTerminal holds raw mode and the signal handlers for the life of loop.
func runInTerminal(c Curator, in, out *os.File, color bool) error {
	state, err := term.MakeRaw(int(in.Fd()))
	if err != nil {
		return fmt.Errorf("entering raw mode: %w", err)
	}
	defer func() { _ = term.Restore(int(in.Fd()), state) }()

	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGTERM, syscall.SIGHUP, os.Interrupt)
	defer signal.Stop(signals)
	stop := make(chan struct{})
	done := make(chan struct{})
	defer close(done)
	go func() {
		select {
		case <-signals:
			close(stop)
		case <-done:
		}
	}()

	resized, cancelResize := watchResize()
	defer cancelResize()

	input := make(chan byte)
	keys := make(chan Key)
	go readInput(in, input)
	go decodeKeys(input, keys)

	size := func() (int, int) {
		width, height, err := term.GetSize(int(out.Fd()))
		if err != nil || width <= 0 || height <= 0 {
			return fallbackWidth, fallbackHeight
		}
		return width, height
	}
	return loop(c, keys, resized, stop, size, out, color)
}

// loop draws the model, in colour when color is on, and applies keys until
// quit, a closed keys channel or stop. It owns the alternate screen: every
// return, a recovered panic included, leaves it.
func loop(c Curator, keys <-chan Key, resized <-chan struct{}, stop <-chan struct{}, size func() (width, height int), out io.Writer, color bool) (err error) {
	_, _ = io.WriteString(out, enterScreen)
	defer func() {
		if recovered := recover(); recovered != nil {
			err = fmt.Errorf("preference yard failed: %v", recovered)
		}
		_, _ = io.WriteString(out, leaveScreen)
	}()

	inventory, err := c.Inventory()
	if err != nil {
		return err
	}
	model := NewModel(inventory)
	model.color = color
	for {
		if err := writeFrame(out, model.View(size())); err != nil {
			return err
		}
		select {
		case <-stop:
			return nil
		case <-resized:
		case key, ok := <-keys:
			if !ok {
				return nil
			}
			var effect *Effect
			model, effect = model.Update(key)
			if effect == nil {
				continue
			}
			if effect.Kind == effectQuit {
				return nil
			}
			status, err := Execute(c, *effect)
			if err != nil {
				status = err.Error()
			}
			if reloaded, err := c.Inventory(); err != nil {
				status = err.Error()
			} else {
				inventory = reloaded
			}
			model = model.Loaded(inventory, status)
		}
	}
}

// writeFrame sends a whole frame in one write, so a slow terminal never shows
// half of one. Each row is erased before it is drawn, while the cursor is in
// the first column: erasing after a full-width line would take its last cell
// on xterm-like terminals. View fills every row, so nothing below needs
// clearing. The last line ends without a line break, which on the bottom row
// would scroll the header off the screen.
func writeFrame(out io.Writer, lines []string) error {
	var frame strings.Builder
	frame.WriteString("\033[H")
	for i, line := range lines {
		if i > 0 {
			frame.WriteString("\r\n")
		}
		frame.WriteString("\033[K")
		frame.WriteString(line)
	}
	_, err := io.WriteString(out, frame.String())
	return err
}
