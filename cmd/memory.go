// SPDX-License-Identifier: MIT

package cmd

import (
	"cmp"
	"context"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/client"

	"github.com/otfabric/adsctl/internal/errs"
	"github.com/otfabric/adsctl/internal/output"
)

// isAddress tells whether an argument is an address of the PLC, such as %MW10, and not
// the name of a symbol: no name begins with a percent sign.
func isAddress(s string) bool { return strings.HasPrefix(s, "%") }

// addressTypes are the types of addresses that come without one.
var addressTypes = map[int]string{1: "BYTE", 2: "WORD", 4: "DWORD", 8: "LWORD"}

// parseAddress takes an address with or without a type: %MW10, %IX2.7 or %MD4:REAL.
func parseAddress(s string) (adscodec.Symbol, error) {
	text, typ, typed := strings.Cut(s, ":")
	p, err := adscodec.ParseAddress(text)
	if err != nil {
		return adscodec.Symbol{}, errs.New(errs.Usage, "usage", "%q: want an address such as %%MW10, %%IX2.7 or %%MD4:REAL", s)
	}
	if !typed {
		if typ = addressTypes[p.Size]; strings.Contains(text, ".") { // only a bit has one
			typ = "BOOL"
		}
	}
	n, err := adscodec.SizeOf(typ)
	if err != nil {
		return adscodec.Symbol{}, errs.New(errs.Unsupported, "unsupported_type", "%s: %w: an address takes an elementary type", s, err)
	}
	if n != p.Size {
		return adscodec.Symbol{}, errs.New(errs.Usage, "usage", "%s: %s has %d bytes, the address has %d", s, typ, n, p.Size)
	}
	return adscodec.Symbol{Name: strings.ToUpper(text), Group: p.Group, Offset: p.Offset, Size: uint32(p.Size), Type: typ}, nil
}

// readAddress reads what is at an address.
func (a *app) readAddress(ctx context.Context, table *typeTable, text string) (value, error) {
	var b []byte
	s, err := parseAddress(text)
	if err == nil {
		b, err = table.d.Read(ctx, s.Group, s.Offset, int(s.Size))
	}
	if err != nil {
		return value{}, err
	}
	if len(b) != int(s.Size) {
		return value{}, errs.New(errs.Protocol, "invalid_answer", "%s has %d bytes, the device sent %d", s.Name, s.Size, len(b))
	}
	return table.value(ctx, s, b)
}

// checkAddresses finds a wrong address before there is a connection.
func checkAddresses(args []string) error {
	for _, arg := range args {
		if isAddress(arg) {
			if _, err := parseAddress(arg); err != nil {
				return err
			}
		}
	}
	return nil
}

// areas are the parts of the memory whose size a device tells.
var areas = []struct {
	name, letter string // the letter of its addresses, if it has one
	what         string
	group, size  uint32
	base         uint32 // the index offset of its first byte
}{
	{"memory", "M", "Memory", adscodec.GroupMemory, adscodec.GroupMemorySize, 0},
	{"input", "I", "Inputs", adscodec.GroupInput, adscodec.GroupInputSize, 0x1F400},
	{"output", "Q", "Outputs", adscodec.GroupOutput, adscodec.GroupOutputSize, 0x3E800},
	{"retain", "", "Retain data", adscodec.GroupRetain, adscodec.GroupRetainSize, 0},
	{"data", "", "Data", adscodec.GroupData, adscodec.GroupDataSize, 0},
}

type area struct {
	Name    string      `json:"name"`
	Address string      `json:"address,omitempty"` // how its addresses begin
	Group   uint32      `json:"indexGroup"`
	Size    *uint32     `json:"size,omitempty"`
	Error   *errs.Error `json:"error,omitempty"`
}

func newMemoryCmd(a *app) *cobra.Command {
	var t target
	cmd := &cobra.Command{
		Use:   "memory",
		Short: "Show how large the memory areas of a PLC are",
		Long: `Ask a PLC runtime for the size of its memory areas: the memory of %M, the inputs %I
and outputs %Q of the process image, the retain data and the data of the program.

Not every device tells each of them. The exit code is 7 then, and the error of the
device when it tells none.`,
		Example: "  adsctl memory -H 192.0.2.10 -t 192.0.2.10.1.1",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return a.connect(cmd.Context(), &t, func(ctx context.Context, _ *client.Client, d *client.Device) error {
				rows := [][]string{{"AREA", "ADDRESS", "GROUP", "BYTES"}}
				var list []area
				var first error
				failed := 0
				for _, p := range areas {
					out := area{Name: p.name, Group: p.group}
					if p.letter != "" {
						out.Address = "%" + p.letter
					}
					text := ""
					if n, err := d.AreaSize(ctx, p.size); err != nil {
						e := errs.Classify(err)
						if e.ADSError == nil {
							return err
						}
						first, out.Error, text = cmp.Or(first, err), e, output.Safe(e.Message)
						failed++
					} else {
						out.Size, text = &n, strconv.FormatUint(uint64(n), 10)
					}
					list = append(list, out)
					rows = append(rows, []string{p.what, cmp.Or(out.Address, "-"), "0x" + strconv.FormatUint(uint64(p.group), 16), text})
				}
				if failed == len(areas) {
					return first
				}
				if err := a.result("memory", output.Table(rows), struct {
					Areas []area `json:"areas"`
				}{list}); err != nil {
					return err
				}
				if failed > 0 {
					return errs.ErrPartial
				}
				return nil
			})
		},
	}
	t.flags(cmd)
	return cmd
}
