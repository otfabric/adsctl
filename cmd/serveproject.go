// SPDX-License-Identifier: MIT

package cmd

import (
	"io"
	"strings"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/server"
	"github.com/otfabric/go-ads/tmc"

	"github.com/otfabric/adsctl/internal/errs"
)

// maxProject bounds a .tmc file, as package tmc does.
const maxProject = 64 << 20

// serveProject names the .tmc file of a TwinCAT project whose types and symbols a
// device has.
type serveProject struct {
	File     string `json:"file"`
	Writable bool   `json:"writable"`
}

// project is what serve takes from a .tmc file.
type project struct {
	types   []adscodec.DataType
	symbols []adscodec.Symbol
	values  []server.Value // the start values
	left    int            // symbols that the file gives no size
	unread  int            // start values that were not understood
	file    *tmc.File
}

func readProject(name string) (*project, error) {
	f, err := openNamed(name)
	if err != nil {
		return nil, errs.Invalid("project: %w", err)
	}
	defer func() { _ = f.Close() }()
	b, err := io.ReadAll(io.LimitReader(f, maxProject+1))
	if err != nil {
		return nil, errs.Invalid("project: %w", err)
	}
	file, err := tmc.Parse(b, tmc.Options{})
	if err != nil {
		return nil, errs.Invalid("project %s: %w", name, err)
	}
	p := &project{types: file.Types, file: file}
	without := map[string]bool{}
	for _, m := range file.Modules {
		for _, s := range m.Symbols {
			if s.Size == 0 {
				p.left++
				without[s.Name] = true
				continue
			}
			p.symbols = append(p.symbols, s)
		}
	}
	starts, unused, err := file.StartValues(0)
	if err != nil {
		return nil, errs.Invalid("project %s: %w", name, err)
	}
	p.unread = len(unused)
	for _, v := range starts {
		if !without[v.Name] {
			p.values = append(p.values, server.Value{Name: v.Name, Data: v.Data})
		}
	}
	return p, nil
}

// typesWith returns the types of the project and those of the configuration. Both have an
// entry for an array that both use, and it is the same: one of them is enough.
func (p *project) typesWith(entries []adscodec.DataType) []adscodec.DataType {
	have := map[string]bool{}
	for _, t := range p.types {
		have[strings.ToUpper(t.Name)] = true
	}
	all := p.types
	for _, t := range entries {
		if !arrayType.MatchString(t.Name) || !have[strings.ToUpper(t.Name)] {
			all = append(all, t)
		}
	}
	return all
}

// setValue gives a symbol of the project the value of an entry without a type.
func (p *project) setValue(s *server.Server, types *adscodec.Types, v serveSymbol) error {
	if v.Comment != "" || v.Writable || v.VariantType != "" {
		return errs.Invalid("symbol %q: an entry without a type has only a value or hex, for a symbol of the project", v.Name)
	}
	for _, sym := range p.symbols {
		if strings.EqualFold(sym.Name, v.Name) {
			v.Type = sym.Type
			out, err := v.symbol(types)
			if err != nil {
				return err
			}
			if out.Data == nil {
				return errs.Invalid("symbol %q: no value", v.Name)
			}
			if err := s.SetValue(sym.Name, out.Data); err != nil {
				return errs.Invalid("symbol %q: %w", v.Name, err)
			}
			return nil
		}
	}
	return errs.Invalid("symbol %q: no type, and the project has no symbol with this name", v.Name)
}

// warn says what of the project the device does not have.
func (p *project) warn(a *app) {
	if p.left > 0 {
		a.warn("the project has %d symbols without a size, which are left out", p.left)
	}
	if p.unread > 0 {
		a.warn("the project has %d start values in a form that adsctl does not know: zeros are there", p.unread)
	}
}
