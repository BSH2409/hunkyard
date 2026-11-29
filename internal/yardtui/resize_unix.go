//go:build unix

package yardtui

import (
	"os"
	"os/signal"
	"syscall"
)

// watchResize reports SIGWINCH on resized; resizes that arrive before the
// loop takes the last one fold into it.
func watchResize() (resized <-chan struct{}, cancel func()) {
	signals := make(chan os.Signal, 1)
	signal.Notify(signals, syscall.SIGWINCH)
	notify := make(chan struct{}, 1)
	done := make(chan struct{})
	go func() {
		for {
			select {
			case <-signals:
				select {
				case notify <- struct{}{}:
				default:
				}
			case <-done:
				return
			}
		}
	}()
	return notify, func() {
		signal.Stop(signals)
		close(done)
	}
}
