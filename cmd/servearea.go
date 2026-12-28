// SPDX-License-Identifier: MIT

package cmd

import (
	"context"
	"crypto/sha256"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/server"

	"github.com/otfabric/adsctl/internal/errs"
)

// serveArea is a part of the memory of the simulator next to its symbols.
type serveArea struct {
	Area     string `json:"area"` // a name of areas, except memory: that is where the symbols are
	Size     int    `json:"size"`
	Hex      string `json:"hex"` // the first bytes
	Writable bool   `json:"writable"`
}

func (a serveArea) add(s *server.Server) error {
	var names []string
	for _, known := range areas {
		if known.group == adscodec.GroupMemory {
			continue
		}
		names = append(names, known.name)
		if known.name != a.Area {
			continue
		}
		data := []byte{}
		if a.Hex != "" {
			var err error
			if data, err = parseHex("hex", a.Hex); err != nil {
				return err
			}
		}
		if len(data) > a.Size {
			return errs.Invalid("%d bytes in hex, and a size of %d", len(data), a.Size)
		}
		err := s.AddArea(known.group, a.Size, a.Writable)
		for i, b := range data {
			err = errors.Join(err, s.SetValueAt(adscodec.Address{Group: known.group, Offset: known.base + uint32(i), Size: 1}, []byte{b}))
		}
		return err
	}
	return errs.Invalid("want %s", strings.Join(names, ", "))
}

// findVariants marks the symbols whose value the simulator keeps with its type, and tells
// whether there are any. Those with their bytes in the file are not among them, and there are
// none when the file declares a type with that name itself.
func (d *serveDevice) findVariants() bool {
	if slices.ContainsFunc(d.Types, func(t serveType) bool { return isVariantType(t.Name) }) {
		return false
	}
	inside := func(typ string) bool {
		for m := arrayType.FindStringSubmatch(typ); m != nil; m = arrayType.FindStringSubmatch(typ) {
			typ = m[2]
		}
		return isVariantType(typ)
	}
	found := slices.ContainsFunc(d.Types, func(t serveType) bool {
		return inside(t.Base) || slices.ContainsFunc(t.Members, func(m serveMember) bool { return inside(m.Type) })
	}) || slices.ContainsFunc(d.Symbols, func(s serveSymbol) bool { return !isVariantType(s.Type) && inside(s.Type) })
	for i := range d.Symbols {
		s := &d.Symbols[i]
		s.variant = (s.Hex == "" || s.VariantType != "") && isVariantType(s.Type)
		found = found || s.variant
	}
	return found
}

func isVariantType(name string) bool {
	return strings.EqualFold(name, "VARIANT") || strings.EqualFold(name, adscodec.VariantType)
}

// maxVariants bounds the values that the simulator makes for the VARIANTs in structures, and
// maxVariantSteps the members and elements that it goes through for them.
const (
	maxVariants     = 100_000
	maxVariantSteps = 1_000_000
)

// variantWork is what giving the VARIANTs of a type a value takes: how many there are, and
// how many members and elements are gone through. Neither is counted past its limit.
type variantWork struct{ variants, steps uint64 }

// plus adds the work of so many parts.
func (w variantWork) plus(part variantWork, times uint64) variantWork {
	return variantWork{min(w.variants+part.variants*times, maxVariants+1), min(w.steps+part.steps*times, maxVariantSteps+1)}
}

// variantWalk goes through the types of a device for their VARIANTs. What a type is made of
// comes from parts only: the count before the walk and the walk follow the same parts, so
// the walk cannot take more than was counted.
type variantWalk struct {
	types *adscodec.Types
	known map[string]variantWork // by type, in capitals
}

// parts tells what an item is made of, as the type table has it with the members that a
// structure inherits: it is a VARIANT, or an array with so many elements of a type, or it
// has members with bytes in it. Anything else, such as an address, has no parts.
func (w *variantWalk) parts(item adscodec.DataType) (variant bool, array, of adscodec.DataType, members []adscodec.DataType) {
	if len(item.Dimensions) == 0 && w.types.IsVariant(item.Type) {
		return true, array, of, nil
	}
	c, ok := w.types.Composed(item)
	if ok && len(c.Dimensions) > 0 {
		return false, c, adscodec.DataType{Type: c.Type}, nil
	}
	return false, array, of, c.Members
}

// work returns what an item takes. Each type is looked at once.
func (w *variantWalk) work(item adscodec.DataType) variantWork {
	key := strings.ToUpper(item.Type)
	if known, ok := w.known[key]; ok && len(item.Dimensions) == 0 {
		return known
	}
	all := variantWork{0, 1}
	if len(item.Dimensions) == 0 {
		w.known[key] = all // a type cannot contain itself
	}
	switch variant, array, of, members := w.parts(item); {
	case variant:
		all.variants = 1
	case len(array.Dimensions) > 0:
		if each := w.work(of); each.variants > 0 {
			all = all.plus(each, elements(array.Dimensions))
		}
	default:
		for _, m := range members {
			if inBytes(m) {
				all = all.plus(w.work(m), 1)
			}
		}
	}
	if all.variants == 0 {
		all.steps = 1 // nothing in it is gone through
	}
	if len(item.Dimensions) == 0 {
		w.known[key] = all
	}
	return all
}

