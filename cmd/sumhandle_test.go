// SPDX-License-Identifier: MIT

package cmd

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/server"

	"github.com/otfabric/adsctl/internal/errs"
)

func le(group uint32) []byte { return binary.LittleEndian.AppendUint32(nil, group) }

// Index groups of refusing: a request to 0x100 + n is answered with 0x700 + n.
const refuse = 0x100

const (
	r701, r702, r704, r711 = refuse + 1, refuse + 2, refuse + 4, refuse + 0x11
	otherVersion           = 0x200 // reads as a symbol version that is not the real one
	noVersion              = 0x201 // reads as no bytes
	zeroVersion            = 0x202 // reads as symbol version 0
	busyGroup              = 0x203 // is busy
)

func refusing(t *testing.T, opts ...server.Option) (*server.Server, string) {
	t.Helper()
	s, address := programWith(t, opts, 1)
	var err error
	for _, n := range []uint32{r701, r702, r704, r711} {
		code := adscodec.ReturnCode(0x700 + n - refuse)
		no := func(context.Context, server.Request) ([]byte, error) { return nil, code }
		err = errors.Join(err, s.HandleChange(n, no), s.HandleRead(n, no))
	}
	for group, b := range map[uint32][]byte{otherVersion: {200}, noVersion: {}, zeroVersion: {0}} {
		err = errors.Join(err, s.HandleRead(group, func(context.Context, server.Request) ([]byte, error) { return b, nil }))
	}
	if err != nil {
		t.Fatal(err)
	}
	return s, address
}

// tap passes requests on to a device. It keeps each one as adsctl sent it, and
// passes on what edit makes of it, or nothing.
type tap struct {
	address string
	mu      sync.Mutex
	sent    [][]byte
}

func newTap(t *testing.T, to string, edit func([]byte) []byte) *tap {
	t.Helper()
	return newProgramTap(t, to, edit, nil)
}

// newProgramTap has another edit for requests for the variables about the
// program: edit does not get those.
func newProgramTap(t *testing.T, to string, edit, program func([]byte) []byte) *tap {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	p := &tap{address: ln.Addr().String()}
	go func() {
		client, err := ln.Accept()
		if err != nil {
			return
		}
		defer func() { _ = client.Close() }()
		device, err := net.Dial("tcp", to)
		if err != nil {
			return
		}
		defer func() { _ = device.Close() }()
		go func() { _, _ = io.Copy(client, device) }()
		for {
			head := make([]byte, 6) // two reserved bytes and the length
			if _, err := io.ReadFull(client, head); err != nil {
				return
			}
			b := make([]byte, 6+binary.LittleEndian.Uint32(head[2:]))
			copy(b, head)
			if _, err := io.ReadFull(client, b[6:]); err != nil {
				return
			}
			p.mu.Lock()
			p.sent = append(p.sent, bytes.Clone(b))
			p.mu.Unlock()
			change := edit
			if bytes.Contains(b, []byte("TwinCAT_SystemInfoVarList")) {
				change = program
			}
			if change != nil {
				b = change(b)
			}
			if _, err := device.Write(b); err != nil {
				return
			}
		}
	}()
	return p
}

// count returns how often an index group is in the requests that have all of
// the others.
func (p *tap) count(group uint32, with ...uint32) (n int) {
	p.mu.Lock()
	defer p.mu.Unlock()
next:
	for _, b := range p.sent {
		for _, w := range with {
			if !bytes.Contains(b, le(w)) {
				continue next
			}
		}
		n += bytes.Count(b, le(group))
	}
	return n
}

const symbols = 0x4020 // the index group of the symbols of program

// swap replaces an index group. With only, it does so in requests that have
// that one too.
func swap(from, to uint32, only ...uint32) func([]byte) []byte {
	return func(b []byte) []byte {
		for _, o := range only {
			if !bytes.Contains(b, le(o)) {
				return b
			}
		}
		return bytes.ReplaceAll(b, le(from), le(to))
	}
}

