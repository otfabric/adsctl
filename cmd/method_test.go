// SPDX-License-Identifier: MIT

package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/client"
	"github.com/otfabric/go-ads/server"

	"github.com/otfabric/adsctl/internal/errs"
)

// block adds Main.pump to a device, a function block with methods, and returns
// how often Start ran.
func block(t *testing.T, s *server.Server) *atomic.Int32 {
	t.Helper()
	return blockWith(t, s, 90000)
}

// blockWith is block with another number of elements in the results of Huge and
// HugeOut. The server checks all of them whenever something is added.
func blockWith(t *testing.T, s *server.Server, elements uint32) *atomic.Int32 {
	t.Helper()
	const in, out = adscodec.ParameterFlagIn, adscodec.ParameterFlagOut
	word := []adscodec.DataType{{Name: "n", Type: "INT", DataType: 2, Size: 2}}
	long := strings.Repeat("m", 200)
	var calls atomic.Int32
	start := func(_ context.Context, c server.Call) (server.Result, error) {
		calls.Add(1)
		switch c.Inputs["id"] {
		case uint64(701):
			return server.Result{}, adscodec.CodeServiceNotSupported
		case uint64(711):
			return server.Result{}, adscodec.CodeSymbolVersionInvalid
		case uint64(723):
			return server.Result{}, adscodec.CodeAccessDenied
		case uint64(745):
			return server.Result{}, adscodec.CodeClientTimeoutElapsed
		}
		return server.Result{Return: c.Inputs["on"], Outputs: map[string]any{"was": c.Inputs["mode"], "speed2": c.Inputs["speed"], "text": "a\x1bb", "job": map[string]any{"n": 7}}}, nil
	}
	huge := func(context.Context, server.Call) (server.Result, error) {
		list := make([]any, elements)
		for i := range list {
			list[i] = map[string]any{long: 0}
		}
		return server.Result{Return: map[string]any{"l": list}}, nil
	}
	hugeOut := func(ctx context.Context, c server.Call) (server.Result, error) {
		r, err := huge(ctx, c)
		return server.Result{Outputs: map[string]any{"list": r.Return}}, err
	}
	none := func(context.Context, server.Call) (server.Result, error) { return server.Result{}, nil }
	list := adscodec.Parameter{Name: "list", Type: "ST_Huge", DataType: 65, Size: 2 * elements, Flags: out}
	if err := errors.Join(s.AddTypes(
		adscodec.DataType{Name: "ST_Job", DataType: 65, Size: 2, Members: word},
		adscodec.DataType{Name: "ST_Long", DataType: 65, Size: 2, Members: []adscodec.DataType{{Name: long, Type: "INT", DataType: 2, Size: 2}}},
		adscodec.DataType{Name: "A_Long", Type: "ST_Long", DataType: 65, Size: 2 * elements, Dimensions: []adscodec.Dimension{{Length: elements}}},
		adscodec.DataType{Name: "ST_Huge", DataType: 65, Size: 2 * elements, Members: []adscodec.DataType{{Name: "l", Type: "A_Long", DataType: 65, Size: 2 * elements}}},
		adscodec.DataType{Name: "T_Opaque", DataType: 65, Size: 3},
		adscodec.DataType{Name: "T_Pump", Type: "FB_Pump", DataType: 65, Size: 2},
		adscodec.DataType{Name: "FB_Pump", DataType: 65, Size: 2, Flags: adscodec.TypeFlagMethods, Members: word, Methods: []adscodec.Method{
			{Name: "Start", Comment: "starts\x1b", ReturnType: "BOOL", ReturnSize: 1, ReturnDataType: 33, Parameters: []adscodec.Parameter{
				{Name: "on", Type: "BOOL", DataType: 33, Size: 1, Flags: in, Comment: "or off"},
				{Name: "speed", Type: "REAL", DataType: 4, Size: 4, Flags: in},
				{Name: "was", Type: "E_State", DataType: 2, Size: 2, Flags: out},
				{Name: "mode", Type: "E_State", DataType: 2, Size: 2, Flags: in},
				{Name: "id", Type: "UDINT", DataType: 19, Size: 4, Flags: in},
			}},
			{Name: "Full", ReturnType: "BOOL", ReturnSize: 1, ReturnDataType: 33, Parameters: []adscodec.Parameter{
				{Name: "on", Type: "BOOL", DataType: 33, Size: 1, Flags: in},
				{Name: "speed", Type: "REAL", DataType: 4, Size: 4, Flags: in},
				{Name: "mode", Type: "E_State", DataType: 2, Size: 2, Flags: in},
				{Name: "was", Type: "E_State", DataType: 2, Size: 2, Flags: out},
				{Name: "speed2", Type: "REAL", DataType: 4, Size: 4, Flags: out},
				{Name: "text", Type: "STRING(7)", DataType: 30, Size: 8, Flags: out},
				{Name: "job", Type: "ST_Job", DataType: 65, Size: 2, Flags: out},
			}},
			{Name: "Reset"},
			{Name: "Huge", ReturnType: "ST_Huge", ReturnSize: 2 * elements, ReturnDataType: 65},
			{Name: "HugeOut", Parameters: []adscodec.Parameter{list}},
			{Name: "Address", Parameters: []adscodec.Parameter{{Name: "p", Type: "POINTER TO INT", Size: 8, Flags: in}}},
		}}),
		s.AddSymbol(server.Symbol{Name: "Main.pump", Type: "FB_Pump", Data: []byte{0, 0}}),
		s.AddSymbol(server.Symbol{Name: "Main.alias", Type: "T_Pump", Data: []byte{0, 0}}),
		s.AddSymbol(server.Symbol{Name: "Main.job", Type: "ST_Job", Data: []byte{0, 0}}),
		s.AddSymbol(server.Symbol{Name: "Main.opaque", Type: "T_Opaque", Data: []byte{1, 2, 3}}),
		s.HandleMethod("Main.pump", "Full", start), s.HandleMethod("Main.pump", "Reset", none),
		s.HandleMethod("Main.pump", "Huge", huge), s.HandleMethod("Main.pump", "HugeOut", hugeOut),
		s.HandleMethod("Main.pump", "Start", func(ctx context.Context, c server.Call) (server.Result, error) {
			r, err := start(ctx, c)
			return server.Result{Return: r.Return, Outputs: map[string]any{"was": r.Outputs["was"]}}, err
		})); err != nil {
		t.Fatal(err)
	}
	return &calls
}

