// SPDX-License-Identifier: MIT

package cmd

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
	"unicode"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/ams"
	"github.com/otfabric/go-ads/client"
	"github.com/otfabric/go-ads/server"

	"github.com/otfabric/adsctl/internal/errs"
)

const typesConfig = `{
	"routes": [{"netId": "127.0.0.1.1.1", "ip": "127.0.0.1"}],
	"types": [
		{"name": "ST_Line", "members": [
			{"name": "name", "type": "STRING(7)"},
			{"name": "motors", "type": "ARRAY [1..2] OF ST_Motor"},
			{"name": "grid", "type": "ARRAY [0..1,-1..1] OF INT"}]},
		{"name": "ST_Motor", "comment": "one drive", "members": [
			{"name": "on", "type": "BOOL"},
			{"name": "speed", "type": "REAL"},
			{"name": "state", "type": "E_State"},
			{"name": "total", "type": "ULINT"}]},
		{"name": "E_State", "values": {"Running": 1, "Idle": 0, "Fault": -1}},
		{"name": "T_Level", "base": "REAL"},
		{"name": "T_State", "base": "E_State"}],
	"symbols": [
		{"name": "Main.motor", "type": "ST_Motor", "writable": true, "value": {"on": true, "speed": 0.1, "state": "Running", "total": 18446744073709551615}},
		{"name": "Main.line", "type": "ST_Line", "writable": true},
		{"name": "Main.state", "type": "E_State", "writable": true, "value": "Fault"},
		{"name": "Main.alias", "type": "T_State", "writable": true, "value": 1},
		{"name": "Main.level", "type": "T_Level", "writable": true, "value": 0.1},
		{"name": "Main.list", "type": "ARRAY [0..2] OF DINT", "writable": true, "value": [1, -2, 3]},
		{"name": "Main.ro", "type": "ST_Motor"},
		{"name": "Main.x", "type": "INT", "writable": true, "value": 5},
		{"name": "Main.fb", "type": "FB_Motor", "hex": "0102", "writable": true}]}`

func typed(t *testing.T) (conn []string, stop func() string) {
	t.Helper()
	name := filepath.Join(t.TempDir(), "device.json")
	if err := os.WriteFile(name, []byte(typesConfig), 0o600); err != nil {
		t.Fatal(err)
	}
	address, stop := serve(t, "--config", name)
	return []string{"-H", address, "-t", "127.0.0.1.1.1"}, stop
}

