// SPDX-License-Identifier: MIT

package cmd

import (
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/server"

	"github.com/otfabric/adsctl/internal/errs"
)

// What is printed is taken again, and so are the other ways to write it.
func TestTimes(t *testing.T) {
	types, err := adscodec.NewTypes([]adscodec.DataType{{Name: "T_Delay", Type: "TIME", DataType: 19, Size: 4}}, adscodec.TypeLimits{})
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range []struct {
		typ, want string
		same      []string
	}{
		{"TIME", "T#1h30m", []string{"t#90m", "TIME#1h30m", "1h30m", "5400s", "5400000", "0x5265C0", "T#1H30M"}},
		{"TIME", "T#0s", []string{"0", "T#0ms", "0d"}},
		{"TIME", "T#49d17h2m47s295ms", []string{"4294967295"}},
		{"T_Delay", "T#5ms", []string{"5", "5ms", "T#5ms"}},
		{"LTIME", "LTIME#1d2h3m4s5ms6us7ns", []string{"1d2h3m4s5ms6us7ns"}},
		{"LTIME", "LTIME#106751d23h47m16s854ms775us807ns", []string{"9223372036854775807", "106751d23h47m16s854ms775us807ns"}},
		{"LTIME", "9223372036854775808", nil},
		{"TOD", "TOD#15:36:55.123", []string{"TIME_OF_DAY#15:36:55.123", "15:36:55.123", "56215123"}},
		{"TIME_OF_DAY", "TOD#15:36:00", []string{"15:36", "tod#15:36:0"}},
		{"LTOD", "LTOD#23:59:59.999999999", []string{"23:59:59.999999999"}},
		{"TOD", "86400000", nil},
		{"DATE", "D#2026-12-01", []string{"DATE#2026-12-1", "2026-12-01", "1796083200"}},
		{"DATE", "1796083201", nil},
		{"LDATE", "LDATE#2026-12-01", []string{"LD#2026-12-1"}},
		{"DT", "DT#2026-12-31-15:36:55", []string{"DATE_AND_TIME#2026-12-31-15:36:55", "2026-12-31 15:36:55", "2026-12-31T15:36:55"}},
		{"DATE_AND_TIME", "DT#2026-12-31-15:36:00", []string{"2026-12-31-15:36", "2026-12-31 15:36", "2026-12-31T15:36"}},
		{"DT", "DT#1970-01-01-00:00:00", []string{"DT#1970-1-1-0:0:0"}}, // as Beckhoff writes it
		{"TOD", "TOD#00:00:00", []string{"TOD#0:0:0", "0"}},
		{"DT", "DT#2106-02-07-06:28:15", []string{"4294967295"}},
		{"LDT", "LDT#2026-12-31-15:36:55.000000001", []string{"LDATE_AND_TIME#2026-12-31-15:36:55.000000001"}},
	} {
		b, err := encodeText(types, c.typ, c.want)
		if err != nil {
			t.Errorf("%s: %v", c.want, err)
			continue
		}
		v := newValue(types, adscodec.Symbol{Name: "x", Type: c.typ}, b)
		if want := "x = " + c.want + " (" + c.typ + ")"; v.line() != want {
			t.Errorf("%q, want %q", v.line(), want)
		}
		doc, err := json.Marshal(v.Value)
		if text := strings.Trim(string(doc), `"`); err != nil || text != c.want || (len(text) == len(doc)) != (c.same == nil) {
			t.Errorf("JSON %s, %v; want %s", doc, err, c.want)
		}
		for _, s := range c.same {
			if again, err := encodeText(types, c.typ, s); err != nil || string(again) != string(b) {
				t.Errorf("%s of %q: %x, %v; want %x", c.typ, s, again, err, b)
			}
		}
	}
	for typ, texts := range map[string][]string{
		"TIME":  {"", "T#", "T#5x", "5m 3s", "30m1h", "t#5m68s", "1h60m", "1d24h", "1s1000ms", "1.5s", "LTIME#1s", "D#2026-12-01", "-5", "T#-5s", "50d", "1us", "99999999999999999999", "99999999999999999999d", "4294967296"},
		"LTIME": {"T#1s", "1us1000ns", "106752d", "106751d24h"},
		"TOD":   {"24:00", "TOD#", "TOD#15:36", "15:36:55.1234", "86400000000", "2026-12-31"},
		"DATE":  {"2026-13-01", "2026-02-30", "1969-12-31", "2026-12-31-15:36", "31-12-2026"},
		"DT":    {"2026-12-31", "DT#2026-12-31 15:36:55", "DT#2026-12-31T15:36:55", "DT#2026-12-31-15:36", "2026-12-31-15:36:55.5", "2026-12-31T15:36:55Z", "2026-12-31T15:36:55+01:00"},
		"LDT":   {"2026-12-31-15:36:55.1234567891", "2026-12-31-15:36:55,5", "2300-01-01-00:00", "1969-12-31-00:00"},
	} {
		for _, s := range texts {
			b, err := encodeText(types, typ, s)
			if e, ok := errors.AsType[*errs.Error](err); !ok || e.Kind != errs.InvalidInput {
				t.Errorf("%s of %q: %x, %v", typ, s, b, err)
			}
		}
	}
	// A type that says nothing about how to write it.
	if s := timeText(nil, "T_Unknown", 90*time.Second); s != "1m30s" {
		t.Error(s)
	}
}

