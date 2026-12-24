// SPDX-License-Identifier: MIT

package main

import (
	"os"
	"testing"
)

func TestMainExitCode(t *testing.T) {
	args := os.Args
	t.Cleanup(func() { os.Args, exit = args, os.Exit })
	code := -1
	exit = func(c int) { code = c }
	os.Args = []string{"adsctl", "nope"}
	main()
	if code != 2 {
		t.Fatalf("exit code %d, want 2", code)
	}
}