const otherTable = 0x203 // reads as another type table

func to(address string) []string { return []string{"-H", address, "-t", "127.0.0.1.1.1"} }

func TestMethods(t *testing.T) {
	t.Parallel()
	s, address := counting(t)
	block(t, s)
	code, out, errOut := run(t, append(to(address), "methods", "main.PUMP")...)
	for _, want := range []string{
		"Main.pump (FB_Pump)\nMETHOD ",
		"on: BOOL, speed: REAL, mode: E_State, id: UDINT  BOOL ",
		"was: E_State",
		"Reset    -  ",
		"no: Address.p: ",
		"unsupported type: \"POINTER TO INT\"",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("no %q in %s", want, out)
		}
	}
	if code != 0 || errOut != "" || strings.Contains(out, "\x1b") {
		t.Errorf("exit %d, %q, %q", code, out, errOut)
	}
	for _, name := range []string{"Main.pump", "Main.alias"} {
		code, out, _ = run(t, append(to(address), "methods", name, "--format=json")...)
		var doc struct {
			Result struct {
				Instance, Type string
				Methods        []method
			}
		}
		if err := json.Unmarshal([]byte(out), &doc); err != nil || code != 0 || doc.Result.Instance != name || len(doc.Result.Methods) != 6 {
			t.Fatalf("%v, exit %d, %s", err, code, out)
		}
		m := doc.Result.Methods[0]
		if m.Name != "Start" || !m.Callable || m.Reason != "" || m.ReturnType != "BOOL" || !slices.Equal(m.Outputs, []parameter{{"was", "E_State", 2, ""}}) || len(m.Inputs) != 4 || m.Inputs[0] != (parameter{"on", "BOOL", 1, "or off"}) {
			t.Errorf("%+v", m)
		}
		if m := doc.Result.Methods[5]; m.Callable || m.Reason == "" {
			t.Errorf("%+v", m)
		}
	}
	for _, c := range []struct {
		code int
		want string
		name string
	}{
		{0, "Main.job (ST_Job): the device lists no methods\n", "Main.job"},
		{0, "Main.x (INT): the device lists no methods\n", "Main.x"},
		{errs.ExitProtocol, "symbol not found", "Main.nope"},
	} {
		if code, out, errOut := run(t, append(to(address), "methods", c.name)...); code != c.code || !strings.Contains(out+errOut, c.want) {
			t.Errorf("%s: exit %d, %q, %q", c.name, code, out, errOut)
		}
	}
}