func drop(groups ...uint32) func([]byte) []byte {
	return func(b []byte) []byte {
		for _, g := range groups {
			if !bytes.Contains(b, le(g)) {
				return b
			}
		}
		return nil
	}
}

func all(edits ...func([]byte) []byte) func([]byte) []byte {
	return func(b []byte) []byte {
		for _, e := range edits {
			b = e(b)
		}
		return b
	}
}

func TestSumWriteByHandle(t *testing.T) {
	t.Parallel()
	const (
		open, value, closing = adscodec.GroupHandleByName, adscodec.GroupValueByHandle, adscodec.GroupReleaseHandle
		sumWrite, sumOpen    = adscodec.GroupSumWrite, adscodec.GroupSumReadWrite
		version              = adscodec.GroupSymbolVersion
		entries              = adscodec.GroupInfoByNameEx
	)
	two := []string{"Main.x=5", "Main.state=0300", "--hex"} // no type table
	plain := []string{"Main.x=5", "Main.x=6"}
	flag := "--allow-unverified-addresses"
	with := func(args []string, more ...string) []string { return append(append([]string{}, args...), more...) }
	two[0] = "Main.x=0500"
	for _, c := range []struct {
		name    string
		args    []string
		edit    func([]byte) []byte
		code    int
		want    []string
		handles int  // handles that are opened, and closed again
		written int  // items sent by handle
		places  int  // items sent by address
		x       byte // Main.x afterwards
	}{
		{"elementary types", plain, nil, 0, []string{`"access": "handle"`, `"accepted": 2`}, 2, 2, 0, 6},
		{"hex", two, nil, 0, []string{`"access": "handle"`, `"accepted": 2`}, 2, 2, 0, 5},
		// The symbols are opened again after the type table.
		{"enumeration", []string{"Main.x=5", "Main.state=Set"}, nil, 0, []string{`"access": "handle"`, `"accepted": 2`}, 4, 2, 0, 5},
		{"the flag does not matter", with(plain, flag), nil, 0, []string{`"access": "handle"`}, 2, 2, 0, 6},

		{"a wrong value", []string{"Main.x=5", "Main.x=70000"}, nil, 3, []string{"not_sent", `"access": "handle"`}, 2, 0, 0, 1},
		{"a wrong size", []string{"Main.x=0500", "Main.x=05", "--hex"}, nil, 3, []string{"not_sent"}, 2, 0, 0, 1},
		{"an unknown symbol", []string{"Main.x=5", "Main.nope=5", flag}, nil, 6, []string{"not_sent", "symbol_not_found"}, 1, 0, 0, 1},
		{"no type table", []string{"Main.x=5", "Main.state=Set"}, swap(adscodec.GroupUploadInfo2, r701), 8, []string{"not_sent"}, 2, 0, 0, 1},

		{"no handles, 0x701", plain, swap(open, r701), 8, []string{"not_sent", "no_handles", `"adsError": 1793`, flag}, 0, 0, 0, 1},
		{"no handles, 0x702", plain, swap(open, r702), 8, []string{"not_sent", "no_handles", `"adsError": 1794`, flag}, 0, 0, 0, 1},
		{"no handles, no sum read-write", plain, all(swap(open, r701), swap(sumOpen, r702)), 8, []string{"not_sent", "no_handles"}, 0, 0, 0, 1},
		{"addresses, 0x701", with(plain, flag), swap(open, r701), 0, []string{`"access": "address"`, `"accepted": 2`, "warning: the device has no handles"}, 0, 0, 2, 6},
		{"addresses, 0x702", with(two, flag), swap(open, r702), 0, []string{`"access": "address"`, `"accepted": 2`, "warning: "}, 0, 0, 2, 5},
		{"addresses, enumeration", []string{"Main.x=5", "Main.state=Set", flag}, swap(open, r702), 0, []string{`"access": "address"`, `"accepted": 2`}, 0, 0, 2, 5},
		{"addresses, a wrong value", []string{"Main.x=5", "Main.x=70000", flag}, swap(open, r702), 3, []string{"not_sent"}, 0, 0, 0, 1},
		{"addresses, an unknown symbol", []string{"Main.x=5", "Main.nope=5", flag}, swap(open, r702), 6, []string{"not_sent", "symbol_not_found", "warning: "}, 0, 0, 0, 1},
		{"addresses, no symbol version", with(plain, flag), all(swap(open, r702), swap(version, r701)), 0, []string{`"access": "address"`}, 0, 0, 2, 6},
		{"addresses, the symbol version may not be read", with(plain, flag), all(swap(open, r702), swap(version, r704)), 6, []string{"not_sent", `"adsError": 1796`}, 0, 0, 0, 1},
		{"addresses, a wrong symbol version", with(plain, flag), all(swap(open, r702), swap(version, noVersion)), 6, []string{"not_sent", "invalid_answer"}, 0, 0, 0, 1},
		{"addresses, another program", with(plain, flag), all(swap(open, r702), from(4, swap(version, otherVersion), version)), 6, []string{"not_sent", "stale_types"}, 0, 0, 0, 1},
		{"addresses, another program meanwhile", with(plain, flag), all(swap(open, r702), from(4, once(swap(version, otherVersion), version), version)), 6, []string{"not_sent", "stale_types", `"access": "address"`}, 0, 0, 0, 1},
		{"addresses, no symbol version any more", with(plain, flag), all(swap(open, r702), from(4, swap(version, r701), version)), 8, []string{"not_sent", "cannot tell whether", `"access": "address"`}, 0, 0, 0, 1},
		{"addresses, a symbol version after all", with(plain, flag), all(swap(open, r702), once(swap(version, r701), version)), 6, []string{"not_sent", "stale_types"}, 0, 0, 0, 1},
		{"addresses, no answer", with(plain, flag), all(swap(open, r702), drop(sumWrite, symbols)), 5, []string{`"outcome": "unknown"`, `"access": "address"`}, 0, 0, 2, 1},

		{"not permitted", with(plain, flag), swap(open, r704), 6, []string{"not_sent", `"adsError": 1796`}, 0, 0, 0, 1},
		{"sum read-write not permitted", with(plain, flag), swap(sumOpen, r704), 6, []string{"not_sent", `"adsError": 1796`}, 0, 0, 0, 1},
		{"one not permitted, one unsupported", with(plain, flag), nth(open, r702, r704), 6, []string{"not_sent", `"adsError": 1796`}, 0, 0, 0, 1},
		{"the same, one at a time", with(plain, flag), all(swap(sumOpen, r701), once(swap(open, r702), open), swap(open, r704)), 6, []string{"not_sent", `"adsError": 1796`}, 0, 0, 0, 1},
		// A handle proves that the device has them.
		{"one handle, one unsupported", with(plain, flag), nth(open, open, r702), 6, []string{"not_sent", `"adsError": 1794`}, 1, 0, 0, 1},
		{"the same, the other way round", with(plain, flag), nth(open, r702, open), 6, []string{"not_sent", `"adsError": 1794`}, 1, 0, 0, 1},
		{"the same, one after the other", with(plain, flag), all(swap(sumOpen, r701), from(3, swap(open, r702), open)), 6, []string{"not_sent", `"adsError": 1794`}, 1, 0, 0, 1},
		{"handles, no entries", with(plain, flag), swap(entries, r702), 8, []string{"not_sent", "does not tell the type of Main.x"}, 2, 0, 0, 1},
		{"handles, no entries in a sum command", with(plain, flag), swap(entries, r702, sumOpen), 8, []string{"not_sent", "does not tell the type of Main.x"}, 2, 0, 0, 1},
		{"handles, no sum command for the entries", with(plain, flag), swap(sumOpen, r701, entries), 8, []string{"not_sent", `"adsError": 1793`}, 2, 0, 0, 1},
		{"handles, no entries, one after the other", with(plain, flag), all(swap(sumOpen, r701), swap(entries, r702)), 8, []string{"not_sent", "does not tell the type of Main.x"}, 2, 0, 0, 1},
		{"no handles any more after the type table", []string{"Main.x=5", "Main.state=Set", flag}, from(2, swap(open, r702), open), 6, []string{"not_sent", `"adsError": 1794`}, 2, 0, 0, 1},
		{"no answer to the open", with(plain, flag), drop(open), 5, []string{"not_sent"}, 0, 0, 0, 1},

		{"one at a time", plain, swap(sumOpen, r701), 0, []string{`"access": "handle"`, `"accepted": 2`}, 2, 2, 0, 6},
		{"one at a time, a wrong value", []string{"Main.x=5", "Main.x=y"}, swap(sumOpen, r701), 3, []string{"not_sent"}, 2, 0, 0, 1},

		{"one invalid handle", with(plain, flag), nth(value, value, r711), 7, []string{`"access": "handle"`, `"accepted": 1`, `"refused": 1`, `"adsError": 1809`}, 2, 2, 0, 5},
		{"all handles invalid", with(plain, flag), swap(value, r711), 7, []string{`"accepted": 0`, `"refused": 2`}, 2, 2, 0, 1},
		{"no write by handle", with(plain, flag), swap(value, r702), 7, []string{`"accepted": 0`, `"refused": 2`}, 2, 2, 0, 1},
		{"no sum write", with(plain, flag), swap(sumWrite, r701, value), 8, []string{`"outcome": "refused"`, "use adsctl write", `"access": "handle"`}, 2, 2, 0, 1},
		{"no answer to the write", with(plain, flag), drop(sumWrite, value), 5, []string{`"outcome": "unknown"`, `"access": "handle"`}, 2, 2, 0, 1},
	} {
		t.Run(c.name, func(t *testing.T) {
			s, address := refusing(t)
			p := newTap(t, address, c.edit)
			code, out, errOut := run(t, append(append([]string{"sum", "write"}, c.args...), "--yes", "--format=json", "--timeout", "1s", "-H", p.address, "-t", "127.0.0.1.1.1")...)
			for _, want := range c.want {
				if !strings.Contains(out+errOut, want) {
					t.Errorf("no %q", want)
				}
			}
			if code != c.code {
				t.Errorf("exit %d, want %d", code, c.code)
			}
			if got := [3]int{p.count(closing), p.count(value, sumWrite), p.count(symbols, sumWrite)}; got != [3]int{c.handles, c.written, c.places} {
				t.Errorf("%v handles closed, items by handle, items by address", got)
			}
			if b, err := s.Value("Main.x"); err != nil || b[0] != c.x {
				t.Errorf("Main.x holds %v, want %d: %v", b, c.x, err)
			}
			if strings.Contains(out, "no_handles") && strings.Contains(out, `"access"`) {
				t.Error("an access although none was chosen")
			}
			if t.Failed() {
				t.Logf("%s\n%s", out, errOut)
			}
		})
	}
}

