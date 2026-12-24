// SPDX-License-Identifier: MIT

package cmd

import (
	"encoding/hex"
	"encoding/json"
	"fmt"
	"math"
	"strconv"
	"strings"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/ams"

	"github.com/otfabric/adsctl/internal/errs"
	"github.com/otfabric/adsctl/internal/output"
)

// parseUint takes decimal and 0x numbers. A leading zero is not octal.
func parseUint(what, s string, bits int) (uint64, error) {
	digits, base := s, 10
	if len(s) > 2 && (s[:2] == "0x" || s[:2] == "0X") {
		digits, base = s[2:], 16
	}
	n, err := strconv.ParseUint(digits, base, bits)
	if err != nil {
		return 0, errs.Invalid("%s %q: want a number of at most %d bits, decimal or 0x", what, s, bits)
	}
	return n, nil
}

// parseHex takes hex digits, with or without spaces between the bytes.
func parseHex(what, s string) ([]byte, error) {
	b, err := hex.DecodeString(strings.ReplaceAll(s, " ", ""))
	if err != nil || len(b) == 0 {
		return nil, errs.Invalid("%s %q: want bytes in hex, such as 01ff", what, s)
	}
	return b, nil
}

// parseAddr takes an AMS address; without a port it gets port.
func parseAddr(flag, s string, port uint16) (ams.Addr, error) {
	if !strings.Contains(s, ":") {
		id, err := ams.ParseNetID(s)
		if err != nil {
			return ams.Addr{}, errs.Invalid("%s: %w", flag, err)
		}
		return ams.Addr{NetID: id, Port: port}, nil
	}
	a, err := ams.ParseAddr(s)
	if err != nil {
		return a, errs.Invalid("%s: %w", flag, err)
	}
	return a, nil
}

// encodeText converts the text of a value to the bytes of a type.
func encodeText(typ, s string) ([]byte, error) {
	size, err := adscodec.SizeOf(typ)
	if err != nil {
		return nil, errs.New(errs.Unsupported, "unsupported_type", "%w: give the bytes with --hex", err)
	}
	zero, err := adscodec.DecodeValue(typ, make([]byte, size))
	if err != nil {
		return nil, err
	}
	var v any
	switch zero.(type) {
	case string:
		v = s
	case bool:
		switch strings.ToLower(s) {
		case "true", "1", "on":
			v = true
		case "false", "0", "off":
			v = false
		default:
			return nil, errs.Invalid("value %q: want true or false for %s", s, typ)
		}
	case float64:
		f, err := strconv.ParseFloat(s, 64)
		if err != nil || math.IsInf(f, 0) || math.IsNaN(f) || strings.ContainsAny(s, "xX_") {
			return nil, errs.Invalid("value %q: want a decimal number for %s", s, typ)
		}
		v = f
	default:
		if digits, ok := strings.CutPrefix(s, "-"); ok {
			n, err := strconv.ParseInt("-"+digits, 10, 64)
			if err != nil {
				return nil, errs.Invalid("value %q: want an integer for %s", s, typ)
			}
			v = n
		} else {
			if v, err = parseUint("value", s, 64); err != nil {
				return nil, err
			}
		}
	}
	b, err := adscodec.EncodeValue(typ, v)
	if err != nil {
		return nil, errs.Invalid("value %q for %s: %w", s, typ, err)
	}
	return b, nil
}

// value is what a symbol holds: decoded when the type is known, and always the
// bytes.
type value struct {
	Name  string `json:"name"`
	Type  string `json:"type,omitempty"`
	Value any    `json:"value,omitempty"`
	Hex   string `json:"hex"`
	text  string // for people
}

func newValue(s adscodec.Symbol, b []byte) value {
	v := value{Name: s.Name, Type: s.Type, Hex: hex.EncodeToString(b)}
	d, err := adscodec.DecodeValue(s.Type, b)
	if err != nil { // a structure, an array or an alias: bytes only
		v.text = "0x" + v.Hex
		return v
	}
	v.Value, v.text = d, fmt.Sprint(d)
	switch d := d.(type) {
	case string:
		v.text = strconv.Quote(d) // it cannot control the terminal
	case float64:
		bits := 64
		if len(b) == 4 {
			bits = 32 // the shortest text that gives the same REAL
		}
		v.text = strconv.FormatFloat(d, 'g', -1, bits)
		if v.Value = json.Number(v.text); math.IsInf(d, 0) || math.IsNaN(d) {
			v.Value = v.text // JSON has no number for it
		}
	}
	return v
}

func (v value) line() string {
	typ := v.Type
	if typ == "" {
		typ = fmt.Sprintf("%d bytes", len(v.Hex)/2)
	}
	return output.Safe(v.Name) + " = " + v.text + " (" + output.Safe(typ) + ")"
}
