// SPDX-License-Identifier: MIT

package cmd

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/netip"
	"os"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/ams"
	"github.com/otfabric/go-ads/client"
	"github.com/otfabric/go-ads/discovery"
	"github.com/otfabric/go-ads/server"

	"github.com/otfabric/adsctl/internal/errs"
)

const secret = "s3cret-pw"

// box is a TwinCAT device as far as its system service goes: a route table that
// both UDP and ADS change.
type box struct {
	tcp, udp string
	requests atomic.Int32 // route requests on UDP
	mu       sync.Mutex
	table    []adscodec.RouteEntry
}

func newBox(t *testing.T) *box {
	t.Helper()
	b := &box{}
	addr := ams.Addr{NetID: ams.NetID{127, 0, 0, 1, 1, 1}, Port: adscodec.PortSystemService}
	r, err := discovery.NewResponder(discovery.Info{NetID: addr.NetID, Name: "BOX", Version: discovery.Version{Major: 3, Minor: 1, Build: 4026}}, func(_ context.Context, r discovery.RouteRequest) error {
		b.requests.Add(1)
		if r.UserName != "admin" || r.Password != secret {
			return adscodec.CodeInvalidAccess
		}
		b.add(adscodec.RouteEntry{Name: r.Name, NetID: r.NetID, Address: r.Address, Transport: adscodec.RouteTransportTCP})
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	conn, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = r.Serve(conn) }()
	t.Cleanup(func() { _ = r.Close() })
	s, err := server.New(addr, server.WithRoute(addr.NetID, netip.MustParseAddr("127.0.0.1")))
	if err != nil {
		t.Fatal(err)
	}
	for _, err := range []error{
		s.HandleRead(adscodec.GroupListRoutes, func(_ context.Context, r server.Request) ([]byte, error) {
			b.mu.Lock()
			defer b.mu.Unlock()
			if int(r.Offset) >= len(b.table) {
				return nil, adscodec.CodeNoMoreHandles
			}
			return b.table[r.Offset].Append(nil)
		}),
		s.HandleChange(adscodec.GroupAddRoute, func(_ context.Context, r server.Request) ([]byte, error) {
			e, err := adscodec.ParseRouteEntry(r.Data)
			if err != nil {
				return nil, adscodec.CodeInvalidData
			}
			if e.Name == "denied" {
				return nil, adscodec.CodeInvalidAccess
			}
			b.add(e)
			return nil, nil
		}),
		s.HandleChange(adscodec.GroupRemoveRoute, func(_ context.Context, r server.Request) ([]byte, error) {
			b.mu.Lock()
			defer b.mu.Unlock()
			n := len(b.table)
			b.table = slices.DeleteFunc(b.table, func(e adscodec.RouteEntry) bool { return e.Name+"\x00" == string(r.Data) })
			if len(b.table) == n {
				return nil, adscodec.CodeNotFound
			}
			return nil, nil
		}),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = s.Serve(ln) }()
	t.Cleanup(func() { _ = s.Close(); <-s.Done() })
	b.tcp, b.udp = ln.Addr().String(), conn.LocalAddr().String()
	return b
}

func (b *box) add(e adscodec.RouteEntry) {
	b.mu.Lock()
	defer b.mu.Unlock()
	b.table = append(b.table, e)
}

type failure struct {
	Error struct {
		Kind, Code, Message, Outcome, Access, Hint string
		ADSError                                   uint32
	}
}

func decode(t *testing.T, text string, v any) {
	t.Helper()
	if err := json.Unmarshal([]byte(text), v); err != nil {
		t.Fatalf("%v: %q", err, text)
	}
}

func TestDiscover(t *testing.T) {
	t.Parallel()
	b := newBox(t)
	want := "ADDRESS          NETID          VERSION   OS  NAME\n" + b.udp + "  127.0.0.1.1.1  3.1.4026  -   BOX\n"
	same := func(code int, out, _ string) bool {
		return code == 0 && strings.Join(strings.Fields(out), " ") == strings.Join(strings.Fields(want), " ")
	}
	if code, out, errOut := run(t, "discover", b.udp); !same(code, out, errOut) {
		t.Errorf("exit %d, %q, %q", code, out, errOut)
	}
	// A search by broadcast listens for as long as --timeout says.
	eventually(t, "--timeout", growing, same, "discover", "--broadcast", b.udp)
	_, out, _ := run(t, "discover", b.udp, "--format=json")
	var doc struct {
		Command string
		Result  struct{ Devices []found }
	}
	decode(t, out, &doc)
	if doc.Command != "discover" || len(doc.Result.Devices) != 1 || doc.Result.Devices[0] != (found{Address: b.udp, NetID: "127.0.0.1.1.1", Name: "BOX", Version: "3.1.4026"}) {
		t.Error(out)
	}
	silent, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = silent.Close() }()
	quiet := silent.LocalAddr().String()
	if code, out, errOut := run(t, "discover", "--broadcast", quiet, "--timeout", "50ms", "--format=json"); code != 0 || !strings.Contains(out, `"devices": []`) || !strings.Contains(errOut, "no device answered") {
		t.Errorf("nobody: exit %d, %q, %q", code, out, errOut)
	}
	if code, _, errOut := run(t, "discover", quiet, "--timeout", "50ms"); code != errs.ExitTimeout || !strings.Contains(errOut, "firewall on UDP port 48899") {
		t.Errorf("no answer: exit %d, %q", code, errOut)
	}
	ctx, cancel := context.WithCancel(t.Context())
	time.AfterFunc(50*time.Millisecond, cancel)
	var o, e bytes.Buffer
	if code := Run(ctx, []string{"discover", "--broadcast", quiet}, &o, &e); code != errs.ExitInterrupted {
		t.Errorf("interrupted: exit %d, %q", code, &e)
	}
	for code, args := range map[int][]string{2: {b.udp, "--broadcast", b.udp}, 3: {"127.0.0.1:x"}} {
		if got, _, errOut := run(t, append([]string{"discover"}, args...)...); got != code {
			t.Errorf("%v: exit %d, %q", args, got, errOut)
		}
	}
}

