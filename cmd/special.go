// SPDX-License-Identifier: MIT

package cmd

import (
	"context"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/client"

	"github.com/otfabric/adsctl/internal/errs"
	"github.com/otfabric/adsctl/internal/output"
)

// inUse replaces a name that ends with [] by the elements of the array that are in use, as
// another variable of the PLC says it.
func (t *typeTable) inUse(ctx context.Context, names []string) ([]string, error) {
	var out []string
	for _, name := range names {
		array, ok := strings.CutSuffix(name, "[]")
		if !ok {
			out = append(out, name)
			continue
		}
		if t.types == nil {
			if err := t.fetch(ctx); err != nil {
				return nil, err
			}
		}
		elements, err := client.SizedElements(ctx, t.types, array)
		if err != nil {
			if errs.Classify(err).ADSError == nil || programChanged(err) {
				return nil, err
			}
			out = append(out, name) // the device refuses it: so it does when it is read
			continue
		}
		if len(elements) > maxRange {
			return nil, errs.New(errs.Unsupported, "limit", "%s has %d elements in use: name a range of at most %d", array, len(elements), maxRange)
		}
		out = append(out, elements...)
	}
	return out, nil
}

// readVariant reads the value of a VARIANT. ok is false when the device does not give one, or
// one that can be shown: then the bytes of the symbol are all there is, as for any type that
// is not known.
func (t *typeTable) readVariant(ctx context.Context, s adscodec.Symbol, name string) (v value, ok bool, err error) {
	got, err := client.ReadVariant(ctx, t.types, name)
	_, refused := errors.AsType[adscodec.ReturnCode](err)
	if refused && !programChanged(err) || errors.Is(err, adscodec.ErrMalformed) || errors.Is(err, adscodec.ErrUnsupportedType) || errors.Is(err, client.ErrLimit) {
		t.a.warn("%s: the value of the VARIANT cannot be shown: %s", output.Safe(name), output.Safe(errs.Classify(err).Message))
		return value{}, false, nil
	}
	if err != nil {
		return value{}, false, err
	}
	if v, ok = t.showVariant(ctx, s, got); !ok {
		t.a.warn("%s: the value of the VARIANT takes more than 16 MiB as JSON", output.Safe(name))
	}
	return v, ok, nil
}

// showVariant returns what to print for the value of a VARIANT, with the type that it has.
func (t *typeTable) showVariant(ctx context.Context, s adscodec.Symbol, got adscodec.Variant) (value, bool) {
	v := value{Name: s.Name, Type: s.Type, VariantType: got.Type}
	if got.Type == "" {
		v.text = "empty"
		return v, true
	}
	list := []any{got.Value}
	if got.Array {
		list, _ = got.Value.([]any) // as go-ads decodes it
		v.VariantType += "[]"
	}
	encode := func(types *adscodec.Types) error {
		var all []byte
		var errs error
		for _, e := range list {
			b, err := types.Encode(got.Type, e)
			all, errs = append(all, b...), errors.Join(errs, err)
		}
		if errs == nil {
			v.Hex = hex.EncodeToString(all)
		}
		return errs
	}
	if types, err := t.toWrite(ctx, encode); err == nil {
		_ = encode(types) // without them, there is the value
	}
	left := maxRendered
	var docs, texts []string
	for _, e := range list {
		one := value{Type: got.Type}
		if !one.show(t.codec, e, left) {
			return v, false
		}
		if got.Array { // as in any other array
			one.text, _ = render(t.codec, got.Type, e, true, left)
		}
		doc, _ := one.Value.(json.RawMessage)
		left -= max(len(doc), len(one.text))
		docs, texts, v.EnumName = append(docs, string(doc)), append(texts, one.text), one.EnumName
	}
	if v.Value, v.text = json.RawMessage(docs[0]), texts[0]; got.Array {
		v.Value, v.text, v.EnumName = json.RawMessage("["+strings.Join(docs, ",")+"]"), "["+strings.Join(texts, ", ")+"]", ""
	}
	return v, true
}

// specialWrite is a write by name that is not one of the bytes of a symbol.
type specialWrite struct {
	name, text       string
	variant          string // the type of the value for a VARIANT, with [] for several
	members, pointer bool
}

