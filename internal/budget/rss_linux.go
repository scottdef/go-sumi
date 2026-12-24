package budget

import (
	"bytes"
	"os"
	"strconv"
)

// PrivateKiB is the process's anonymous (private) resident memory.
func PrivateKiB() int64 { return status("RssAnon:") }

// PeakKiB is the high-water mark of total resident memory.
func PeakKiB() int64 { return status("VmHWM:") }

func status(key string) int64 {
	b, err := os.ReadFile("/proc/self/status")
	if err != nil {
		return -1
	}
	for _, ln := range bytes.Split(b, []byte("\n")) {
		if v, ok := bytes.CutPrefix(ln, []byte(key)); ok {
			n, _ := strconv.ParseInt(string(bytes.Fields(v)[0]), 10, 64)
			return n
		}
	}
	return -1
}
