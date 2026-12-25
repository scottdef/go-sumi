//go:build unix

package term

import (
	"os"
	"os/signal"
	"syscall"
)

var stopSignals = []os.Signal{syscall.SIGTERM, syscall.SIGHUP}

func watchResize(t *Term) {
	sig := make(chan os.Signal, 1)
	signal.Notify(sig, syscall.SIGWINCH)
	go func() {
		defer signal.Stop(sig)
		for {
			select {
			case <-sig:
				if s, err := size(t); err == nil {
					t.sendSize(s)
				}
			case <-t.quit:
				return
			}
		}
	}()
}
