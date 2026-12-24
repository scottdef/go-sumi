//go:build !linux

package budget

func PrivateKiB() int64 { return -1 } // per-OS readers: task_info, GetProcessMemoryInfo, /proc/$pid/segment

func PeakKiB() int64 { return -1 } // per-OS: Getrusage Maxrss, PeakWorkingSetSize