// What a search found is printed when a part of it failed, and the exit code
// says so.
func TestDiscoverPartial(t *testing.T) {
	var out, errOut bytes.Buffer
	a := &app{out: &out, errOut: &errOut, json: true}
	d := discovery.Device{Name: "a\x1b[2J", OS: adscodec.OSVersion{Major: 10, Build: 19045}}
	if err := a.devices([]discovery.Device{d}, discovery.ErrLimit); !errors.Is(err, errs.ErrPartial) || !strings.Contains(out.String(), `"code": "limit"`) || !strings.Contains(errOut.String(), "not complete") {
		t.Errorf("%v, %s, %s", err, &out, &errOut)
	}
	out.Reset()
	a.json = false
	if err := a.devices([]discovery.Device{d}, nil); err != nil || !strings.Contains(out.String(), `10.0.19045  a\x1b[2J`) {
		t.Errorf("%v, %q", err, &out)
	}
}

func TestServeDiscovery(t *testing.T) {
	probe, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	udp := probe.LocalAddr().String()
	_ = probe.Close()
	serve(t, "--route", route, "--discovery", udp, "--name", "sim")
	if code, out, errOut := run(t, "discover", udp); code != 0 || !strings.Contains(out, "sim") {
		t.Errorf("exit %d, %q, %q", code, out, errOut)
	}
	args := []string{"route", "add-with-password", udp, "--user", "u", "--yes", "--" + optIn, "--password-file", "-"}
	var out, errOut bytes.Buffer
	if code := runWith(t.Context(), args, strings.NewReader("x\n"), nil, &out, &errOut); code != errs.ExitUnsupported || !strings.Contains(errOut.String(), "outcome: refused") {
		t.Errorf("a route from the simulator: exit %d, %q", code, &errOut)
	}
	if code, _, errOut := run(t, "serve", "--route", route, "--listen", "127.0.0.1:0", "--discovery", udp); code != errs.ExitTransport {
		t.Errorf("a UDP port in use: exit %d, %q", code, errOut)
	}
}

