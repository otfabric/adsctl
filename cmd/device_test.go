// SPDX-License-Identifier: MIT

package cmd

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/ams"
	"github.com/otfabric/go-ads/client"
	"github.com/otfabric/go-ads/server"

	"github.com/otfabric/adsctl/internal/errs"
)

func TestDevice(t *testing.T) {
	t.Parallel()
	conn, stop := device(t, "--name", "sim", "--allow-control")
	for _, c := range []struct {
		code int
		want string // in stdout, or in stderr when the code is not 0 or 7
		args []string
	}{
		{0, "Name           sim\n", []string{"info"}},
		{0, `"version": "0.0.0"`, []string{"info", "--format=json"}},
		{0, "Run (device state 0)\n", []string{"state"}},
		{0, "Main.on   BOOL", []string{"symbols"}},
		{0, "NAME    TYPE  SIZE  GROUP   OFFSET  FLAGS  COMMENT\nMain.x  INT   2     0x4020  0x0     -\n", []string{"symbols", "MAIN.X"}},
		{0, "read-only", []string{"symbols", "Main.r"}},
		{0, `"readOnly": true`, []string{"symbols", "Main.r", "--format=json"}},
		{0, `"responseTimeMs": `, []string{"info", "--format=json"}},
		{0, "Source         127.0.0.1.1.1:33000\n", []string{"info"}},
		{0, `"type":"summary","record":{"samples":1,"lost":0,"malformed":0,"compatibility":0,"subscriptions":[{"name":"Main.x","samples":1,"lost":0}]}`, []string{"watch", "Main.x", "--count", "1", "--format=json"}},
		{0, `"symbols": []`, []string{"symbols", "nothing", "--format=json"}},
		{0, "Main.x = 5 (INT)\nMain.s = \"a=b:c\" (STRING(20))\nMain.r = 0.1 (REAL)\n", []string{"read", "Main.x", "main.s", "Main.r"}},
		{0, `"value": 0.1,`, []string{"read", "Main.r", "--format=json"}},
		{0, `"value": false,`, []string{"read", "Main.on", "--format=json"}},
		{7, "Main.nope: symbol", []string{"read", "Main.nope", "Main.x"}},
		{7, `"adsError": 1808`, []string{"read", "Main.nope", "Main.x", "--format=json"}},
		{6, "symbol not found", []string{"read", "Main.nope"}},
		{6, "symbol not found", []string{"read", "Main.nope", "Main.no"}},
		{0, "wrote Main.x = -5 (INT)\n", []string{"write", "--yes", "--", "Main.x", "-5"}},
		{0, "wrote Main.x = 10 (INT)\n", []string{"write", "Main.x", "010", "--yes"}},
		{0, "wrote Main.x = 255 (INT)\n", []string{"write", "Main.x", "0xff", "--yes"}},
		{0, "wrote Main.x = 513 (INT)\n", []string{"write", "Main.x", "01 02", "--hex", "--yes"}},
		{0, "Main.x = 513", []string{"read", "Main.x"}},
		{0, "= true", []string{"write", "Main.on", "TRUE", "--yes"}},
		{0, "= false", []string{"write", "Main.on", "off", "--yes"}},
		{0, "= 1.5", []string{"write", "Main.f", "1.5", "--yes"}},
		{0, `"value": 18446744073709551615,`, []string{"write", "Main.big", "18446744073709551615", "--yes", "--format=json"}},
		{0, "Main.f = NaN (LREAL)\n", []string{"write", "Main.f", "000000000000f87f", "--hex", "--yes"}},
		{0, `"value": "NaN"`, []string{"read", "Main.f", "--format=json"}},
		{0, `= "\x1b[2J"`, []string{"write", "Main.s", "\x1b[2J", "--yes"}},
		{0, "wrote", []string{"write", "Main.s", "", "--yes"}},
		{3, "has 2 bytes, the value has 1", []string{"write", "Main.x", "01", "--hex", "--yes"}},
		{3, "does not fit", []string{"write", "Main.x", "40000", "--yes"}},
		{3, "want a number", []string{"write", "Main.x", "1.5", "--yes"}},
		{3, "want an integer", []string{"write", "--yes", "--", "Main.x", "-x"}},
		{3, "want true or false", []string{"write", "Main.on", "2", "--yes"}},
		{3, "want a decimal number", []string{"write", "Main.f", "1e400", "--yes"}},
		{3, "want a decimal number", []string{"write", "Main.f", "nan", "--yes"}},
		{6, "not permitted", []string{"write", "Main.r", "1", "--yes"}},
		{6, "symbol not found", []string{"write", "Main.nope", "1", "--yes"}},
		{0, "0x4020:0x0 = 0x0102 (2 bytes)\n", []string{"read", "-g", "0x4020", "-o", "0", "-l", "2"}},
		{0, "wrote 0x4020:0x0 = 0x0700 (2 bytes)\n", []string{"write", "0700", "--hex", "-g", "16416", "-o", "0", "--yes"}},
		{0, "0x4020:0x0 = 7 (INT)\n", []string{"read", "-g", "0x4020", "-o", "0", "--type", "INT"}},
		{0, `"indexOffset": 0,`, []string{"read", "-g", "0x4020", "-o", "0", "-l", "2", "--format=json"}},
		{0, "wrote 0x4020:0x0 = 7 (INT)\n", []string{"write", "7", "-g", "0x4020", "-o", "0", "--type", "INT", "--yes"}},
		{6, "hint: this ADS port does not have the index group", []string{"read", "-g", "1", "-o", "0", "-l", "2"}},
		{6, "index group", []string{"write", "00", "--hex", "-g", "1", "-o", "0", "--yes"}},
		{6, "hint: the variable is read-only", []string{"write", "Main.r", "1", "--yes"}},
		{0, `"requestedAdsStateName": "Stop"`, []string{"control", "stop", "--yes", "--format=json"}},
		{0, `"outcome": "accepted"`, []string{"write", "Main.x", "7", "--yes", "--format=json"}},
		{0, "accepted the request for Stop;", []string{"control", "stop", "--yes", "--device-state", "3"}},
		{0, "Stop (device state 3)\n", []string{"state"}},
		{0, "Main.x = 7 (INT)\n", []string{"watch", "Main.x", "--count", "1"}},
		{0, "", []string{"watch", "Main.x", "--duration", "50ms"}},
		{0, `"record":{"time":`, []string{"watch", "Main.x", "Main.on", "--count", "4", "--cyclic", "--cycle", "10ms", "--format=json"}},
		{5, "of 9 samples in", []string{"watch", "Main.x", "--count", "9", "--duration", "50ms"}},
		{6, "symbol not found", []string{"watch", "Main.x", "Main.nope"}},
	} {
		code, out, errOut := run(t, append(append([]string{}, conn...), c.args...)...)
		got := out
		if c.code != 0 && c.code != 7 {
			got = errOut
		}
		if code != c.code || !strings.Contains(got, c.want) {
			t.Errorf("%v: exit %d, want %d; stdout %q, stderr %q", c.args, code, c.code, out, errOut)
		}
	}
	events := stop()
	for _, want := range []string{`"event":"ConnectionAccepted"`, `"event":"ChangeDone"`, `"event":"ChangeRefused"`, `"adsError":1796`} {
		if !strings.Contains(events, want) {
			t.Errorf("events have no %s", want)
		}
	}
}

