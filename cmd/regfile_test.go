// SPDX-License-Identifier: MIT

package cmd

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/server"

	"github.com/otfabric/adsctl/internal/errs"
)

type registryDevice struct {
	fileDevice // for run, which has a stdin
	*server.Registry
}

func newRegistryDevice(t *testing.T, opts server.RegistryOptions) registryDevice {
	t.Helper()
	r, err := server.NewRegistry(opts)
	if err != nil {
		t.Fatal(err)
	}
	return registryDevice{fileDevice{t: t, conn: systemDevice(t, func(s *server.Server) error { return s.ServeRegistry(r) })}, r}
}

func (d registryDevice) set(key string, v adscodec.RegistryValue) {
	d.t.Helper()
	if err := d.SetValue(adscodec.RegistryLocalMachine, key, v); err != nil {
		d.t.Fatal(err)
	}
}

const exported = `REGEDIT4

[HKEY_LOCAL_MACHINE\A]
@="de\\fau\"lt"
"a \"b\" \\"=dword:12345678
"q"=hex(b):88,77,66,55,44,33,22,11
"none"=hex(0):
"bytes"=hex:01,ff
"path"=hex(2):25,41,25,00
"list"=hex(7):61,00,62,00,00
"lines"=hex(1):61,00,0d,00,0a,00,62,00,00,00

[HKEY_LOCAL_MACHINE\A\B]

[HKEY_LOCAL_MACHINE\A\B\C]
"n"=dword:00000001

[HKEY_LOCAL_MACHINE\A\D]
"n"=dword:00000002
`

var writes = server.RegistryOptions{Write: true, Delete: true}