func TestRoutes(t *testing.T) {
	b := newBox(t)
	b.add(adscodec.RouteEntry{Name: "me\x1b", NetID: ams.NetID{127, 0, 0, 1, 1, 1}, Address: "127.0.0.1", Transport: 1})
	conn := []string{"-H", b.tcp, "-t", "127.0.0.1.1.1:851"} // the port is not used
	for _, c := range []struct {
		code int
		want string
		args []string
	}{
		{0, `me\x1b  127.0.0.1.1.1  127.0.0.1  tcp        0x0`, []string{"list"}},
		{2, "outcome: not_sent", []string{"add", "a", "1.2.3.4.1.1", "1.2.3.4"}},
		{2, "outcome: not_sent", []string{"remove", "a"}},
		{3, "outcome: not_sent", []string{"add", "a", "1.2.3", "1.2.3.4", "--yes"}},
		{3, "outcome: not_sent", []string{"add", "\u00e9", "1.2.3.4.1.1", "1.2.3.4", "--yes"}},
		{0, "accepted the route a to 1.2.3.4.1.1 at 1.2.3.4;", []string{"add", "a", "1.2.3.4.1.1", "1.2.3.4", "--yes", "--temporary"}},
		{0, "temporary", []string{"list"}},
		{0, `"temporary": true`, []string{"list", "--format=json"}},
		{0, `"outcome": "accepted"`, []string{"remove", "a", "--yes", "--format=json"}},
		{6, "outcome: refused", []string{"remove", "a", "--yes"}},
		{6, "outcome: refused", []string{"add", "denied", "1.2.3.4.1.1", "1.2.3.4", "--yes"}},
	} {
		code, out, errOut := run(t, append(append([]string{"route"}, c.args...), conn...)...)
		if got := out + errOut; code != c.code || !strings.Contains(got, c.want) || strings.Contains(got, "variable") {
			t.Errorf("%v: exit %d, want %d with %q: %q", c.args, code, c.code, c.want, got)
		}
	}
	b.mu.Lock()
	if len(b.table) != 1 || b.requests.Load() != 0 {
		t.Errorf("%d routes, %d requests on UDP", len(b.table), b.requests.Load())
	}
	b.mu.Unlock()
	plain, _ := device(t) // no route table
	if code, _, errOut := run(t, append([]string{"route", "list"}, plain...)...); code != errs.ExitProtocol || !strings.Contains(errOut, "no route table at AMS port 10000") {
		t.Errorf("exit %d, %q", code, errOut)
	}
	if err := routeError(client.ErrTimeout); !errors.Is(err, client.ErrTimeout) {
		t.Error(err)
	}
}

type fakeTerminal struct {
	read     func() (string, error)
	restored atomic.Bool
}

func (f *fakeTerminal) readPassword() (string, error) { return f.read() }
func (f *fakeTerminal) restore()                      { f.restored.Store(true) }

