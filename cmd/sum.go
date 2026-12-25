// SPDX-License-Identifier: MIT

package cmd

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/spf13/cobra"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/client"

	"github.com/otfabric/adsctl/internal/errs"
	"github.com/otfabric/adsctl/internal/output"
)

func newSumCmd(a *app) *cobra.Command {
	cmd := group("sum", "Read or write several values with one request", `An ADS sum command is one request with several items, each with a result of its own.
Not every device has sum commands.

An item is the name of a symbol, or an index group, an offset and a type:
0x4020:0:INT.`, "  adsctl sum read Main.counter Main.speed -H 192.0.2.10 -t 192.0.2.10.1.1")
	cmd.AddCommand(newSumReadCmd(a), newSumWriteCmd(a))
	return cmd
}

// sumItem is one item of a sum command. Its place comes from the command line
// or from the symbol table of the device.
type sumItem struct {
	text   string // from the command line, without the value
	placed bool   // text is a place, not a name
	symbol adscodec.Symbol
	value  string // to write
	data   []byte
	err    error // the device does not have the symbol
}

// place takes <group>:<offset>[:<type or length>]. The name of a symbol has no
// colon.
func (i *sumItem) place() (last string, err error) {
	p := strings.SplitN(i.text, ":", 3)
	g, err := parseUint("index group", p[0], 32)
	if err != nil {
		return "", err
	}
	o, err := parseUint("index offset", p[1], 32)
	if err != nil {
		return "", err
	}
	i.placed = true
	i.symbol = adscodec.Symbol{Name: fmt.Sprintf("%#x:%#x", g, o), Group: uint32(g), Offset: uint32(o)}
	if len(p) == 3 {
		last = p[2]
	}
	return last, nil
}

func parseSumRead(arg string) (sumItem, error) {
	i := sumItem{text: arg}
	if !strings.Contains(arg, ":") {
		return i, nil
	}
	last, err := i.place()
	if err != nil {
		return i, err
	}
	if last == "" {
		return i, errs.New(errs.Usage, "usage", "%s: want group:offset:type or group:offset:length", arg)
	}
	if last[0] >= '0' && last[0] <= '9' {
		n, err := parseUint("length", last, 31)
		if err == nil && n == 0 {
			err = errs.Invalid("%s: the length is 0", arg)
		}
		i.symbol.Size = uint32(n)
		return i, err
	}
	n, err := adscodec.SizeOf(last)
	if err != nil {
		return i, errs.New(errs.Unsupported, "unsupported_type", "%s: %w: give the length in bytes", arg, err)
	}
	i.symbol.Type, i.symbol.Size = last, uint32(n)
	return i, nil
}

func parseSumWrite(arg string, asHex bool) (sumItem, error) {
	i := sumItem{}
	var ok bool
	var err error
	if i.text, i.value, ok = strings.Cut(arg, "="); !ok || i.text == "" {
		return i, errs.New(errs.Usage, "usage", "%q: want item=value", arg)
	}
	if asHex {
		if i.data, err = parseHex(i.text, i.value); err != nil {
			return i, err
		}
	}
	if !strings.Contains(i.text, ":") {
		return i, nil
	}
	if i.symbol.Type, err = i.place(); err != nil {
		return i, err
	}
	return i, nil
}

// find gets the place of a symbol. An error of the device is the error of the
// item; any other is returned.
func (i *sumItem) find(ctx context.Context, d *client.Device) error {
	if i.placed {
		return nil
	}
	s, err := d.Symbol(ctx, i.text)
	if err != nil {
		if errs.Classify(err).ADSError == nil {
			return err
		}
		i.symbol.Name, i.err = i.text, err
		return nil
	}
	i.symbol = s
	return nil
}

// resolve finds the places of the items, and calls load when one has a type
// that needs the type table. A sum command sends the places, and nothing in it
// fails when the program moved a symbol. So once the table is there, resolve
// finds all places again: table.check then covers places and types.
func resolve(ctx context.Context, table *typeTable, items []sumItem, load func(context.Context, string) error) error {
	find := func() error {
		for n := range items {
			items[n].err = nil
			if err := items[n].find(ctx, table.d); err != nil {
				return err
			}
		}
		return nil
	}
	if err := find(); err != nil || load == nil {
		return err
	}
	for _, i := range items {
		if i.placed || i.err != nil {
			continue
		}
		if err := load(ctx, i.symbol.Type); err != nil {
			return err
		}
	}
	if table.types == nil {
		return nil
	}
	return find()
}