// The program changes before each request in turn: no list goes with another
// program than the instance.
func TestMethodsAfterOnlineChange(t *testing.T) {
	t.Parallel()
	refused := 0
	for n := range 60 {
		s, address := counting(t)
		blockWith(t, s, 10)
		p, changed := changing(t, s, address, n)
		code, out, errOut := run(t, append(to(p.address), "methods", "Main.pump")...)
		if !*changed {
			break
		}
		switch {
		case code == errs.ExitProtocol && out == "":
			refused++
		case code != 0:
			t.Errorf("before request %d: exit %d, %s%s", n, code, out, errOut)
		}
	}
	if refused < 3 {
		t.Errorf("%d refused", refused)
	}
}

// changing counts up the online changes right before the nth request.
func changing(t *testing.T, s *server.Server, address string, n int) (*tap, *bool) {
	t.Helper()
	request, changed := 0, new(bool)
	each := func(b []byte) []byte {
		if request == n {
			*changed = true
			if err := s.SetValue(counter, []byte{1, 0, 0, 0}); err != nil {
				t.Error(err)
			}
		}
		request++
		return b
	}
	return newProgramTap(t, address, each, each), changed
}

var start = []string{"call", "Main.pump#Start", "on=true", "speed=0.1", "mode=New", "id=5"}

func TestCall(t *testing.T) {
	t.Parallel()
	s, address := counting(t)
	calls := block(t, s)
	with := func(id string) []string { return append(slices.Clone(start[:5]), "id="+id, "--yes") }
	for _, c := range []struct {
		code int
		want string // in both outputs
		ran  int32
		args []string
	}{
		{0, "Main.pump#Start returned true (BOOL)\nwas = New (E_State)\n", 1, append(slices.Clone(start), "--yes")},
		{0, "main.pump#Start returned false (BOOL)\nwas = Set (E_State)\n", 1, []string{"call", "main.pump#START", "ID=0x10", "Mode=3", "SPEED=-1e3", "On=off", "--yes"}},
		{0, "returned true (BOOL)\nwas = Old (E_State)\nspeed2 = 0.1 (REAL)\ntext = \"a\\x1bb\" (STRING(7))\njob = {\"n\": 7} (ST_Job)\n", 1, []string{"call", "Main.pump#Full", "on=1", "speed=0.1", "mode=Old", "--yes"}},
		{0, "Main.pump#Reset was acknowledged, it has no return value\n", 0, []string{"call", "Main.pump#Reset", "--yes"}},
		{2, "call changes the device: add --yes", 0, start},
		{2, "such as Main.pump#Start", 0, []string{"call", "Main.pump.Start", "--yes"}},
		{2, "such as Main.pump#Start", 0, []string{"call", "Main.pump#a#b", "--yes"}},
		{2, "want name=value", 0, []string{"call", "Main.pump#Reset", "5", "--yes"}},
		{2, "want name=value", 0, []string{"call", "Main.pump#Reset", "=5", "--yes"}},
		{3, `"ON" comes twice`, 0, append(slices.Clone(start), "ON=1", "--yes")},
		{3, `Start has no input "was"`, 0, append(slices.Clone(start), "was=New", "--yes")},
		{3, `Reset has no input "x"`, 0, []string{"call", "Main.pump#Reset", "x=1", "--yes"}},
		{3, `Start needs a value for "id"`, 0, append(slices.Clone(start[:5]), "--yes")},
		{3, `input id: value "many"`, 0, with("many")},
		{3, "id: ", 0, with("4294967296")},
		{6, "error: method Main.pump#Nope: ", 0, []string{"call", "Main.pump#Nope", "--yes"}},
		{6, "hint: adsctl methods lists", 0, []string{"call", "Main.pump#Nope", "--yes"}},
		{6, "symbol not found", 0, []string{"call", "Main.nope#Start", "--yes"}},
		{8, "unsupported type: \"POINTER TO INT\"", 0, []string{"call", "Main.pump#Address", "p=1", "--yes"}},
		{7, "outcome: accepted: the device accepted the request, so do not repeat it", 0, []string{"call", "Main.pump#Huge", "--yes"}},
		{7, "the result cannot be shown: all its values together take more than 16 MiB", 0, []string{"call", "Main.pump#HugeOut", "--yes"}},
	} {
		calls.Store(0)
		code, out, errOut := run(t, append(to(address), c.args...)...)
		notSent := strings.Contains(errOut, "outcome: not_sent")
		if code != c.code || !strings.Contains(out+errOut, c.want) || calls.Load() != c.ran || notSent != (code != 0 && code != errs.ExitPartial) || strings.Contains(errOut, "warning") {
			t.Errorf("%v: exit %d, %d calls: %s%s", c.args, code, calls.Load(), out, errOut)
		}
	}
	code, out, errOut := run(t, append(append(to(address), start...), "--yes", "--format=json")...)
	var doc struct{ Result json.RawMessage }
	var compact bytes.Buffer
	if err := errors.Join(json.Unmarshal([]byte(out), &doc), json.Compact(&compact, doc.Result)); err != nil || code != 0 || errOut != "" ||
		compact.String() != `{"instance":"Main.pump","method":"Start","return":{"type":"BOOL","value":true},"outputs":[{"name":"was","type":"E_State","value":2,"enumName":"New"}],"outcome":"accepted","onlineChangeDetection":true}` {
		t.Errorf("%v: exit %d, %s, %s", err, code, &compact, errOut)
	}
	_, out, _ = run(t, append(to(address), "call", "Main.pump#Reset", "--yes", "--format=json")...)
	if strings.Contains(out, `"return"`) || !strings.Contains(out, `"outputs": []`) {
		t.Error(out)
	}
	var stderr bytes.Buffer
	if code := Run(t.Context(), append(append(to(address), start...), "--yes"), failingWriter{}, &stderr); code != errs.ExitInternal || !strings.Contains(stderr.String(), "outcome: accepted") {
		t.Errorf("the output fails: exit %d, %s", code, &stderr)
	}
}

