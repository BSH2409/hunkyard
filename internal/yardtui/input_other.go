//go:build !unix

package yardtui

import (
	"errors"
	"os"
)

// ttyReader reads the terminal; it cannot stop a blocked read, so it cannot
// hand the terminal over.
type ttyReader struct{ in *os.File }

func newTTYReader(in *os.File) *ttyReader { return &ttyReader{in: in} }

func (t *ttyReader) read(input chan<- byte) { readInput(t.in, input) }

func (t *ttyReader) handOver(func() error) error {
	return errors.New("logging in here needs Linux or macOS")
}
