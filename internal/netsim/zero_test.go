//go:build !goexperiment.synctest

package netsim

type zero struct{}

func (zero) Read(p []byte) (int, error) { clear(p); return len(p), nil }