// Whatever error the device answers a call with, the method may have run.
func TestCallErrorAnswer(t *testing.T) {
	t.Parallel()
	s, address := counting(t)
	calls := block(t, s)
	for i, id := range []string{"701", "711", "723", "745"} {
		code, out, _ := run(t, append(append(to(address), start[:5]...), "id="+id, "--yes", "--format=json")...)
		if code != errs.ExitProtocol || calls.Load() != int32(i+1) || strings.Contains(out, "run the command again") {
			t.Errorf("0x%s: exit %d, %d calls: %s", id, code, calls.Load(), out)
		}
		for _, want := range []string{`"outcome": "unknown"`, `"code": "ads_error"`, `"adsError": `, "look at the state of the machine"} {
			if !strings.Contains(out, want) {
				t.Errorf("0x%s: no %s in %s", id, want, out)
			}
		}
	}
}

// calledHandle returns the handle in a request that calls a method: a ReadWrite
// request with 0xF005. The counter of online changes is read with Read requests.
func calledHandle(b []byte) []byte {
	const command, data = 6 + 16, 6 + 32 // after the TCP header, and in and after the AMS header
	if b[command] != byte(adscodec.CmdReadWrite) || !bytes.Equal(b[data:data+4], le(adscodec.GroupValueByHandle)) {
		return nil
	}
	return b[data+4 : data+8]
}

// The call is lost: it was sent once, and is not repeated.
func TestCallNoAnswer(t *testing.T) {
	t.Parallel()
	s, address := counting(t)
	block(t, s)
	p := newTap(t, address, func(b []byte) []byte {
		if calledHandle(b) != nil {
			return nil
		}
		return b
	})
	code, out, _ := run(t, append(append(to(p.address), start...), "--yes", "--timeout=300ms", "--format=json")...)
	p.mu.Lock()
	defer p.mu.Unlock()
	sent := 0
	for _, b := range p.sent {
		if calledHandle(b) != nil {
			sent++
		}
	}
	if code != errs.ExitTimeout || !strings.Contains(out, `"outcome": "unknown"`) || !strings.Contains(out, "the method may have run") || sent != 1 {
		t.Errorf("exit %d, %d calls: %s", code, sent, out)
	}
}

