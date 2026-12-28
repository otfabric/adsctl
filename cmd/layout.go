// SPDX-License-Identifier: MIT

package cmd

import (
	"cmp"
	"encoding/json"
	"errors"
	"math"
	"regexp"
	"slices"
	"strconv"
	"strings"

	"github.com/otfabric/go-ads/adscodec"

	"github.com/otfabric/adsctl/internal/errs"
)

// serveType is a type of the configuration file: a structure has members, an
// enumeration has values, and anything else is an alias of base.
type serveType struct {
	Name    string                 `json:"name"`
	Comment string                 `json:"comment"`
	Base    string                 `json:"base"`
	Members []serveMember          `json:"members"`
	Union   bool                   `json:"union"` // the members share their bytes
	Values  map[string]json.Number `json:"values"`
}

type serveMember struct {
	Name    string `json:"name"`
	Type    string `json:"type"`
	Comment string `json:"comment"`
}

// maxTypeSize bounds a type of the simulator.
const maxTypeSize = 16 << 20

var (
	arrayType     = regexp.MustCompile(`(?i)^ARRAY\s*\[([^\]]*)\]\s*OF\s+(.+)$`)
	dimensionText = regexp.MustCompile(`^\s*(-?\d+)\s*\.\.\s*(-?\d+)\s*$`)

	errUnknownType = errors.New("unknown type")
)

// placed is what the layout of a structure needs to know about a type.
type placed struct{ size, align, id uint32 }

// layout works out sizes and offsets the way TwinCAT 3 does by default: each
// member is aligned to its own size, and a structure to its largest member.
type layout struct {
	declared map[string]serveType
	done     map[string]placed
	busy     map[string]bool
	entries  []adscodec.DataType
}

// layoutTypes returns the type table for the declared types, and for the arrays
// that they and the symbols use. The type of a symbol may be unknown: its bytes
// come as hex then.
func layoutTypes(types []serveType, symbols []serveSymbol) ([]adscodec.DataType, error) {
	l := layout{map[string]serveType{}, map[string]placed{}, map[string]bool{}, nil}
	for _, t := range types {
		key := strings.ToUpper(t.Name)
		if _, ok := l.declared[key]; ok {
			return nil, errs.Invalid("type %q comes twice", t.Name)
		}
		if t.Name == "" || elementary(t.Name) || arrayType.MatchString(t.Name) {
			return nil, errs.Invalid("type %q: this name cannot be declared", t.Name)
		}
		l.declared[key] = t
	}
	for _, t := range types {
		if _, err := l.place(t.Name); err != nil {
			return nil, errs.Invalid("type %q: %w", t.Name, err)
		}
	}
	for _, s := range symbols {
		if _, err := l.place(s.Type); err != nil && !errors.Is(err, errUnknownType) {
			return nil, errs.Invalid("symbol %q: %w", s.Name, err)
		}
	}
	return l.entries, nil
}

func (l *layout) place(name string) (placed, error) {
	if n, err := adscodec.SizeOf(name); err == nil {
		id, err := adscodec.DataTypeID(name)
		p := placed{byteSize(n), byteSize(n), id}
		if v, _ := adscodec.DecodeValue(name, make([]byte, n)); v == "" { // a string aligns its characters
			p.align = 1
			if strings.HasPrefix(strings.ToUpper(name), "W") {
				p.align = 2
			}
		}
		return p, err
	}
	key := strings.ToUpper(name)
	if p, ok := l.done[key]; ok {
		return p, nil
	}
	if l.busy[key] {
		return placed{}, errs.Invalid("%s contains itself", name)
	}
	l.busy[key] = true
	defer delete(l.busy, key)
	var e adscodec.DataType
	var p placed
	var err error
	if t, ok := l.declared[key]; ok {
		e, p, err = l.declare(t)
	} else if m := arrayType.FindStringSubmatch(name); m != nil {
		e, p, err = l.array(m[1], m[2])
		e.Name = name
	} else if isAddressType(name) { // of a 64-bit system
		e.Name, e.Flags, p = name, typeFlagAddress, placed{8, 8, typeIDOther}
	} else if isVariantType(name) { // withVariants has its entry
		return placed{variantHeader, 8, typeIDOther}, nil
	} else {
		err = errs.New(errs.InvalidInput, "invalid_value", "%w %q", errUnknownType, name)
	}
	if err != nil {
		return placed{}, err
	}
	e.Size, e.DataType = p.size, p.id
	l.done[key], l.entries = p, append(l.entries, e)
	return p, nil
}

