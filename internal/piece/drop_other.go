//go:build darwin || freebsd || openbsd || netbsd || dragonfly

package piece

// dropPages does nothing: syscall has no Madvise on these systems, and
// their RSS isn't gated. The kernel still reclaims clean file pages under
// pressure.
func dropPages(b []byte, off, n int64) {}
