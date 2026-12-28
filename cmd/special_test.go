// SPDX-License-Identifier: MIT

package cmd

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/server"

	"github.com/otfabric/adsctl/internal/errs"
)

type tried struct {
	code int
	want string // in the output
	args []string
}

func (s tried) run(t *testing.T, conn []string) {
	t.Helper()
	code, out, errOut := run(t, append(append([]string{}, s.args...), conn...)...)
	if code != s.code || !strings.Contains(out+errOut, s.want) {
		t.Errorf("%q: exit %d, want %d with %q:\n%s\n%s", s.args, code, s.code, s.want, out, errOut)
	}
}

func configured(t *testing.T, config string, args ...string) []string {
	t.Helper()
	name := filepath.Join(t.TempDir(), "device.json")
	if err := os.WriteFile(name, []byte(config), 0o600); err != nil {
		t.Fatal(err)
	}
	address, _ := serve(t, append([]string{"--route", route, "--config", name}, args...)...)
	return to(address)
}

const specialDevice = `{
  "types": [
    {"name": "E_State", "values": {"Idle": 0, "Running": 1}},
    {"name": "ST_Motor", "members": [{"name": "speed", "type": "INT"}, {"name": "state", "type": "E_State"}, {"name": "text", "type": "STRING(9)"}, {"name": "after", "type": "TIME"}]},
    {"name": "U_Value", "union": true, "members": [{"name": "b", "type": "BYTE"}, {"name": "whole", "type": "DWORD"}, {"name": "r", "type": "REAL"}]}
  ],
  "symbols": [
    {"name": "Main.w", "type": "WORD", "value": 513, "writable": true},
    {"name": "Main.motor", "type": "ST_Motor", "value": {"speed": 1, "state": "Idle", "text": "a", "after": "T#1s"}, "writable": true},
    {"name": "Main.fixed", "type": "ST_Motor"},
    {"name": "Main.u", "type": "U_Value", "value": {"r": 1.5}, "writable": true},
    {"name": "Main.v", "type": "VARIANT", "variantType": "INT", "value": 5, "writable": true},
    {"name": "Main.list", "type": "VARIANTTYPE", "variantType": "E_State[]", "value": [1, "Idle"]},
    {"name": "Main.empty", "type": "variant"}
  ],
  "areas": [{"area": "input", "size": 16, "hex": "0102030400000000", "writable": true}, {"area": "output", "size": 8}, {"area": "retain", "size": 4}, {"area": "data", "size": 4}]
}`

func TestAddresses(t *testing.T) {
	conn := configured(t, specialDevice)
	for _, s := range []tried{
		{0, "%MW0 = 513 (WORD)\n%MX0.0 = true (BOOL)\n%IB1 = 2 (BYTE)\n%ID0 = 67305985 (DWORD)\n%IL0 = 67305985 (LWORD)\n%IX2.0 = true (BOOL)\n%IW0 = 513 (INT)\n", []string{"read", "%mw0", "%MX0.0", "%IB1", "%ID0", "%IL0", "%IX2.0", "%IW0:INT"}},
		{0, `"hex": "0102"`, []string{"read", "%MW0", "--format=json"}},
		{0, "wrote %IX2.7 = true (BOOL)", []string{"write", "%IX2.7", "true", "--yes"}},
		{0, "%IB2 = 131 (BYTE)", []string{"read", "%IB2"}},
		{0, "wrote %ID0 = 2.5 (REAL)", []string{"write", "%ID0:REAL", "2.5", "--yes"}},
		{0, "wrote %MW0 = 1 (WORD)", []string{"write", "%MW0", "0100", "--hex", "--yes"}},
		{0, `"indexGroup": 61472`, []string{"write", "%IB0", "1", "--yes", "--format=json"}},
		{0, "%MW0 = 1 (WORD)\nMain.w = 1 (WORD)\n", []string{"sum", "read", "%MW0", "Main.w"}},
		{0, "%MW0 = 7 (WORD): accepted\n%IB0 = 8 (BYTE): accepted\n", []string{"sum", "write", "%MW0=7", "%IB0=8", "--yes"}},
		{0, "%MW0 = 0x0900 (2 bytes): accepted", []string{"sum", "write", "%MW0=0900", "--hex", "--yes"}},
		{0, "%MW0 = 9 (WORD)", []string{"watch", "%MW0", "--count", "1"}},
		{7, "%IB99: ", []string{"read", "%IB99", "%IB0"}},
		{6, "", []string{"read", "%IB99"}},
		{6, "outcome: refused", []string{"write", "%QB0", "1", "--yes"}},
		{6, "address %IB99", []string{"watch", "%IB99", "--count", "1"}},
		{2, "want an address such as %MW10", []string{"read", "%MX1"}},
		{2, "want an address such as %MW10", []string{"watch", "%nope"}},
		{2, "want an address such as %MW10", []string{"sum", "read", "%nope"}},
		{2, "want an address such as %MW10", []string{"write", "%nope", "1", "--yes"}},
		{2, "REAL has 4 bytes, the address has 2", []string{"read", "%MW1:REAL"}},
		{8, "an address takes an elementary type", []string{"read", "%MW1:ST_Motor"}},
		{3, "%MW0 has 2 bytes, the value has 1", []string{"write", "%MW0", "01", "--hex", "--yes"}},
		{3, "%MW0 has 2 bytes, the value has 1", []string{"sum", "write", "%MW0=01", "--hex", "--yes"}},
		{3, "does not fit", []string{"write", "%MB0", "256", "--yes"}},
		{2, "an address has its type after a colon, as %MD4:REAL", []string{"write", "%MB0", "2", "--type", "INT", "--yes"}},
		{2, "needs the names of symbols", []string{"write", "%MB0", "2", "--require-online-change-detection", "--yes"}},
		{2, "need names", []string{"watch", "%MW0", "--reconnect"}},
		{2, "outcome: not_sent", []string{"write", "%MB0", "2"}},
	} {
		s.run(t, conn)
	}
}