// The counter goes up right before each request in turn. No method runs after a
// change that a later look could show, and a result that may be of another
// program is not shown.
func TestCallAfterOnlineChange(t *testing.T) {
	t.Parallel()
	outcomes := map[int]int{}
	for n := range 80 {
		s, address := counting(t)
		calls := blockWith(t, s, 10)
		p, changed := changing(t, s, address, n)
		code, out, errOut := run(t, append(append(to(p.address), start...), "--yes", "--format=json")...)
		if !*changed {
			break
		}
		outcomes[code]++
		var want string
		ran := int32(1)
		switch code {
		case errs.ExitProtocol:
			want, ran = `"outcome": "not_sent"`, 0
		case errs.ExitPartial:
			want = `"code": "result_unavailable"`
			if !strings.Contains(out, `"outcome": "accepted"`) || strings.Contains(out, "was") && strings.Contains(out, "enumName") {
				t.Errorf("before request %d: %s", n, out)
			}
		case 0:
			want = `"onlineChangeDetection": true`
		}
		if want == "" || !strings.Contains(out, want) || calls.Load() != ran {
			t.Errorf("before request %d: exit %d, %d calls, %s%s", n, code, calls.Load(), out, errOut)
		}
	}
	if outcomes[errs.ExitProtocol] < 5 || outcomes[errs.ExitPartial] < 1 || outcomes[0] < 1 {
		t.Error(outcomes)
	}
}

// Without a counter of online changes nothing is called, unless that is allowed.
func TestCallWithoutDetection(t *testing.T) {
	t.Parallel()
	s, address := refusing(t)
	calls := block(t, s)
	args := append(append(to(address), start...), "--yes", "--format=json")
	code, out, errOut := run(t, args...)
	if code != errs.ExitUnsupported || calls.Load() != 0 || errOut != "" || !strings.Contains(out, "no_online_change_detection") || !strings.Contains(out, "not_sent") || !strings.Contains(out, "--allow-undetected-online-change") {
		t.Errorf("exit %d, %d calls: %s%s", code, calls.Load(), out, errOut)
	}
	code, out, errOut = run(t, append(args, "--allow-undetected-online-change")...)
	if code != 0 || calls.Load() != 1 || !strings.Contains(out, `"onlineChangeDetection": false`) || strings.Count(errOut, "warning: the device does not tell about online changes") != 1 {
		t.Errorf("exit %d, %d calls: %s%s", code, calls.Load(), out, errOut)
	}
}

// A device that does not release the handle has acknowledged the call all the same.
func TestCallNotReleased(t *testing.T) {
	t.Parallel()
	s, address := counting(t)
	calls := block(t, s)
	var handle []byte
	p := newTap(t, address, func(b []byte) []byte {
		if h := calledHandle(b); h != nil {
			handle = bytes.Clone(h)
		}
		if handle != nil && bytes.HasSuffix(b, handle) {
			return swap(adscodec.GroupReleaseHandle, r711)(b)
		}
		return b
	})
	code, out, errOut := run(t, append(append(to(p.address), start...), "--yes", "-v")...)
	if code != 0 || calls.Load() != 1 || !strings.Contains(out, "returned true") || !strings.Contains(errOut, "method handle not released") {
		t.Errorf("exit %d, %d calls: %s%s", code, calls.Load(), out, errOut)
	}
}

// Without the type table there is nothing to list and nothing to call.
func TestCallNoTypes(t *testing.T) {
	t.Parallel()
	s, address := counting(t)
	calls := block(t, s)
	for _, args := range [][]string{{"methods", "Main.pump"}, append(slices.Clone(start), "--yes")} {
		p := newTap(t, address, swap(adscodec.GroupTypeUpload, r702))
		if code, out, errOut := run(t, append(to(p.address), args...)...); code != errs.ExitProtocol || out != "" || !strings.Contains(errOut, "0x702") || calls.Load() != 0 {
			t.Errorf("%v: exit %d, %s%s", args, code, out, errOut)
		}
	}
}

