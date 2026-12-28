// SPDX-License-Identifier: MIT

package cmd

import (
	"context"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/client"

	"github.com/otfabric/adsctl/internal/errs"
	"github.com/otfabric/adsctl/internal/output"
)

// typeTable is the type table of a device. It is read when the first symbol
// needs it: elementary types and strings do without.
type typeTable struct {
	a       *app
	d       *client.Device
	c       *client.Client // of d, when a session makes another one
	types   *client.Types
	codec   *adscodec.Types // the same table; nil when there is none
	failed  bool
	checked time.Time
	tooLong map[string]bool // symbols that the user was warned about
	text    textStorage     // how a STRING is stored
	broken  error           // the table may be from another program than the symbols
}

func elementary(typ string) bool {
	_, err := adscodec.SizeOf(typ)
	return err == nil
}

// anyType is for load: it reads the table whatever the type is.
const anyType = ""

// declared adds to a symbol what the structure or the array around it says: that it
// is an address, or how its text is encoded. name is the one it was asked by. With
// the type table, INT16 of TwinCAT 2 becomes INT: go-ads decides that. Without it,
// the type keeps its name, which load takes for one that needs the table.
func (t *typeTable) declared(ctx context.Context, s adscodec.Symbol, name string) (adscodec.Symbol, error) {
	s.Type = t.codec.TypeOf(s)
	s, err := t.codec.Declaration(s, name, func(name string) (adscodec.Symbol, bool, error) {
		outer, err := t.d.Symbol(ctx, name)
		if errors.Is(err, adscodec.CodeSymbolNotFound) {
			return outer, false, nil // such as the name of a program
		}
		return outer, err == nil, err
	})
	if err != nil {
		err = fmt.Errorf("symbol %q: what it is part of: %w", name, err)
	}
	return s, err
}

// unclear tells that nothing says how the text of a STRING is encoded. For a member
// of a structure, the type table can.
func unclear(s adscodec.Symbol) bool {
	return s.Flags&adscodec.SymbolFlagAttributes != 0 && s.Attributes == nil && strings.HasPrefix(strings.ToUpper(s.Type), "STRING")
}

// noType is the error of a value for a symbol of which the device tells only the place.
func noType(name string) error {
	return errs.New(errs.Unsupported, "unsupported_type", "the device does not tell the type of %s: give the bytes with --hex", name)
}

func ascii(s string) bool {
	return !strings.ContainsFunc(s, func(r rune) bool { return r >= utf8.RuneSelf })
}

// load reads the table when typ needs it.
func (t *typeTable) load(ctx context.Context, typ string) error {
	if t.codec != nil || elementary(typ) {
		return nil
	}
	return t.fetch(ctx)
}

// fetch reads the table.
func (t *typeTable) fetch(ctx context.Context) error {
	types, err := t.d.Types(ctx)
	if err != nil {
		return err
	}
	codec, err := adscodec.NewTypes(types.List(), adscodec.TypeLimits{})
	if err != nil {
		return err
	}
	t.types, t.codec, t.checked, t.text = types, codec, time.Now(), notAsked
	return nil
}

// loadToShow is load for a value to show. A device without a usable table is
// no error: the value is shown as bytes then.
func (t *typeTable) loadToShow(ctx context.Context, typ string) error {
	if t.failed {
		return nil
	}
	err := t.load(ctx, typ)
	if err == nil || errors.Is(err, client.ErrStaleTypes) {
		return err
	}
	// An ADS error is an answer, also one about a timeout of the device: it has
	// no usable type table then. Without any answer the command ends.
	e := errs.Classify(err)
	if e.Unanswered() || e.Kind == errs.Interrupted {
		return err
	}
	t.failed = true
	t.a.warn("structures, arrays, enumerations and text of an unknown encoding are shown as bytes: the device gives no usable type table: %s", output.Safe(e.Message))
	return nil
}