func TestMemory(t *testing.T) {
	t.Parallel()
	conn := configured(t, specialDevice)
	tried{0, "Inputs       %I       0xf020  16", []string{"memory"}}.run(t, conn)
	tried{0, `"indexGroup": 61488,
        "size": 8`, []string{"memory", "--format=json"}}.run(t, conn)
	plain, _ := device(t)
	tried{7, "Inputs       %I       0xf020  read 127.0.0.1.1.1:851: ads: invalid index group", []string{"memory"}}.run(t, plain)
	tried{7, `"adsError": 1794`, []string{"memory", "--format=json"}}.run(t, plain)
	_, address := refusing(t)
	none := newTap(t, address, swap(adscodec.GroupMemorySize, r702))
	tried{6, "hint: this ADS port does not have the index group", []string{"memory"}}.run(t, to(none.address))
	silent := newTap(t, address, drop(adscodec.GroupInputSize))
	tried{5, "timeout", []string{"memory", "--timeout", "200ms"}}.run(t, to(silent.address))
	var errOut bytes.Buffer
	if code := Run(t.Context(), append([]string{"memory"}, conn...), failingWriter{}, &errOut); code != errs.ExitInternal {
		t.Errorf("the output fails: exit %d, %s", code, &errOut)
	}
}

func TestVariant(t *testing.T) {
	conn := configured(t, specialDevice)
	for _, s := range []tried{
		{0, "Main.v = 5 (VARIANT of INT)\nMain.list = [\"Running\", \"Idle\"] (VARIANT of E_State[])\nMain.empty = empty (VARIANTTYPE)\n", []string{"read", "Main.v", "Main.list", "main.empty"}},
		{0, `"hex": "0500",
        "variantType": "INT"`, []string{"read", "Main.v", "--format=json"}},
		{0, "wrote Main.v = 2.5 (VARIANT of LREAL)", []string{"write", "Main.v", "2.5", "--type", "LREAL", "--yes"}},
		{0, "Main.v = 2.5 (VARIANT of LREAL)", []string{"read", "Main.v"}},
		{0, `wrote Main.v = "hé" (VARIANT of STRING(5))`, []string{"write", "Main.v", "hé", "--type", "STRING(5)", "--yes"}},
		{0, `"hex": "68e900000000"`, []string{"read", "Main.v", "--format=json"}},
		{0, "wrote Main.v = Running (VARIANT of E_State)", []string{"write", "Main.v", "Running", "--type", "E_State", "--yes"}},
		{0, `"hex": "01000200"`, []string{"write", "Main.v", "[1, 2]", "--type", "INT[]", "--yes", "--format=json"}},
		{0, `= {"speed": 2, "state": "Idle", "text": "", "after": "T#5s"} (VARIANT of ST_Motor)`, []string{"write", "Main.v", `{"speed": 2, "state": 0, "text": "", "after": "T#5s"}`, "--type", "ST_Motor", "--yes"}},
		{0, `"hex": "0000e03f"`, []string{"write", "Main.v", "1.75", "--type", "REAL", "--yes", "--format=json"}},
		{3, "outcome: not_sent", []string{"write", "Main.v", "70000", "--type", "INT", "--yes"}},
		{3, "outcome: not_sent", []string{"write", "Main.v", "[1, 70000]", "--type", "INT[]", "--yes"}},
		{3, "outcome: not_sent", []string{"write", "Main.v", `[{"after": "nonsense"}]`, "--type", "ST_Motor[]", "--yes"}},
		{3, "want a JSON array for INT[]", []string{"write", "Main.v", "1", "--type", "INT[]", "--yes"}},
		{3, "not valid JSON", []string{"write", "Main.v", "[", "--type", "INT[]", "--yes"}},
		{8, "outcome: not_sent", []string{"write", "Main.v", "1", "--type", "T_None", "--yes"}},
		{7, "Main.none: ", []string{"read", "Main.w", "Main.none"}},
		{3, "WORD is no VARIANT", []string{"write", "Main.w", "1", "--type", "INT", "--yes"}},
		{6, "symbol not found", []string{"write", "Main.none", "1", "--type", "INT", "--yes"}},
		{6, "outcome: refused", []string{"write", "Main.list", "1", "--type", "INT", "--yes"}},
		{2, "outcome: not_sent", []string{"write", "Main.v", "1", "--type", "INT"}},
		{2, "exclude each other", []string{"write", "Main.v", "1", "--type", "INT", "--members", "--yes"}},
	} {
		s.run(t, conn)
	}
}

