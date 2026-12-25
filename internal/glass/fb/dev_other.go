//go:build !linux

package fb

import "errors"

// Open is Linux only: other systems have no fbdev.
func Open(n int) (*Framebuffer, error) {
	return nil, errors.New("fb: the framebuffer console is Linux only")
}
