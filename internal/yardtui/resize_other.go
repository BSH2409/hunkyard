//go:build !unix

package yardtui

// watchResize never fires: there is no SIGWINCH here.
func watchResize() (resized <-chan struct{}, cancel func()) {
	return nil, func() {}
}