func TestMembers(t *testing.T) {
	conn := configured(t, specialDevice)
	for _, s := range []tried{
		{0, "Main.motor.speed: accepted\nMain.motor.after: accepted\n2 accepted, 0 refused, 0 unknown\n", []string{"write", "Main.motor", `{"after": "T#2s", "speed": 7}`, "--members", "--yes"}},
		{0, `{"speed": 7, "state": "Idle", "text": "a", "after": "T#2s"}`, []string{"read", "Main.motor"}},
		{0, "Main.motor.state: accepted", []string{"write", "Main.motor", `{"state": "Running"}`, "--members", "--yes", "--single-requests"}},
		{0, "Main.u.b: accepted", []string{"write", "Main.u", `{"b": 1}`, "--members", "--yes"}},
		{0, `"whole": 1069547521`, []string{"read", "Main.u"}},
		{0, "wrote Main.u", []string{"write", "Main.u", `{"whole": 0}`, "--yes"}},
		{7, `"refused": 1`, []string{"write", "Main.fixed", `{"speed": 7}`, "--members", "--yes", "--format=json"}},
		{7, "Main.fixed.speed: refused: ", []string{"write", "Main.fixed", `{"speed": 7}`, "--members", "--yes"}},
		{3, "outcome: not_sent", []string{"write", "Main.u", `{"b": 1, "r": 1}`, "--members", "--yes"}},
		{3, "outcome: not_sent", []string{"write", "Main.motor", `{"none": 1}`, "--members", "--yes"}},
		{3, "outcome: not_sent", []string{"write", "Main.motor", `{"speed": 70000}`, "--members", "--yes"}},
		{3, "outcome: not_sent", []string{"write", "Main.motor", `{"after": "x"}`, "--members", "--yes"}},
		{3, "names no member", []string{"write", "Main.motor", `{}`, "--members", "--yes"}},
		{3, "not valid JSON", []string{"write", "Main.motor", `{`, "--members", "--yes"}},
		{6, "symbol not found", []string{"write", "Main.none", `{"a": 1}`, "--members", "--yes"}},
	} {
		s.run(t, conn)
	}
	var errOut bytes.Buffer
	if code := Run(t.Context(), append([]string{"write", "Main.motor", `{"speed": 1}`, "--members", "--yes"}, conn...), failingWriter{}, &errOut); code != errs.ExitInternal || !strings.Contains(errOut.String(), "outcome: accepted") {
		t.Errorf("the output fails: exit %d, %s", code, &errOut)
	}
}

func TestPointer(t *testing.T) {
	s, address := counting(t)
	if err := errors.Join(
		s.AddTypes(adscodec.DataType{Name: "POINTER TO INT", Type: "INT", DataType: 65, Size: 8, Flags: 1 << 27}),
		s.AddSymbol(server.Symbol{Name: "Main.p", Type: "POINTER TO INT", Writable: true}),
		s.AddSymbol(server.Symbol{Name: "Main.fixed", Type: "POINTER TO INT"})); err != nil {
		t.Fatal(err)
	}
	conn := to(address)
	for _, s := range []tried{
		{8, "outcome: not_sent", []string{"write", "Main.p", "0x10", "--yes"}},
		{0, "wrote Main.p = 0x102 (POINTER TO INT)", []string{"write", "Main.p", "0x102", "--pointer", "--yes"}},
		{0, `"value": 0`, []string{"write", "Main.p", "0", "--pointer", "--yes", "--format=json"}},
		{0, "wrote Main.p", []string{"write", "Main.p", "258", "--pointer", "--yes"}},
		{6, "outcome: refused", []string{"write", "Main.fixed", "1", "--pointer", "--yes"}},
		{3, "want a number", []string{"write", "Main.p", "1x", "--pointer", "--yes"}},
		{6, "symbol not found", []string{"write", "Main.none", "1", "--pointer", "--yes"}},
		{2, "exclude each other", []string{"write", "Main.p", "01", "--pointer", "--hex", "--yes"}},
	} {
		s.run(t, conn)
	}
	if b, err := s.Value("Main.p"); err != nil || !bytes.Equal(b, []byte{2, 1, 0, 0, 0, 0, 0, 0}) {
		t.Errorf("%x, %v", b, err)
	}
}

// The device tells the size of the pointer twice, and not the same the first time. adsctl
// sees the first answer and go-ads the second, so adsctl must not say which bytes were sent.
func TestPointerOfTwoSizes(t *testing.T) {
	for _, size := range []uint32{0, 1, 4, 600000} {
		s, address := counting(t)
		const other = 0x301
		if err := errors.Join(
			s.AddTypes(adscodec.DataType{Name: "POINTER TO INT", Type: "INT", DataType: 65, Size: 8, Flags: 1 << 27}),
			s.AddSymbol(server.Symbol{Name: "Main.p", Type: "POINTER TO INT", Writable: true}),
			s.HandleChange(other, func(context.Context, server.Request) ([]byte, error) {
				return adscodec.Symbol{Group: adscodec.GroupMemory, Name: "Main.p", Type: "POINTER TO INT", DataType: 65, Size: size}.Append(nil)
			})); err != nil {
			t.Fatal(err)
		}
		conn := to(newTap(t, address, once(swap(adscodec.GroupInfoByNameEx, other), adscodec.GroupInfoByNameEx)).address)
		code, out, errOut := run(t, append(conn, "write", "Main.p", "0x12345", "--pointer", "--yes", "--format=json")...)
		if code != 0 || !strings.Contains(out, `"value": 74565`) || strings.Contains(out, `"hex"`) {
			t.Errorf("a size of %d: exit %d, %s%s", size, code, out, errOut)
		}
		if b, err := s.Value("Main.p"); err != nil || !bytes.Equal(b, []byte{0x45, 0x23, 1, 0, 0, 0, 0, 0}) {
			t.Errorf("%x, %v", b, err)
		}
	}
}

