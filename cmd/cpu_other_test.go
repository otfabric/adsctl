// SPDX-License-Identifier: MIT

//go:build !unix

package cmd

import "time"

// cpu returns the time that passed while f ran: package syscall has nothing better here.
func cpu(f func()) time.Duration {
	start := time.Now()
	f()
	return time.Since(start)
}
