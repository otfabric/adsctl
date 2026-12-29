// SPDX-License-Identifier: MIT

//go:build unix

package cmd

import (
	"syscall"
	"time"
)

// cpu returns the time that processors worked for the process while f ran, and not the time
// that passed, which has what else the machine did. A system can count it in steps of some
// milliseconds, so f runs again until there are many of them, and the time is that of one run.
func cpu(f func()) time.Duration {
	start := used()
	for n := time.Duration(1); ; n++ {
		f()
		if took := used() - start; took >= 100*time.Millisecond {
			return took / n
		}
	}
}

func used() time.Duration {
	var u syscall.Rusage
	if err := syscall.Getrusage(syscall.RUSAGE_SELF, &u); err != nil {
		panic(err) // the arguments are constant
	}
	return time.Duration(u.Utime.Nano() + u.Stime.Nano())
}