// What a write needs before it can fail, and then nothing is written.
func TestSpecialNotSent(t *testing.T) {
	t.Parallel()
	s, address := counting(t)
	if err := s.AddTypes(adscodec.DataType{Name: "ST", DataType: 65, Size: 2, Members: []adscodec.DataType{{Name: "a", Type: "INT", DataType: 2, Size: 2}}}); err != nil {
		t.Fatal(err)
	}
	write := []string{"write", "Main.x", "1", "--pointer", "--yes", "--timeout", "300ms"}
	tried{8, "INT is no pointer", write}.run(t, to(address))
	for _, edit := range []func([]byte) []byte{drop(adscodec.GroupSymbolVersion), drop(adscodec.GroupUploadInfo2)} {
		tried{5, "outcome: not_sent", write}.run(t, to(newTap(t, address, edit).address))
	}
	tried{6, "stale_types", append([]string{"--format=json"}, write...)}.run(t, to(newTap(t, address, from(4, swap(adscodec.GroupSymbolVersion, otherVersion), adscodec.GroupSymbolVersion)).address))
}

func TestInUse(t *testing.T) {
	t.Parallel()
	s, address := counting(t)
	one := adscodec.DataType{Name: "ARRAY [1..1] OF INT", Type: "INT", DataType: 2, Size: 2, Dimensions: []adscodec.Dimension{{Lower: 1, Length: 1}}}
	if err := errors.Join(s.AddTypes(one, adscodec.DataType{Name: "ST_List", DataType: 65, Size: 6, Members: []adscodec.DataType{
		{Name: "n", Type: "INT", DataType: 2, Size: 2},
		{Name: "items", Type: one.Name, DataType: 2, Offset: 2, Size: 2, Flags: adscodec.TypeFlagAnySize, Attributes: []adscodec.Attribute{{Name: "TcArrayLengthIs", Value: "n"}}},
	}}), s.AddSymbol(server.Symbol{Name: "Main.list", Type: "ST_List", Data: []byte{2, 0, 7, 0, 8, 0}})); err != nil {
		t.Fatal(err)
	}
	conn := to(address)
	tried{0, "Main.list.items[1] = 7 (INT)\n", []string{"read", "Main.list.items[1]"}}.run(t, conn)
	for _, command := range [][]string{{"read"}, {"sum", "read"}} {
		tried{7, "Main.x = 1 (INT)\nMain.list.items[1] = 7 (INT)\n", append(command, "Main.x", "Main.list.items[]")}.run(t, conn)
		tried{7, "Main.none[]: ", append(command, "Main.x", "Main.none[]")}.run(t, conn)
		tried{3, "no attribute says", append(command, "Main.x[]")}.run(t, conn)
	}
	if err := s.SetValue("Main.list", []byte{0, 0, 7, 0, 8, 0}); err != nil {
		t.Fatal(err)
	}
	tried{0, `"symbols": []`, []string{"read", "Main.list.items[]", "--format=json"}}.run(t, conn)
	tried{0, `"items": []`, []string{"sum", "read", "Main.list.items[]", "--format=json"}}.run(t, conn)
	if err := s.SetValue("Main.list", []byte{0xe9, 3, 7, 0, 8, 0}); err != nil {
		t.Fatal(err)
	}
	tried{8, "1001 elements in use", []string{"read", "Main.list.items[]"}}.run(t, conn)
	tried{5, "timeout", []string{"read", "Main.list.items[]", "--timeout", "200ms"}}.run(t, to(newTap(t, address, drop(adscodec.GroupUploadInfo2)).address))
}

