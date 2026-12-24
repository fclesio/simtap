// SPDX-License-Identifier: Apache-2.0

//go:build !windows

package collect

import (
	"syscall"
	"time"
)

// cpuTime is the CPU time this process has used.
//
// It adds user and system time from getrusage, for the cpu_pct in STATS.
//
// Returns:
//   - time.Duration: user plus system time, or 0 on error.
func cpuTime() time.Duration {
	var ru syscall.Rusage
	if syscall.Getrusage(syscall.RUSAGE_SELF, &ru) != nil {
		return 0
	}
	return time.Duration(ru.Utime.Nano() + ru.Stime.Nano())
}