// check finds what does not go together.
func (w specialWrite) check(asHex bool) error {
	n := 0
	for _, on := range []bool{w.variant != "", w.members, w.pointer, asHex} {
		if on {
			n++
		}
	}
	switch {
	case n > 1:
		return errs.New(errs.Usage, "usage", "--type, --members, --pointer and --hex exclude each other")
	case w.pointer:
		_, err := parseUint("address", w.text, 64)
		return err
	case w.members:
		_, err := parseJSON(w.text)
		return err
	}
	return nil
}

func (w specialWrite) used() bool { return w.variant != "" || w.members || w.pointer }

func (a *app) writeSpecial(cmd *cobra.Command, t *target, w specialWrite, require bool, sent *bool) error {
	return a.connect(cmd.Context(), t, func(ctx context.Context, _ *client.Client, d *client.Device) error {
		g := &guard{a: a, d: d, require: require}
		if err := g.start(ctx); err != nil {
			return err
		}
		table := &typeTable{a: a, d: d}
		if err := table.loadToWrite(ctx, anyType); err != nil {
			return err
		}
		if err := g.same(table.types.Revision()); err != nil {
			return err
		}
		switch detection := g.revision.HasOnlineChanges; {
		case w.members:
			return a.writeMembers(ctx, table, w, detection, sent)
		case w.pointer:
			return a.writePointer(ctx, table, w, detection, sent)
		default:
			return a.writeVariant(ctx, table, w, detection, sent)
		}
	})
}

type writtenName struct {
	value
	Outcome   string `json:"outcome"`
	Detection bool   `json:"onlineChangeDetection"`
}

func (a *app) writePointer(ctx context.Context, table *typeTable, w specialWrite, detection bool, sent *bool) error {
	address, _ := parseUint("address", w.text, 64) // check has looked at it
	s, err := table.d.Symbol(ctx, w.name)
	if err != nil {
		return err
	}
	*sent = true
	if err := client.WritePointer(ctx, table.types, w.name, address); err != nil {
		return errs.Changed(err)
	}
	text := fmt.Sprintf("%#x", address)
	b := binary.LittleEndian.AppendUint64(nil, address)
	if s.Size == 4 {
		b = b[:4]
	}
	v := value{Name: s.Name, Type: s.Type, Value: address, Hex: hex.EncodeToString(b), text: text}
	return a.accepted("write", "wrote "+v.line(), writtenName{v, errs.Accepted, detection})
}

func (a *app) writeVariant(ctx context.Context, table *typeTable, w specialWrite, detection bool, sent *bool) error {
	v := adscodec.Variant{}
	v.Type, v.Array = strings.CutSuffix(w.variant, "[]")
	types, err := table.toWrite(ctx, func(types *adscodec.Types) error { _, err := variantValue(types, v, w.text); return err })
	if err == nil {
		v, err = variantValue(types, v, w.text)
	}
	if err != nil {
		return err
	}
	s, err := table.d.Symbol(ctx, w.name)
	if err != nil {
		return err
	}
	*sent = true
	if err := client.WriteVariant(ctx, table.types, w.name, v); err != nil {
		return errs.Changed(unsupportedVariant(err))
	}
	// As it is in the PLC now: with the names and numbers of its type.
	out := value{Name: s.Name, Type: s.Type, VariantType: w.variant, text: output.Safe(w.text)}
	if b, err := types.EncodeVariant(v); err == nil {
		if stored, err := types.DecodeVariant(b); err == nil {
			if shown, ok := table.showVariant(ctx, s, stored); ok {
				out = shown
			}
		}
	}
	return a.accepted("write", "wrote "+out.line(), writtenName{out, errs.Accepted, detection})
}

func unsupportedVariant(err error) error {
	if !errors.Is(err, adscodec.ErrUnsupportedType) {
		return err
	}
	e := errs.New(errs.Unsupported, "unsupported_type", "%w", err)
	e.Hint = "--type is for a VARIANT, and a type that the device describes with a GUID"
	return e
}

// variantValue converts the text of a value: with Array it is a JSON list.
func variantValue(types *adscodec.Types, v adscodec.Variant, text string) (adscodec.Variant, error) {
	convert := func(e any) (any, error) { return timesIn(types, adscodec.DataType{Type: v.Type}, e) }
	if !v.Array {
		var err error
		if v.Value, err = textValue(types, v.Type, text); err == nil {
			_, err = types.Encode(v.Type, v.Value)
		}
		return v, invalidValue(err)
	}
	doc, err := parseJSON(text)
	if err != nil {
		return v, err
	}
	list, ok := doc.([]any)
	if !ok {
		return v, errs.Invalid("want a JSON array for %s[]", v.Type)
	}
	for i := range list {
		if list[i], err = convert(list[i]); err == nil {
			_, err = types.Encode(v.Type, list[i])
		}
		if err != nil {
			return v, invalidValue(err)
		}
	}
	v.Value = list
	return v, nil
}