func TestCallArguments(t *testing.T) {
	const in, out = adscodec.ParameterFlagIn, adscodec.ParameterFlagOut
	s, address := counting(t)
	three := adscodec.DataType{Name: "ARRAY [1..3] OF INT", Type: "INT", DataType: 2, Size: 6, Dimensions: []adscodec.Dimension{{Lower: 1, Length: 3}}}
	if err := errors.Join(s.AddTypes(three, adscodec.DataType{Name: "FB_List", DataType: 65, Size: 8, Flags: adscodec.TypeFlagMethods, Methods: []adscodec.Method{
		{Name: "Sort", ReturnType: three.Name, ReturnDataType: 2, ReturnSize: 6, Parameters: []adscodec.Parameter{
			{Name: "list", Type: three.Name, DataType: 2, Size: 6, Flags: in | out | adscodec.ParameterFlagReference}}},
		{Name: "Fill", Parameters: []adscodec.Parameter{{Name: "n", Type: "INT", DataType: 2, Size: 2, Flags: in},
			{Name: "b", Type: "POINTER TO BYTE", DataType: 65, Size: 8, LengthIs: 1, Flags: in | out}}},
	}}), s.AddSymbol(server.Symbol{Name: "Main.list", Type: "FB_List"}),
		s.HandleMethod("Main.list", "Sort", func(_ context.Context, c server.Call) (server.Result, error) {
			l := c.Inputs["list"].([]any)
			return server.Result{Return: l, Outputs: map[string]any{"list": []any{l[2], l[1], l[0]}}}, nil
		}),
		s.HandleMethod("Main.list", "Fill", func(_ context.Context, c server.Call) (server.Result, error) {
			return server.Result{Outputs: map[string]any{"b": bytes.ToUpper(c.Inputs["b"].([]byte))}}, nil
		})); err != nil {
		t.Fatal(err)
	}
	for _, c := range []tried{
		{0, "Main.list#Sort returned [1, 2, 3] (ARRAY [1..3] OF INT)\nlist = [3, 2, 1] (ARRAY [1..3] OF INT)\n", []string{"call", "Main.list#Sort", "list=[1,2,3]", "--yes"}},
		{0, "b = 0x4142 (POINTER TO BYTE)\n", []string{"call", "Main.list#Fill", "n=2", "b=61 62", "--yes"}},
		{0, `"value": "0x4142"`, []string{"call", "Main.list#Fill", "n=2", "b=6162", "--yes", "--format=json"}},
		{3, "outcome: not_sent", []string{"call", "Main.list#Fill", "n=3", "b=6162", "--yes"}},
		{3, "want bytes in hex", []string{"call", "Main.list#Fill", "n=3", "b=ab c", "--yes"}},
		{0, "Fill", []string{"methods", "Main.list"}},
	} {
		c.run(t, to(address))
	}
}

// Without sum commands, adsctl changes over only when it is told to.
func TestSingleRequests(t *testing.T) {
	t.Parallel()
	_, address := refusing(t)
	noSum := all(swap(adscodec.GroupSumRead, r701), swap(adscodec.GroupSumWrite, r701), swap(adscodec.GroupSumReadWrite, r701))
	tap := func(edit func([]byte) []byte, more ...string) []string {
		return append(more, to(newTap(t, address, edit).address)...)
	}
	const single = "--single-requests"
	tried{8, "or --single-requests", []string{"sum", "read", "Main.x"}}.run(t, tap(noSum))
	tried{0, "Main.x = 1 (INT)\nMain.state = Old (E_State)\n", []string{"sum", "read", "Main.x", "Main.state"}}.run(t, tap(noSum, single))
	tried{0, "2 accepted, 0 refused, 0 unknown\n", []string{"sum", "write", "Main.x=3", "Main.state=New", "--yes"}}.run(t, tap(noSum, single))

	tried{8, "use --single-requests", []string{"write", "Main.x", "5", "--members", "--yes"}}.run(t, tap(noSum))

	// It stops at the first item without an answer, and tells what became of each.
	three := []string{"sum", "write", "Main.x=5", "Main.x=6", "Main.x=7", "--yes", "--timeout", "300ms"}
	const value = adscodec.GroupValueByHandle
	for want, n := range map[string]int{"0 accepted, 0 refused, 1 unknown, 2 not sent\n": 1, "1 accepted, 0 refused, 1 unknown, 1 not sent\n": 2, "Main.x = 6 (INT): unknown: ": 2, "Main.x = 7 (INT): not_sent: ": 2, "2 accepted, 0 refused, 1 unknown\n": 3} {
		tried{7, want, three}.run(t, tap(dropNth(value, n), single))
	}
	tried{7, `"code": "skipped"`, three}.run(t, tap(dropNth(value, 2), single, "--format=json"))
	tried{5, "outcome: unknown", []string{"sum", "write", "Main.x=5", "--yes", "--timeout", "300ms"}}.run(t, tap(dropNth(value, 1), single))
	// The bytes of the others can be for an old layout after a change of the program.
	tried{7, "0 accepted, 1 refused, 0 unknown, 2 not sent\n", three}.run(t, tap(once(swap(value, r711), value), single))
	for n := range 3 {
		var errOut bytes.Buffer
		conn := tap(nil, single)
		want := "outcome: accepted"
		if n > 0 {
			conn, want = tap(dropNth(value, n), single), "outcome: unknown"
		}
		if code := Run(t.Context(), append(append([]string{}, three...), conn...), failingWriter{}, &errOut); code != errs.ExitInternal || !strings.Contains(errOut.String(), want) {
			t.Errorf("the output fails: exit %d, %s", code, &errOut)
		}
	}
}

// A router that answers for a silent device has no answer of the device.
func TestSingleRequestsRouterTimeout(t *testing.T) {
	s, address := refusing(t)
	const silent = 0x300
	if err := s.HandleChange(silent, func(context.Context, server.Request) ([]byte, error) { return nil, adscodec.CodeDeviceTimeout }); err != nil {
		t.Fatal(err)
	}
	const value = adscodec.GroupValueByHandle
	conn := to(newTap(t, address, once(swap(value, silent), value)).address)
	tried{7, "0 accepted, 0 refused, 1 unknown, 2 not sent\n", []string{"sum", "write", "Main.x=5", "Main.x=6", "Main.x=7", "--yes", "--single-requests"}}.run(t, conn)
	if b, err := s.Value("Main.x"); err != nil || !bytes.Equal(b, []byte{1, 0}) {
		t.Errorf("%x, %v", b, err)
	}
}

