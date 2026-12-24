// Package budget pins sumi to its resource envelope unless the user overrides.
package budget

import (
	"os"
	"runtime"
	"runtime/debug"
	"runtime/metrics"
)

// Apply: two Ps, a soft heap ceiling, an eager GC. Env vars always win.
func Apply(limitMiB int64) {
	if os.Getenv("GOMAXPROCS") == "" {
		runtime.GOMAXPROCS(2)
	}
	if os.Getenv("GOMEMLIMIT") == "" {
		debug.SetMemoryLimit(limitMiB << 20)
	}
	if os.Getenv("GOGC") == "" {
		debug.SetGCPercent(50)
	}
}

// Heap is live heap objects, for the "mem" ctl command. Resident memory
// comes from the OS (rss_linux.go reads RssAnon from /proc/self/status):
// the runtime's /memory/classes/total:bytes counts mapped, not resident.
func Heap() uint64 {
	s := []metrics.Sample{{Name: "/memory/classes/heap/objects:bytes"}}
	metrics.Read(s)
	return s[0].Value.Uint64()
}