func TestAddWithPassword(t *testing.T) {
	b := newBox(t)
	base := []string{"route", "add-with-password", b.udp, "--user", "admin"}
	all := []string{"--yes", "--" + optIn, "--password-file", "-"}
	typed := func(s string, err error) terminal {
		return &fakeTerminal{read: func() (string, error) { return s, err }}
	}
	for _, c := range []struct {
		name     string
		exit     int
		code     string // of the error
		outcome  string
		sent     int32
		terminal terminal
		stdin    string
		args     []string
	}{
		{"nothing agreed to", 2, "confirmation_required", "not_sent", 0, nil, secret, nil},
		{"--yes alone", 2, "password_in_clear", "not_sent", 0, nil, secret, []string{"--yes", "--password-file", "-"}},
		{"the opt-in alone", 2, "confirmation_required", "not_sent", 0, nil, secret, []string{"--" + optIn, "--password-file", "-"}},
		{"no terminal", 2, "usage", "not_sent", 0, nil, secret, all[:2]},
		{"stdin is empty", 3, "invalid_value", "not_sent", 0, nil, "", all},
		{"a long line", 3, "invalid_value", "not_sent", 0, nil, strings.Repeat("x", maxPassword+1), all},
		{"not ASCII", 3, "invalid_value", "not_sent", 0, nil, secret + "\u00e9", all},
		{"the terminal fails", 3, "invalid_value", "not_sent", 0, typed("", errors.New("EOF")), "", all[:2]},
		{"wrong", 9, "login_refused", "refused", 1, nil, secret + "x\n", all},
		{"an empty line", 9, "login_refused", "refused", 1, nil, "\n", all},
		{"stdin", 0, "", "accepted", 1, nil, secret + "\r\nmore", all},
		{"stdin without a line end", 0, "", "accepted", 1, nil, secret, all},
		{"terminal", 0, "", "accepted", 1, typed(secret, nil), "", all[:2]},
	} {
		t.Run(c.name, func(t *testing.T) {
			b.requests.Store(0)
			for _, format := range []string{"json", "text"} {
				var out, errOut bytes.Buffer
				args := append(append(append([]string{}, base...), c.args...), "-v", "--quiet=false", "--format", format)
				exit := runWith(t.Context(), args, strings.NewReader(c.stdin), c.terminal, &out, &errOut)
				if exit != c.exit || strings.Contains(out.String()+errOut.String(), secret) {
					t.Fatalf("exit %d, %q, %q", exit, &out, &errOut)
				}
				if c.terminal != nil && !strings.Contains(errOut.String(), "Password of admin on "+b.udp+": \n") {
					t.Errorf("no prompt: %q", &errOut)
				}
				if format == "text" {
					continue
				}
				var doc struct {
					failure
					Result struct {
						Outcome string
						NetID   string
						Name    string
					}
				}
				decode(t, out.String(), &doc)
				if doc.Error.Code != c.code || doc.Error.Outcome+doc.Result.Outcome != c.outcome || c.exit == 0 && (doc.Result.NetID != "127.0.0.1.1.1" || doc.Result.Name != "127.0.0.1") {
					t.Errorf("%s", &out)
				}
				if c.exit == errs.ExitPermission && (!strings.Contains(doc.Error.Hint, "password is wrong") || doc.Error.Kind != "permission" || doc.Error.ADSError != 0x704) {
					t.Errorf("hint %q", doc.Error.Hint)
				}
				if n := b.requests.Load(); n != c.sent {
					t.Errorf("%d requests, want %d", n, c.sent)
				}
			}
		})
	}
	var out, errOut bytes.Buffer
	args := append(append(append([]string{}, base...), all...), "--source", "1.2.3.4.5.6", "--route-address", "1.2.3.4", "--name", "n", "--temporary")
	if code := runWith(t.Context(), args, strings.NewReader(secret), nil, &out, &errOut); code != 0 || !strings.Contains(out.String(), "accepted the route n to 1.2.3.4.5.6 at 1.2.3.4;") {
		t.Errorf("exit %d, %q, %q", code, &out, &errOut)
	}
	for code, args := range map[int][]string{
		2: {"route", "add-with-password", b.udp, "--yes"},
		3: append(append([]string{}, base...), append(all, "--source", "1.2")...),
		4: append([]string{"route", "add-with-password", "nope.invalid", "--user", "x"}, all...),
	} {
		errOut.Reset()
		if got := runWith(t.Context(), args, strings.NewReader(secret), nil, &out, &errOut); got != code || !strings.Contains(errOut.String(), "outcome: not_sent") {
			t.Errorf("%v: exit %d, %q", args, got, &errOut)
		}
	}
}

