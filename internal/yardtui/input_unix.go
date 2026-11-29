//go:build unix

package yardtui

import (
	"errors"
	"os"

	"golang.org/x/sys/unix"
)

// pollInterval is how often the reader looks up from waiting for a key to
// see whether the terminal is being handed over.
const pollInterval = 100

// ttyReader reads the terminal for the Yard and can hand it to another
// program: while it is handed over the reader reads nothing, so every key
// reaches that program.
type ttyReader struct {
	fd int
	// handoff carries a handover's request: the reader takes it when it is
	// not reading, then waits until the handover closes the channel.
	handoff chan chan struct{}
}

func newTTYReader(in *os.File) *ttyReader {
	return &ttyReader{fd: int(in.Fd()), handoff: make(chan chan struct{})}
}

// read sends every byte of the terminal on input and closes input when the
// terminal ends or fails.
func (t *ttyReader) read(input chan<- byte) {
	defer close(input)
	buffer := make([]byte, 256)
	fds := []unix.PollFd{{Fd: int32(t.fd), Events: unix.POLLIN}}
	for {
		select {
		case resumed := <-t.handoff:
			<-resumed
			continue
		default:
		}
		ready, err := unix.Poll(fds, pollInterval)
		switch {
		case errors.Is(err, unix.EINTR) || ready == 0:
			continue
		case err != nil:
			return
		}
		n, err := unix.Read(t.fd, buffer)
		switch {
		case errors.Is(err, unix.EINTR) || errors.Is(err, unix.EAGAIN):
			continue
		case err != nil || n <= 0:
			return
		}
		for _, b := range buffer[:n] {
			t.send(input, b)
		}
	}
}

// send delivers b, and lets a handover in meanwhile, so a handover never
// waits on a key the Yard is not taking.
func (t *ttyReader) send(input chan<- byte, b byte) {
	for {
		select {
		case input <- b:
			return
		case resumed := <-t.handoff:
			<-resumed
		}
	}
}

// handOver stops reading, runs run, which has the terminal to itself, and
// reads again once it returns.
func (t *ttyReader) handOver(run func() error) error {
	resumed := make(chan struct{})
	t.handoff <- resumed
	defer close(resumed)
	return run()
}