// sumError is the error of a sum command as a whole.
func sumError(err error, n int, instead string) error {
	e := *errs.Classify(fmt.Errorf("all %d items: %w", n, err))
	if code, ok := errors.AsType[adscodec.ReturnCode](err); ok {
		switch code {
		case adscodec.CodeServiceNotSupported:
			e.Hint = "the device has no sum commands: use adsctl " + instead
		case adscodec.CodeInvalidIndexGroup:
			e.Hint = "the device has no sum commands, or it answers for all items with the error of one: adsctl " + instead + " shows which"
		default:
			e.Hint = ""
		}
	}
	return &e
}

type sumRead struct {
	Name   string  `json:"name"`
	Group  *uint32 `json:"indexGroup,omitempty"`
	Offset *uint32 `json:"indexOffset,omitempty"`
	*value
	Error *errs.Error `json:"error,omitempty"`
}

func newSumReadCmd(a *app) *cobra.Command {
	var t target
	cmd := &cobra.Command{
		Use:   "read item...",
		Short: "Read several values with one request",
		Long: `Read several values with one request (0xF080). An item is the name of a symbol,
<group>:<offset>:<type>, or <group>:<offset>:<length> for bytes in hex.

adsctl first looks up each name, with a request of its own. An item that fails does
not stop the others: every item is printed, and the exit code is 7 when any failed.`,
		Example: "  adsctl sum read Main.counter Main.speed 0x4020:8:REAL -H 192.0.2.10 -t 192.0.2.10.1.1",
		Args:    cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			items := make([]sumItem, len(args))
			for i, arg := range args {
				var err error
				if items[i], err = parseSumRead(arg); err != nil {
					return err
				}
			}
			return a.connect(cmd.Context(), &t, func(ctx context.Context, _ *client.Client, d *client.Device) error {
				table := &typeTable{a: a, d: d}
				if err := resolve(ctx, table, items, table.loadToShow); err != nil {
					return err
				}
				var requests []adscodec.ReadRequest
				for i := range items {
					if s := items[i].symbol; items[i].err == nil {
						requests = append(requests, adscodec.ReadRequest{Group: s.Group, Offset: s.Offset, Length: s.Size})
					}
				}
				results, err := d.SumRead(ctx, requests)
				if err != nil {
					return sumError(err, len(requests), "read")
				}
				if err := table.check(ctx, 0); err != nil {
					return err
				}
				out, lines, failed := []sumRead{}, []string{}, 0
				for _, i := range items {
					r := sumRead{Name: i.symbol.Name}
					if i.err == nil {
						r.Group, r.Offset = &i.symbol.Group, &i.symbol.Offset
						i.data, i.err = results[0].Data, results[0].Err()
						results = results[1:]
					}
					if i.err != nil {
						failed++
						r.Error = errs.Classify(i.err)
						lines = append(lines, output.Safe(r.Name)+": "+output.Safe(r.Error.Message))
					} else {
						v := table.value(i.symbol, i.data)
						r.value = &v
						lines = append(lines, v.line())
					}
					out = append(out, r)
				}
				if err := a.result("sum read", strings.Join(lines, "\n"), struct {
					Items  []sumRead `json:"items"`
					Failed int       `json:"failed"`
				}{out, failed}); err != nil {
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

type sumWrite struct {
	located
	Outcome string      `json:"outcome"`
	Error   *errs.Error `json:"error,omitempty"`
}

type sumWritten struct {
	Items    []sumWrite `json:"items"`
	Accepted int        `json:"accepted"`
	Refused  int        `json:"refused"`
	Unknown  int        `json:"unknown"`
}

func newSumWriteCmd(a *app) *cobra.Command {
	var t target
	var yes, asHex bool
	cmd := &cobra.Command{
		Use:   "write item=value...",
		Short: "Write several values with one request",
		Long: `Write several values with one request (0xF081). An item is the name of a symbol, or
<group>:<offset>:<type>. The values are those of adsctl write. With --hex they are
bytes, and a place is <group>:<offset>.

It is NOT atomic: the device writes what it can, and an item that fails does not undo
the others. Every item is printed with its outcome: accepted, refused or unknown. The
exit code is 7 when any was not accepted. An error of the whole request, such as a
timeout, is about every item.

adsctl looks up the names and converts the values first; when one of them is wrong,
nothing is written. The request then has the addresses of the symbols, so do not use
it while the PLC program is being changed: an address may belong to another variable
by then. Nothing checks that a value written to a place fits what is there.`,
		Example: "  adsctl sum write Main.setpoint=21.5 Main.enable=true --yes -H 192.0.2.10 -t 192.0.2.10.1.1\n  adsctl sum write 0x4020:4:REAL=21.5 0x4020:8:INT=-5 --yes -H 192.0.2.10 -t 192.0.2.10.1.1",
		Args:    cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return change(func(sent *bool) error {
				items := make([]sumItem, len(args))
				for n, arg := range args {
					var err error
					if items[n], err = parseSumWrite(arg, asHex); err != nil {
						return err
					}
					if i := &items[n]; i.placed {
						if (i.symbol.Type != "") == asHex {
							return errs.New(errs.Usage, "usage", "%s: want group:offset:type, or group:offset with --hex", i.text)
						}
						if !asHex {
							if i.data, err = encodeText(nil, i.symbol.Type, i.value); err != nil {
								return errs.Invalid("%s: %w", i.text, err)
							}
						}
					}
				}
				if err := confirmed(yes, "sum write"); err != nil {
					return err
				}
				return a.connect(cmd.Context(), &t, func(ctx context.Context, _ *client.Client, d *client.Device) error {
					table := &typeTable{a: a, d: d}
					load := table.loadToWrite
					if asHex {
						load = nil
					}
					if err := resolve(ctx, table, items, load); err != nil {
						return err
					}
					requests := make([]adscodec.WriteRequest, len(items))
					for n := range items {
						i := &items[n]
						if i.err != nil {
							return i.err
						}
						if !i.placed {
							if err := i.fit(table.codec, asHex); err != nil {
								return err
							}
						}
						requests[n] = adscodec.WriteRequest{Group: i.symbol.Group, Offset: i.symbol.Offset, Data: i.data}
					}
					if err := table.check(ctx, 0); err != nil {
						return err
					}
					*sent = true
					results, err := d.SumWrite(ctx, requests)
					if err != nil {
						return errs.Changed(sumError(err, len(items), "write"))
					}
					return a.sumWritten(table, items, results)
				})
			})
		},
	}
	t.flags(cmd)
	yesFlag(cmd, &yes)
	cmd.Flags().BoolVar(&asHex, "hex", false, "The values are bytes in hex")
	return cmd
}

// fit converts the value to the type of the symbol and checks its size.
func (i *sumItem) fit(types *adscodec.Types, asHex bool) error {
	if !asHex {
		var err error
		if i.data, err = encodeText(types, i.symbol.Type, i.value); err != nil {
			e := *errs.Classify(err)
			e.Message = i.symbol.Name + ": " + e.Message
			return &e
		}
	}
	if uint64(len(i.data)) != uint64(i.symbol.Size) {
		return errs.Invalid("%s has %d bytes, the value has %d", i.symbol.Name, i.symbol.Size, len(i.data))
	}
	return nil
}

func (a *app) sumWritten(table *typeTable, items []sumItem, results []adscodec.SumResult) error {
	var out sumWritten
	var lines []string
	for n, i := range items {
		s := i.symbol
		w := sumWrite{located: located{s.Group, s.Offset, table.value(s, i.data)}, Outcome: errs.Accepted}
		line := w.line() + ": "
		if err := results[n].Err(); err != nil {
			w.Error = errs.Classify(err)
			w.Outcome = errs.Changed(err).Outcome
			line += w.Outcome + ": " + output.Safe(w.Error.Message)
		} else {
			line += w.Outcome
		}
		switch w.Outcome {
		case errs.Accepted:
			out.Accepted++
		case errs.Refused:
			out.Refused++
		default:
			out.Unknown++
		}
		out.Items = append(out.Items, w)
		lines = append(lines, line)
	}
	lines = append(lines, fmt.Sprintf("%d accepted, %d refused, %d unknown", out.Accepted, out.Refused, out.Unknown))
	if err := a.result("sum write", strings.Join(lines, "\n"), out); err != nil {
		outcome := errs.Unknown // it differs between the items
		switch len(items) {
		case out.Accepted:
			outcome = errs.Accepted
		case out.Refused:
			outcome = errs.Refused
		}
		return errs.WithOutcome(err, outcome)
	}
	if out.Accepted != len(items) {
		return errs.ErrPartial
	}
	return nil
}