// loadToWrite is load for a value to write.
func (t *typeTable) loadToWrite(ctx context.Context, typ string) error {
	err := t.load(ctx, typ)
	if err == nil {
		return nil
	}
	e := *errs.Classify(err)
	if e.Kind == errs.Protocol || e.Kind == errs.Unsupported || e.Answered() && e.Kind != errs.Permission {
		if !errors.Is(err, client.ErrStaleTypes) {
			e.Hint = "without the type table of the device, only the bytes can be written, with --hex"
		}
	}
	return &e
}

// symbolText is [symbolText] with the encoding of the program.
func (t *typeTable) symbolText(ctx context.Context, s adscodec.Symbol, text string) (v any, b []byte, err error) {
	types, err := t.toWrite(ctx, func(types *adscodec.Types) error { _, _, err := symbolText(types, s, text); return err })
	if err != nil {
		return nil, nil, err
	}
	return symbolText(types, s, text)
}

// check returns an error when the program of the device is no longer the one the
// table is from, as far as the device tells. It sends nothing when the table was
// not used, or was checked less than age ago.
func (t *typeTable) check(ctx context.Context, age time.Duration) error {
	if t.types == nil || time.Since(t.checked) < age {
		return nil
	}
	if err := t.types.Check(ctx); err != nil {
		return err
	}
	t.checked = time.Now()
	return nil
}

// open opens a symbol to show, and reads the table when that needs it. It returns
// the symbol as declared does. When it reads the table,
// the symbol is opened again: the program may have changed in between, and the
// handle and type of the older one do not go with the table. An error when the
// first handle is released can say so: it is in broken too, and ends the command.
func (t *typeTable) open(ctx context.Context, name string) (*client.Handle, adscodec.Symbol, error) {
	h, s, err := t.openOnce(ctx, name)
	if err != nil {
		return nil, s, err
	}
	had, typ := t.types, s.Type
	if unclear(s) && t.codec == nil {
		typ = anyType
	}
	err = t.loadToShow(ctx, typ)
	if err == nil && t.types == had {
		return h, s, nil
	}
	if err != nil {
		if changed := t.a.release(context.WithoutCancel(ctx), h); changed != nil {
			err = fmt.Errorf("symbol %q: release the first handle: %w", name, changed)
		}
		return nil, s, err
	}
	if err := h.Close(ctx); err != nil {
		t.broken = fmt.Errorf("symbol %q: release the first handle: %w", name, err)
		return nil, s, t.broken
	}
	return t.openOnce(ctx, name)
}

func (t *typeTable) openOnce(ctx context.Context, name string) (*client.Handle, adscodec.Symbol, error) {
	h, err := t.d.Open(ctx, name)
	if err != nil {
		return nil, adscodec.Symbol{}, err
	}
	s, err := t.declared(ctx, h.Symbol(), name)
	if err != nil {
		if changed := t.a.release(context.WithoutCancel(ctx), h); changed != nil {
			err = fmt.Errorf("symbol %q: release the handle: %w", name, changed)
		}
		return nil, s, err
	}
	return h, s, nil
}

// value returns what to print for a symbol. An error says that nobody knows what the
// bytes mean.
func (t *typeTable) value(ctx context.Context, s adscodec.Symbol, b []byte) (value, error) {
	types, err := t.toShow(ctx, s, b)
	if err != nil {
		return value{}, fmt.Errorf("symbol %q: %w", s.Name, err)
	}
	return t.shown(types, s, b), nil
}

// written returns what to print for bytes that the device was sent. It has no error: the
// outcome of the write is known, and nothing after it may hide that.
func (t *typeTable) written(ctx context.Context, s adscodec.Symbol, b []byte) value {
	types, err := t.toShow(ctx, s, b)
	if err != nil {
		t.noText(err)
		t.text = isUnknown
		types = t.text.with(t.codec)
	}
	return t.shown(types, s, b)
}

