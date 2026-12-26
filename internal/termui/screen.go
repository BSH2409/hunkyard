// Package termui is the terminal layer Hunkyard's full-screen menus share: raw
// mode, keys and the mouse, styled lines, and the layout of a list beside its
// detail.
package termui

import (
	"fmt"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"strings"
	"sync/atomic"
	"syscall"

	"golang.org/x/term"
)

const (
	enterScreen = "\033[?1049h\033[?25l\033[?2004h"
	leaveScreen = "\033[?2004l\033[?25h\033[?1049l"
	// Mouse reporting: presses and the wheel (1000), reported as SGR (1006).
	enableMouse  = "\033[?1000h\033[?1006h"
	disableMouse = "\033[?1006l\033[?1000l"
)

// fallbackWidth and fallbackHeight are used when the terminal size is unavailable.
const (
	fallbackWidth  = 80
	fallbackHeight = 24
)

// ColorEnabled is false when NO_COLOR is set to anything or TERM is dumb;
// bold, dim and reverse are drawn either way.
func ColorEnabled(lookupEnv func(string) (string, bool)) bool {
	_, noColor := lookupEnv("NO_COLOR")
	termName, _ := lookupEnv("TERM")
	return !noColor && termName != "dumb"
}

// screenModes is what turns the screen and input modes on and off.
func screenModes(mouse bool) (enter, leave string) {
	if mouse {
		return enterScreen + enableMouse, disableMouse + leaveScreen
	}
	return enterScreen, leaveScreen
}

// Screen is a terminal held in raw mode: what it types, its size and where
// it is drawn.
type Screen struct {
	Keys    <-chan Key
	Resized <-chan struct{}
	Stop    <-chan struct{} // closed when the process is asked to end
	Size    func() (width, height int)
	Out     io.Writer
	Mouse   bool
	// Lend runs command in this terminal after printing notice, and takes
	// the terminal back when it ends.
	Lend func(notice string, command *exec.Cmd) error
}

// RunScreen holds raw mode and the signal handlers for the life of show.
func RunScreen(in, out *os.File, mouse bool, show func(*Screen) error) error {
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
	// While another program has the terminal, ctrl+c is that program's.
	var lent atomic.Bool
	go func() {
		for {
			select {
			case received := <-signals:
				if received == os.Interrupt && lent.Load() {
					continue
				}
				close(stop)
				return
			case <-done:
				return
			}
		}
	}()

	resized, cancelResize := watchResize()
	defer cancelResize()

	input := make(chan byte)
	keys := make(chan Key)
	reader := newTTYReader(in)
	go reader.read(input)
	go decodeKeys(input, keys)

	enter, leave := screenModes(mouse)
	lend := func(notice string, command *exec.Cmd) error {
		return reader.handOver(func() error {
			lent.Store(true)
			defer lent.Store(false)
			_, _ = io.WriteString(out, leave)
			_ = term.Restore(int(in.Fd()), state)
			defer func() {
				_, _ = term.MakeRaw(int(in.Fd()))
				_, _ = io.WriteString(out, enter)
			}()
			fmt.Fprint(out, notice)
			command.Stdin, command.Stdout, command.Stderr = in, out, out
			return command.Run()
		})
	}
	size := func() (int, int) {
		width, height, err := term.GetSize(int(out.Fd()))
		if err != nil || width <= 0 || height <= 0 {
			return fallbackWidth, fallbackHeight
		}
		return width, height
	}
	return show(&Screen{Keys: keys, Resized: resized, Stop: stop, Size: size, Out: out, Mouse: mouse, Lend: lend})
}

// Hold owns the alternate screen and mouse reporting while show runs: every
// return, a recovered panic of name included, turns reporting off and
// leaves the screen.
func (s *Screen) Hold(name string, show func() error) (err error) {
	enter, leave := screenModes(s.Mouse)
	_, _ = io.WriteString(s.Out, enter)
	defer func() {
		if recovered := recover(); recovered != nil {
			err = fmt.Errorf("%s failed: %v", name, recovered)
		}
		_, _ = io.WriteString(s.Out, leave)
	}()
	return show()
}

// WriteFrame sends a whole frame in one write, so a slow terminal never shows
// half of one. Each row is erased before it is drawn, while the cursor is in
// the first column: erasing after a full-width line would take its last cell
// on xterm-like terminals. View fills every row, so nothing below needs
// clearing. The last line ends without a line break, which on the bottom row
// would scroll the header off the screen.
func WriteFrame(out io.Writer, lines []string) error {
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
