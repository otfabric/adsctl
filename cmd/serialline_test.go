// SPDX-License-Identifier: MIT

//go:build linux || darwin

package cmd

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"io"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/otfabric/go-ads/adsserial"
	"github.com/otfabric/go-ads/ams"
	"github.com/otfabric/go-ads/server"

	"github.com/otfabric/adsctl/internal/errs"
)

// lineEnd is the end of a line that stays open when a connection on it ends: a
// pseudo-terminal cannot be opened a second time from this end.
type lineEnd struct {
	*os.File
	done   chan struct{}
	closed sync.Once
}

func (k *lineEnd) Read(b []byte) (int, error) {
	n, err := k.File.Read(b)
	select {
	case <-k.done:
		return n, os.ErrClosed
	default:
		return n, err
	}
}

// Close ends a Read that waits.
func (k *lineEnd) Close() error {
	k.closed.Do(func() { close(k.done) })
	return k.SetReadDeadline(time.Now())
}

// serialDevice is a device of go-ads on one end of a pseudo-terminal, and
// returns the flags that reach it over the other end, which is a serial port
// of the system.
func serialDevice(t *testing.T) (*server.Server, []string) {
	t.Helper()
	master, path, err := openPTY()
	if err != nil {
		t.Fatal(err)
	}
	// The line stays up between two commands, as a cable does.
	cable, err := os.OpenFile(path, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	device, peer := ams.NetID{192, 0, 2, 10, 1, 1}, ams.NetID{192, 0, 2, 30, 1, 1}
	s, err := server.New(ams.Addr{NetID: device, Port: 851}, server.WithPeer(peer))
	if err != nil {
		t.Fatal(err)
	}
	for _, err := range []error{
		s.AddSymbol(server.Symbol{Name: "Main.x", Type: "INT", Writable: true}),
		s.AddSymbol(server.Symbol{Name: "Main.r", Type: "INT"}),
		s.SetValue("Main.x", []byte{5, 0}),
		s.SetValue("Main.r", []byte{4, 0}),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	ln, err := adsserial.Listen(t.Context(), func(context.Context) (io.ReadWriteCloser, error) {
		if err := master.SetReadDeadline(time.Time{}); err != nil {
			return nil, err
		}
		return &lineEnd{File: master, done: make(chan struct{})}, nil
	}, adsserial.Config{}, peer)
	if err != nil {
		t.Fatal(err)
	}
	served := make(chan error, 1)
	go func() { served <- s.Serve(ln) }()
	t.Cleanup(func() {
		_ = s.Close()
		<-served
		_ = cable.Close()
		_ = master.Close()
	})
	return s, []string{"--serial", path, "--serial-baud", "115200", "-t", device.String(), "--source", peer.String() + ":33000"}
}

// Whole commands over a serial port of the system: what they print, how they
// end, and what the device has afterwards.
func TestSerialLine(t *testing.T) {
	t.Parallel()
	s, conn := serialDevice(t)
	value := func(name string, want int16) {
		t.Helper()
		if b, err := s.Value(name); err != nil || len(b) != 2 || int16(binary.LittleEndian.Uint16(b)) != want {
			t.Errorf("the device has %s = %x (%v), want %d", name, b, err, want)
		}
	}
	on := func(args ...string) []string { return append(args, conn...) }
	if code, out, stderr := run(t, on("read", "Main.x", "Main.r")...); code != errs.ExitOK || out != "Main.x = 5 (INT)\nMain.r = 4 (INT)\n" || stderr != "" {
		t.Errorf("read: exit %d, %q, stderr %q", code, out, stderr)
	}
	if code, out, stderr := run(t, on("state")...); code != errs.ExitOK || out != "Run (device state 0)\n" || stderr != "" {
		t.Errorf("state: exit %d, %q, stderr %q", code, out, stderr)
	}
	if code, out, stderr := run(t, on("write", "Main.x", "7", "--yes")...); code != errs.ExitOK || out != "wrote Main.x = 7 (INT)\n" || strings.Contains(stderr, "error") {
		t.Errorf("write: exit %d, %q, stderr %q", code, out, stderr)
	}
	value("Main.x", 7)

	// What is refused changes nothing.
	if code, out, stderr := run(t, on("write", "Main.x", "8")...); code != errs.ExitUsage || out != "" || !strings.Contains(stderr, "outcome: not_sent") {
		t.Errorf("write without --yes: exit %d, %q, stderr %q", code, out, stderr)
	}
	if code, out, stderr := run(t, on("write", "Main.r", "8", "--yes")...); code != errs.ExitProtocol || out != "" || !strings.Contains(stderr, "(0x704)") || !strings.Contains(stderr, "outcome: refused") {
		t.Errorf("write to a read-only symbol: exit %d, %q, stderr %q", code, out, stderr)
	}
	if code, out, _ := run(t, on("read", "Main.nope", "--format", "json")...); code != errs.ExitProtocol || !strings.Contains(out, `"code": "symbol_not_found"`) {
		t.Errorf("read of an unknown symbol: exit %d, %q", code, out)
	}
	value("Main.x", 7)
	value("Main.r", 4)

	// The first sample is the value that is there, the second the one that the device gets then.
	for _, more := range [][]string{nil, {"--reconnect"}} {
		var next int16
		out := &script{steps: []step{{`"type":"sample"`, func() {
			b, _ := s.Value("Main.x")
			next = int16(binary.LittleEndian.Uint16(b)) + 1
			if err := s.SetValue("Main.x", binary.LittleEndian.AppendUint16(nil, uint16(next))); err != nil {
				t.Error(err)
			}
		}}}}
		var errOut bytes.Buffer
		code := Run(t.Context(), on(append([]string{"watch", "Main.x", "--count", "2", "--format", "json"}, more...)...), out, &errOut)
		types, end := out.lines(t)
		if code != errs.ExitOK || types != "sample summary" || end.Samples != 2 || end.Lost != 0 || end.Gaps != 0 {
			t.Fatalf("watch %v: exit %d, %s, %+v\n%s%s", more, code, types, end, out, &errOut)
		}
		for i, want := range []int16{next - 1, next} {
			if line := strings.Split(out.String(), "\n")[i]; !strings.Contains(line, fmt.Sprintf(`"name":"Main.x","type":"INT","value":%d,`, want)) {
				t.Errorf("watch %v: sample %d is %s, want the value %d", more, i, line, want)
			}
		}
		value("Main.x", next)
		// The subscription is gone with the command.
		for _, c := range s.Clients() {
			if c.Subscriptions != 0 || c.Handles != 0 {
				t.Errorf("watch %v left %+v", more, c)
			}
		}
	}
}

// A serial port that opens, with nobody at the other end of the line.
func TestSerialLineSilent(t *testing.T) {
	t.Parallel()
	master, path, err := openPTY()
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = master.Close() })
	conn := []string{"--serial", path, "-t", "192.0.2.10.1.1", "--source", "192.0.2.30.1.1", "--timeout", "300ms"} // less than the wait for an acknowledgement, 1 s
	code, out, stderr := run(t, append([]string{"state"}, conn...)...)
	if code != errs.ExitTimeout || out != "" || !strings.Contains(stderr, "hint: opened the serial port, and there was no answer at all: does the device speak ADS on this line") {
		t.Errorf("state: exit %d, %q, stderr %q", code, out, stderr)
	}
	code, out, _ = run(t, append([]string{"write", "Main.x", "1", "--yes", "--format", "json"}, conn...)...)
	if code != errs.ExitTimeout || !strings.Contains(out, `"kind": "timeout"`) || !strings.Contains(out, `"outcome": "not_sent"`) {
		t.Errorf("write: exit %d, %q", code, out)
	}
}
