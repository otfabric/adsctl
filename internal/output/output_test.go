// SPDX-License-Identifier: MIT

package output

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestTable(t *testing.T) {
	long := strings.Repeat("\u00e4", MaxColumn+1)
	rows := [][]string{{"A", "B", "C"}, {"\u00e4\u00e4", "b", ""}, {long, "b", "c"}, {"", "", ""}, {"a", "", "c"}}
	pad := strings.Repeat(" ", MaxColumn)
	want := "A" + pad[1:] + "  B  C\n\u00e4\u00e4" + pad[2:] + "  b\n" + long + "  b  c\n\na" + pad[1:] + "     c\n"
	if got := Table(rows); got != want {
		t.Errorf("%q\nwant %q", got, want)
	}
}

func TestResultWithin(t *testing.T) {
	deep := any("x")
	for range 30 {
		deep = []any{deep, map[string]any{"a\\\"{[,:": deep == nil}, []any{}, map[string]any{}}
	}
	var b bytes.Buffer
	for _, asJSON := range []bool{false, true} {
		b.Reset()
		if err := Result(&b, asJSON, "call", "some text", deep); err != nil {
			t.Fatal(err)
		}
		want := b.String()
		size := len(want)
		b.Reset()
		if err := ResultWithin(&b, asJSON, "call", "some text", deep, size-1); !errors.Is(err, ErrTooLong) || b.Len() > 0 {
			t.Errorf("JSON %t: %v, %d bytes", asJSON, err, b.Len())
		}
		if err := ResultWithin(&b, asJSON, "call", "some text", deep, size+100); err != nil || b.String() != want {
			t.Errorf("JSON %t: %v, %d of %d bytes", asJSON, err, b.Len(), size)
		}
	}
	var unsupported *json.UnsupportedTypeError
	if err := ResultWithin(&b, true, "call", "", func() {}, 1000); !errors.As(err, &unsupported) {
		t.Error(err)
	}
}

// What a terminal could take as a command is escaped, and what is written is valid UTF-8.
func TestSafe(t *testing.T) {
	for in, want := range map[string]string{
		"":                      "",
		"Main.caf\u00e9 \u4e16": "Main.caf\u00e9 \u4e16",
		"a\x1b[2Jb":             `a\x1b[2Jb`,
		"a\r\nb\tc":             `a\r\nb\tc`,
		"\x00\x7f":              `\x00\x7f`,
		"\x9b2J":                `\x9b2J`,       // C1 controls as bytes: CSI,
		"\x9d0;T\x9c":           `\x9d0;T\x9c`,  // OSC and ST,
		"a\x85b\x90":            `a\x85b\x90`,   // NEL and DCS
		"\u009b2J":              `\u009b2J`,     // and as characters
		"\u0080\u009f":          `\u0080\u009f`, //
		"caf\xe9":               `caf\xe9`,      // Latin-1
		"\xe2\x82":              `\xe2\x82`,     // a sequence that is cut off
		"\xed\xa0\x80":          `\xed\xa0\x80`, // a surrogate
		"\xc0\xaf\xff":          `\xc0\xaf\xff`, // too long, and no UTF-8 at all
		"\u4e16\xff\u4e16":      "\u4e16" + `\xff` + "\u4e16",
		"a\u202eb\u2066":        `a\u202eb\u2066`,     // the direction of the text
		"\u200b\u200f\ufeff":    `\u200b\u200f\ufeff`, // no width
		"\u2028\u2029":          `\u2028\u2029`,       // ends of lines
		"\U000e0001":            `\U000e0001`,         // a tag
		"\ufffd":                "\ufffd",             // the character itself is none of them
	} {
		got := Safe(in)
		if got != want {
			t.Errorf("%q: got %q, want %q", in, got, want)
		}
		if !utf8.ValidString(got) {
			t.Errorf("%q: % x is not valid UTF-8", in, got)
		}
		for _, r := range got {
			if r < 0x20 || r >= 0x7F && r < 0xA0 {
				t.Errorf("%q: %q has the control character %U", in, got, r)
			}
		}
	}
}