// A device can describe methods in a way that go-ads cannot read, here with
// another version of an entry. The values of the type are still readable.
func TestMethodsUnreadable(t *testing.T) {
	t.Parallel()
	s, address := counting(t)
	block(t, s)
	a := &app{out: io.Discard, errOut: io.Discard, timeout: 5 * time.Second, logger: slog.New(slog.DiscardHandler)}
	if err := a.connect(t.Context(), targetOf(address), func(ctx context.Context, _ *client.Client, d *client.Device) error {
		table, err := d.Read(ctx, adscodec.GroupTypeUpload, 0, 1<<20)
		if err != nil {
			return err
		}
		const version = 56 - 4 // so far in front of the name
		table[bytes.Index(table, []byte("Reset\x00"))-version] = 9
		return s.HandleRead(otherTable, func(context.Context, server.Request) ([]byte, error) { return table, nil })
	}); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		code int
		want string
		args []string
	}{
		{errs.ExitProtocol, "the methods of FB_Pump in a way that adsctl cannot read", []string{"methods", "Main.pump"}},
		{errs.ExitProtocol, "outcome: not_sent", append(slices.Clone(start), "--yes")},
		{0, `Main.job = {"n": 0} (ST_Job)` + "\nMain.opaque = 0x010203 (T_Opaque)\n", []string{"read", "Main.job", "Main.opaque"}},
	} {
		p := newTap(t, address, swap(adscodec.GroupTypeUpload, otherTable))
		if code, out, errOut := run(t, append(to(p.address), c.args...)...); code != c.code || !strings.Contains(out+errOut, c.want) {
			t.Errorf("%v: exit %d, %s%s", c.args, code, out, errOut)
		}
	}
}

func TestShowResultNames(t *testing.T) {
	r := callResult{Instance: "a\x1b", Method: "b\x1b"}
	text, err := showResult(nil, adscodec.Method{Parameters: []adscodec.Parameter{{Name: "c\x1b", Type: "INT", Flags: adscodec.ParameterFlagOut}}}, client.MethodResult{Outputs: map[string]any{"c\x1b": int64(1)}}, &r)
	if err != nil || strings.Contains(text, "\x1b") {
		t.Errorf("%q, %v", text, err)
	}
}

// What the simulated device does not do: two methods with one name, methods that
// cannot be read, and aliases without an end.
func TestMethodsOf(t *testing.T) {
	types, err := adscodec.NewTypes([]adscodec.DataType{
		{Name: "FB", DataType: 65, Size: 2, Flags: adscodec.TypeFlagMethods, Methods: []adscodec.Method{{Name: "Twice"}, {Name: "TWICE"}}},
		{Name: "FB_Broken", DataType: 65, Size: 2, Flags: adscodec.TypeFlagMethods},
		{Name: "T_Loop", Type: "T_Loop", DataType: 65, Size: 2},
	}, adscodec.TypeLimits{})
	if err != nil {
		t.Fatal(err)
	}
	list, err := methodsOf(types, "FB")
	if err != nil || len(list) != 2 {
		t.Fatal(list, err)
	}
	describe := newDescriber(types, list)
	for _, m := range list {
		if m := describe.method(m); m.Callable || !strings.Contains(m.Reason, "two methods") {
			t.Errorf("%+v", m)
		}
	}
	if _, err := methodsOf(types, "FB_Broken"); err == nil || errs.Classify(err).Code != "invalid_answer" {
		t.Error(err)
	}
	for _, typ := range []string{"T_Loop", "FB_Unknown", ""} {
		if list, err := methodsOf(types, typ); err != nil || len(list) != 0 {
			t.Error(typ, list, err)
		}
	}
}

// One long text of a device, or many methods, must not make the list many times
// as long as what the device sent, and the checks end.
func TestMethodsBounded(t *testing.T) {
	const n = 600
	long := strings.Repeat("M", 30000)
	list := []adscodec.Method{{Name: long, Comment: "first"}}
	for i := range n {
		list = append(list, adscodec.Method{Name: fmt.Sprintf("Do%d", i), ReturnType: "BOOL", ReturnSize: 1, ReturnDataType: 33})
	}
	s, address := counting(t)
	if err := errors.Join(
		s.AddTypes(adscodec.DataType{Name: "FB_Many", DataType: 65, Size: 2, Flags: adscodec.TypeFlagMethods, Methods: list, Members: []adscodec.DataType{{Name: "n", Type: "INT", DataType: 2, Size: 2}}}),
		s.AddSymbol(server.Symbol{Name: "Main.many", Type: "FB_Many", Data: []byte{0, 0}})); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := run(t, append(to(address), "methods", "Main.many")...)
	if code != 0 || errOut != "" || len(out) > len(long)+n*200 || !strings.Contains(out, long+"  -  ") || strings.Count(out, "  yes") != n+1 {
		t.Errorf("exit %d, %d bytes, %s", code, len(out), errOut)
	}
	code, out, errOut = run(t, append(to(address), "methods", "Main.many", "--format=json")...)
	if code != 0 || errOut != "" || strings.Count(out, `"callable": true`) != n+1 {
		t.Errorf("exit %d, %d bytes, %s", code, len(out), errOut)
	}

	types, err := adscodec.NewTypes(nil, adscodec.TypeLimits{})
	if err != nil {
		t.Fatal(err)
	}
	text := methodTable(newDescriber(types, list[1:]), list[1:], 10000)
	if shown := strings.Count(text, "\nDo"); len(text) > 10000 || shown < 10 || !strings.HasSuffix(text, fmt.Sprintf("\n%d more methods are not shown: --format=json lists them all", n-shown)) {
		t.Errorf("%d methods, %d bytes: %s", shown, len(text), text)
	}
}

