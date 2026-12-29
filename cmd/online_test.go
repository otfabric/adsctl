// SPDX-License-Identifier: MIT

package cmd

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"errors"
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
	"github.com/otfabric/go-ads/server"

	"github.com/otfabric/adsctl/internal/errs"
)

// program is a PLC program with Main.state at a place that depends on what is
// in front of it.
func program(t *testing.T, value byte, before ...string) (*server.Server, string) {
	t.Helper()
	return programWith(t, nil, value, before...)
}

func programWith(t *testing.T, opts []server.Option, value byte, before ...string) (*server.Server, string) {
	t.Helper()
	s, err := server.New(ams.Addr{NetID: ams.NetID{127, 0, 0, 1, 1, 1}, Port: 851}, append(opts, server.InsecureAllowAnyClient())...)
	if err != nil {
		t.Fatal(err)
	}
	err = s.AddTypes(adscodec.DataType{Name: "E_State", Type: "INT", Size: 2, DataType: 2, Enum: []adscodec.EnumValue{{Name: "Idle", Value: int64(0)}, {Name: "Old", Value: int64(1)}, {Name: "New", Value: int64(2)}, {Name: "Set", Value: int64(3)}}})
	for _, name := range before {
		err = errors.Join(err, s.AddSymbol(server.Symbol{Name: name, Type: "INT", Writable: true}))
	}
	err = errors.Join(err, s.AddSymbol(server.Symbol{Name: "Main.state", Type: "E_State", Writable: true, Data: []byte{value, 0}}),
		s.AddSymbol(server.Symbol{Name: "Main.x", Type: "INT", Writable: true, Data: []byte{value, 0}}))
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = s.Serve(ln) }()
	t.Cleanup(func() { _ = s.Close(); <-s.Done() })
	return s, ln.Addr().String()
}

// onlineChange is a device whose program changes from one server to the other,
// right before it answers the nth request with an index group. Each look at the
// revision asks for the symbol version twice. A write looks before it opens the
// symbols, after it asked for the symbol version once on its own; before and after
// the type table; and before it writes. For a type of the table, write also looks
// before and after it opens the symbol again. A read does not do the first.
func onlineChange(t *testing.T, before, after string, group uint32, nth int32) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	pattern := binary.LittleEndian.AppendUint32(nil, group)
	go func() {
		client, err := ln.Accept()
		if err != nil {
			return
		}
		defer func() { _ = client.Close() }()
		var servers [2]net.Conn
		for i, address := range []string{before, after} {
			if servers[i], err = net.Dial("tcp", address); err != nil {
				return
			}
			defer func() { _ = servers[i].Close() }()
			go func() { _, _ = io.Copy(client, servers[i]) }() // one request at a time, so answers do not mix
		}
		var seen atomic.Int32
		b := make([]byte, 4096) // more than any request of these tests
		for {
			n, err := client.Read(b)
			if err != nil {
				return
			}
			if bytes.Contains(b[:n], pattern) {
				seen.Add(1)
			}
			to := servers[0]
			if seen.Load() >= nth {
				to = servers[1]
			}
			if _, err := to.Write(b[:n]); err != nil {
				return
			}
		}
	}()
	return ln.Addr().String()
}

// A program change moves Main.state. No command uses its old place together
// with the type table of the new program.
func TestOnlineChange(t *testing.T) {
	for _, c := range []struct {
		name string
		nth  int32
		code int
		want string
		set  byte // value of Main.state afterwards
		args []string
	}{
		{"sum write", 1, 0, "Main.state = Set (E_State): accepted", 3, []string{"sum", "write", "Main.x=5", "Main.state=Set", "--yes"}},
		{"sum write, change before the type table", 4, errs.ExitProtocol, "outcome: not_sent", 2, []string{"sum", "write", "Main.x=5", "Main.state=Set", "--yes"}},
		{"write, change before the type table", 4, errs.ExitProtocol, "outcome: not_sent", 2, []string{"write", "Main.state", "Set", "--yes"}},
		{"sum write, change before the last check", 8, errs.ExitProtocol, "outcome: not_sent", 2, []string{"sum", "write", "Main.x=5", "Main.state=Set", "--yes"}},
		{"sum read", 1, 0, "Main.x = 2 (INT)\nMain.state = New (E_State)\n", 2, []string{"sum", "read", "Main.x", "Main.state"}},
		{"sum read, change before the last check", 5, errs.ExitProtocol, "the symbols of the device changed", 2, []string{"sum", "read", "Main.x", "Main.state"}},
		// The first handle is of the old program, and the device says so.
		{"read, change before the type table", 1, errs.ExitProtocol, "release the first handle", 2, []string{"read", "Main.state"}},
		{"read, change while the type table is read", 3, errs.ExitProtocol, "the symbols of the device changed", 2, []string{"read", "Main.state"}},
		{"write", 1, 0, "Main.state = Set (E_State)\n", 3, []string{"write", "Main.state", "Set", "--yes"}},
		{"write, change after the type table", 8, errs.ExitProtocol, "outcome: not_sent", 2, []string{"write", "Main.state", "Set", "--yes"}},
		{"write, change while the symbol is opened with its type", 10, errs.ExitProtocol, "outcome: not_sent", 2, []string{"write", "Main.state", "Set", "--yes"}},
		{"write, change before the last check", 12, errs.ExitProtocol, "outcome: not_sent", 2, []string{"write", "Main.state", "Set", "--yes"}},
		{"watch, change before the type table", 1, errs.ExitProtocol, "release the first handle", 2, []string{"watch", "Main.state", "--count", "1"}},
	} {
		t.Run(c.name, func(t *testing.T) {
			_, before := program(t, 1)
			s, after := program(t, 2, "Main.other1", "Main.other2") // where Main.state and Main.x were
			code, out, errOut := run(t, append(c.args, "-H", onlineChange(t, before, after, adscodec.GroupSymbolVersion, c.nth), "-t", "127.0.0.1.1.1", "--timeout", "2s")...)
			if code != c.code || !strings.Contains(out+errOut, c.want) {
				t.Errorf("exit %d, want %d with %q; %q, %q", code, c.code, c.want, out, errOut)
			}
			for name, want := range map[string]byte{"Main.other1": 0, "Main.other2": 0, "Main.state": c.set} {
				if b, err := s.Value(name); err != nil || b[0] != want {
					t.Errorf("%s holds %v, want %d: %v", name, b, want, err)
				}
			}
		})
	}
}