// once applies edit to the first request with a group.
func once(edit func([]byte) []byte, group uint32) func([]byte) []byte {
	done := false
	return func(b []byte) []byte {
		if done || !bytes.Contains(b, le(group)) {
			return b
		}
		done = true
		return edit(b)
	}
}

// from applies edit to the nth request with a group and to those after it.
func from(n int, edit func([]byte) []byte, group uint32) func([]byte) []byte {
	return func(b []byte) []byte {
		if bytes.Contains(b, le(group)) {
			n--
		}
		if n > 0 {
			return b
		}
		return edit(b)
	}
}

// nth replaces the first index group from in a request, and the second one.
func nth(from, first, second uint32) func([]byte) []byte {
	return func(b []byte) []byte {
		parts := bytes.SplitN(b, le(from), 3)
		if len(parts) < 3 {
			return b
		}
		return bytes.Join([][]byte{parts[0], le(first), parts[1], le(second), parts[2]}, nil)
	}
}

// Ctrl-C at any point: nothing is sent after it but the release of the handles.
func TestSumWriteCancelled(t *testing.T) {
	const value, sumWrite, closing = adscodec.GroupValueByHandle, adscodec.GroupSumWrite, adscodec.GroupReleaseHandle
	for _, c := range []struct {
		name    string
		at      []uint32 // the request that is not answered
		edit    func([]byte) []byte
		outcome string
		handles int
	}{
		{"open", []uint32{adscodec.GroupHandleByName}, nil, errs.NotSent, 0},
		{"entries", []uint32{adscodec.GroupInfoByNameEx}, nil, errs.NotSent, 2},
		{"type table", []uint32{adscodec.GroupUploadInfo2}, nil, errs.NotSent, 2},
		{"type table, one at a time", []uint32{adscodec.GroupUploadInfo2}, swap(adscodec.GroupSumReadWrite, r701), errs.NotSent, 2},
		{"write", []uint32{value, sumWrite}, nil, errs.Unknown, 4},
		{"write by address", []uint32{symbols, sumWrite}, swap(adscodec.GroupHandleByName, r701), errs.Unknown, 0},
	} {
		t.Run(c.name, func(t *testing.T) {
			s, address := refusing(t)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			p := newTap(t, address, func(b []byte) []byte {
				if drop(c.at...)(b) == nil {
					cancel()
					return nil
				}
				if c.edit != nil {
					b = c.edit(b)
				}
				return b
			})
			var out, errOut bytes.Buffer
			start := time.Now()
			code := Run(ctx, []string{"sum", "write", "Main.x=5", "Main.state=Set", "--yes", "--allow-unverified-addresses", "--timeout", "2m", "-H", p.address, "-t", "127.0.0.1.1.1"}, &out, &errOut)
			if code != errs.ExitInterrupted || !strings.Contains(errOut.String(), "outcome: "+c.outcome) || time.Since(start) > time.Minute {
				t.Errorf("exit %d after %v: %s", code, time.Since(start), &errOut)
			}
			writes := p.count(value, sumWrite) + p.count(symbols, sumWrite)
			if n := p.count(closing); n != c.handles || c.outcome == errs.NotSent && writes != 0 || c.outcome == errs.Unknown && writes != 2 {
				t.Errorf("%d handles closed, %d items written", n, writes)
			}
			if b, err := s.Value("Main.x"); err != nil || b[0] != 1 {
				t.Errorf("Main.x holds %v, %v", b, err)
			}
		})
	}
}