// The methods name the same large value again and again. That is not converted
// for each of them.
func TestMethodsLargeValues(t *testing.T) {
	t.Parallel()
	const elements = 400_000
	member := func(name, typ string, id, size, offset uint32) adscodec.DataType {
		return adscodec.DataType{Name: name, Type: typ, DataType: id, Size: size, Offset: offset}
	}
	property := member("p", "ST_Large", 65, 2*elements, adscodec.OffsetNone)
	property.Flags = adscodec.TypeFlagProperty
	inline := member("a", "INT", 2, 2*elements, 0)
	inline.Dimensions = []adscodec.Dimension{{Length: elements / 2}, {Length: 2}}
	list := []adscodec.Method{
		{Name: "Pointer", ReturnType: "POINTER TO " + strings.Repeat("\u00e4", 1000), ReturnSize: 8},
		{Name: "TooLarge", ReturnType: "ST_TooLarge", ReturnSize: 24 * elements, ReturnDataType: 65},
	}
	for i := range 100 {
		list = append(list, adscodec.Method{Name: fmt.Sprintf("Do%d", i), ReturnType: "ST_Large", ReturnSize: 2 * elements, ReturnDataType: 65})
	}
	s, address := counting(t)
	if err := errors.Join(
		s.AddTypes(
			adscodec.DataType{Name: "ST_Large", DataType: 65, Size: 2 * elements, Members: []adscodec.DataType{inline}},
			adscodec.DataType{Name: "A_Large", Type: "ST_Large", DataType: 65, Size: 24 * elements, Dimensions: []adscodec.Dimension{{Length: 12}}},
			adscodec.DataType{Name: "ST_TooLarge", DataType: 65, Size: 24 * elements, Members: []adscodec.DataType{member("a", "A_Large", 65, 24*elements, 0)}},
			adscodec.DataType{Name: "FB_Large", DataType: 65, Size: 2, Flags: adscodec.TypeFlagMethods, Methods: list, Members: []adscodec.DataType{member("n", "INT", 2, 2, 0)}}),
		s.AddSymbol(server.Symbol{Name: "Main.large", Type: "FB_Large", Data: []byte{0, 0}})); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := run(t, append(to(address), "methods", "Main.large", "--format=json")...)
	var doc struct{ Result struct{ Methods []method } }
	if err := json.Unmarshal([]byte(out), &doc); err != nil || code != 0 || len(doc.Result.Methods) != len(list) {
		t.Fatalf("%v, exit %d, %s%s", err, code, out, errOut)
	}
	all := doc.Result.Methods
	if r := all[0].Reason; all[0].Callable || len([]rune(r)) != maxReason+3 || !strings.HasSuffix(r, "...") {
		t.Errorf("%q", r)
	}
	if r := all[1].Reason; all[1].Callable || !strings.Contains(r, "more than 1000000 parts") {
		t.Errorf("%q", r)
	}
	callable, unchecked := 0, 0
	for _, m := range all[2:] {
		if m.Callable {
			callable++
		} else if strings.HasPrefix(m.Reason, "not checked: ") {
			unchecked++
		}
	}
	if callable < 10 || callable > 20 || callable+unchecked != 100 || !strings.Contains(errOut, fmt.Sprintf("whether it can call %d of the methods", unchecked)) {
		t.Errorf("%d callable, %d not checked, %s", callable, unchecked, errOut)
	}
	// Without the property, which has no bytes: a type counts once, as a member.
	types, err := adscodec.NewTypes([]adscodec.DataType{{Name: "ST", DataType: 65, Size: 2 * elements, Members: []adscodec.DataType{inline, property}}}, adscodec.TypeLimits{})
	if err != nil {
		t.Fatal(err)
	}
	if n := newDescriber(types, nil).count(adscodec.DataType{Type: "ST"}); n != elements+3 {
		t.Errorf("%d parts", n)
	}
}