func (t *typeTable) shown(types *adscodec.Types, s adscodec.Symbol, b []byte) value {
	v := newValue(types, s, b)
	if v.tooLong && !t.tooLong[s.Name] {
		if t.tooLong == nil {
			t.tooLong = map[string]bool{}
		}
		t.tooLong[s.Name] = true
		t.a.warn("%s is shown as bytes: as JSON it takes more than %d MiB", output.Safe(s.Name), maxRendered>>20)
	}
	return v
}

// maxRendered bounds the JSON of one value. The names of the members come with
// every element of an array, so a few bytes can stand for a lot of it.
const maxRendered = 16 << 20

// renderer writes a decoded value as JSON, with the members of a structure in
// the order of the device.
type renderer struct {
	types *adscodec.Types
	// forPeople adds spaces and the names of enumerations, and escapes what
	// could control a terminal.
	forPeople bool
	b         []byte
	limit     int  // of b
	full      bool // it takes more than that
}

// render returns false when the text is longer than limit.
func render(types *adscodec.Types, typ string, v any, forPeople bool, limit int) (string, bool) {
	r := renderer{types: types, forPeople: forPeople, limit: limit}
	r.value(adscodec.DataType{Type: typ}, v)
	return string(r.b), !r.full
}

// renderList is render for several values of one type, as a JSON list.
func renderList(types *adscodec.Types, typ string, list []any, forPeople bool, limit int) (string, bool) {
	r := renderer{types: types, forPeople: forPeople, limit: limit}
	r.array(adscodec.DataType{Type: typ}, 1, list)
	return string(r.b), !r.full
}

// add appends s, or nothing any more once the text is too long.
func (r *renderer) add(s string) {
	if r.full = r.full || len(r.b)+len(s) > r.limit; !r.full {
		r.b = append(r.b, s...)
	}
}

func (r *renderer) next(first bool) {
	if first {
		return
	}
	r.add(",")
	r.space()
}

func (r *renderer) space() {
	if r.forPeople {
		r.add(" ")
	}
}

// value writes v, which is of the type of item: a member, or an entry with
// only a type.
func (r *renderer) value(item adscodec.DataType, v any) {
	switch v := v.(type) {
	case map[string]any:
		e, _ := r.types.Composed(item)
		r.add("{")
		first := true
		for _, m := range e.Members {
			if r.full {
				return
			}
			f, ok := v[m.Name]
			if !ok { // it has no bytes in the structure
				continue
			}
			r.next(first)
			first = false
			r.string(m.Name)
			r.add(":")
			r.space()
			r.value(m, f)
		}
		r.add("}")
	case []any:
		e, _ := r.types.Composed(item)
		r.array(adscodec.DataType{Type: e.Type}, len(e.Dimensions), v)
	case adscodec.Variant:
		r.variant(v)
	case string:
		r.string(v)
	case []byte:
		r.string("0x" + hex.EncodeToString(v))
	case float64:
		text := formatFloat(v, r.isReal(item))
		if math.IsNaN(v) || math.IsInf(v, 0) {
			r.string(text) // JSON has no number for it
			return
		}
		r.add(text)
	case time.Duration, time.Time:
		r.string(timeText(r.types, item.Type, v))
	case bool:
		r.add(strconv.FormatBool(v))
	case int64:
		if !r.enum(item, v) {
			r.add(strconv.FormatInt(v, 10))
		}
	case uint64:
		if !r.enum(item, v) {
			r.add(strconv.FormatUint(v, 10))
		}
	}
}

func (r *renderer) array(element adscodec.DataType, dimensions int, list []any) {
	r.add("[")
	for i, v := range list {
		if r.full {
			return
		}
		r.next(i == 0)
		if inner, ok := v.([]any); ok && dimensions > 1 {
			r.array(element, dimensions-1, inner)
		} else {
			r.value(element, v)
		}
	}
	r.add("]")
}