// Dates and times in a structure: read, changed, and written back.
func TestTimesInStructure(t *testing.T) {
	s, address := program(t, 1)
	part := func(name, typ string, offset, size uint32) adscodec.DataType {
		return adscodec.DataType{Name: name, Type: typ, DataType: 65, Offset: offset, Size: size}
	}
	if err := errors.Join(s.AddTypes(
		adscodec.DataType{Name: "A_Steps", Type: "TIME", DataType: 19, Size: 16, Dimensions: []adscodec.Dimension{{Length: 2}, {Length: 2}}},
		adscodec.DataType{Name: "ST_Batch", DataType: 65, Size: 28, Members: []adscodec.DataType{part("at", "DT", 0, 4), part("steps", "A_Steps", 4, 16), part("text", "STRING(7)", 20, 8)}}),
		s.AddSymbol(server.Symbol{Name: "Main.batch", Type: "ST_Batch", Writable: true, Data: append(make([]byte, 20), "abc\x00\x00\x00\x00\x00"...)})); err != nil {
		t.Fatal(err)
	}
	const zero = `{"at": "DT#1970-01-01-00:00:00", "steps": [["T#0s", "T#0s"], ["T#0s", "T#0s"]], "text": "abc"}`
	if code, out, errOut := run(t, append(to(address), "read", "Main.batch")...); code != 0 || !strings.Contains(out, zero) {
		t.Errorf("exit %d, %s%s", code, out, errOut)
	}
	const next = `{"at": "DT#2026-12-31-15:36:55", "steps": [["T#1h30m", "T#5ms"], ["T#0s", "T#1d"]], "text": "1h"}`
	if code, out, errOut := run(t, append(to(address), "write", "Main.batch", strings.Replace(next, `"T#5ms"`, "5", 1), "--yes")...); code != 0 {
		t.Errorf("exit %d, %s%s", code, out, errOut)
	}
	if code, out, errOut := run(t, append(to(address), "read", "Main.batch")...); code != 0 || !strings.Contains(out, next) {
		t.Errorf("exit %d, %s%s", code, out, errOut)
	}
	for _, bad := range []string{strings.Replace(next, "T#1d", "T#1x", 1), strings.Replace(next, "DT#2026-12-31-15", "DT#2026-12-31-25", 1)} {
		if code, _, errOut := run(t, append(to(address), "write", "Main.batch", bad, "--yes")...); code != errs.ExitInvalidInput || !strings.Contains(errOut, "want ") {
			t.Errorf("exit %d, %s", code, errOut)
		}
	}
}