// A signal between the items: the outcome of each, and the exit code of a signal.
func TestSingleRequestsInterrupted(t *testing.T) {
	_, address := refusing(t)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	nth := dropNth(adscodec.GroupValueByHandle, 2)
	conn := to(newTap(t, address, func(b []byte) []byte {
		if b = nth(b); b == nil {
			cancel()
		}
		return b
	}).address)
	var out, errOut bytes.Buffer
	code := Run(ctx, append([]string{"sum", "write", "Main.x=5", "Main.x=6", "Main.x=7", "--yes", "--single-requests", "--timeout", "1m"}, conn...), &out, &errOut)
	if code != errs.ExitInterrupted || !strings.Contains(out.String(), "1 accepted, 0 refused, 1 unknown, 1 not sent\n") {
		t.Errorf("exit %d, %s%s", code, &out, &errOut)
	}
}

// dropNth drops the nth request with an index group.
func dropNth(group uint32, n int) func([]byte) []byte {
	return func(b []byte) []byte {
		if bytes.Contains(b, le(group)) {
			if n--; n == 0 {
				return nil
			}
		}
		return b
	}
}

// Files from before the simulator had VARIANT: the bytes of the symbol, or an own type.
func TestServeOldVariant(t *testing.T) {
	for want, config := range map[string]string{
		"Main.v = 0x0100000000002c42 (VARIANT)\n": `{"symbols": [{"name": "Main.v", "type": "VARIANT", "hex": "0100000000002c42"}]}`,
		"Main.v = {\"a\": 5} (VARIANT)\n":         `{"types": [{"name": "VARIANT", "members": [{"name": "a", "type": "INT"}]}], "symbols": [{"name": "Main.v", "type": "VARIANT", "value": {"a": 5}}]}`,
	} {
		tried{0, want, []string{"read", "Main.v"}}.run(t, configured(t, config))
	}
}

// An empty text is a value, and no text is none.
func TestServeEmptyText(t *testing.T) {
	conn := configured(t, `{"symbols": [
    {"name": "Main.v", "type": "VARIANT", "variantType": "STRING(5)", "value": "", "writable": true},
    {"name": "Main.list", "type": "VARIANT", "variantType": "STRING(5)[]", "value": ["", "a"]},
    {"name": "Main.none", "type": "VARIANT"},
    {"name": "Main.n", "type": "INT", "value": ""}
  ]}`, "--symbol", "Main.s:STRING(5)=")
	const all = "Main.v = \"\" (VARIANT of STRING(5))\nMain.list = [\"\", \"a\"] (VARIANT of STRING(5)[])\nMain.none = empty (VARIANTTYPE)\nMain.n = 0 (INT)\nMain.s = \"\" (STRING(5))\n"
	tried{0, all, []string{"read", "Main.v", "Main.list", "Main.none", "Main.n", "Main.s"}}.run(t, conn)
	tried{0, `"hex": "000000000000"`, []string{"read", "Main.v", "--format=json"}}.run(t, conn)
	tried{0, "wrote Main.v = \"\" (VARIANT of STRING(5))", []string{"write", "Main.v", "", "--type", "STRING(5)", "--yes"}}.run(t, conn)
}

// The bytes of a VARIANT are those that the device sent: behind the end of a text there can
// be anything, and nothing that encodes the text again has it.
func TestVariantBytes(t *testing.T) {
	for _, length := range []int{5, 4066, 4071, 4072, 9000} { // up to 4071, all of it is in the first answer
		text := append([]byte("a\x00left \xe9 over"), bytes.Repeat([]byte{0x5a}, length)...)[:length+1]
		raw := append(le(0x18071995), 0, 0, 0, 0, 0, 0, 0, 1)
		raw = binary.BigEndian.AppendUint32(raw, uint32(length))
		raw = append(append(append(raw, le(uint32(length+1))...), 0, 0, 30, 0), text...)
		raw = append(raw, make([]byte, 8)...)
		s, address := counting(t)
		if err := errors.Join(s.AddTypes(adscodec.DataType{Name: adscodec.VariantType, DataType: 65, Size: 24}),
			s.AddSymbol(server.Symbol{Name: "Main.vv", Type: adscodec.VariantType}),
			s.AddSymbol(server.Symbol{Name: "Main.raw", Type: "raw", Size: len(raw), Data: raw})); err != nil {
			t.Fatal(err)
		}
		conn := to(newTap(t, address, func(b []byte) []byte { return bytes.ReplaceAll(b, []byte("Main.vv$"), []byte("Main.raw")) }).address)
		code, out, errOut := run(t, append(conn, "read", "Main.vv", "--format=json")...)
		if code != 0 || !strings.Contains(out, `"value": "a"`) || !strings.Contains(out, `"hex": "`+hex.EncodeToString(text)+`"`) {
			t.Errorf("STRING(%d): exit %d, %.500s\n%s", length, code, out, errOut)
		}
	}
}

