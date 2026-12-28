// SPDX-License-Identifier: MIT

package cmd

import (
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
	"time"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/ams"

	"github.com/otfabric/adsctl/internal/errs"
	"github.com/otfabric/adsctl/internal/output"
)

// radix returns the digits of a number and their base: decimal, or hex after 0x. A leading
// zero is not octal.
func radix(s string) (string, int) {
	if len(s) > 2 && (s[:2] == "0x" || s[:2] == "0X") {
		return s[2:], 16
	}
	return s, 10
}

func notNumber(what, s string, bits int) error {
	return errs.Invalid("%s %q: want a number of at most %d bits, decimal or 0x", what, s, bits)
}

// parseUint takes decimal and 0x numbers.
func parseUint(what, s string, bits int) (uint64, error) {
	digits, base := radix(s)
	n, err := strconv.ParseUint(digits, base, bits)
	if err != nil {
		return 0, notNumber(what, s, bits)
	}
	return n, nil
}

// parseUint8, parseUint16 and parseUint32 are parseUint for a number of that many bits, in the
// type that holds them: the conversion stands next to the parsing that makes it fit.
func parseUint8(what, s string) (uint8, error) {
	digits, base := radix(s)
	n, err := strconv.ParseUint(digits, base, 8)
	if err != nil {
		return 0, notNumber(what, s, 8)
	}
	return uint8(n), nil
}

func parseUint16(what, s string) (uint16, error) {
	digits, base := radix(s)
	n, err := strconv.ParseUint(digits, base, 16)
	if err != nil {
		return 0, notNumber(what, s, 16)
	}
	return uint16(n), nil
}

func parseUint32(what, s string) (uint32, error) {
	digits, base := radix(s)
	n, err := strconv.ParseUint(digits, base, 32)
	if err != nil {
		return 0, notNumber(what, s, 32)
	}
	return uint32(n), nil
}

// parseLength takes a number of bytes. It has 31 bits, so that it is an int on every
// platform, 32-bit ones included, and a length of ADS.
func parseLength(what, s string) (uint32, error) {
	digits, base := radix(s)
	n, err := strconv.ParseUint(digits, base, 31)
	if err != nil {
		return 0, notNumber(what, s, 31)
	}
	return uint32(n), nil
}

// byteSize is the size of an elementary type, or of bytes that were compared with one, as
// the 32 bits that ADS has for a size. No such size comes near the ends; one that did would
// be the nearest end, not another number.
func byteSize(n int) uint32 { return uint32(min(uint64(max(n, 0)), math.MaxUint32)) }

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

// maxZero bounds the bytes that encodeText makes to see what a type holds.
const maxZero = 16 << 20

// encodeText converts the text of a value to the bytes of a type, for a place
// that has no symbol. For a symbol, use symbolText.
func encodeText(types *adscodec.Types, typ, s string) ([]byte, error) {
	_, b, err := parseText(types, typ, s, types.Encode)
	return b, err
}

// symbolText converts the text of a value for a symbol of a device. Every write
// to a name goes through it: it refuses an address, also when only the flags of
// the symbol tell.
func symbolText(types *adscodec.Types, symbol adscodec.Symbol, s string) (v any, b []byte, err error) {
	return parseText(types, symbol.Type, s, func(_ string, v any) ([]byte, error) { return types.EncodeSymbol(symbol, v) })
}

// parseText converts the text of a value for a type: JSON for a structure or an
// array, a name or a number for an enumeration. types can be nil: it is needed
// for types that are not elementary.
func parseText(types *adscodec.Types, typ, s string, encode func(string, any) ([]byte, error)) (v any, b []byte, err error) {
	if v, err = textValue(types, typ, s); err != nil {
		return nil, nil, err
	}
	b, err = encode(typ, v)
	switch {
	case errors.Is(err, adscodec.ErrUnsupportedType):
		return nil, nil, unsupported(err)
	case errors.Is(err, adscodec.ErrValue):
		return nil, nil, errs.Invalid("value %q for %s: %w", s, typ, err)
	}
	return v, b, err
}

// unsupported adds what to do to an error about a type that cannot be written.
func unsupported(err error) error {
	if !errors.Is(err, adscodec.ErrUnsupportedType) {
		return err
	}
	return errs.New(errs.Unsupported, "unsupported_type", "%w: write its members one by one, or give the bytes with --hex", err)
}