func TestControlRefused(t *testing.T) {
	conn, _ := device(t)
	if code, _, errOut := run(t, append([]string{"control", "stop", "--yes"}, conn...)...); code != errs.ExitUnsupported {
		t.Errorf("exit %d, %q", code, errOut)
	}
}

// The connection flags come from the environment too.
func TestEnvironment(t *testing.T) {
	conn, _ := device(t)
	t.Setenv("ADSCTL_HOST", conn[1])
	t.Setenv("ADSCTL_TARGET", conn[3])
	if code, out, errOut := run(t, "-v", "state"); code != 0 || out != "Run (device state 0)\n" || !strings.Contains(errOut, "connected") {
		t.Errorf("exit %d, %q, %q", code, out, errOut)
	}
	if code, _, errOut := run(t, "-v", "-q", "state"); code != 0 || errOut != "" {
		t.Errorf("--quiet: exit %d, %q", code, errOut)
	}
	t.Setenv("ADSCTL_SOURCE", "192.0.2.9.1.1")
	if code, _, errOut := run(t, "state"); code != errs.ExitTransport || !strings.Contains(errOut, "a route to 192.0.2.9.1.1:33000 ") {
		t.Errorf("without a route: exit %d, %q", code, errOut)
	}
}

// silent accepts connections and answers nothing.
func silent(t *testing.T) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			go func() { _, _ = io.Copy(io.Discard, c); _ = c.Close() }()
		}
	}()
	return ln.Addr().String()
}

