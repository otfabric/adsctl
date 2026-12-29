// SPDX-License-Identifier: MIT

//go:build linux || darwin

package e2e

import (
	"bufio"
	"net"
	"os"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/unix"
)

// unread returns how many bytes wait in a pipe.
func unread(t *testing.T, r *os.File) int {
	t.Helper()
	conn, err := r.SyscallConn()
	if err != nil {
		t.Fatal(err)
	}
	n, failed := 0, error(nil)
	if err := conn.Control(func(fd uintptr) { n, failed = unix.IoctlGetInt(int(fd), inQueue) }); err != nil || failed != nil {
		t.Fatal(err, failed)
	}
	return n
}

// full waits until the process writes no more to a pipe that nobody reads:
// until some bytes wait in it, and their number stays the same for a while
// in which the process has many reasons to write.
func full(t *testing.T, r *os.File) {
	t.Helper()
	const polls, pause = 25, 20 * time.Millisecond
	last, same := -1, 0
	for begin := time.Now(); same < polls; time.Sleep(pause) {
		if time.Since(begin) > patience {
			t.Fatalf("the pipe still takes bytes after %v: %d wait in it", patience, last)
		}
		n := unread(t, r)
		if n > 0 && n == last {
			same++
		} else {
			last, same = n, 0
		}
	}
}

// A pipe that nobody reads does not keep adsctl from ending, and a closed one
// does not hide what happened to the device.
func TestPipes(t *testing.T) {
	symbols := []string{"--route", route, "--symbol", "Main.x:INT:rw=1"}
	server := startUnread(t, append([]string{"serve", "--listen", "127.0.0.1:0", "--symbol", "Main.long:STRING(9000)=x"}, symbols...)...)
	// A small buffer: what serve prints after its first line stays in the pipe.
	line, err := bufio.NewReaderSize(server.stdout, 16).ReadString('\n')
	if err != nil {
		t.Fatal(err)
	}
	address := strings.Fields(line)[2]
	conn := []string{"-H", address, "-t", "127.0.0.1.1.1"}
	// A sample of 9000 bytes each 10 ms, and nobody reads them.
	watch := startUnread(t, append([]string{"watch", "Main.long", "--cyclic", "--cycle", "10ms", "--format", "json"}, conn...)...)
	full(t, watch.stdout)
	// Two events for each connection, until serve cannot print any more.
	for begin, before := time.Now(), -1; ; {
		if time.Since(begin) > patience {
			t.Fatal("the pipe of serve does not fill")
		}
		for range 100 {
			c, err := net.Dial("tcp", address)
			if err != nil {
				t.Fatal(err)
			}
			_ = c.Close()
		}
		full(t, server.stdout)
		n := unread(t, server.stdout)
		if n == before {
			break // a hundred connections more, and not one byte more
		}
		before = n
	}
	for _, p := range []*process{watch, server} {
		begin := time.Now()
		p.interrupt()
		// The output is given up one second after the signal.
		if code, stderr := p.wait(); code != 10 || time.Since(begin) > 10*time.Second || !strings.Contains(stderr, "the reader of the output does not read") {
			t.Errorf("%s: exit %d after %v, stderr %q", p.cmd.Args[1], code, time.Since(begin), stderr)
		}
	}

	server = startUnread(t, append([]string{"serve", "--listen", "127.0.0.1:0"}, symbols...)...)
	if line, err = bufio.NewReader(server.stdout).ReadString('\n'); err != nil {
		t.Fatal(err)
	}
	conn[1] = strings.Fields(line)[2] // another port: the first one can belong to somebody else by now
	closed := startUnread(t, append([]string{"write", "Main.x", "5", "--yes"}, conn...)...)
	_ = closed.stdout.Close() // before the write is done: adsctl first has to connect
	if code, stderr := closed.wait(); code != 10 || !strings.Contains(stderr, "outcome: accepted: the device accepted the request, so do not repeat it\n") {
		t.Errorf("closed pipe: exit %d, %q", code, stderr)
	}
	if code, out, stderr := run(t, append([]string{"read", "Main.x"}, conn...)...); code != 0 || out != "Main.x = 5 (INT)\n" || stderr != "" {
		t.Errorf("read: exit %d, %q, stderr %q", code, out, stderr)
	}
}
