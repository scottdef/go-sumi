//go:build unix

package budget

import (
	"syscall"
	"time"
)

// CPU is this process's user+system CPU time on the host clock. Inside a
// synctest bubble time.Now is fake, so cost is measured here instead.
func CPU() time.Duration {
	var ru syscall.Rusage
	if syscall.Getrusage(syscall.RUSAGE_SELF, &ru) != nil {
		return -1
	}
	return time.Duration(ru.Utime.Nano() + ru.Stime.Nano())
}