// Explicit places are addresses, also when nothing comes back.
func TestSumWriteAccessOfPlaces(t *testing.T) {
	for _, args := range [][]string{{"-H", silent(t)}, {"-H", "127.0.0.1:1"}} {
		code, out, _ := run(t, append([]string{"sum", "write", "1:0:INT=1", "--yes", "-t", "127.0.0.1.1.1", "--timeout", "1s", "--format=json"}, args...)...)
		var f failure
		decode(t, out, &f)
		if code == 0 || f.Error.Access != accessAddress || f.Error.Outcome == "" {
			t.Errorf("exit %d, %s", code, out)
		}
	}
	// The output fails after the write.
	_, address := refusing(t)
	var errOut bytes.Buffer
	if code := Run(t.Context(), []string{"sum", "write", "Main.x=5", "--yes", "--format=json", "-H", address, "-t", "127.0.0.1.1.1"}, failingWriter{}, &errOut); code != errs.ExitInternal || !strings.Contains(errOut.String(), `"access":"handle"`) || !strings.Contains(errOut.String(), `"outcome":"accepted"`) {
		t.Errorf("exit %d, %s", code, &errOut)
	}
}

// The type of a symbol is read after its handle, so it is never older.
func TestHandleBeforeEntry(t *testing.T) {
	for _, args := range [][]string{{"sum", "write", "Main.x=5"}, {"write", "Main.x", "5"}} {
		_, address := refusing(t)
		p := newTap(t, address, swap(adscodec.GroupSumReadWrite, r701))
		if code, out, errOut := run(t, append(args, "--yes", "-H", p.address, "-t", "127.0.0.1.1.1")...); code != 0 {
			t.Errorf("%v: exit %d, %s%s", args, code, out, errOut)
		}
		handle, entry := -1, -1
		p.mu.Lock()
		for n, b := range p.sent {
			if bytes.Contains(b, le(adscodec.GroupSumReadWrite)) || bytes.Contains(b, []byte("TwinCAT_SystemInfoVarList")) {
				continue // refused, or not about Main.x
			}
			if bytes.Contains(b, le(adscodec.GroupHandleByName)) {
				handle = n
			}
			if bytes.Contains(b, le(adscodec.GroupInfoByNameEx)) {
				entry = n
			}
		}
		p.mu.Unlock()
		if handle < 0 || entry < handle {
			t.Errorf("%v: handle in request %d, entry in %d", args, handle, entry)
		}
	}
}