func (l *layout) declare(t serveType) (e adscodec.DataType, p placed, err error) {
	e = adscodec.DataType{Name: t.Name, Type: t.Base, Comment: t.Comment}
	switch {
	case len(t.Members) > 0 && (t.Base != "" || len(t.Values) > 0):
		return e, p, errs.Invalid("a structure has members only, no base and no values")
	case t.Union && len(t.Members) == 0:
		return e, p, errs.Invalid("a union needs members")
	case len(t.Members) > 0:
		return l.structure(e, t.Members, t.Union)
	case t.Base == "" && len(t.Values) == 0:
		return e, p, errs.Invalid("want members, values or a base")
	case t.Base == "":
		e.Type = "INT" // the default of IEC 61131-3 and TwinCAT
	}
	if p, err = l.place(e.Type); err != nil {
		return e, p, err
	}
	for name, n := range t.Values {
		v, err := jsonNumber(n)
		if err != nil {
			return e, p, err
		}
		if _, err := adscodec.EncodeValue(e.Type, v); err != nil {
			return e, p, errs.Invalid("%s: %w", name, err)
		}
		e.Enum = append(e.Enum, adscodec.EnumValue{Name: name, Value: v})
	}
	slices.SortFunc(e.Enum, func(a, b adscodec.EnumValue) int {
		x, _ := t.Values[a.Name].Float64()
		y, _ := t.Values[b.Name].Float64()
		return cmp.Or(cmp.Compare(x, y), cmp.Compare(a.Name, b.Name))
	})
	return e, p, nil
}

func (l *layout) structure(e adscodec.DataType, members []serveMember, union bool) (adscodec.DataType, placed, error) {
	end, size, align := uint64(0), uint32(0), uint32(1)
	up := func(n, to uint64) uint64 { return (n + to - 1) / to * to }
	names := map[string]bool{}
	for _, m := range members {
		key := strings.ToUpper(m.Name)
		if key == "" || names[key] {
			return e, placed{}, errs.Invalid("member %q has no name of its own", m.Name)
		}
		names[key] = true
		p, err := l.place(m.Type)
		if err != nil {
			return e, p, errs.Invalid("member %q: %w", m.Name, err)
		}
		at := up(end, uint64(p.align))
		if union {
			at = 0
		}
		e.Members = append(e.Members, adscodec.DataType{Name: m.Name, Type: m.Type, Comment: m.Comment, Offset: uint32(at), Size: p.size, DataType: p.id})
		end, align = max(end, at+uint64(p.size)), max(align, p.align)
		// The structure ends where its own alignment does, which is what has to fit.
		whole := up(end, uint64(align))
		if whole > maxTypeSize {
			return e, p, errs.Invalid("more than %d bytes", maxTypeSize)
		}
		size = uint32(whole)
	}
	return e, placed{size, align, typeIDOther}, nil
}

// typeFlagAddress marks a type that is an address.
const typeFlagAddress = 1 << 23

func isAddressType(name string) bool {
	name = strings.ToUpper(name)
	return strings.HasPrefix(name, "POINTER TO ") || strings.HasPrefix(name, "REFERENCE TO ")
}

// typeIDOther is the ADS data type ID of a type without one of its own.
const typeIDOther = 65

func (l *layout) array(bounds, element string) (e adscodec.DataType, p placed, err error) {
	if p, err = l.place(element); err != nil {
		return e, p, err
	}
	e.Type = element
	size, fits := uint64(p.size), p.size
	for text := range strings.SplitSeq(bounds, ",") {
		m := dimensionText.FindStringSubmatch(text)
		if m == nil {
			return e, p, errs.Invalid("array bounds %q: want lower..upper", text)
		}
		low, err1 := strconv.ParseInt(m[1], 10, 32)
		high, err2 := strconv.ParseInt(m[2], 10, 32)
		if err1 != nil || err2 != nil || high < low {
			return e, p, errs.Invalid("array bounds %q", text)
		}
		// Both bounds have 32 bits and high is not under low, so the count is 1 to 2^32.
		n := uint64(max(high-low, 0)) + 1
		if size *= n; n > math.MaxUint32 || size > maxTypeSize {
			return e, p, errs.Invalid("more than %d bytes", maxTypeSize)
		}
		fits = uint32(size)
		e.Dimensions = append(e.Dimensions, adscodec.Dimension{Lower: int32(low), Length: uint32(n)})
	}
	p.size = fits
	return e, p, nil
}