// fill gives the VARIANTs of an item a value. The caller has counted them.
func (w *variantWalk) fill(ctx context.Context, s *server.Server, name string, item adscodec.DataType) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	switch variant, array, of, members := w.parts(item); {
	case variant:
		if _, err := s.Variant(name); err == nil {
			return nil // it has a value
		}
		return s.SetVariant(name, adscodec.Variant{})
	case len(array.Dimensions) > 0:
		return eachElement(array.Dimensions, func(index string) error { return w.fill(ctx, s, name+"["+index+"]", of) })
	default:
		for _, m := range members {
			if !inBytes(m) || w.work(m).variants == 0 {
				continue
			}
			if err := w.fill(ctx, s, name+"."+m.Name, m); err != nil {
				return err
			}
		}
	}
	return nil
}

// emptyVariants gives every VARIANT in a structure or an array a value, as it has on a PLC:
// the empty one. The server has none for them, and a client could not read the structure.
// One that has a value keeps it. Types that others made say how much work that is, so it is
// counted from the types before any of it is done.
func emptyVariants(ctx context.Context, s *server.Server, symbols []adscodec.Symbol, types *adscodec.Types) error {
	w := variantWalk{types: types, known: map[string]variantWork{}}
	var all variantWork
	for _, sym := range symbols {
		switch all = all.plus(w.work(adscodec.DataType{Type: sym.Type}), 1); {
		case all.variants > maxVariants:
			return errs.Invalid("symbol %q: more than %d VARIANTs", sym.Name, maxVariants)
		case all.steps > maxVariantSteps:
			return errs.Invalid("symbol %q: more than %d members and elements beside VARIANTs", sym.Name, maxVariantSteps)
		}
	}
	for _, sym := range symbols {
		item := adscodec.DataType{Type: sym.Type}
		if w.work(item).variants == 0 {
			continue
		}
		if err := w.fill(ctx, s, sym.Name, item); err != nil {
			if ctx.Err() != nil {
				return ctx.Err()
			}
			return errs.Invalid("symbol %q: %w", sym.Name, err)
		}
	}
	return nil
}

// inBytes tells whether a member has bytes in its structure. A static one and a property
// have none.
func inBytes(m adscodec.DataType) bool {
	return m.Offset != adscodec.OffsetNone && m.Flags&(adscodec.TypeFlagStatic|adscodec.TypeFlagProperty) == 0
}

// elements returns how many elements an array has, or maxVariantSteps+1 for more than that.
func elements(dims []adscodec.Dimension) uint64 {
	if slices.ContainsFunc(dims, func(d adscodec.Dimension) bool { return d.Length == 0 }) {
		return 0
	}
	n := uint64(1)
	for _, d := range dims {
		if n *= uint64(d.Length); n > maxVariantSteps { // at most 32 bits more than the limit
			return maxVariantSteps + 1
		}
	}
	return n
}

// eachElement calls f with the index of every element, such as "1,2".
func eachElement(dims []adscodec.Dimension, f func(index string) error) error {
	d, rest := dims[0], dims[1:]
	for i := range int64(d.Length) {
		index := strconv.FormatInt(int64(d.Lower)+i, 10)
		one := func(more string) error { return f(index + more) }
		var err error
		if len(rest) == 0 {
			err = one("")
		} else {
			err = eachElement(rest, func(more string) error { return one("," + more) })
		}
		if err != nil {
			return err
		}
	}
	return nil
}

func (s serveSymbol) setVariant(to *server.Server, types *adscodec.Types) error {
	v := adscodec.Variant{}
	v.Type, v.Array = strings.CutSuffix(s.VariantType, "[]")
	v, err := variantValue(types, v, s.Value.text)
	if err != nil {
		return errs.Invalid("symbol %q: %w", s.Name, err)
	}
	return to.SetVariant(s.Name, v)
}

// withVariants adds what a client needs to read a VARIANT: its type, the elementary types,
// and a GUID for every type. The GUIDs are of this simulator: they come from the names.
func withVariants(entries []adscodec.DataType) []adscodec.DataType {
	for _, name := range []string{"BOOL", "BYTE", "WORD", "DWORD", "LWORD", "SINT", "USINT", "INT", "UINT", "DINT", "UDINT", "LINT", "ULINT", "REAL", "LREAL"} {
		n, _ := adscodec.SizeOf(name)
		id, _ := adscodec.DataTypeID(name)
		entries = append(entries, adscodec.DataType{Name: name, DataType: id, Size: byteSize(n)})
	}
	entries = append(entries, adscodec.DataType{Name: adscodec.VariantType, DataType: typeIDOther, Size: 24})
	call := func(typ *string) { // it by the name that clients know
		if isVariantType(*typ) {
			*typ = adscodec.VariantType
		}
	}
	for i := range entries {
		e := &entries[i]
		call(&e.Type)
		for k := range e.Members {
			call(&e.Members[k].Type)
		}
		sum := sha256.Sum256([]byte("adsctl serve " + strings.ToUpper(e.Name)))
		e.Flags |= adscodec.TypeFlagGUID
		copy(e.GUID[:], sum[:])
	}
	return entries
}
