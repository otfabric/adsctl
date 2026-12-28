// SPDX-License-Identifier: MIT

package cmd

import (
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/otfabric/go-ads/adscodec"

	"github.com/otfabric/adsctl/internal/errs"
)

const goldenKey = `Software\adsctl-golden`

func text(s string) []byte { return append([]byte(s), 0) }

// golden is what testdata/regedit/make.ps1 writes with the API of .NET, as it is over ADS.
func golden() map[string][]adscodec.RegistryValue {
	const (
		str, expand, bin, dword, multi, qword = adscodec.RegistryString, adscodec.RegistryExpandString, adscodec.RegistryBinary, adscodec.RegistryDWord, adscodec.RegistryMultiString, adscodec.RegistryQWord
	)
	long := make([]byte, 80)
	for i := range long {
		long[i] = byte(i)
	}
	return map[string][]adscodec.RegistryValue{
		goldenKey: {
			{Type: str, Data: text(`the "default" \ value`)},
			{Name: "text", Type: str, Data: text("plain")},
			{Name: "empty", Type: str, Data: text("")},
			{Name: `a "b" \c`, Type: dword, Data: []byte{0x78, 0x56, 0x34, 0x12}},
			{Name: "zero", Type: dword, Data: make([]byte, 4)},
			{Name: "all", Type: dword, Data: slices.Repeat([]byte{0xFF}, 4)},
			{Name: "qword", Type: qword, Data: []byte{0x88, 0x77, 0x66, 0x55, 0x44, 0x33, 0x22, 0x11}},
			{Name: "binary", Type: bin, Data: long},
			{Name: "no bytes", Type: bin},
			{Name: "none", Type: adscodec.RegistryNone},
			{Name: "none with bytes", Type: adscodec.RegistryNone, Data: []byte{1, 0xFF}},
			{Name: "expand", Type: expand, Data: text(`%SystemRoot%\a path that is long enough for two lines`)},
			{Name: "multi", Type: multi, Data: []byte("one\x00two and three\x00\x00")},
			{Name: "no texts", Type: multi, Data: []byte{0}},
			{Name: "; [x]", Type: str, Data: text("; no comment")},
			{Name: " = ", Type: str, Data: text(" 1=2 ")},
			{Name: "tab", Type: str, Data: text("a\tb")},
			{Name: "lines", Type: str, Data: text("a\r\n[b]\r\n\"c\"")},
		},
		goldenKey + `\sub\deep [1]`: {{Name: "n", Type: dword, Data: []byte{1, 0, 0, 0}}},
	}
}

func goldenFile(t *testing.T, name string) string {
	t.Helper()
	b, err := os.ReadFile("testdata/regedit/" + name)
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func goldenDevice(t *testing.T) registryDevice {
	t.Helper()
	d := newRegistryDevice(t, writes)
	for key, values := range golden() {
		for _, v := range values {
			if err := d.SetValue(adscodec.RegistryCurrentUser, key, v); err != nil {
				t.Fatal(err)
			}
		}
	}
	return d
}

// TestRegeditImport reads what regedit exported, in both forms of its files.
func TestRegeditImport(t *testing.T) {
	want := goldenDevice(t)
	_, expected, _ := want.run("", "registry", "export", "HKCU", "--format=json")
	for _, name := range []string{"version5.reg", "regedit4.reg", "adsctl-imported.reg", "adsctl.reg"} {
		d := newRegistryDevice(t, writes)
		code, out, errOut := d.run("", "registry", "import", "testdata/regedit/"+name, "--yes")
		if code != 0 || out != "19 of 19 changes accepted\n" || strings.Contains(errOut, `without values has no values`) != (name[0] != 'a') {
			t.Errorf("%s: exit %d, %s%s", name, code, out, errOut)
		}
		if _, got, _ := d.run("", "registry", "export", "HKCU", "--format=json"); got != expected {
			t.Errorf("%s: %s", name, got)
		}
	}
	for name, want := range map[string]string{"other-type.reg": "line 4: adscodec: value does not fit the type: registry type 5", "not-ascii.reg": "line 4: the value is no ASCII text"} {
		if code, _, errOut := refusedFile(t, name); code != errs.ExitInvalidInput || !strings.Contains(errOut, want) {
			t.Errorf("%s: exit %d, %s", name, code, errOut)
		}
	}
}

func refusedFile(t *testing.T, name string) (int, string, string) {
	t.Helper()
	return newRegistryDevice(t, writes).run("", "registry", "import", "testdata/regedit/"+name, "--yes")
}

// TestRegeditSame compares the files of adsctl and regedit.
func TestRegeditSame(t *testing.T) {
	// What regedit had after it read the file of adsctl is what .NET wrote: but for the key
	// without values, which is not in that file.
	before, err := regText([]byte(goldenFile(t, "version5.reg")))
	after, err2 := regText([]byte(goldenFile(t, "adsctl-imported.reg")))
	const empty = "[HKEY_CURRENT_USER\\" + goldenKey + "\\without values]\r\n\r\n"
	if err != nil || err2 != nil || !strings.HasSuffix(before, empty) || strings.TrimSuffix(before, empty) != after {
		t.Errorf("%v, %v\n%s", err, err2, after)
	}
	// regedit itself drops a text with ends of lines: the file of adsctl has more.
	own, err := regText([]byte(goldenFile(t, "version5-imported.reg")))
	if lost := "\"lines\"=\"a\r\r\n[b]\r\r\n\\\"c\\\"\"\r\n"; err != nil || own != strings.Replace(before, lost, "", 1) || own == before {
		t.Errorf("%v\n%s", err, own)
	}
	// Both write the same REGEDIT4 file, but for the ends of lines and texts with control characters.
	theirs := strings.TrimSuffix(goldenFile(t, "regedit4.reg"), empty)
	theirs = strings.Replace(theirs, "\"a\tb\"", "hex(1):61,00,09,00,62,00,00,00", 1)
	theirs = strings.Replace(theirs, "\"a\r\r\n[b]\r\r\n\\\"c\\\"\"", "hex(1):61,00,0d,00,0a,00,5b,00,62,00,5d,00,0d,00,0a,00,22,00,63,00,22,\\\r\n  00,00,00", 1)
	if ours := goldenFile(t, "adsctl.reg") + "\n"; ours != strings.ReplaceAll(theirs, "\r\n", "\n") {
		t.Errorf("%s\n%s", ours, theirs)
	}
}

// TestRegeditExport writes the file that make.ps1 gives to regedit.
func TestRegeditExport(t *testing.T) {
	d := goldenDevice(t)
	code, out, errOut := d.run("", "registry", "export", `HKCU\`+goldenKey)
	if code != 0 || out != goldenFile(t, "adsctl.reg") {
		t.Errorf("exit %d, %s\n%s", code, errOut, out)
	}
}
