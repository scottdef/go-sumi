//go:build !goexperiment.synctest

package bubble

import "errors"

const Available = false

var ErrUnavailable = errors.New("bubble: this binary was built without GOEXPERIMENT=synctest")

func Run(f func()) error { return ErrUnavailable }
func Wait()              { panic(ErrUnavailable) }