func TestNoAnswer(t *testing.T) {
	t.Parallel()
	conn := []string{"-H", silent(t), "-t", "127.0.0.1.1.1", "--timeout", "1s", "--format=json"}
	for _, c := range []struct {
		outcome string
		args    []string
	}{
		{"", []string{"state"}},
		{"unknown", []string{"write", "00", "--hex", "-g", "1", "-o", "1", "--yes"}},
		{"unknown", []string{"control", "stop", "--yes"}},
		{"not_sent", []string{"write", "Main.x", "1", "--yes"}}, // the symbol could not be opened
	} {
		code, out, _ := run(t, append(c.args, conn...)...)
		var doc struct {
			Error struct{ Kind, Outcome, Hint string }
		}
		if err := json.Unmarshal([]byte(out), &doc); err != nil || code != errs.ExitTimeout || doc.Error.Kind != "timeout" || doc.Error.Outcome != c.outcome || !strings.Contains(doc.Error.Hint, "have a route to") {
			t.Errorf("%v: exit %d, %q", c.args, code, out)
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	time.AfterFunc(50*time.Millisecond, cancel)
	var out, errOut bytes.Buffer
	if code := Run(ctx, []string{"state", "-H", conn[1], "-t", "127.0.0.1.1.1"}, &out, &errOut); code != errs.ExitInterrupted {
		t.Errorf("interrupted: exit %d, %q", code, &errOut)
	}
}

func TestWatchEnds(t *testing.T) {
	t.Parallel()
	conn, stop := device(t)
	for _, c := range []struct {
		code int
		args []string
	}{{errs.ExitOK, nil}, {errs.ExitInterrupted, []string{"--count", "100"}}} {
		ctx, cancel := context.WithCancel(t.Context())
		out, errOut := &script{steps: []step{{"Main.x = 5", cancel}}}, new(bytes.Buffer)
		if code := Run(ctx, append(append([]string{"watch", "Main.x"}, conn...), c.args...), out, errOut); code != c.code || !strings.Contains(out.String(), "Main.x = 5") {
			t.Errorf("%v: exit %d, %q, %q", c.args, code, out, errOut)
		}
	}
	out, errOut := &script{steps: []step{{"Main.x = 5", func() { stop() }}}}, new(bytes.Buffer)
	if code := Run(t.Context(), append([]string{"watch", "Main.x"}, conn...), out, errOut); code != errs.ExitTransport {
		t.Errorf("connection lost: exit %d, %q", code, errOut)
	}
}

// slowWriter stops at the first sample until the client has lost some.
type slowWriter struct {
	bytes.Buffer
	t    *testing.T
	s    *server.Server
	done bool
}

func (w *slowWriter) Write(b []byte) (int, error) {
	// The queue of go-ads has 256 samples. One more is printed, and one waits
	// between them. The next one is lost, and with --fail-on-overflow it is the last
	// that the device sends.
	start := time.Now()
	for !w.done && w.s.Stats().Notifications < 258 {
		if time.Since(start) > patience {
			w.t.Error("too few samples")
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	if !w.done {
		time.Sleep(time.Second)
	}
	w.done = true
	return w.Buffer.Write(b)
}

// slow is a device for a watch with a slowWriter.
func slow(t *testing.T) ([]string, *slowWriter) {
	t.Helper()
	s, address := program(t, 5)
	return to(address), &slowWriter{t: t, s: s}
}

// Samples lost to a slow output are on the line after the gap and in the summary.
func TestWatchLost(t *testing.T) {
	t.Parallel()
	conn, out := slow(t)
	var errOut bytes.Buffer
	args := append([]string{"watch", "Main.x", "--cyclic", "--cycle", "10ms", "--count", "280", "--format=json"}, conn...)
	if code := Run(t.Context(), args, out, &errOut); code != errs.ExitOK {
		t.Fatalf("exit %d, %q", code, &errOut)
	}
	var inLines, inSummary uint64
	for line := range strings.Lines(out.String()) {
		var doc struct {
			Type   string
			Record struct {
				Samples, Lost uint64
				Subscriptions []struct{ Samples, Lost uint64 }
			}
		}
		if err := json.Unmarshal([]byte(line), &doc); err != nil {
			t.Fatal(err)
		}
		if doc.Type == "summary" {
			inSummary = doc.Record.Lost
			if s := doc.Record.Subscriptions; doc.Record.Samples != 280 || len(s) != 1 || s[0].Samples != 280 || s[0].Lost != inSummary {
				t.Errorf("summary %s", line)
			}
		} else {
			inLines += doc.Record.Lost
		}
	}
	if inLines == 0 || inSummary < inLines {
		t.Errorf("lost: %d on the lines, %d in the summary", inLines, inSummary)
	}
}

// The loss that ends a subscription is on no line: no sample follows it.
func TestWatchFailOnOverflow(t *testing.T) {
	t.Parallel()
	conn, out := slow(t)
	var errOut bytes.Buffer
	args := append([]string{"watch", "Main.x", "--cyclic", "--cycle", "10ms", "--fail-on-overflow", "--format=json"}, conn...)
	if code := Run(t.Context(), args, out, &errOut); code != errs.ExitPartial {
		t.Errorf("exit %d, %q", code, &errOut)
	}
	for _, want := range []string{`"type":"summary"`, `"lost":1,"error":{"kind":"partial","code":"overflow"`, `"schemaVersion":"1.0","error":{"kind":"partial"`} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("no %s in %s", want, out)
		}
	}
}

// A loss counts too when --count, --duration or both end the watch before the
// end of the subscription is seen.
func TestWatchOverflowAtTheEnd(t *testing.T) {
	t.Parallel()
	for _, limit := range [][]string{{"--count", "1"}, {"--duration", "3s"}, {"--count", "2", "--duration", "3s"}} {
		t.Run(strings.Join(limit, " "), func(t *testing.T) {
			t.Parallel()
			conn, out := slow(t)
			var errOut bytes.Buffer
			args := append([]string{"watch", "Main.x", "--cyclic", "--cycle", "10ms", "--fail-on-overflow", "--format=json"}, conn...)
			if code := Run(t.Context(), append(args, limit...), out, &errOut); code != errs.ExitPartial {
				t.Errorf("exit %d, %q", code, &errOut)
			}
			if lines := strings.Split(strings.TrimSpace(out.String()), "\n"); !strings.Contains(lines[len(lines)-1], `"code":"overflow"`) || !strings.Contains(lines[len(lines)-2], `"type":"summary"`) {
				t.Errorf("no summary and overflow error at the end of %s", out)
			}
		})
	}
}

// What the errors of a change say about the change.
func TestOutcomes(t *testing.T) {
	addr := ams.Addr{NetID: ams.NetID{127, 0, 0, 1, 1, 1}, Port: 851}
	s, err := server.New(addr, server.InsecureAllowAnyClient())
	if err != nil {
		t.Fatal(err)
	}
	var answer atomic.Uint32
	s.HandleControl(func(context.Context, server.Request) ([]byte, error) {
		return nil, adscodec.ReturnCode(answer.Load())
	})
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = s.Serve(ln) }()
	t.Cleanup(func() { _ = s.Close(); <-s.Done() })
	control := []string{"control", "stop", "--yes"}
	for _, c := range []struct {
		code    adscodec.ReturnCode
		host    string
		exit    int
		kind    string
		outcome string
		args    []string
	}{
		// A router that says that the device did not answer in time is a timeout,
		// and one that has no connection to it is a failure of the transport.
		{adscodec.CodeDeviceTimeout, "", errs.ExitTimeout, "timeout/ads_timeout", "unknown", control},
		{adscodec.CodeClientTimeoutElapsed, "", errs.ExitTimeout, "timeout/ads_timeout", "unknown", control},
		{10060, "", errs.ExitTimeout, "timeout/ads_timeout", "unknown", control},
		{10054, "", errs.ExitTransport, "transport/device_unreachable", "unknown", control},
		{adscodec.CodeHostUnreachable, "", errs.ExitTransport, "transport/device_unreachable", "refused", control},
		{adscodec.CodeTransModeNotSupported, "", errs.ExitUnsupported, "unsupported/unsupported", "refused", control},
		{adscodec.CodeInvalidState, "", errs.ExitProtocol, "protocol/ads_error", "refused", control},
		{0, "127.0.0.1:1", errs.ExitTransport, "transport/network", "not_sent", control},
		{0, "127.0.0.1:1", errs.ExitTransport, "transport/network", "not_sent", []string{"write", "Main.x", "1", "--yes"}},
		{0, "", errs.ExitUsage, "usage/confirmation_required", "not_sent", []string{"control", "stop"}},
		{adscodec.CodeSymbolNotFound, "", errs.ExitProtocol, "protocol/symbol_not_found", "not_sent", []string{"write", "Main.nope", "1", "--yes"}},
	} {
		answer.Store(uint32(c.code))
		if c.host == "" {
			c.host = ln.Addr().String()
		}
		args := append(c.args, "-H", c.host, "-t", "127.0.0.1.1.1")
		exit, out, _ := run(t, append(args, "--format=json")...)
		var doc struct {
			Error struct {
				Kind, Code, Outcome string
				ADSError            uint32
			}
		}
		if err := json.Unmarshal([]byte(out), &doc); err != nil || exit != c.exit || doc.Error.Kind+"/"+doc.Error.Code != c.kind || doc.Error.Outcome != c.outcome || doc.Error.ADSError != uint32(c.code) {
			t.Errorf("%v, %v: exit %d, want %d, %s and %s: %s", c.args, c.code, exit, c.exit, c.kind, c.outcome, out)
		}
		if exit, _, errOut := run(t, args...); exit != c.exit || !strings.Contains(errOut, "\noutcome: "+c.outcome+": ") {
			t.Errorf("%v: exit %d, %q", c.args, exit, errOut)
		}
	}
}

func TestServeConfig(t *testing.T) {
	dir := t.TempDir()
	file := func(text string) string {
		name := filepath.Join(dir, "device.json")
		if err := os.WriteFile(name, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		return name
	}
	address, _ := serve(t, "--config", file(`{"address":"192.0.2.1.1.1:852","name":"plc","version":{"major":3,"minor":1,"build":4024},
		"routes":[{"netId":"127.0.0.1.1.1","ip":"127.0.0.1"}],
		"symbols":[{"name":"a","type":"INT","value":"-3","comment":"tab\there"},{"name":"b","type":"ST_Motor","hex":"0102","writable":true}]}`), "--symbol", "c:BOOL=on", "--symbol", "w:WSTRING(4)=€ü")
	conn := []string{"-H", address, "-t", "192.0.2.1.1.1:852"}
	if _, out, _ := run(t, append([]string{"info"}, conn...)...); !strings.Contains(out, "plc") || !strings.Contains(out, "3.1.4024") {
		t.Error(out)
	}
	if _, out, _ := run(t, append([]string{"read", "a", "b", "c", "w"}, conn...)...); out != "a = -3 (INT)\nb = 0x0102 (ST_Motor)\nc = true (BOOL)\nw = \"€ü\" (WSTRING(4))\n" {
		t.Error(out)
	}
	if _, out, _ := run(t, append([]string{"symbols", "a"}, conn...)...); !strings.Contains(out, `tab\there`) {
		t.Error(out)
	}
	if code, _, errOut := run(t, append([]string{"write", "b", "1", "--yes"}, conn...)...); code != errs.ExitUnsupported || !strings.Contains(errOut, "--hex") {
		t.Errorf("exit %d, %q", code, errOut)
	}
	if code, out, _ := run(t, append([]string{"write", "b", "0304", "--hex", "--yes"}, conn...)...); code != 0 || out != "wrote b = 0x0304 (ST_Motor)\n" {
		t.Errorf("exit %d, %q", code, out)
	}
	for _, text := range []string{"", "{} {}", `{"nope":1}`, `{"symbols":[{"name":"a","type":"INT","value":"1","hex":"01"}]}`, `{"symbols":[{"name":"a","type":"X","hex":"0"}]}`} {
		if code, _, errOut := run(t, "serve", "--route", route, "--config", file(text)); code != errs.ExitInvalidInput {
			t.Errorf("%s: exit %d, %q", text, code, errOut)
		}
	}
	if code, _, _ := run(t, "serve", "--route", route, "--config", file(strings.Repeat(" ", maxConfig+1))); code != errs.ExitInvalidInput {
		t.Errorf("a large file: exit %d", code)
	}
}

// Events that a slow output has no room for are lost, and serve says how many.
func TestServeEventsDropped(t *testing.T) {
	t.Parallel()
	out, in := io.Pipe()
	var errOut bytes.Buffer
	ctx, cancel := context.WithTimeout(t.Context(), patience)
	defer cancel()
	ended := make(chan int, 1)
	go func() {
		ended <- Run(ctx, []string{"serve", "--listen", "127.0.0.1:0", "--address", "127.0.0.1.1.1:851", "--route", route, "--symbol", "Main.x:INT:rw", "--format=json"}, in, &errOut)
		_ = in.Close()
	}()
	lines := bufio.NewReader(out)
	first, err := lines.ReadBytes('\n')
	var listening struct{ Record struct{ Address string } }
	if err = errors.Join(err, json.Unmarshal(first, &listening)); err != nil {
		t.Fatal(err)
	}
	c, err := client.Dial(ctx, listening.Record.Address)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = c.Close() }()
	d := c.Device(ams.Addr{NetID: ams.NetID{127, 0, 0, 1, 1, 1}, Port: 851})
	for range 1100 { // more than the 1024 that wait, and nobody reads the output now
		if err := d.Write(ctx, server.SymbolGroup, 0, []byte{1, 0}); err != nil {
			t.Fatal(err)
		}
	}
	cancel()
	rest, err := io.ReadAll(lines)
	if code := <-ended; code != 0 || err != nil {
		t.Errorf("exit %d, %v", code, err)
	}
	var dropped int
	if _, err := fmt.Sscanf(errOut.String(), "warning: %d events were not printed", &dropped); err != nil {
		t.Fatalf("%v: %q", err, &errOut)
	}
	// Each write is an event, and so are the connection and its end.
	if printed := bytes.Count(rest, []byte{'\n'}); dropped == 0 || printed+dropped < 1101 {
		t.Errorf("%d printed, %d dropped", printed, dropped)
	}
}

// Several devices behind one address: each has its own symbols and types, and the
// routes are those of all.
func TestServeDevices(t *testing.T) {
	file := func(text string) string {
		name := filepath.Join(t.TempDir(), "devices.json")
		if err := os.WriteFile(name, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		return name
	}
	device := func(port int, more string) string {
		return fmt.Sprintf(`{"address": "192.0.2.1.1.1:%d"%s}`, port, more)
	}
	config := file(`{"listen": "192.0.2.1:1", "routes": [{"netId": "127.0.0.1.1.1", "ip": "127.0.0.1"}], "devices": [` +
		device(851, `, "name": "PLC1", "version": {"major": 3}, "types": [{"name": "E", "values": {"On": 1}}], "symbols": [{"name": "Main.x", "type": "E", "value": "On", "writable": true}]`) + "," +
		device(852, `, "types": [{"name": "E", "values": {"Off": 2}}], "symbols": [{"name": "Main.x", "type": "E", "value": "Off", "writable": true}, {"name": "Main.y", "type": "INT"}]`) + `]}`)
	address, stop := serve(t, "--config", config, "--allow-control") // --listen of the command line counts
	for _, c := range []struct {
		code int
		want string
		args []string
	}{
		{0, "PLC1", []string{"info", "-t", "192.0.2.1.1.1:851"}},
		{0, "adsctl", []string{"info", "-t", "192.0.2.1.1.1:852"}},
		{0, "Main.x = On (E)", []string{"read", "Main.x", "-t", "192.0.2.1.1.1:851"}},
		{0, "Main.x = Off (E)", []string{"read", "Main.x", "-t", "192.0.2.1.1.1:852"}},
		{0, "wrote", []string{"write", "Main.x", "7", "--yes", "-t", "192.0.2.1.1.1:852"}},
		{0, "Main.x = On (E)", []string{"read", "Main.x", "-t", "192.0.2.1.1.1:851"}},
		{0, "", []string{"control", "stop", "--yes", "-t", "192.0.2.1.1.1:852"}},
		{0, "Run", []string{"state", "-t", "192.0.2.1.1.1:851"}},
		{0, "Stop", []string{"state", "-t", "192.0.2.1.1.1:852"}},
		{6, "nothing runs on this ADS port", []string{"state", "-t", "192.0.2.1.1.1:853"}},
		{6, "does not know this AMS NetID", []string{"state", "-t", "192.0.2.2.1.1:851"}},
	} {
		if code, out, errOut := run(t, append(c.args, "-H", address)...); code != c.code || !strings.Contains(out+errOut, c.want) {
			t.Errorf("%v: exit %d, %s%s", c.args, code, out, errOut)
		}
	}
	if events := stop(); !strings.Contains(events, `"target":"192.0.2.1.1.1:852"`) || strings.Contains(events, `"target":"192.0.2.1.1.1:851"`) {
		t.Errorf("only the second device was changed: %s", events)
	}

	many := strings.TrimSuffix(strings.Repeat(device(851, "")+",", maxDevices+1), ",")
	for text, want := range map[string]string{
		`{"devices": [` + device(851, "") + "," + device(851, "") + `]}`:     "already",
		`{"devices": [{"name": "a"}]}`:                                       "device 1 of the file has no address",
		`{"address": "192.0.2.1.1.1", "devices": [` + device(851, "") + `]}`: "not both",
		`{"devices": [` + device(851, "") + `, {"address": "nope"}]}`:        "nope",
		`{"devices": [` + device(851, `, "routes": []`) + `]}`:               "routes",
		`{"devices": [` + device(851, `, "symbols": [{"name": "a"}]`) + `]}`: "a",
		`{"devices": [` + device(851, `, "types": [{"name": "INT"}]`) + `]}`: "cannot be declared",
		`{"devices": [` + many + `]}`:                                        "at most 1000",
	} {
		if code, _, errOut := run(t, "serve", "--route", route, "--listen", "127.0.0.1:0", "--config", file(text)); code != errs.ExitInvalidInput || want != "already" && !strings.Contains(errOut, want) {
			t.Errorf("%.80s: exit %d, %s", text, code, errOut)
		}
	}
	open, _ := serve(t, "--insecure-allow-any-client", "--symbol", "a:INT=1")
	if code, out, errOut := run(t, "read", "a", "-H", open, "-t", "127.0.0.1.1.1", "--source", "192.0.2.9.1.1"); code != 0 {
		t.Errorf("a client without a route: exit %d, %s%s", code, out, errOut)
	}
	for _, flag := range []string{"--address=192.0.2.1.1.1", "--name=a", "--symbol=a:INT"} {
		if code, _, errOut := run(t, "serve", "--config", config, flag); code != errs.ExitUsage {
			t.Errorf("%s: exit %d, %s", flag, code, errOut)
		}
	}
	// The address of the file counts without --listen. It is not one of this machine.
	if code, _, errOut := run(t, "serve", "--config", config); code != errs.ExitTransport || !strings.Contains(errOut, "192.0.2.1:1") {
		t.Errorf("exit %d, %s", code, errOut)
	}
}
