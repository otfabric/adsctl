// SPDX-License-Identifier: MIT

package output

import (
	"bytes"
	"encoding/json"
	"errors"
	"strings"
	"testing"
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
