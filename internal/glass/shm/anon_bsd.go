//go:build freebsd || openbsd || netbsd || dragonfly

package shm

import "os"

func anon() (*os.File, error) { return tempAnon() }