// Each request for the value of a VARIANT can fail, and the program can change meanwhile.
func TestVariantReadFails(t *testing.T) {
	t.Parallel()
	s, address := counting(t)
	if err := errors.Join(s.AddTypes(adscodec.DataType{Name: adscodec.VariantType, DataType: 65, Size: 24}),
		s.AddSymbol(server.Symbol{Name: "Main.vv", Type: adscodec.VariantType}),
		s.SetVariant("Main.vv", adscodec.Variant{Type: "STRING(9000)", Value: "h\u00e9"})); err != nil {
		t.Fatal(err)
	}
	read := []string{"read", "Main.vv", "--timeout", "500ms"}
	tried{0, "Main.vv = \"h\u00e9\" (VARIANT of STRING(9000))", read}.run(t, to(address))
	value := func(n int, then func()) func([]byte) []byte {
		return func(b []byte) []byte {
			if bytes.Contains(b, []byte("Main.vv$")) {
				if n--; n == 0 {
					if then == nil {
						return nil
					}
					then()
				}
			}
			return b
		}
	}
	for n := 1; n <= 2; n++ {
		tried{5, "timeout", read}.run(t, to(newTap(t, address, value(n, nil)).address))
	}
	// The third look at the upload information is for the encoding of the text.
	const info = adscodec.GroupUploadInfo2
	seen := 0
	tried{0, "", read}.run(t, to(newTap(t, address, func(b []byte) []byte {
		if bytes.Contains(b, le(info)) {
			seen++
		}
		return b
	}).address))
	tried{5, "timeout", read}.run(t, to(newTap(t, address, dropNth(info, seen)).address))
	changed := value(2, func() {
		if err := s.SetValue(counter, []byte{9, 0, 0, 0}); err != nil {
			t.Error(err)
		}
	})
	tried{6, "stale_types", append([]string{"--format=json"}, read...)}.run(t, to(newTap(t, address, changed).address))
}

// Everything that is printed counts, also what is between the elements.
func TestVariantLimit(t *testing.T) {
	types, err := adscodec.NewTypes([]adscodec.DataType{{Name: "E", Type: "INT", DataType: 2, Size: 2, Enum: []adscodec.EnumValue{{Name: "A", Value: int64(1)}}}}, adscodec.TypeLimits{})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		v     adscodec.Variant
		limit int // what the longer one of these takes
		doc   string
		text  string
	}{
		{adscodec.Variant{Type: "INT", Array: true, Value: []any{int64(7)}}, 3, "[7]", "[7]"},
		{adscodec.Variant{Type: "INT", Array: true, Value: []any{int64(7), int64(8), int64(9)}}, 9, "[7,8,9]", "[7, 8, 9]"},
		{adscodec.Variant{Type: "E", Array: true, Value: []any{int64(1), int64(1)}}, 10, "[1,1]", `["A", "A"]`},
		{adscodec.Variant{Type: "STRING(5)", Array: true, Value: []any{"\x01"}}, 10, `["\u0001"]`, `["\u0001"]`},
		{adscodec.Variant{Type: "STRING(5)", Value: "abc"}, 5, `"abc"`, `"abc"`},
	} {
		got, ok := showVariant(types, adscodec.Symbol{}, c.v, c.limit)
		if doc, _ := got.Value.(json.RawMessage); !ok || string(doc) != c.doc || got.text != c.text {
			t.Errorf("%+v: %s, %s, %t", c.v, doc, got.text, ok)
		}
		if _, ok := showVariant(types, adscodec.Symbol{}, c.v, c.limit-1); ok {
			t.Errorf("%+v fits %d bytes", c.v, c.limit-1)
		}
	}
}

func TestServeSpecialConfig(t *testing.T) {
	for want, config := range map[string]string{
		"a union needs members":                `{"types": [{"name": "U", "union": true, "base": "INT"}]}`,
		"or neither":                           `{"symbols": [{"name": "a", "type": "VARIANT", "value": 5}]}`,
		"a value with its variantType":         `{"symbols": [{"name": "a", "type": "VARIANT", "value": ""}]}`,
		"a VARIANT has a value":                `{"symbols": [{"name": "a", "type": "VARIANT", "variantType": "STRING(5)"}]}`,
		`symbol "b": `:                         `{"symbols": [{"name": "b", "type": "VARIANT", "variantType": "INT", "value": ""}]}`,
		"variantType is for a VARIANT":         `{"symbols": [{"name": "a", "type": "INT", "variantType": "INT"}]}`,
		"want input, output, retain, data":     `{"areas": [{"area": "memory", "size": 5}]}`,
		"2 bytes in hex, and a size of 1":      `{"areas": [{"area": "data", "size": 1, "hex": "0102"}]}`,
		"want bytes in hex":                    `{"areas": [{"area": "data", "size": 1, "hex": "x"}]}`,
		"an area of 0 bytes":                   `{"areas": [{"area": "data"}]}`,
		"with its variantType":                 `{"symbols": [{"name": "a", "type": "VARIANT", "variantType": "INT", "hex": "05"}]}`,
		`symbol "a": `:                         `{"symbols": [{"name": "a", "type": "VARIANT", "variantType": "INT", "value": 70000}]}`,
		"devices, or one device next to":       `{"areas": [{"area": "data", "size": 1}], "devices": [{"address": "1.1.1.1.1.1"}]}`,
		"adscodec: unsupported type: \"NOPE\"": `{"symbols": [{"name": "a", "type": "VARIANT", "variantType": "NOPE", "value": 1}]}`,
	} {
		name := filepath.Join(t.TempDir(), "device.json")
		if err := os.WriteFile(name, []byte(config), 0o600); err != nil {
			t.Fatal(err)
		}
		if code, out, errOut := run(t, "serve", "--listen", "127.0.0.1:0", "--route", route, "--config", name); code != errs.ExitInvalidInput || !strings.Contains(errOut, want) {
			t.Errorf("%s: exit %d, %s%s", want, code, out, errOut)
		}
	}
}