func textValue(types *adscodec.Types, typ, s string) (any, error) {
	size, err := types.SizeOf(typ)
	if err != nil {
		return nil, errs.New(errs.Unsupported, "unsupported_type", "%w: give the bytes with --hex", err)
	}
	if _, ok := types.Composed(adscodec.DataType{Type: typ}); ok {
		return jsonText(types, typ, s)
	}
	if size > maxZero {
		return nil, errs.New(errs.Unsupported, "limit", "%s has %d bytes", typ, size)
	}
	zero, err := types.Decode(typ, make([]byte, size))
	if err != nil {
		return nil, err
	}
	switch zero.(type) {
	case map[string]any: // a structure without members
		return jsonText(types, typ, s)
	case []byte: // Encode refuses it
		return nil, nil
	case string:
		return s, nil
	case time.Duration, time.Time:
		name, t, _ := timeTypeOf(types, typ)
		return parseTime(name, t, s)
	case bool:
		switch strings.ToLower(s) {
		case "true", "1", "on":
			return true, nil
		case "false", "0", "off":
			return false, nil
		}
		return nil, errs.Invalid("value %q: want true or false for %s", s, typ)
	case float64:
		f, err := strconv.ParseFloat(s, 64)
		if err != nil || math.IsInf(f, 0) || math.IsNaN(f) || strings.ContainsAny(s, "xX_") {
			return nil, errs.Invalid("value %q: want a decimal number for %s", s, typ)
		}
		return f, nil
	}
	if !elementary(typ) && s != "" && s[0] != '-' && (s[0] < '0' || s[0] > '9') {
		return s, nil // a name, when it is an enumeration
	}
	return integer(s, typ)
}

// integer takes what parseUint does, and negative numbers.
func integer(s, typ string) (any, error) {
	if strings.HasPrefix(s, "-") {
		n, err := strconv.ParseInt(s, 10, 64)
		if err != nil {
			return nil, errs.Invalid("value %q: want an integer for %s", s, typ)
		}
		return n, nil
	}
	return parseUint("value", s, 64)
}

// jsonText reads the JSON of a structure or an array.
func jsonText(types *adscodec.Types, typ, s string) (any, error) {
	v, err := parseJSON(s)
	if err != nil {
		return nil, err
	}
	return timesIn(types, adscodec.DataType{Type: typ}, v)
}

// value is what a symbol holds: decoded when the type is known, and always the
// bytes.
type value struct {
	Name     string `json:"name"`
	Type     string `json:"type,omitempty"`
	Value    any    `json:"value,omitempty"`
	EnumName string `json:"enumName,omitempty"`
	Hex      string `json:"hex"`

	VariantType string `json:"variantType,omitempty"` // of the value of a VARIANT

	text    string // for people
	tooLong bool   // as JSON, so there are only the bytes
}

func newValue(types *adscodec.Types, s adscodec.Symbol, b []byte) value {
	v := value{Name: s.Name, Type: s.Type, Hex: hex.EncodeToString(b)}
	d, err := types.DecodeSymbol(s, b)
	if err != nil || !v.show(types, d, maxRendered) { // the bytes only: nothing describes the type, or it is too long
		v.Value, v.text = nil, "0x"+v.Hex
	}
	return v
}

// show fills in what to print for a decoded value of v.Type. It returns false
// when there is nothing to print but the bytes, also because the JSON or the text
// takes more than limit.
func (v *value) show(types *adscodec.Types, d any, limit int) bool {
	if _, ok := d.([]byte); ok {
		return false
	}
	doc, ok := render(types, v.Type, d, false, limit)
	if v.tooLong = !ok; v.tooLong {
		return false
	}
	v.Value = json.RawMessage(doc)
	switch d := d.(type) {
	case string:
		v.text = strconv.Quote(d) // it cannot control the terminal
	case time.Duration, time.Time:
		v.text = timeText(types, v.Type, d)
	case float64:
		size, _ := types.SizeOf(v.Type) // it was decoded, so it has one
		v.text = formatFloat(d, size == 4)
	case int64, uint64:
		v.text = fmt.Sprint(d)
		if name, ok := types.EnumName(v.Type, d); ok {
			v.EnumName, v.text = name, output.Safe(name)
		}
	default:
		v.text, ok = render(types, v.Type, d, true, limit)
		v.tooLong = !ok
	}
	return !v.tooLong
}

func (v value) line() string {
	typ := v.Type
	if typ == "" {
		typ = fmt.Sprintf("%d bytes", len(v.Hex)/2)
	}
	if v.VariantType != "" {
		typ = "VARIANT of " + v.VariantType
	}
	return output.Safe(v.Name) + " = " + v.text + " (" + output.Safe(typ) + ")"
}