// variant writes the value of a VARIANT with its type. An empty one is null.
func (r *renderer) variant(v adscodec.Variant) {
	if v.Type == "" {
		r.add("null")
		return
	}
	name := v.Type
	if v.Array {
		name += "[]"
	}
	for i, part := range []string{"variantType", "value"} {
		r.next(i == 0)
		if i == 0 {
			r.add("{")
		}
		r.string(part)
		r.add(":")
		r.space()
		if i == 0 {
			r.string(name)
		}
	}
	if list, ok := v.Value.([]any); ok && v.Array {
		r.array(adscodec.DataType{Type: v.Type}, 1, list)
	} else {
		r.value(adscodec.DataType{Type: v.Type}, v.Value)
	}
	r.add("}")
}

func (r *renderer) enum(item adscodec.DataType, v any) bool {
	if !r.forPeople {
		return false
	}
	name, ok := r.types.EnumName(item.Type, v)
	if ok {
		r.string(name)
	}
	return ok
}

func (r *renderer) isReal(item adscodec.DataType) bool {
	n, err := r.types.SizeOf(item.Type)
	return err == nil && n == 4 || err != nil && item.Size == 4
}

func (r *renderer) string(s string) {
	var quoted strings.Builder
	e := json.NewEncoder(&quoted)
	e.SetEscapeHTML(false)
	_ = e.Encode(s) // a string has no error
	text := strings.TrimSuffix(quoted.String(), "\n")
	if !r.forPeople {
		r.add(text)
		return
	}
	for _, c := range text {
		if r.full {
			return
		}
		if unicode.IsPrint(c) {
			r.add(string(c))
			continue
		}
		for _, u := range utf16.Encode([]rune{c}) {
			r.add(`\u` + hex.EncodeToString(binary.BigEndian.AppendUint16(nil, u)))
		}
	}
}

// formatFloat returns the shortest text that gives the same REAL or LREAL.
func formatFloat(f float64, isReal bool) string {
	bits := 64
	if isReal {
		bits = 32
	}
	return strconv.FormatFloat(f, 'g', -1, bits)
}

// maxJSONDepth is more than any type that go-ads converts.
const maxJSONDepth = 100

// parseJSON reads the value of a structure or an array. A name that comes twice
// is an error: one of the two values would be lost.
func parseJSON(s string) (any, error) {
	d := json.NewDecoder(strings.NewReader(s))
	d.UseNumber()
	v, err := jsonValue(d, 0)
	if err != nil {
		if errors.Is(err, io.EOF) {
			err = errors.New("it is empty")
		}
		return nil, errs.Invalid("the value is not valid JSON: %w", err)
	}
	if _, err := d.Token(); !errors.Is(err, io.EOF) {
		return nil, errs.Invalid("the value has text after the JSON")
	}
	return v, nil
}

func jsonValue(d *json.Decoder, depth int) (any, error) {
	if depth > maxJSONDepth {
		return nil, errs.Invalid("more than %d levels", maxJSONDepth)
	}
	token, err := d.Token()
	if err != nil {
		return nil, err
	}
	switch token := token.(type) {
	case json.Number:
		return jsonNumber(token)
	case json.Delim:
		if token == '[' {
			list := []any{}
			for d.More() {
				v, err := jsonValue(d, depth+1)
				if err != nil {
					return nil, err
				}
				list = append(list, v)
			}
			_, err := d.Token()
			return list, err
		}
		fields := map[string]any{}
		for d.More() {
			key, err := d.Token()
			if err != nil {
				return nil, err
			}
			name, _ := key.(string)
			if _, ok := fields[name]; ok {
				return nil, errs.Invalid("%q comes twice", name)
			}
			if fields[name], err = jsonValue(d, depth+1); err != nil {
				return nil, err
			}
		}
		_, err := d.Token()
		return fields, err
	}
	return token, nil // a string, a boolean or nil
}

func jsonNumber(n json.Number) (any, error) {
	if i, err := n.Int64(); err == nil {
		return i, nil
	}
	if u, err := strconv.ParseUint(n.String(), 10, 64); err == nil {
		return u, nil
	}
	f, err := n.Float64()
	if err != nil {
		return nil, errs.Invalid("%s is too large", n)
	}
	return f, nil
}