// Ctrl-C at the prompt ends adsctl, sends nothing and gives the terminal back.
func TestPromptInterrupted(t *testing.T) {
	b := newBox(t)
	block := make(chan struct{})
	defer close(block)
	f := &fakeTerminal{read: func() (string, error) { <-block; return secret, nil }}
	ctx, cancel := context.WithCancel(t.Context())
	time.AfterFunc(50*time.Millisecond, cancel)
	var out, errOut bytes.Buffer
	args := []string{"route", "add-with-password", b.udp, "--user", "admin", "--yes", "--" + optIn}
	if code := runWith(ctx, args, nil, f, &out, &errOut); code != errs.ExitInterrupted || !f.restored.Load() || b.requests.Load() != 0 || !strings.Contains(errOut.String(), "outcome: not_sent") {
		t.Errorf("exit %d, restored %v, %q", code, f.restored.Load(), &errOut)
	}
}

func TestNoTerminal(t *testing.T) {
	f, err := os.CreateTemp(t.TempDir(), "")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if newTerminal(f) != nil || newTerminal(strings.NewReader("")) != nil {
		t.Error("a file is no terminal")
	}
}

// answering answers every datagram with what do returns; nil is no answer.
func answering(t *testing.T, do func([]byte) []byte) (string, *atomic.Int32) {
	t.Helper()
	conn, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	var got atomic.Int32
	go func() {
		buf := make([]byte, 2048)
		for {
			n, from, err := conn.ReadFrom(buf)
			if err != nil {
				return
			}
			got.Add(1)
			if b := do(buf[:n]); b != nil {
				_, _ = conn.WriteTo(b, from)
			}
		}
	}()
	return conn.LocalAddr().String(), &got
}

// Without a valid answer nobody knows whether the route is there, and the
// password is not sent a second time.
func TestAddWithPasswordUnknown(t *testing.T) {
	t.Parallel()
	malformed := func(b []byte) []byte { // as devices answer a wrong password
		out := append([]byte{}, b[:20]...)
		binary.LittleEndian.PutUint32(out[8:], 0x80000006)
		return append(out, 1, 0, 0, 0, 1, 0, 0, 4, 7, 0, 0, 0)
	}
	for _, c := range []struct {
		exit int
		hint string
		do   func([]byte) []byte
	}{
		{errs.ExitTimeout, "firewall on UDP port 48899", func([]byte) []byte { return nil }},
		{errs.ExitProtocol, "wrong password with an invalid message", malformed},
	} {
		udp, got := answering(t, c.do)
		var out, errOut bytes.Buffer
		args := []string{"route", "add-with-password", udp, "--user", "admin", "--yes", "--" + optIn, "--password-file", "-", "--timeout", "200ms", "--format=json"}
		exit := runWith(t.Context(), args, strings.NewReader(secret), nil, &out, &errOut)
		var doc failure
		decode(t, out.String(), &doc)
		if exit != c.exit || doc.Error.Outcome != errs.Unknown || !strings.Contains(doc.Error.Hint, c.hint) || got.Load() != 1 {
			t.Errorf("exit %d, %d datagrams, %s", exit, got.Load(), &out)
		}
	}
}

// The answers to a search end with the simulator, without a word. Any other
// end is a warning on stderr, also without --verbose.
func TestDiscoveryEnded(t *testing.T) {
	var errOut bytes.Buffer
	a := &app{logger: slog.New(slog.NewTextHandler(&errOut, &slog.HandlerOptions{Level: slog.LevelWarn}))}
	a.discoveryEnded(discovery.ErrClosed)
	a.discoveryEnded(fmt.Errorf("x: %w", discovery.ErrClosed))
	if errOut.Len() != 0 {
		t.Errorf("the usual end: %q", &errOut)
	}
	a.discoveryEnded(fmt.Errorf("ads: read: %w", net.ErrClosed))
	if got := errOut.String(); !strings.Contains(got, "level=WARN") || !strings.Contains(got, "discovery ended") || !strings.Contains(got, `error="ads: read: use of closed network connection"`) {
		t.Errorf("%q", got)
	}
}
