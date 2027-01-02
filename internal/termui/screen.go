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
	enterScreen  = "\033[?1049h\033[?25l\033[?2004h"
	leaveScreen  = "\033[?2004l\033[?25h\033[?1049l"
	enableMouse  = "\033[?1000h\033[?1006h"
	disableMouse = "\033[?1006l\033[?1000l"
)

const (
	fallbackWidth  = 80
	fallbackHeight = 24
)

func ColorEnabled(lookupEnv func(string) (string, bool)) bool {
	_, noColor := lookupEnv("NO_COLOR")
	termName, _ := lookupEnv("TERM")
	return !noColor && termName != "dumb"
}

func screenModes(mouse bool) (enter, leave string) {
	if mouse {
		return enterScreen + enableMouse, disableMouse + leaveScreen
	}
	return enterScreen, leaveScreen
}

type Screen struct {
	Keys    <-chan Key
	Resized <-chan struct{}
	Stop    <-chan struct{}
	Size    func() (width, height int)
	Out     io.Writer
	Mouse   bool
	Lend    func(notice string, command *exec.Cmd) error
}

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

// The whole frame goes in one write, so a slow terminal never shows half of
// one. Each row is erased before it is drawn, while the cursor is in the first
// column: erasing after a full-width line would take its last cell on
// xterm-like terminals. The last line ends without a line break, which on the
// bottom row would scroll the header off the screen.
// WriteChanges writes only the lines that differ from before, so that the rest of
// the screen does not flicker while a part of it moves.
func WriteChanges(out io.Writer, before, lines []string) error {
	if len(before) != len(lines) {
		return WriteFrame(out, lines)
	}
	var changes strings.Builder
	for i, line := range lines {
		if line != before[i] {
			fmt.Fprintf(&changes, "\033[%d;1H\033[K%s", i+1, line)
		}
	}
	_, err := io.WriteString(out, changes.String())
	return err
}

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