func TestStructured(t *testing.T) {
	t.Parallel()
	conn, _ := typed(t)
	const motor = `{"on": true, "speed": 0.1, "state": "Running", "total": 18446744073709551615}`
	const zero = `{"on": false, "speed": 0, "state": "Idle", "total": 0}`
	const line = `{"name": "\u001b[2J", "motors": [` + motor + `, ` + zero + `], "grid": [[1, 2, 3], [4, 5, -6]]}`
	for _, c := range []struct {
		code int
		want string // in stdout, or in stderr when the code is not 0 or 7
		args []string
	}{
		{0, "Main.motor = " + motor + " (ST_Motor)\n", []string{"read", "Main.motor"}},
		{0, "Main.motor.speed = 0.1 (REAL)\nMain.state = Fault (E_State)\nMain.alias = Running (T_State)\nMain.level = 0.1 (T_Level)\nMain.list = [1, -2, 3] (ARRAY [0..2] OF DINT)\nMain.fb = 0x0102 (FB_Motor)\n",
			[]string{"read", "Main.motor.speed", "Main.state", "Main.alias", "Main.level", "Main.list", "Main.fb"}},
		{0, `"value": -1,` + "\n        \"enumName\": \"Fault\",", []string{"read", "Main.state", "--format=json"}},
		{0, "\"on\": true,\n          \"speed\": 0.1,\n          \"state\": 1,\n          \"total\": 18446744073709551615\n", []string{"read", "Main.motor", "--format=json"}},
		{0, "wrote Main.line = " + line + " (ST_Line)\n", []string{"write", "Main.line", line, "--yes"}},
		{0, "Main.line = " + line + " (ST_Line)\nMain.line.motors[1].state = Running (E_State)\n", []string{"read", "Main.line", "Main.line.motors[1].state"}},
		{0, "= Idle (E_State)\n", []string{"write", "Main.line.motors[1].state", "idle", "--yes"}},
		{0, "= 7 (E_State)\n", []string{"write", "Main.state", "7", "--yes"}},
		{0, "= Fault (T_State)\n", []string{"write", "--yes", "--", "Main.alias", "-1"}},
		{0, "= 2.5 (T_Level)\n", []string{"write", "Main.level", "2.5", "--yes"}},
		{0, "= [3, 2, 1] ", []string{"write", "Main.list", "[3,2,1]", "--yes"}},
		{0, `"outcome": "accepted"`, []string{"write", "Main.list", "[3,2,1]", "--yes", "--format=json"}},
		{0, "Main.fb = 0x0304", []string{"write", "Main.fb", "0304", "--hex", "--yes"}},
		{0, "= 0x030000000200000001000000", []string{"write", "Main.list", "030000000200000001000000", "--hex", "--yes"}},
		{2, "confirmation", []string{"write", "Main.motor", motor, "--format=json"}},
		{3, `needs a value for "speed"`, []string{"write", "Main.motor", `{"on": true}`, "--yes"}},
		{3, `4 members, the value has 5`, []string{"write", "Main.motor", strings.Replace(motor, "{", `{"off": 1, `, 1), "--yes"}},
		{3, `"on" comes twice`, []string{"write", "Main.motor", strings.Replace(motor, "{", `{"on": false, `, 1), "--yes"}},
		{3, `no name "Broken"`, []string{"write", "Main.state", "Broken", "--yes"}},
		{3, `no name "Broken"`, []string{"write", "Main.motor", strings.Replace(motor, "Running", "Broken", 1), "--yes"}},
		{3, "for T_Level", []string{"write", "Main.level", "fast", "--yes"}},
		{3, "want an integer", []string{"write", "--yes", "--", "Main.state", "-Idle"}},
		{3, "2 elements, want 3", []string{"write", "Main.list", "[1,2]", "--yes"}},
		{3, "too large", []string{"write", "Main.list", "[1,2,1e400]", "--yes"}},
		{3, "not valid JSON", []string{"write", "Main.list", "[1,2", "--yes"}},
		{3, "it is empty", []string{"write", "Main.list", "", "--yes"}},
		{3, "text after", []string{"write", "Main.list", "[1,2,3] 4", "--yes"}},
		{3, "text after", []string{"write", "Main.list", "0x01", "--yes"}},
		{3, "outcome: not_sent", []string{"write", "Main.list", "[1.5,2,3]", "--yes"}},
		{3, "more than 100 levels", []string{"write", "Main.list", strings.Repeat("[", 200), "--yes"}},
		{6, "outcome: refused", []string{"write", "Main.ro", motor, "--yes"}},
		{8, "--hex", []string{"write", "Main.fb", "1", "--yes"}},
		{0, "Main.state = 7 (E_State)\nMain.x = 5 (INT)\nMain.list = [3, 2, 1]", []string{"sum", "read", "Main.state", "Main.x", "Main.list"}},
		{7, "Main.state = Running (E_State): accepted\nMain.motor = " + zero + " (ST_Motor): accepted\nMain.ro = " + zero + " (ST_Motor): refused", []string{"sum", "write", "Main.state=Running", "Main.motor=" + zero, "Main.ro=" + zero, "--yes"}},
		{3, "Main.state: ", []string{"sum", "write", "Main.x=1", "Main.state=Broken", "--yes"}},
		{0, "Main.state = Running (E_State)\n", []string{"watch", "Main.state", "--count", "1"}},
		{0, `"name":"Main.motor","type":"ST_Motor","value":{"on":false,"speed":0,"state":0,"total":0}`, []string{"watch", "Main.motor", "--count", "1", "--format=json"}},
	} {
		code, out, errOut := run(t, append(append([]string{}, conn...), c.args...)...)
		got := out
		if c.code != 0 && c.code != 7 && !strings.Contains(strings.Join(c.args, " "), "json") {
			got = errOut
		}
		if code != c.code || !strings.Contains(got, c.want) {
			t.Errorf("%v: exit %d, want %d with %q; stdout %q, stderr %q", c.args, code, c.code, c.want, out, errOut)
		}
	}
}