func TestRegistryFile(t *testing.T) {
	from, to := newRegistryDevice(t, writes), newRegistryDevice(t, writes)
	for _, v := range []adscodec.RegistryValue{
		{Type: adscodec.RegistryString, Data: []byte("de\\fau\"lt\x00")},
		{Name: `a "b" \`, Type: adscodec.RegistryDWord, Data: []byte{0x78, 0x56, 0x34, 0x12}},
		{Name: "q", Type: adscodec.RegistryQWord, Data: []byte{0x88, 0x77, 0x66, 0x55, 0x44, 0x33, 0x22, 0x11}},
		{Name: "none", Type: adscodec.RegistryNone},
		{Name: "bytes", Type: adscodec.RegistryBinary, Data: []byte{1, 0xFF}},
		{Name: "path", Type: adscodec.RegistryExpandString, Data: []byte("%A%\x00")},
		{Name: "list", Type: adscodec.RegistryMultiString, Data: []byte("a\x00b\x00\x00")},
		{Name: "lines", Type: adscodec.RegistryString, Data: []byte("a\r\nb\x00")},
	} {
		from.set("A", v)
	}
	n := func(v byte) adscodec.RegistryValue {
		return adscodec.RegistryValue{Name: "n", Type: adscodec.RegistryDWord, Data: []byte{v, 0, 0, 0}}
	}
	from.set(`A\B\C`, n(1))
	from.set(`A\D`, n(2))
	if code, out, errOut := from.run("", "registry", "export", `HKLM\A`); code != 0 || out != exported || errOut != "" {
		t.Fatalf("exit %d, %s\n%s", code, errOut, out)
	}
	code, out, errOut := to.run(exported, "registry", "import", "-", "--yes")
	if code != 0 || out != "10 of 10 changes accepted\n" || errOut != "" {
		t.Fatalf("exit %d, %s\n%s", code, errOut, out)
	}
	if _, out, _ := to.run("", "registry", "export", "HKLM"); out != strings.Replace(exported, "\n[", "\n[HKEY_LOCAL_MACHINE]\n\n[", 1) {
		t.Error(out)
	}
	// regedit writes UTF-16, long data over several lines, and texts of two bytes for a character.
	wide := "\uFEFF" + regWide + "\r\n\r\n; a comment\r\n[HKEY_LOCAL_MACHINE\\W]\r\n\"s\"=\"x\"\r\n\"e\"=hex(2):25,00,\\\r\n  41,00,00,00\r\n\"m\"=hex(7):61,00,00,00,62,00,00,00,00,00\r\n\"o\"=hex(7):61,00,62,00,00\r\n\"b\"=hex:00,00\r\n[HKEY_LOCAL_MACHINE\\Empty]\r\n[-HKEY_LOCAL_MACHINE\\A\\D]\r\n"
	var b []byte
	for _, u := range utf16.Encode([]rune(wide)) {
		b = binary.LittleEndian.AppendUint16(b, u)
	}
	name := filepath.Join(t.TempDir(), "wide.reg")
	if err := os.WriteFile(name, b, 0o600); err != nil {
		t.Fatal(err)
	}
	tried{2, "line 12 deletes HKEY_LOCAL_MACHINE\\A\\D with everything below it", []string{"registry", "import", name, "--yes"}}.run(t, to.conn)
	code, out, errOut = to.run("", "registry", "import", name, "--yes", "--delete-keys", "--format=json")
	var doc struct {
		Result struct {
			Changes  []importedValue
			Accepted int
			NotMade  []string
		}
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil || code != 0 || !strings.Contains(errOut, "Empty has no values, and is not made") {
		t.Fatalf("exit %d, %v, %s\n%s", code, err, errOut, out)
	}
	if r := doc.Result; r.Accepted != 6 || len(r.Changes) != 6 || !slices.Equal(r.NotMade, []string{`HKEY_LOCAL_MACHINE\Empty`}) || r.Changes[5].Name != nil || *r.Changes[1].Name != "e" || r.Changes[2].Line != 8 || r.Changes[5].Outcome != errs.Accepted {
		t.Errorf("%+v", r)
	}
	tried{0, "\"s\"=\"x\"\n\"e\"=hex(2):25,41,00\n\"m\"=hex(7):61,00,62,00,00\n\"o\"=hex(7):61,00,62,00,00\n\"b\"=hex:00,00\n", []string{"registry", "export", `HKLM\W`}}.run(t, to.conn)
	tried{0, `KEY_LOCAL_MACHINE\A\D]` + "\n", []string{"registry", "export", `HKLM\A\D`}}.run(t, to.conn)
}

// Names that could not be in a file, or would change what it says.
func TestRegistryExportNames(t *testing.T) {
	computes(t)
	d := newRegistryDevice(t, writes)
	d.set("A\\x\n[HKEY_LOCAL_MACHINE\\B]", adscodec.RegistryValue{Type: adscodec.RegistryBinary})
	d.set("A", adscodec.RegistryValue{Name: "x\n\"y", Type: adscodec.RegistryBinary})
	d.set("A", adscodec.RegistryValue{Name: "z", Type: adscodec.RegistryBinary})
	code, out, errOut := d.run("", "registry", "export", `HKLM\A`)
	if code != errs.ExitPartial || out != "REGEDIT4\n\n[HKEY_LOCAL_MACHINE\\A]\n\"z\"=hex:\n" || strings.Count(errOut, "warning: left out the ") != 2 {
		t.Errorf("exit %d, %s\n%s", code, errOut, out)
	}
	tried{errs.ExitPartial, `"complete": false`, []string{"registry", "export", `HKLM\A`, "--format=json"}}.run(t, d.conn)
	for i := range 88 {
		d.set("Large", adscodec.RegistryValue{Name: strconv.Itoa(i), Type: adscodec.RegistryBinary, Data: make([]byte, 65_000)})
	}
	tried{8, "more than 16 MiB", []string{"registry", "export", `HKLM\Large`}}.run(t, d.conn)
}

func TestRegLine(t *testing.T) {
	for want, v := range map[string]adscodec.RegistryValue{"@=hex(4):01": {Type: adscodec.RegistryDWord, Data: []byte{1}}, "@=hex(5):00,01": {Type: 5, Data: []byte{0, 1}}} {
		if line, ok := regLine(v); !ok || line != want {
			t.Error(line)
		}
	}
	var text strings.Builder
	var errOut bytes.Buffer
	written := (&omissions{a: &app{errOut: &errOut}}).exportValues(&text, "K", []adscodec.RegistryValue{
		{Name: "a", Type: adscodec.RegistryString, Data: []byte("caf\xe9\x00")},
		{Name: "b", Type: adscodec.RegistryMultiString, Data: []byte("caf\xe9\x00\x00")},
		{Name: "c", Type: adscodec.RegistryExpandString, Data: []byte("a")},
		{Name: "d", Type: adscodec.RegistryString},
		{Name: "e", Type: adscodec.RegistryString, Data: []byte{0}},
	})
	if len(written) != 1 || text.String() != "\n[K]\n\"e\"=\"\"\n" || strings.Count(errOut.String(), "its text is not ASCII, or has no end") != 4 {
		t.Errorf("%+v, %s\n%s", written, &text, &errOut)
	}
}

func TestRegistryImportRefused(t *testing.T) {
	d := newRegistryDevice(t, server.RegistryOptions{Write: true})
	const key = "REGEDIT4\n[HKLM\\A]\n"
	for content, want := range map[string]string{
		"":                            "the first line is",
		"\xff\xfea":                   "the file is cut off",
		"REGEDIT4\n":                  "the file has no values",
		"REGEDIT4\n@=\"a\"":           "line 2: a value without a key",
		"REGEDIT4\n[HKLM\\A":          "line 2: \"[HKLM\\\\A\" has no end",
		"REGEDIT4\n[HKU\\A]":          "want one below a root",
		"REGEDIT4\n[HKLM]\n@=\"a\"":   "a value needs a key below the root",
		"REGEDIT4\n[-HKLM\\A]":        "too near the root",
		key + "a=\"b\"":               "want a text in quotes",
		key + "\"a\"":                 "want = and a value",
		key + "\"a":                   "has no end",
		key + "\"a\"=\"b":             "has no end",
		key + "\"a\"=\"b\"c":          "behind the text",
		key + "\"a\"=-":               "one value cannot be deleted",
		key + "\"a\"=x:1":             "of this form is not known",
		key + "\"a\"=dword:1ffffffff": "line 3: ",
		key + "\"a\"=hex(x):1":        "line 3: ",
		key + "\"a\"=hex:1":           "line 3: ",
		key + "\"a\"=hex(9):01":       "registry type 9",
		key + "\"a\"=\"\u00e9\"":      "line 3: ",
		key + "\"\u00e9\"=\"a\"":      "ASCII",
		strings.Repeat(" ", 16<<20+1): "more than 16777216 bytes",
	} {
		if code, _, errOut := d.run(content, "registry", "import", "-", "--yes", "--delete-keys"); code != errs.ExitInvalidInput || !strings.Contains(errOut, want) || !strings.Contains(errOut, "not_sent") {
			t.Errorf("%.40q: exit %d, want %q in %s", content, code, want, errOut)
		}
	}
	tried{3, "no such file", []string{"registry", "import", filepath.Join(t.TempDir(), "x"), "--yes"}}.run(t, d.conn)

	// The device refuses to delete, so what comes after it is not sent.
	const file = key + "\"a\"=\"1\"\n[-HKLM\\A\\B]\n[HKLM\\C]\n\"c\"=\"3\"\n"
	args := []string{"registry", "import", "-", "--yes", "--delete-keys", "--format=json"}
	code, out, errOut := d.run(file, args...)
	if code != errs.ExitPartial || !strings.Contains(errOut, "warning: line 4, HKLM\\A\\B: refused: ") || !strings.Contains(out, `"accepted": 1`) || strings.Count(out, `"outcome": "not_sent"`) != 1 || strings.Count(out, `"outcome": "refused"`) != 2 {
		t.Errorf("exit %d, %s\n%s", code, errOut, out)
	}
	tried{0, "NAME  TYPE  VALUE\n", []string{"registry", "list", `HKLM\C`}}.run(t, d.conn)
	if code, out, _ := d.run("REGEDIT4\n[-HKLM\\A\\B]\n"+file[9:], args...); code != errs.ExitProtocol || !strings.Contains(out, `"outcome": "refused"`) {
		t.Errorf("exit %d, %s", code, out)
	}
	var stderr bytes.Buffer
	if code := runWith(t.Context(), append(args, d.conn...), strings.NewReader(file), nil, failingWriter{}, &stderr); code != errs.ExitInternal || !strings.Contains(stderr.String(), "accepted") {
		t.Errorf("exit %d, %s", code, &stderr)
	}
}

func TestRegistryExportFails(t *testing.T) {
	t.Parallel()
	d := newRegistryDevice(t, writes)
	d.set("A", adscodec.RegistryValue{Name: "z", Type: adscodec.RegistryBinary})
	for n := 1; n <= 3; n++ { // the value, that there is no other, and the first key
		conn := append([]string{"--timeout", "3s"}, to(newTap(t, d.conn[1], dropNth(adscodec.RegistryLocalMachine.Group(), n)).address)...)
		tried{5, "timeout", []string{"registry", "export", `HKLM\A`}}.run(t, conn)
	}
}

// A name of a device with bytes that are no UTF-8 is escaped in text, and JSON stays valid.
func TestRegistryListNameNotUTF8(t *testing.T) {
	t.Parallel()
	name := []byte{0x9b, '2', 'J', 0x9d, '0', ';', 'T', 0x9c, 0xe2, 0x82}
	keys := func(_ context.Context, q server.Request) ([]byte, error) {
		if q.Offset == adscodec.OffsetRegistryKeys {
			return append(bytes.Clone(name), 0), nil
		}
		return nil, adscodec.CodeNotFound
	}
	conn := systemDevice(t, func(s *server.Server) error {
		if err := s.HandleRead(adscodec.RegistryLocalMachine.Group(), keys); err != nil {
			return err
		}
		return s.HandleChange(adscodec.RegistryLocalMachine.Group(), keys)
	})
	code, out, errOut := run(t, append([]string{"registry", "list", `HKLM\SOFTWARE`}, conn...)...)
	if code != 0 || !strings.Contains(out, `\x9b2J\x9d0;T\x9c\xe2\x82  key`+"\n") || !utf8.ValidString(out) {
		t.Errorf("exit %d, %q\n%s", code, out, errOut)
	}
	code, out, errOut = run(t, append([]string{"registry", "list", `HKLM\SOFTWARE`, "--format", "json"}, conn...)...)
	// The encoder may write the replacement character itself or its escape: decoded, it is the same.
	var got struct {
		Result struct {
			Keys []string `json:"keys"`
		} `json:"result"`
	}
	err := json.Unmarshal([]byte(out), &got)
	if code != 0 || err != nil || !utf8.ValidString(out) || !slices.Equal(got.Result.Keys, []string{"\ufffd2J\ufffd0;T\ufffd\ufffd\ufffd"}) {
		t.Errorf("exit %d, %v, %q\n%s", code, err, out, errOut)
	}
}

// The time to read a file grows with its size and not with its square, whatever is in it.
func TestParseRegTime(t *testing.T) {
	const key = "REGEDIT4\n[HKEY_LOCAL_MACHINE\\A"
	for name, file := range map[string]func(n int) string{
		"a value on many lines":     func(n int) string { return key + "]\n\"v\"=hex:" + strings.Repeat("00,\\\n", n/4) + "00\n" },
		"a key of many parts":       func(n int) string { return key + strings.Repeat(`\a`, n/2) + "]\n@=\"x\"\n" },
		"many values of a long key": func(n int) string { return key + strings.Repeat("a", n/2) + "]" + strings.Repeat("\n@=\"x\"", n/12) },
		"many keys below a key": func(n int) string {
			return key + strings.Repeat("]\n[HKLM\\A]\n[HKLM\\A\\B]\n@=\"x\"\n[HKLM\\C", n/40) + "]\n@=\"x\""
		},
	} {
		took := func(n int) time.Duration {
			b, least := []byte(file(n)), time.Hour
			for range 3 {
				least = min(least, cpu(func() {
					if all, _, err := parseReg(b); err != nil || len(all) == 0 {
						t.Errorf("%s: %d changes, %v", name, len(all), err)
					}
				}))
			}
			return least
		}
		// 64 times as much text: work that grows with the square of it takes 4096 times as long;
		// a small file can be some times faster for each byte, as it fits in the cache.
		times := 64
		if withRace {
			times = 16 // it takes ten times as long there
		}
		if small, large := took(64<<10), took(times*64<<10); large > time.Duration(8*times)*small {
			t.Errorf("%s: %v for 64 KiB and %v for %d times as much", name, small, large, times)
		}
	}
}

// A file is checked before adsctl asks for --yes, as the local file of every other command.
func TestRegistryImportChecksFirst(t *testing.T) {
	d := newRegistryDevice(t, server.RegistryOptions{Write: true})
	if code, _, errOut := d.run("REGEDIT4\n[HKLM\\A]\n\"a\"=x:1\n", "registry", "import", "-"); code != errs.ExitInvalidInput || !strings.Contains(errOut, "line 3: ") || !strings.Contains(errOut, "not_sent") {
		t.Errorf("exit %d, %s", code, errOut)
	}
	if code, _, errOut := d.run("REGEDIT4\n[HKLM\\A]\n\"a\"=\"1\"\n", "registry", "import", "-"); code != errs.ExitUsage || !strings.Contains(errOut, "add --yes") || !strings.Contains(errOut, "not_sent") {
		t.Errorf("exit %d, %s", code, errOut)
	}
	if code, out, errOut := d.run("", "registry", "list", `HKLM\A`); code != 0 || out != "NAME  TYPE  VALUE\n" {
		t.Errorf("exit %d, %s\n%s", code, errOut, out)
	}
}

// wideRegistry is a device with a chain of keys with long names, and many keys below the
// last of them. It counts the requests for those.
func wideRegistry(t *testing.T, depth, width int, leaf string) (conn []string, asked *atomic.Int64) {
	t.Helper()
	long := strings.Repeat("k", 1000)
	asked = new(atomic.Int64)
	answer := func(_ context.Context, q server.Request) ([]byte, error) {
		path := string(bytes.TrimSuffix(q.Data, []byte{0}))
		switch parts := strings.Count(path, long); {
		case strings.HasSuffix(path, leaf):
			asked.Add(1)
		case q.Offset >= adscodec.OffsetRegistryValues:
		case parts < depth && q.Offset == 0:
			return append([]byte(long), 0), nil
		case parts == depth && int(q.Offset) < width:
			return append([]byte(leaf), 0), nil
		}
		return nil, adscodec.CodeNotFound
	}
	return systemDevice(t, func(s *server.Server) error {
		if err := s.HandleRead(adscodec.RegistryLocalMachine.Group(), answer); err != nil {
			return err
		}
		return s.HandleChange(adscodec.RegistryLocalMachine.Group(), answer)
	}), asked
}

// An export does not keep more names of keys than its limit, and names only the first of
// what it leaves out.
func TestRegistryExportManyKeys(t *testing.T) {
	t.Parallel()
	conn, asked := wideRegistry(t, 20, 2000, "z") // 2000 paths of 20 kB each
	code, out, errOut := run(t, append([]string{"registry", "export", `HKLM\S`}, conn...)...)
	if code != errs.ExitUnsupported || out != "" || !strings.Contains(errOut, "more than 16 MiB of names of keys") || asked.Load() != 0 {
		t.Errorf("exit %d, %d requests for the keys, %d bytes: %.300s", code, asked.Load(), len(out), errOut)
	}
	conn, asked = wideRegistry(t, 20, 500, "z")
	if code, out, errOut := run(t, append([]string{"registry", "export", `HKLM\S`}, conn...)...); code != 0 || strings.Count(out, `\z]`) != 500 || errOut != "" || asked.Load() != 1000 {
		t.Errorf("exit %d, %d requests for the keys, %d bytes: %.300s", code, asked.Load(), len(out), errOut)
	}
	conn, asked = wideRegistry(t, 20, 2000, "\x80")
	code, out, errOut = run(t, append([]string{"registry", "export", `HKLM\S`}, conn...)...)
	if code != errs.ExitPartial || strings.Count(out, "\n[") != 21 || asked.Load() != 0 ||
		strings.Count(errOut, "warning: left out the key ") != 10 || !strings.Contains(errOut, `kkk\\\x80": its name`) ||
		!strings.Contains(errOut, "warning: left out 1990 more keys and values\n") || len(errOut) > 4000 {
		t.Errorf("exit %d, %d requests for the keys, %d bytes, and %d of warnings: %.600s", code, asked.Load(), len(out), len(errOut), errOut)
	}
}

// The values that an export leaves out are counted with the keys.
func TestRegistryExportManyValues(t *testing.T) {
	t.Parallel()
	d := newRegistryDevice(t, writes)
	for i := range 50 {
		d.set("A", adscodec.RegistryValue{Name: "a\n" + strconv.Itoa(i), Type: adscodec.RegistryBinary})
	}
	code, out, errOut := d.run("", "registry", "export", `HKLM\A`)
	if code != errs.ExitPartial || out != "REGEDIT4\n\n[HKEY_LOCAL_MACHINE\\A]\n" || strings.Count(errOut, "warning: left out the value ") != 10 || !strings.Contains(errOut, "warning: left out 40 more keys and values\n") {
		t.Errorf("exit %d, %s\n%s", code, errOut, out)
	}
}