// A few bytes of a device can stand for far more JSON: the name of a member
// comes with every element.
func TestLargeJSON(t *testing.T) {
	t.Parallel()
	member := strings.Repeat("m", 10_000)
	config, err := json.Marshal(map[string]any{
		"routes":  []serveRoute{{"127.0.0.1.1.1", "127.0.0.1"}},
		"types":   []serveType{{Name: "ST_Small", Members: []serveMember{{Name: member, Type: "BYTE"}}}},
		"symbols": []map[string]any{{"name": "Main.big", "type": "ARRAY [1..2000] OF ST_Small", "writable": true}, {"name": "Main.x", "type": "INT", "value": 5}},
	})
	if err != nil {
		t.Fatal(err)
	}
	name := filepath.Join(t.TempDir(), "device.json")
	if err := os.WriteFile(name, config, 0o600); err != nil {
		t.Fatal(err)
	}
	address, _ := serve(t, "--config", name)
	conn := []string{"-H", address, "-t", "127.0.0.1.1.1", "--timeout", "10s"}
	written := "[" + strings.TrimSuffix(strings.Repeat(`{"`+member+`":255},`, 2000), ",") + "]"
	zero, set := strings.Repeat("00", 2000), strings.Repeat("ff", 2000)
	for _, c := range []struct {
		want string
		args []string
	}{
		{"Main.big = 0x" + zero + " (ARRAY [1..2000] OF ST_Small)\nMain.x = 5 (INT)\n", []string{"read", "Main.big", "Main.x"}},
		{`"hex": "` + zero + `"`, []string{"read", "Main.big", "--format=json"}},
		{"Main.big = 0x" + zero, []string{"sum", "read", "Main.big"}},
		{"Main.big = 0x" + zero, []string{"watch", "Main.big", "--cyclic", "--cycle", "10ms", "--count", "3"}},
		{"wrote Main.big = 0x" + set, []string{"write", "Main.big", written, "--yes"}},
		{`"outcome": "accepted"`, []string{"write", "Main.big", written, "--yes", "--format=json"}},
		{"1 accepted, 0 refused, 0 unknown", []string{"sum", "write", "Main.big=" + written, "--yes"}},
	} {
		code, out, errOut := run(t, append(c.args, conn...)...)
		if code != 0 || !strings.Contains(out, c.want) || len(out) > 20_000 || strings.Count(errOut, "warning: Main.big is shown as bytes") != 1 {
			t.Errorf("%s %.10s: exit %d, %d bytes: %.200q, %.300q", c.args[0], c.args[1], code, len(out), out, errOut)
		}
	}
}

// GHSA-p2qr-66gp-386x: a device chooses how long the names of its types are.
// go-ads v0.3.0 worked through the name for every element of an array, so this
// took most of a minute, and neither --timeout nor a signal ended it.
func TestLongTypeName(t *testing.T) { // not parallel: it measures the work of the process
	long := strings.Repeat("b", 65_000)
	config, err := json.Marshal(map[string]any{
		"routes":  []serveRoute{{"127.0.0.1.1.1", "127.0.0.1"}},
		"types":   []serveType{{Name: long, Base: "BYTE"}, {Name: "T_List", Base: "ARRAY [1..30000] OF " + long}},
		"symbols": []map[string]string{{"name": "Main.list", "type": "T_List"}},
	})
	if err != nil {
		t.Fatal(err)
	}
	name := filepath.Join(t.TempDir(), "device.json")
	if err := os.WriteFile(name, config, 0o600); err != nil {
		t.Fatal(err)
	}
	address, _ := serve(t, "--config", name)
	var code int
	var out, errOut string
	took := cpu(func() { code, out, errOut = run(t, "read", "Main.list", "-H", address, "-t", "127.0.0.1.1.1") })
	if code != 0 || !strings.HasPrefix(out, "Main.list = [0, 0, ") || took > 10*time.Second {
		t.Errorf("exit %d after %v, %.60q, %.200q", code, took, out, errOut)
	}
}

// The device refuses the write itself because the program changed: it was sent,
// and refused.
func TestWriteRefusedAfterChange(t *testing.T) {
	s, address := refusing(t)
	p := newTap(t, address, swap(adscodec.GroupValueByHandle, r711))
	code, out, errOut := run(t, "write", "Main.state", "Set", "--yes", "--format=json", "-H", p.address, "-t", "127.0.0.1.1.1")
	if b, _ := s.Value("Main.state"); code != errs.ExitProtocol || b[0] != 1 || !strings.Contains(out, "after a change of the PLC program") || !strings.Contains(out, `"outcome": "refused"`) || !strings.Contains(out, `"adsError": 1809`) {
		t.Errorf("exit %d, %v: %s%s", code, b, out, errOut)
	}
}