// plc is a server that the test can change while a client uses it.
func plc(t *testing.T, opts ...server.Option) (*server.Server, string) {
	t.Helper()
	s, err := server.New(ams.Addr{NetID: ams.NetID{127, 0, 0, 1, 1, 1}, Port: 851}, append(opts, server.InsecureAllowAnyClient())...)
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(
		s.AddTypes(adscodec.DataType{Name: "E_State", Type: "INT", Size: 2, DataType: 2, Enum: []adscodec.EnumValue{{Name: "Idle", Value: int64(0)}}}),
		s.AddSymbol(server.Symbol{Name: "Main.state", Type: "E_State", Writable: true})); err != nil {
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

func online(t *testing.T, s *server.Server, name string) {
	t.Helper()
	if err := s.AddSymbol(server.Symbol{Name: name, Type: "INT"}); err != nil {
		t.Fatal(err)
	}
}

// No value is shown or written with the type table of an older program.
func TestStaleTypes(t *testing.T) {
	s, address := plc(t)
	a := &app{out: io.Discard, errOut: io.Discard, timeout: 5 * time.Second, logger: slog.New(slog.DiscardHandler)}
	err := a.connect(t.Context(), targetOf(address), func(ctx context.Context, _ *client.Client, d *client.Device) error {
		table := &typeTable{a: a, d: d}
		if err := table.check(ctx, 0); err != nil {
			t.Error("without a table:", err)
		}
		if err := errors.Join(table.loadToWrite(ctx, "E_State"), table.check(ctx, 0)); err != nil {
			return err
		}
		online(t, s, "Main.new")
		if err := table.check(ctx, time.Hour); err != nil {
			t.Error("checked a moment ago:", err)
		}
		if e := errs.Changed(client.Write[any](ctx, table.types, "Main.state", "Idle")); e.Outcome != errs.NotSent || e.Code != "stale_types" || e.ExitCode() != errs.ExitProtocol || e.Hint == "" {
			t.Errorf("write: %+v", e)
		}
		return table.check(ctx, 0)
	})
	if !errors.Is(err, client.ErrStaleTypes) {
		t.Error(err)
	}
}

// withoutTypes passes connections on to a server, and turns requests for the
// symbol version into requests for an index group that it does not have.
func withoutTypes(t *testing.T, address string) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	version := binary.LittleEndian.AppendUint32(nil, adscodec.GroupSymbolVersion)
	go func() {
		for {
			from, err := ln.Accept()
			if err != nil {
				return
			}
			to, err := net.Dial("tcp", address)
			if err != nil {
				_ = from.Close()
				return
			}
			go func() { _, _ = io.Copy(from, to); _ = from.Close() }()
			go func() {
				defer func() { _ = to.Close() }()
				b := make([]byte, 4096) // more than any request of the test
				for {
					n, err := from.Read(b)
					if err != nil {
						return
					}
					if _, err := to.Write(bytes.ReplaceAll(b[:n], version, []byte{1, 0, 0, 0})); err != nil {
						return
					}
				}
			}()
		}
	}()
	return ln.Addr().String()
}

// Without a type table, reading goes on with bytes and writing needs --hex.
func TestNoTypeTable(t *testing.T) {
	_, address := plc(t)
	conn := []string{"-H", withoutTypes(t, address), "-t", "127.0.0.1.1.1"}
	for _, c := range []struct {
		code   int
		stdout string
		stderr string
		args   []string
	}{
		{0, "Main.state = 0x0000 (E_State)\nMain.state = 0x0000 (E_State)\n", "shown as bytes", []string{"read", "Main.state", "Main.state"}},
		{0, "Main.state = 0x0000 (E_State)\n", "shown as bytes", []string{"watch", "Main.state", "--count", "1"}},
		{6, "", "hint: without the type table", []string{"write", "Main.state", "Idle", "--yes"}},
		{0, "wrote Main.state = 0x0100 (E_State)\n", "", []string{"write", "Main.state", "0100", "--hex", "--yes"}},
	} {
		code, out, errOut := run(t, append(c.args, conn...)...)
		if code != c.code || !strings.HasSuffix(out, c.stdout) || !strings.Contains(errOut, c.stderr) || strings.Count(errOut, "shown as bytes") > 1 {
			t.Errorf("%v: exit %d, %q, %q", c.args, code, out, errOut)
		}
	}
}

// notify calls do once, after the first write.
type notify struct {
	bytes.Buffer
	do func()
}

func (n *notify) Write(b []byte) (int, error) {
	if n.do != nil {
		n.do()
		n.do = nil
	}
	return n.Buffer.Write(b)
}

func TestWatchStaleTypes(t *testing.T) {
	t.Parallel()
	s, address := plc(t)
	out := &notify{do: func() { online(t, s, "Main.new") }}
	var errOut bytes.Buffer
	ctx, cancel := context.WithTimeout(t.Context(), patience)
	defer cancel()
	code := Run(ctx, []string{"watch", "Main.state", "--cyclic", "--cycle", "50ms", "-H", address, "-t", "127.0.0.1.1.1", "--format=json"}, out, &errOut)
	if code != errs.ExitProtocol || !strings.Contains(out.String(), `"type":"summary"`) || !strings.Contains(out.String(), `"code":"stale_types"`) {
		t.Errorf("exit %d, %q, %q", code, out, &errOut)
	}
}

func TestRender(t *testing.T) {
	entries, err := layoutTypes([]serveType{
		{Name: "ST_\u202e", Members: []serveMember{{Name: "a\x1b", Type: "LREAL"}, {Name: "b", Type: "T_Real"}, {Name: "c", Type: "WSTRING(4)"}, {Name: "d", Type: "BYTE"}}},
		{Name: "T_Real", Base: "REAL"},
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	entries[len(entries)-1].Members = append(entries[len(entries)-1].Members, adscodec.DataType{Name: "x", Type: "FB_X", Size: 0, Offset: 23})
	types, err := adscodec.NewTypes(entries, adscodec.TypeLimits{})
	if err != nil {
		t.Fatal(err)
	}
	v := map[string]any{"a\x1b": math.Inf(1), "b": float64(float32(0.1)), "c": "\u202e\U000e0001<", "d": []byte{1, 0xff}}
	if got, _ := render(types, "ST_\u202e", v, true, maxRendered); got != `{"a\u001b": "+Inf", "b": 0.1, "c": "\u202e\udb40\udc01<", "d": "0x01ff"}` {
		t.Error(got)
	}
	if got, _ := render(types, "ST_\u202e", v, false, maxRendered); !strings.HasPrefix(got, `{"a\u001b":"+Inf","b":0.1,`) || !json.Valid([]byte(got)) {
		t.Error(got)
	}
}

// The limit holds for every part of the text: names, spaces and escapes.
func TestRenderLimit(t *testing.T) {
	computes(t)
	types, err := adscodec.NewTypes([]adscodec.DataType{{Name: "A", Type: "STRING(9)", Size: 10, DataType: 30, Dimensions: []adscodec.Dimension{{Length: 1}}}}, adscodec.TypeLimits{})
	if err != nil {
		t.Fatal(err)
	}
	const around = len(`[""]`)
	for _, c := range []struct {
		char      string
		n         int
		forPeople bool
		ok        bool
	}{
		{"a", maxRendered - around, true, true}, {"a", maxRendered - around + 1, true, false},
		{"a", maxRendered - around, false, true}, {"a", maxRendered - around + 1, false, false},
		{"\x01", (maxRendered - around) / 6, false, true}, {"\x01", maxRendered/6 + 1, false, false},
		{"\u0085", (maxRendered - around) / 6, true, true}, {"\u0085", maxRendered/6 + 1, true, false},
	} {
		if withRace && c.char != "a" {
			continue // the jobs without the race detector have the characters that take more room
		}
		got, ok := render(types, "A", []any{strings.Repeat(c.char, c.n)}, c.forPeople, maxRendered)
		if ok != c.ok || len(got) > maxRendered || ok && !json.Valid([]byte(got)) {
			t.Errorf("%d times %q: %v, %d bytes", c.n, c.char, ok, len(got))
		}
	}
}

// FuzzStructure checks what a device can cause: the text cannot control a
// terminal, the JSON is valid, and what is shown can be written back.
func FuzzStructure(f *testing.F) {
	var c serveConfig
	if err := json.Unmarshal([]byte(typesConfig), &c); err != nil {
		f.Fatal(err)
	}
	entries, err := layoutTypes(c.Types, c.Symbols)
	if err != nil {
		f.Fatal(err)
	}
	types, err := adscodec.NewTypes(entries, adscodec.TypeLimits{})
	if err != nil {
		f.Fatal(err)
	}
	size, err := types.SizeOf("ST_Line")
	if err != nil {
		f.Fatal(err)
	}
	f.Add([]byte("\x1b[2J"))
	f.Add(bytes.Repeat([]byte{0xff}, size))
	f.Fuzz(func(t *testing.T, b []byte) {
		b = append(b, make([]byte, size)...)[:size]
		b[7] = 0 // a STRING(7) without an end can be read, not written
		v := newValue(types, adscodec.Symbol{Name: "Main.line", Type: "ST_Line"}, b)
		if i := strings.IndexFunc(v.line(), func(r rune) bool { return !unicode.IsPrint(r) }); i >= 0 {
			t.Errorf("control character at %d of %q", i, v.line())
		}
		doc, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		for _, text := range []string{v.text, string(v.Value.(json.RawMessage))} {
			if !json.Valid([]byte(text)) {
				t.Fatalf("%s in %s", text, doc)
			}
			back, err := encodeText(types, "ST_Line", text)
			if strings.Contains(text, `"NaN"`) || strings.Contains(text, `Inf"`) {
				continue // no number: it is refused
			}
			if err != nil {
				t.Fatalf("%s: %v", text, err)
			}
			if again := newValue(types, adscodec.Symbol{Name: "Main.line", Type: "ST_Line"}, back); again.text != strings.ReplaceAll(v.text, ": -0,", ": 0,") {
				t.Fatalf("%s became %s", v.text, again.text)
			}
		}
	})
}

func FuzzParseJSON(f *testing.F) {
	for _, s := range []string{`{"a":[1,-2.5,"x",null,true]}`, `{"a":1,"a":2}`, `[[[`, `{"a" 1}`, `18446744073709551616`} {
		f.Add(s)
	}
	f.Fuzz(func(t *testing.T, s string) {
		if _, err := parseJSON(s); err == nil && !json.Valid([]byte(s)) {
			t.Errorf("%q is not JSON", s)
		}
	})
}

func TestLayout(t *testing.T) {
	entries, err := layoutTypes([]serveType{
		{Name: "ST_Sample", Members: []serveMember{{Name: "flag", Type: "BOOL"}, {Name: "count", Type: "DINT"}, {Name: "ratio", Type: "LREAL"}, {Name: "s", Type: "STRING(3)"}, {Name: "w", Type: "WSTRING(1)"}, {Name: "l", Type: "BOOL"}}},
		{Name: "ST_Outer", Members: []serveMember{{Name: "b", Type: "BYTE"}, {Name: "in", Type: "st_sample"}, {Name: "a", Type: "array[1..3] of e_x"}}},
		{Name: "E_X", Base: "BYTE", Values: map[string]json.Number{"b": "1", "a": "1", "z": "0"}},
	}, []serveSymbol{{Type: "ARRAY [0..1] OF FB_Unknown"}})
	if err != nil {
		t.Fatal(err)
	}
	types := map[string]adscodec.DataType{}
	for _, e := range entries {
		types[e.Name] = e
	}
	var offsets []uint32
	for _, m := range append(types["ST_Sample"].Members, types["ST_Outer"].Members...) {
		offsets = append(offsets, m.Offset)
	}
	names := []string{}
	for _, v := range types["E_X"].Enum {
		names = append(names, fmt.Sprint(v.Name, "=", v.Value))
	}
	got, _ := json.Marshal([]any{len(entries), offsets, types["ST_Sample"].Size, types["ST_Outer"].Size, types["array[1..3] of e_x"].Size, names})
	if want := `[4,[0,4,8,16,20,24,0,8,40],32,48,3,["z=0","a=1","b=1"]]`; string(got) != want {
		t.Errorf("%s, want %s", got, want)
	}
}

func TestServeTypesRefused(t *testing.T) {
	for text, want := range map[string]string{
		`{"types":[{"name":"INT","base":"INT"}]}`:                                                                                                "cannot be declared",
		`{"types":[{"name":"A","base":"INT"},{"name":"a","base":"INT"}]}`:                                                                        "comes twice",
		`{"types":[{"name":"A"}]}`:                                                                                                               "want members",
		`{"types":[{"name":"A","base":"INT","members":[{"name":"x","type":"INT"}]}]}`:                                                            "members only",
		`{"types":[{"name":"A","members":[{"name":"x","type":"B"}]}]}`:                                                                           `unknown type \"B\"`,
		`{"types":[{"name":"A","members":[{"name":"x","type":"INT"},{"name":"X","type":"INT"}]}]}`:                                               "name of its own",
		`{"types":[{"name":"A","members":[{"name":"x","type":"ARRAY [0..1] OF A"}]}]}`:                                                           "contains itself",
		`{"types":[{"name":"A","base":"BYTE","values":{"x":256}}]}`:                                                                              "x: ",
		`{"types":[{"name":"A","base":"BYTE","values":{"x":1e999}}]}`:                                                                            "too large",
		`{"types":[{"name":"A","base":"REAL","values":{"x":1}}]}`:                                                                                "enumeration",
		`{"types":[{"name":"A","members":[{"name":"x","type":"ARRAY [0..9999999] OF BYTE"},{"name":"y","type":"ARRAY [1..9999999] OF BYTE"}]}]}`: "more than",
		`{"symbols":[{"name":"a","type":"ARRAY [0..99999999] OF INT"}]}`:                                                                         "more than",
		`{"symbols":[{"name":"a","type":"ARRAY [-2147483648..2147483647] OF BYTE"}]}`:                                                            "more than", // 2^32 elements: one more than a length holds
		`{"symbols":[{"name":"a","type":"ARRAY [2..1] OF INT"}]}`:                                                                                "array bounds",
		`{"symbols":[{"name":"a","type":"ARRAY [x] OF INT"}]}`:                                                                                   "want lower..upper",
		`{"symbols":[{"name":"a","type":"ARRAY [0..1] OF INT","value":[1]}]}`:                                                                    "1 elements, want 2",
		`{"symbols":[{"name":"a","type":"INT","value":null}]}`:                                                                                   "null",
	} {
		name := filepath.Join(t.TempDir(), "device.json")
		if err := os.WriteFile(name, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		if code, out, _ := run(t, "serve", "--listen", "127.0.0.1:0", "--route", route, "--config", name, "--format=json"); code != errs.ExitInvalidInput || !strings.Contains(out, want) {
			t.Errorf("%s: exit %d, %s", text, code, out)
		}
	}
}
