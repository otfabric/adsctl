// SPDX-License-Identifier: MIT

package cmd

import (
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

// maxVariants bounds the values that the simulator makes for the VARIANTs in structures.
const maxVariants = 100_000

// emptyVariants gives every VARIANT in a structure or an array a value, as it has on a PLC:
// the empty one. The server has none for them, and a client could not read the structure.
// One that has a value keeps it.
func emptyVariants(s *server.Server, symbols []adscodec.Symbol, entries []adscodec.DataType, types *adscodec.Types) error {
	byName := map[string]*adscodec.DataType{}
	for i := range entries {
		byName[strings.ToUpper(entries[i].Name)] = &entries[i]
	}
	// has tells whether a type has a VARIANT with bytes in it: most have none, and may be
	// large. It leaves out what fill leaves out, so that fill counts a VARIANT for every
	// element of an array that it goes through.
	known := map[string]bool{}
	var has func(typ string) bool
	has = func(typ string) bool {
		key := strings.ToUpper(typ)
		if v, ok := known[key]; ok {
			return v
		}
		known[key] = false // a type cannot contain itself
		e := byName[key]
		v := types.IsVariant(typ) || e != nil && elements(e.Dimensions) > 0 && (e.Type != "" && has(e.Type) ||
			slices.ContainsFunc(e.Members, func(m adscodec.DataType) bool { return inBytes(m) && has(m.Type) }))
		known[key] = v
		return v
	}
	n := 0
	var fill func(name, typ string) error
	fill = func(name, typ string) error {
		e := byName[strings.ToUpper(typ)]
		switch {
		case !has(typ):
			return nil
		case types.IsVariant(typ):
			if n++; n > maxVariants {
				return errs.Invalid("more than %d VARIANTs", maxVariants)
			}
			if _, err := s.Variant(name); err == nil {
				return nil
			}
			return s.SetVariant(name, adscodec.Variant{})
		case elements(e.Dimensions) > maxVariants: // before the first of them
			return errs.Invalid("more than %d VARIANTs", maxVariants)
		case len(e.Dimensions) > 0:
			return eachElement(e.Dimensions, func(index string) error { return fill(name+"["+index+"]", e.Type) })
		case len(e.Members) == 0: // another name
			return fill(name, e.Type)
		}
		for _, m := range e.Members {
			if !inBytes(m) {
				continue
			}
			if err := fill(name+"."+m.Name, m.Type); err != nil {
				return err
			}
		}
		return nil
	}
	for _, sym := range symbols {
		if err := fill(sym.Name, sym.Type); err != nil {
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

// elements returns how many elements an array has, or maxVariants+1 for more than that. It
// is 1 for no array.
func elements(dims []adscodec.Dimension) uint64 {
	if slices.ContainsFunc(dims, func(d adscodec.Dimension) bool { return d.Length == 0 }) {
		return 0
	}
	n := uint64(1)
	for _, d := range dims {
		if n *= uint64(d.Length); n > maxVariants { // at most 32 bits more than maxVariants
			return maxVariants + 1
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
