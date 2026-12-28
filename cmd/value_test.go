// SPDX-License-Identifier: MIT

package cmd

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"
	"testing"
	"unicode"

	"github.com/otfabric/go-ads/adscodec"

	"github.com/otfabric/adsctl/internal/errs"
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

// A number is converted where it is parsed: one bit more than the type holds is refused with
// the bits in the message, and the most that fits arrives whole.
func TestParseSized(t *testing.T) {
	sized := map[int]func(string) (uint64, error){
		8:  func(s string) (uint64, error) { n, err := parseUint8("n", s); return uint64(n), err },
		16: func(s string) (uint64, error) { n, err := parseUint16("n", s); return uint64(n), err },
		31: func(s string) (uint64, error) { n, err := parseLength("n", s); return uint64(n), err },
		32: func(s string) (uint64, error) { n, err := parseUint32("n", s); return uint64(n), err },
	}
	for bits, parse := range sized {
		most := uint64(1)<<bits - 1
		for _, text := range []string{strconv.FormatUint(most, 10), "0x" + strconv.FormatUint(most, 16), "0X" + strconv.FormatUint(most, 16)} {
			if n, err := parse(text); err != nil || n != most {
				t.Errorf("%d bits, %s: %d, %v", bits, text, n, err)
			}
		}
		if n, err := parse("0"); err != nil || n != 0 {
			t.Errorf("%d bits, 0: %d, %v", bits, n, err)
		}
		want := fmt.Sprintf("want a number of at most %d bits, decimal or 0x", bits)
		for _, text := range []string{strconv.FormatUint(most+1, 10), "0x" + strconv.FormatUint(most+1, 16), "18446744073709551616", "-1", "", "0x", "1e3", "010x"} {
			n, err := parse(text)
			if n != 0 || errs.Classify(err).Kind != errs.InvalidInput || !strings.Contains(err.Error(), fmt.Sprintf("n %q: %s", text, want)) {
				t.Errorf("%d bits, %q: %d, %v", bits, text, n, err)
			}
		}
		// A leading zero is not octal.
		if n, err := parse("010"); err != nil || n != 10 {
			t.Errorf("%d bits, 010: %d, %v", bits, n, err)
		}
	}
}

func TestByteSize(t *testing.T) {
	for n, want := range map[int]uint32{0: 0, 1: 1, 8: 8, 81: 81, math.MaxInt32: math.MaxInt32, -1: 0, math.MinInt: 0} {
		if got := byteSize(n); got != want {
			t.Errorf("%d: %d, want %d", n, got, want)
		}
	}
	// More than 32 bits exists only where an int has 64.
	if n := math.MaxInt; uint64(n) > math.MaxUint32 && byteSize(n) != math.MaxUint32 {
		t.Errorf("%d: %d", n, byteSize(n))
	}
}

func TestParseIDN(t *testing.T) {
	for text, want := range map[string]uint16{"S-0-0036": 36, "s-1-0001": 1<<12 | 1, "P-0-0100": 1<<15 | 100, "P-7-4095": 0xFFFF, "S-7-4095": 0x7FFF, "0x8024": 0x8024, "65535": 0xFFFF} {
		if got, err := parseIDN(text); err != nil || got != want {
			t.Errorf("%s: %#x, %v, want %#x", text, got, err, want)
		}
	}
	for _, text := range []string{"S-8-0001", "P-0-4096", "S--1-1", "65536", "X-0-1", "S-0"} {
		if got, err := parseIDN(text); got != 0 || errs.Classify(err).Kind != errs.InvalidInput {
			t.Errorf("%s: %#x, %v", text, got, err)
		}
	}
}