// A device that tells less than the simulator does.
func TestSpecialUnknown(t *testing.T) {
	t.Parallel()
	s, address := counting(t)
	variant := adscodec.DataType{Name: adscodec.VariantType, DataType: 65, Size: 24}
	raw := make([]byte, 32) // a value of a type with a GUID that nothing has
	raw[0], raw[16] = 0x77, 8
	if err := errors.Join(s.AddTypes(variant),
		s.AddSymbol(server.Symbol{Name: "Main.vv", Type: variant.Name, Writable: true}),
		s.AddSymbol(server.Symbol{Name: "Main.raw", Type: "ARRAY [0..31] OF BYTE", Size: 32, Data: raw})); err != nil {
		t.Fatal(err)
	}
	through := func(edit func([]byte) []byte) []string { return to(newTap(t, address, edit).address) }
	tried{0, "the value of the VARIANT cannot be shown", []string{"read", "Main.vv"}}.run(t, through(func(b []byte) []byte {
		return bytes.ReplaceAll(b, []byte("Main.vv$"), []byte("Main.raw"))
	}))
	tried{5, "timeout", []string{"read", "Main.vv", "--timeout", "300ms"}}.run(t, through(func(b []byte) []byte {
		if bytes.Contains(b, []byte("Main.vv$")) {
			return nil
		}
		return b
	}))
	// The device has the symbol, and no value with a type for it: its bytes, and those before it.
	for _, name := range []string{"Main.no$", "Main.x\x00\x00"} {
		for _, want := range []string{"Main.x = 1 (INT)\n", "Main.vv = 0x0000", "the value of the VARIANT cannot be shown"} {
			tried{0, want, []string{"read", "Main.x", "Main.vv"}}.run(t, through(func(b []byte) []byte {
				return bytes.ReplaceAll(b, []byte("Main.vv$"), []byte(name))
			}))
		}
	}
	tried{8, "a type that the device describes with a GUID", []string{"write", "Main.vv", "Old", "--type", "E_State", "--yes"}}.run(t, to(address))

	untyped := through(swap(adscodec.GroupInfoByNameEx, r701))
	tried{8, "does not tell the type of Main.x", []string{"write", "Main.x", "5", "--yes"}}.run(t, untyped)

	// An address of two bytes, of which the device sends one.
	short := func(b []byte) []byte {
		at := append(append(le(adscodec.GroupMemory), le(0)...), le(2)...)
		return bytes.ReplaceAll(b, at, append(at[:8:8], le(1)...))
	}
	tried{6, "%MW0 has 2 bytes, the device sent 1", []string{"read", "%MW0"}}.run(t, through(short))
	tried{7, "%MW0: it has 2 bytes, the device sent 1", []string{"sum", "read", "%MW0", "--single-requests"}}.run(t, through(short))
}

// A value of 4 bytes for each element, which takes more than 16 MiB as JSON. The limits
// of the time are long, since the size is what is tested: with the race detector and coverage
// the command takes half a minute on a slow computer.
func TestVariantTooLarge(t *testing.T) {
	t.Parallel()
	const elements = 50000
	a, b := strings.Repeat("a", 200), strings.Repeat("b", 200)
	s, address := counting(t)
	list := make([]any, elements)
	for i := range list {
		list[i] = map[string]any{a: int64(1), b: int64(1)}
	}
	if err := errors.Join(s.AddTypes(adscodec.DataType{Name: adscodec.VariantType, DataType: 65, Size: 24},
		adscodec.DataType{Name: "ST_Name", DataType: 65, Size: 4, Flags: adscodec.TypeFlagGUID, GUID: adscodec.GUID{1},
			Members: []adscodec.DataType{{Name: a, Type: "INT", DataType: 2, Size: 2}, {Name: b, Type: "INT", DataType: 2, Offset: 2, Size: 2}}}),
		s.AddSymbol(server.Symbol{Name: "Main.v", Type: adscodec.VariantType}),
		s.SetVariant("Main.v", adscodec.Variant{Type: "ST_Name", Array: true, Value: list})); err != nil {
		t.Fatal(err)
	}
	code, out, errOut := runFor(t, 5*time.Minute, append(to(address), "read", "Main.v", "--timeout=2m")...)
	if code != 0 || !strings.Contains(errOut, "warning: Main.v: the value of the VARIANT takes more than 16 MiB as JSON") {
		t.Errorf("exit %d, %.300s\n%s", code, out, errOut)
	}
}