// The end does not wait for each handle of a device that no longer answers: after the first
// request without an answer it sends no other.
func TestSumWriteRelease(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		edit             func([]byte) []byte
		closes, requests int
	}{
		"no answer":              {drop(adscodec.GroupReleaseHandle), 5, 1},
		"one at a time":          {all(swap(adscodec.GroupSumReadWrite, r701), drop(adscodec.GroupReleaseHandle)), 1, 1},
		"one at a time, refused": {all(swap(adscodec.GroupSumReadWrite, r701), swap(adscodec.GroupReleaseHandle, r702)), 5, 5},
	} {
		_, address := refusing(t)
		p := newTap(t, address, c.edit)
		code, out, errOut := run(t, "sum", "write", "Main.x=1", "Main.x=2", "Main.x=3", "Main.x=4", "Main.x=5", "--yes", "-v", "--timeout", "3s", "-H", p.address, "-t", "127.0.0.1.1.1")
		requests := 0
		p.mu.Lock()
		for _, b := range p.sent {
			if bytes.Contains(b, le(adscodec.GroupReleaseHandle)) {
				requests++
			}
		}
		p.mu.Unlock()
		if n := p.count(adscodec.GroupReleaseHandle); code != 0 || !strings.Contains(out, "5 accepted") || !strings.Contains(errOut, "symbol handles not released") || n != c.closes || requests != c.requests {
			t.Errorf("%s: exit %d, %d closed with %d requests: %s%s", name, code, n, requests, out, errOut)
		}
	}
}

// An online change right before the write moves the variables. The version check
// does not see it, and the addresses belong to others now.
func TestSumWriteAfterOnlineChange(t *testing.T) {
	_, before := program(t, 1)
	s, after := program(t, 2, "Main.other1", "Main.other2")
	code, out, errOut := run(t, "sum", "write", "Main.x=5", "Main.x=6", "--yes", "-H", onlineChange(t, before, after, adscodec.GroupValueByHandle, 1), "-t", "127.0.0.1.1.1", "--timeout", "2s")
	if code != errs.ExitPartial || !strings.Contains(out, "0 accepted, 2 refused, 0 unknown") {
		t.Errorf("exit %d, %q, %q", code, out, errOut)
	}
	for name, want := range map[string]byte{"Main.other1": 0, "Main.other2": 0, "Main.state": 2, "Main.x": 2} {
		if b, err := s.Value(name); err != nil || b[0] != want {
			t.Errorf("%s holds %v, want %d: %v", name, b, want, err)
		}
	}
}
