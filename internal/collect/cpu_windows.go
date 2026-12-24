// SPDX-License-Identifier: Apache-2.0

//go:build windows

package collect

import (
	"syscall"
	"time"
)

// cpuTime is the CPU time this process has used.
//
// It adds kernel and user time from GetProcessTimes, for the cpu_pct in STATS.
//
// Returns:
//   - time.Duration: user plus kernel time, or 0 when Windows does not answer.
func cpuTime() time.Duration {
	h, err := syscall.GetCurrentProcess()
	if err != nil {
		return 0
	}
	var c, e, k, u syscall.Filetime
	if syscall.GetProcessTimes(h, &c, &e, &k, &u) != nil {
		return 0
	}
	ft := func(f syscall.Filetime) time.Duration {
		return time.Duration((int64(f.HighDateTime)<<32 | int64(f.LowDateTime)) * 100)
	}
	return ft(k) + ft(u)
}