// Each output fits, but not all of them, and not when the JSON is indented.
func TestCallResultTogether(t *testing.T) {
	t.Parallel()
	const elements = 30000
	s, address := counting(t, server.WithHandlerTimeout(2*time.Minute), server.WithFrameTimeout(2*time.Minute))
	block(t, s)
	name := strings.Repeat("m", 200)
	value := map[string]any{"l": slices.Repeat([]any{map[string]any{name: 0}}, elements)}
	flat := map[string]any{"l": slices.Repeat([]any{-10000}, 950_000)}
	out := func(name, typ string, size uint32) adscodec.Parameter {
		return adscodec.Parameter{Name: name, Type: typ, DataType: 65, Size: size, Flags: adscodec.ParameterFlagOut}
	}
	large, wide := uint32(2*elements), uint32(1_900_000)
	var calls atomic.Int32
	handle := func(r server.Result) func(context.Context, server.Call) (server.Result, error) {
		return func(context.Context, server.Call) (server.Result, error) { calls.Add(1); return r, nil }
	}
	if err := errors.Join(s.AddTypes(
		adscodec.DataType{Name: "A_Part", Type: "ST_Long", DataType: 65, Size: large, Dimensions: []adscodec.Dimension{{Length: elements}}},
		adscodec.DataType{Name: "ST_Part", DataType: 65, Size: large, Members: []adscodec.DataType{{Name: "l", Type: "A_Part", DataType: 65, Size: large}}},
		adscodec.DataType{Name: "A_Wide", Type: "INT", DataType: 2, Size: wide, Dimensions: []adscodec.Dimension{{Length: wide / 2}}},
		adscodec.DataType{Name: "ST_Wide", DataType: 65, Size: wide, Members: []adscodec.DataType{{Name: "l", Type: "A_Wide", DataType: 2, Size: wide}}},
		adscodec.DataType{Name: "FB_Long", DataType: 65, Size: 2, Flags: adscodec.TypeFlagMethods, Members: []adscodec.DataType{{Name: "n", Type: "INT", DataType: 2, Size: 2}}, Methods: []adscodec.Method{
			{Name: "Two", Parameters: []adscodec.Parameter{out("a", "ST_Part", large), out("b", "ST_Part", large)}},
			{Name: "Three", ReturnType: "ST_Part", ReturnSize: large, ReturnDataType: 65, Parameters: []adscodec.Parameter{out("a", "ST_Part", large), out("b", "ST_Part", large)}},
			{Name: "Wide", ReturnType: "ST_Wide", ReturnSize: wide, ReturnDataType: 65},
		}}),
		s.AddSymbol(server.Symbol{Name: "Main.long", Type: "FB_Long", Data: []byte{0, 0}}),
		s.HandleMethod("Main.long", "Two", handle(server.Result{Outputs: map[string]any{"a": value, "b": value}})),
		s.HandleMethod("Main.long", "Three", handle(server.Result{Return: value, Outputs: map[string]any{"a": value, "b": value}})),
		s.HandleMethod("Main.long", "Wide", handle(server.Result{Return: flat}))); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		code         int
		name, format string
	}{
		{0, "Two", "text"}, {0, "Two", "json"},
		{errs.ExitPartial, "Three", "text"}, {errs.ExitPartial, "Three", "json"},
		{0, "Wide", "text"}, {errs.ExitPartial, "Wide", "json"},
	} {
		if withRace && c.format == "text" {
			continue // the same data once is enough there; the jobs without the race detector have both
		}
		calls.Store(0)
		// The amount of data is what is tested, not the time: with the race detector and
		// coverage a call takes many seconds, also in the device.
		code, out, errOut := runFor(t, 5*time.Minute, append(to(address), "call", "Main.long#"+c.name, "--yes", "--timeout=2m", "--format="+c.format)...)
		if code != c.code || calls.Load() != 1 || len(out) > maxRendered || code != 0 && (len(out) > 1000 || !strings.Contains(out+errOut, "result_unavailable") && c.format == "json" || !strings.Contains(out+errOut, "accepted") || !strings.Contains(out+errOut, "all its values together take more than 16 MiB")) {
			t.Errorf("%s, %s: exit %d, %d calls, %d bytes, %.300s", c.name, c.format, code, calls.Load(), len(out), errOut)
		}
	}
}
