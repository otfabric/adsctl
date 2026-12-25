// SPDX-License-Identifier: MIT

package cmd

import (
	"encoding/hex"
	"encoding/json"
	"strings"
	"testing"
	"unicode"

	"github.com/otfabric/go-ads/adscodec"
)

// Whatever a device sends, the text cannot control a terminal and the JSON is
// valid, with the bytes in it.
func FuzzValue(f *testing.F) {
	f.Add("Main.x", "INT", []byte{1, 2})
	f.Add("Main.s", "STRING(3)", []byte("\x1b[2\x00"))
	f.Add("Main.s\x1b[2J", "STRING(3)", []byte("\xff\x80\x81\x00"))
	f.Add("a", "REAL", []byte{0, 0, 0x80, 0x7f})
	f.Add("a", "LREAL", []byte{0, 0, 0, 0, 0, 0, 0xf8, 0x7f})
	f.Add("a\n", "ST_\u202eMotor", []byte{})
	f.Fuzz(func(t *testing.T, name, typ string, b []byte) {
		v := newValue(nil, adscodec.Symbol{Name: name, Type: typ}, b)
		if i := strings.IndexFunc(v.line(), func(r rune) bool { return !unicode.IsPrint(r) }); i >= 0 {
			t.Errorf("control character at %d of %q", i, v.line())
		}
		doc, err := json.Marshal(v)
		if err != nil {
			t.Fatal(err)
		}
		var back struct{ Hex string }
		if err := json.Unmarshal(doc, &back); err != nil || back.Hex != hex.EncodeToString(b) {
			t.Errorf("%s: %v", doc, err)
		}
	})
}
