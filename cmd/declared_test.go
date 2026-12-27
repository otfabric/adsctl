// SPDX-License-Identifier: MIT

package cmd

import (
	"bytes"
	"errors"
	"strings"
	"testing"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/server"
)

// Text is shown and written in the encoding that its declaration names, by every
// command, also when only the type table has the declaration of a member.
func TestEncodingOfText(t *testing.T) {
	utf8Text := []adscodec.Attribute{{Name: "TcEncoding", Value: "UTF-8"}}
	s, address := plc(t)
	if err := errors.Join(
		s.AddTypes(adscodec.DataType{Name: "S", DataType: 65, Size: 20, Members: []adscodec.DataType{
			{Name: "text", Type: "STRING(9)", DataType: 30, Size: 10, Attributes: utf8Text, Flags: adscodec.TypeFlagAttributes},
			{Name: "plain", Type: "STRING(9)", DataType: 30, Offset: 10, Size: 10}}},
			adscodec.DataType{Name: "INT (1..5)", Type: "INT", DataType: 2, Size: 2}),
		s.AddSymbol(server.Symbol{Name: "Main.s", Type: "S", Writable: true}),
		s.AddSymbol(server.Symbol{Name: "Main.text", Type: "STRING(9)", Attributes: utf8Text, Writable: true}),
		s.AddSymbol(server.Symbol{Name: "Main.level", Type: "INT (1..5)", Data: []byte{9, 0}, Writable: true}),
		s.AddSymbol(server.Symbol{Name: "Main.plain", Type: "STRING(9)", Writable: true})); err != nil {
		t.Fatal(err)
	}
	conn := []string{"-H", address, "-t", "127.0.0.1.1.1"}
	for _, c := range []struct {
		code int
		want string
		args []string
	}{
		{0, `Main.text = "5 €"`, []string{"write", "Main.text", "5 €", "--yes"}},
		{0, `Main.text = "5 €"`, []string{"read", "Main.text"}},
		{0, `Main.s.text = "é€"`, []string{"write", "Main.s.text", "é€", "--yes"}},
		{0, `Main.s.text = "é€"`, []string{"read", "Main.s.text"}},
		{0, `Main.s.text = "é€"`, []string{"sum", "read", "Main.s.text"}},
		{0, `Main.s.text = "é€"`, []string{"watch", "Main.s.text", "--count", "1"}},
		{0, `Main.s.text = "ü€"`, []string{"sum", "write", "Main.s.text=ü€", "Main.s.plain=ü", "--yes"}},
		{0, `Main.s = {"text": "ü€", "plain": "ü"}`, []string{"read", "Main.s"}},
		{0, `Main.s.text = "ascii"`, []string{"write", "Main.s.text", "ascii", "--yes"}},
		{3, "", []string{"write", "Main.s.plain", "€", "--yes"}},
		{3, "outside", []string{"write", "Main.level", "6", "--yes"}},
		{3, "outside", []string{"sum", "write", "Main.level=0", "--yes"}},
		{0, "Main.level = 9", []string{"read", "Main.level"}},
		{0, "Main.level = 5", []string{"write", "Main.level", "5", "--yes"}},
	} {
		code, out, stderr := run(t, append(c.args, conn...)...)
		if code != c.code || !strings.Contains(out+stderr, c.want) {
			t.Errorf("%v: exit %d, %s%s; want %d with %s", c.args, code, out, stderr, c.code, c.want)
		}
	}
	for name, want := range map[string]string{"Main.text": "5 €", "Main.s": "ascii\x00\x80\xac"} { // the end of "ü€" stays behind the terminator
		if b, err := s.Value(name); err != nil || !strings.HasPrefix(string(b), strings.SplitN(want, "\x00", 2)[0]) {
			t.Errorf("%s: %q, %v", name, b, err)
		}
	}
}

// Without a type table, text is only shown when it is ASCII, and only that is written.
func TestTextWithoutTypeTable(t *testing.T) {
	s, address := plc(t)
	if err := errors.Join(
		s.AddTypes(adscodec.DataType{Name: "S", DataType: 65, Size: 10, Members: []adscodec.DataType{{Name: "text", Type: "STRING(9)", DataType: 30, Size: 10}}}),
		s.AddSymbol(server.Symbol{Name: "Main.s", Type: "S", Writable: true, Data: []byte("\xe9\x00\x00\x00\x00\x00\x00\x00\x00\x00")})); err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		code int
		want string
		args []string
	}{
		{0, "Main.s.text = 0xe9", []string{"read", "Main.s.text"}},
		{0, "Main.s.text = 0xe9", []string{"sum", "read", "Main.s.text"}},
		{6, "--hex", []string{"write", "Main.s.text", "é", "--yes"}},
		{6, "--hex", []string{"sum", "write", "Main.s.text=é", "--yes"}},
		{0, `"b"`, []string{"write", "Main.s.text", "b", "--yes"}},
		{0, `"c"`, []string{"sum", "write", "Main.s.text=c", "--yes"}},
		{0, `"c"`, []string{"read", "Main.s.text"}},
	} {
		p := newTap(t, address, swap(adscodec.GroupTypeUpload, r702))
		code, out, stderr := run(t, append(c.args, "-H", p.address, "-t", "127.0.0.1.1.1")...)
		if code != c.code || !strings.Contains(out+stderr, c.want) {
			t.Errorf("%v: exit %d, %s%s; want %d with %s", c.args, code, out, stderr, c.code, c.want)
		}
	}
}

// Nothing is shown or written when the device does not say what a symbol is part of.
func TestDeclarationRefused(t *testing.T) {
	s, address := refusing(t)
	if err := errors.Join(
		s.AddTypes(adscodec.DataType{Name: "S", DataType: 65, Size: 10, Members: []adscodec.DataType{{Name: "text", Type: "STRING(9)", DataType: 30, Size: 10}}}),
		s.AddSymbol(server.Symbol{Name: "Main.s", Type: "S", Writable: true})); err != nil {
		t.Fatal(err)
	}
	refuse := func(group, code uint32) func([]byte) []byte {
		return func(b []byte) []byte {
			if group == adscodec.GroupInfoByNameEx && bytes.Contains(b, []byte("Main.s.")) {
				return b // the symbol itself
			}
			return swap(group, code)(b)
		}
	}
	outer := refuse(adscodec.GroupInfoByNameEx, r702)
	for _, c := range []struct {
		args []string
		edit func([]byte) []byte
		want string
	}{
		{[]string{"read", "Main.s.text"}, outer, "whether something in it is an address"},
		{[]string{"read", "Main.s.text"}, all(outer, swap(adscodec.GroupReleaseHandle, r711)), "release the handle"},
		{[]string{"sum", "read", "Main.s.text"}, outer, "whether something in it is an address"},
		{[]string{"write", "Main.s.text", "é", "--yes"}, outer, "outcome: not_sent"},
		{[]string{"write", "Main.s.text", "b", "--yes"}, outer, "outcome: not_sent"},
		{[]string{"sum", "write", "Main.s.text=b", "--yes"}, outer, "outcome: not_sent"},
	} {
		p := newTap(t, address, c.edit)
		code, out, stderr := run(t, append(c.args, "-H", p.address, "-t", "127.0.0.1.1.1")...)
		if code == 0 || !strings.Contains(out+stderr, c.want) || strings.Contains(out, " = ") {
			t.Errorf("%v: exit %d, %s%s; want %s", c.args, code, out, stderr, c.want)
		}
	}
	if b, err := s.Value("Main.s"); err != nil || strings.Trim(string(b), "\x00") != "" {
		t.Errorf("wrote %q, %v", b, err)
	}
}
