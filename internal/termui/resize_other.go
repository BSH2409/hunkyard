//go:build !unix

package termui

func watchResize() (resized <-chan struct{}, cancel func()) {
	return nil, func() {}
}