// invalidValue is what parseText makes of an error of go-ads.
func invalidValue(err error) error {
	if errors.Is(err, adscodec.ErrValue) {
		return errs.Invalid("%w", err)
	}
	return unsupported(err)
}

type memberWritten struct {
	Name    string      `json:"name"`
	Outcome string      `json:"outcome"`
	Error   *errs.Error `json:"error,omitempty"`
}

// writeMembers writes the members that the JSON names, and leaves the others alone.
func (a *app) writeMembers(ctx context.Context, table *typeTable, w specialWrite, detection bool, sent *bool) error {
	doc, _ := parseJSON(w.text) // check has looked at it
	s, err := table.d.Symbol(ctx, w.name)
	if err != nil {
		return err
	}
	if doc, err = timesIn(table.codec, adscodec.DataType{Type: s.Type}, doc); err != nil {
		return err
	}
	s.Name = w.name
	parts, err := table.codec.Parts(s, doc)
	if err != nil {
		return invalidValue(err)
	}
	if len(parts) == 0 {
		return errs.Invalid("the value names no member")
	}
	names, values := make([]string, len(parts)), make([]any, len(parts))
	for i, p := range parts {
		names[i], values[i] = p.Name, p.Value
	}
	*sent = true
	err = client.WriteMany(ctx, table.types, names, values)
	each := make([]error, len(parts))
	if err != nil {
		items, ok := errors.AsType[*client.ItemsError](err)
		if !ok {
			e := errs.Changed(invalidValue(err))
			if errors.Is(err, adscodec.CodeServiceNotSupported) {
				e.Hint = "the device has no sum commands: use --single-requests"
			}
			return e
		}
		each = items.Errors
	}
	out := struct {
		Name      string          `json:"name"`
		Type      string          `json:"type"`
		Detection bool            `json:"onlineChangeDetection"`
		Members   []memberWritten `json:"members"`
		counts
	}{Name: s.Name, Type: s.Type, Detection: detection}
	var lines []string
	for i, name := range names {
		m := memberWritten{Name: name}
		line := output.Safe(name) + ": "
		m.Outcome, m.Error = out.count(each[i])
		if line += m.Outcome; m.Error != nil {
			line += ": " + output.Safe(m.Error.Message)
		}
		out.Members, lines = append(out.Members, m), append(lines, line)
	}
	return out.print(a, "write", len(names), append(lines, out.String()), out)
}

// counts are the outcomes of the items of one command.
type counts struct {
	Accepted int `json:"accepted"`
	Refused  int `json:"refused"`
	Unknown  int `json:"unknown"`
	NotSent  int `json:"notSent,omitempty"` // only when they were sent one by one

	stopped bool // by a signal
}

// count returns the outcome of an item with that error, or nil, and counts it.
func (c *counts) count(err error) (outcome string, e *errs.Error) {
	outcome = errs.Accepted
	if err != nil {
		e, outcome = errs.Classify(err), errs.Changed(err).Outcome
		c.stopped = c.stopped || errors.Is(err, context.Canceled)
	}
	switch outcome {
	case errs.Accepted:
		c.Accepted++
	case errs.Refused:
		c.Refused++
	case errs.NotSent:
		c.NotSent++
	default:
		c.Unknown++
	}
	return outcome, e
}

func (c *counts) String() string {
	s := fmt.Sprintf("%d accepted, %d refused, %d unknown", c.Accepted, c.Refused, c.Unknown)
	if c.NotSent > 0 {
		s += fmt.Sprintf(", %d not sent", c.NotSent)
	}
	return s
}

// print prints the result of a command with n items. The error, also of the output, has
// what is known of all of them.
func (c *counts) print(a *app, command string, n int, lines []string, doc any) error {
	if err := a.result(command, strings.Join(lines, "\n"), doc); err != nil {
		outcome := errs.Unknown // it differs between the items
		switch n {
		case c.Accepted:
			outcome = errs.Accepted
		case c.Refused:
			outcome = errs.Refused
		}
		return errs.WithOutcome(err, outcome)
	}
	switch {
	case c.stopped:
		return errs.ErrStopped
	case c.Accepted != n:
		return errs.ErrPartial
	}
	return nil
}
