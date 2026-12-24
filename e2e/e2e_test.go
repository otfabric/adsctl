// SPDX-License-Identifier: MIT

package e2e

import (
	"bufio"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestBinary(t *testing.T) {
	bin := filepath.Join(t.TempDir(), "adsctl")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	if out, err := exec.Command("go", "build", "-o", bin, "..").CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	start := func(args ...string) (*exec.Cmd, *bufio.Scanner) {
		t.Helper()
		cmd := exec.Command(bin, args...)
		cmd.Stderr = os.Stderr
		out, err := cmd.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = cmd.Process.Kill() })
		return cmd, bufio.NewScanner(out)
	}
	server, lines := start("serve", "--listen", "127.0.0.1:0", "--route", "127.0.0.1.1.1=127.0.0.1", "--symbol", "Main.x:INT:rw=1")
	if !lines.Scan() {
		t.Fatal("serve printed nothing")
	}
	address := strings.Fields(lines.Text())[2]
	drained := make(chan int)
	go func() {
		n := 0
		for lines.Scan() {
			n++
		}
		drained <- n
	}()
	conn := []string{"-H", address, "-t", "127.0.0.1.1.1"}
	run := func(want int, args ...string) string {
		t.Helper()
		cmd := exec.Command(bin, append(args, conn...)...)
		out, _ := cmd.Output()
		if code := cmd.ProcessState.ExitCode(); code != want {
			t.Errorf("%v: exit %d, want %d", args, code, want)
		}
		return string(out)
	}
	watch, samples := start(append([]string{"watch", "Main.x", "--cycle", "10ms"}, conn...)...)
	if !samples.Scan() || !strings.Contains(samples.Text(), "Main.x = 1 (INT)") {
		t.Errorf("first sample %q", samples.Text())
	}
	if out := run(0, "write", "Main.x", "2", "--yes"); out != "wrote Main.x = 2 (INT)\n" {
		t.Errorf("%q", out)
	}
	if !samples.Scan() || !strings.Contains(samples.Text(), "Main.x = 2 (INT)") {
		t.Errorf("second sample %q", samples.Text())
	}
	run(2, "write", "Main.x", "3")
	run(6, "read", "Main.nope")
	if runtime.GOOS == "windows" {
		return // no SIGINT for another process
	}
	stop := func(cmd *exec.Cmd, last func()) {
		t.Helper()
		if err := cmd.Process.Signal(os.Interrupt); err != nil {
			t.Fatal(err)
		}
		timer := time.AfterFunc(10*time.Second, func() { _ = cmd.Process.Kill() })
		defer timer.Stop()
		last()
		if err := cmd.Wait(); err != nil {
			t.Errorf("%v: %v", cmd.Args[1], err)
		}
	}
	stop(watch, func() {
		for samples.Scan() {
		}
	})
	stop(server, func() {
		if n := <-drained; n < 6 {
			t.Errorf("%d events", n)
		}
	})
}
