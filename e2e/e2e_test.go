// SPDX-License-Identifier: MIT

package e2e

import (
	"bufio"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func build(t *testing.T) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), "adsctl")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	if out, err := exec.Command("go", "build", "-o", bin, "..").CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	return bin
}

func TestBinary(t *testing.T) {
	bin := build(t)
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

// A pipe that nobody reads does not keep adsctl from ending, and a closed one
// does not hide what happened to the device.
func TestPipes(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no SIGINT for another process, and no SIGPIPE")
	}
	bin := build(t)
	conn := []string{"-H", "", "-t", "127.0.0.1.1.1"}
	start := func(args ...string) (*exec.Cmd, *os.File) {
		t.Helper()
		r, w, err := os.Pipe()
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = r.Close() })
		cmd := exec.Command(bin, args...)
		cmd.Stdout = w
		if err := cmd.Start(); err != nil {
			t.Fatal(err)
		}
		_ = w.Close()
		t.Cleanup(func() { _ = cmd.Process.Kill() })
		return cmd, r
	}
	server, events := start("serve", "--listen", "127.0.0.1:0", "--route", "127.0.0.1.1.1=127.0.0.1", "--symbol", "Main.x:INT:rw=1", "--symbol", "Main.long:STRING(9000)=x")
	first := bufio.NewReaderSize(events, 16)
	line, err := first.ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	conn[1] = strings.Fields(line)[2]
	watch, _ := start(append([]string{"watch", "Main.long", "--cyclic", "--cycle", "10ms", "--format", "json"}, conn...)...)
	for range 600 { // fills the pipe of the server, which nobody reads any more
		c, err := net.Dial("tcp", conn[1])
		if err != nil {
			t.Fatal(err)
		}
		_ = c.Close()
	}
	time.Sleep(time.Second) // the pipe of watch is full after a few samples
	for _, cmd := range []*exec.Cmd{watch, server} {
		if err := cmd.Process.Signal(os.Interrupt); err != nil {
			t.Fatal(err)
		}
		begin := time.Now()
		timer := time.AfterFunc(20*time.Second, func() { _ = cmd.Process.Kill() })
		_ = cmd.Wait()
		timer.Stop()
		if d, code := time.Since(begin), cmd.ProcessState.ExitCode(); d > 8*time.Second || code != 10 {
			t.Errorf("%s: exit %d after %v", cmd.Args[1], code, d)
		}
	}

	server, events = start("serve", "--listen", conn[1], "--route", "127.0.0.1.1.1=127.0.0.1", "--symbol", "Main.x:INT:rw=1")
	if _, err := bufio.NewReader(events).ReadString('\n'); err != nil {
		t.Fatal(err)
	}
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	_ = r.Close()
	var errOut strings.Builder
	write := exec.Command(bin, append([]string{"write", "Main.x", "5", "--yes"}, conn...)...)
	write.Stdout, write.Stderr = w, &errOut
	_ = write.Run()
	_ = w.Close()
	if code := write.ProcessState.ExitCode(); code != 10 || !strings.Contains(errOut.String(), "outcome: accepted") {
		t.Errorf("closed pipe: exit %d, %q", code, errOut.String())
	}
	if out, _ := exec.Command(bin, append([]string{"read", "Main.x"}, conn...)...).Output(); string(out) != "Main.x = 5 (INT)\n" {
		t.Errorf("%q", out)
	}
	_ = server.Process.Kill()
	_ = server.Wait()
}
