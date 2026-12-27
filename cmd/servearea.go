// SPDX-License-Identifier: MIT

package cmd

import (
	"crypto/sha256"
	"errors"
	"slices"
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
	found := false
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

func (s serveSymbol) setVariant(to *server.Server, types *adscodec.Types) error {
	v := adscodec.Variant{}
	v.Type, v.Array = strings.CutSuffix(s.VariantType, "[]")
	v, err := variantValue(types, v, string(s.Value))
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
		entries = append(entries, adscodec.DataType{Name: name, DataType: id, Size: uint32(n)})
	}
	entries = append(entries, adscodec.DataType{Name: adscodec.VariantType, DataType: typeIDOther, Size: 24})
	for i := range entries {
		e := &entries[i]
		sum := sha256.Sum256([]byte("adsctl serve " + strings.ToUpper(e.Name)))
		e.Flags |= adscodec.TypeFlagGUID
		copy(e.GUID[:], sum[:])
	}
	return entries
}
