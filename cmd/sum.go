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
Not every device has sum commands. With --single-requests adsctl sends a request for
each item instead, one after the other.

An item is the name of a symbol, an address of the PLC, such as %MW10 or %MD4:REAL, or
an index group, an offset and a type: 0x4020:0:INT.`, "  adsctl sum read Main.counter Main.speed -H 192.0.2.10 -t 192.0.2.10.1.1")
	cmd.AddCommand(newSumReadCmd(a), newSumWriteCmd(a))
	return cmd
}

// sumItem is one item of a sum command. Its place comes from the command line
// or from the symbol table of the device.
type sumItem struct {
	text   string // from the command line, without the value
	placed bool   // text is a place, not a name
	symbol adscodec.Symbol
	write  bool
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
	if isAddress(arg) {
		var err error
		i.placed = true
		i.symbol, err = parseAddress(arg)
		return i, err
	}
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
	i := sumItem{write: true}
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
	if isAddress(i.text) {
		i.placed = true
		if i.symbol, err = parseAddress(i.text); err == nil && asHex {
			i.symbol.Type = ""
			if len(i.data) != int(i.symbol.Size) {
				err = errs.Invalid("%s has %d bytes, the value has %d", i.text, i.symbol.Size, len(i.data))
			}
		}
		return i, err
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
func (i *sumItem) find(ctx context.Context, table *typeTable) error {
	if i.placed {
		return nil
	}
	s, err := table.d.Symbol(ctx, i.text)
	if err == nil {
		s, err = table.declared(ctx, s, i.text)
	}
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

// needs returns the type that load is to be called with.
func (i *sumItem) needs() string {
	if unclear(i.symbol) && (!i.write || !ascii(i.value)) {
		return anyType
	}
	return i.symbol.Type
}

// resolve finds the places of the items, and calls load when one has a type
// that needs the type table. A sum command sends the places, and nothing in it
// fails when the program moved a symbol. So once the table is there, resolve
// finds all places again: table.check then covers places and types.
func resolve(ctx context.Context, table *typeTable, items []sumItem, load func(context.Context, string) error) error {
	find := func() error {
		for n := range items {
			items[n].err = nil
			if err := items[n].find(ctx, table); err != nil {
				return err
			}
			if programChanged(items[n].err) {
				return items[n].err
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
		if err := load(ctx, i.needs()); err != nil {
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
			e.Hint = "the device has no sum commands: use adsctl " + instead + ", or --single-requests"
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
			args, err := expand(args)
			if err != nil {
				return err
			}
			for _, arg := range args { // a mistake is found before there is a connection
				if _, err := parseSumRead(arg); err != nil {
					return err
				}
			}
			return a.connect(cmd.Context(), &t, func(ctx context.Context, _ *client.Client, d *client.Device) error {
				table := &typeTable{a: a, d: d}
				args, err := table.inUse(ctx, args)
				if err != nil {
					return err
				}
				items := make([]sumItem, len(args))
				for i, arg := range args {
					items[i], _ = parseSumRead(arg)
				}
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
						if n := len(i.data); i.err == nil && uint64(n) != uint64(i.symbol.Size) {
							i.err = errs.New(errs.Protocol, "invalid_answer", "it has %d bytes, the device sent %d", i.symbol.Size, n)
						}
					}
					if programChanged(i.err) {
						return fmt.Errorf("symbol %q: %w", i.symbol.Name, i.err)
					}
					if i.err != nil {
						failed++
						r.Error = errs.Classify(i.err)
						lines = append(lines, output.Safe(r.Name)+": "+output.Safe(r.Error.Message))
					} else {
						v, err := table.value(ctx, i.symbol, i.data)
						if err != nil {
							return err
						}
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
	Access    string     `json:"access"`
	Detection *bool      `json:"onlineChangeDetection,omitempty"` // of names
	Items     []sumWrite `json:"items"`
	counts
}

func newSumWriteCmd(a *app) *cobra.Command {
	var t target
	var yes, asHex, addresses, require bool
	cmd := &cobra.Command{
		Use:   "write item=value...",
		Short: "Write several values with one request",
		Long: `Write several values with one request (0xF081). The items are names of symbols, or
places: <group>:<offset>:<type>. One command takes names or places, not both. The
values are those of adsctl write. With --hex they are bytes, and a place is
<group>:<offset>.

It is NOT atomic: the device writes what it can, and an item that fails does not undo
the others. Every item is printed with its outcome: accepted, refused or unknown. The
exit code is 7 when any was not accepted. An error of the whole request, such as a
timeout, is about every item.

With --single-requests, adsctl stops at the first item without an answer, or at the
answer that the PLC program changed. That item keeps its outcome, and those after it are
not_sent. Nothing is sent twice.

adsctl opens the symbols and converts the values first; when one of them is wrong,
nothing is written. The request then has a handle for each symbol, which the device
can refuse when the PLC program changed. A device without handles is an error. With
--allow-unverified-addresses adsctl then writes to the addresses of the symbols: do
not use it while the PLC program is being changed, because an address may belong to
another variable by then. Nothing checks that a value written to a place fits what is
there.

For names, adsctl also asks for the revision of the PLC program before it opens the
symbols and right before it writes, and writes nothing when the program changed. That
is best effort: a change after that is not noticed, and a device without a counter of
online changes does not tell about them. adsctl then warns; with
--require-online-change-detection it writes nothing. When the revision cannot be
read, it writes nothing either way.`,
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
							if err = checkPlace(i.symbol.Type, i.value); err != nil {
								return errs.Invalid("%s: %w", i.text, err)
							}
						}
					}
				}
				for _, i := range items {
					if i.placed != items[0].placed {
						return errs.New(errs.Usage, "usage", "%s and %s: one command writes names or places, not both", items[0].text, i.text)
					}
				}
				if items[0].placed {
					if err := needsNames(require); err != nil {
						return err
					}
				}
				if err := confirmed(yes, "sum write"); err != nil {
					return err
				}
				w := sumWriter{items: items, asHex: asHex, sent: sent}
				if items[0].placed {
					w.access = accessAddress
				}
				err := a.connect(cmd.Context(), &t, func(ctx context.Context, _ *client.Client, d *client.Device) error {
					w.table = &typeTable{a: a, d: d}
					if items[0].placed {
						if err := w.encodePlaces(ctx); err != nil {
							return err
						}
						return w.places(ctx)
					}
					w.guard = &guard{a: a, d: d, require: require}
					err := w.byHandle(ctx)
					if e, ok := errors.AsType[*errs.Error](err); !addresses || !ok || e.Code != "no_handles" {
						return err
					}
					a.warn("the device has no handles for symbols: writing to addresses, which nothing protects from a change of the PLC program")
					return w.byAddress(ctx)
				})
				return errs.WithAccess(err, w.access)
			})
		},
	}
	t.flags(cmd)
	yesFlag(cmd, &yes)
	requireFlag(cmd, &require)
	cmd.Flags().BoolVar(&asHex, "hex", false, "The values are bytes in hex")
	cmd.Flags().BoolVar(&addresses, "allow-unverified-addresses", false, "When the device has no handles, write names to their addresses, which can belong to other variables after a change of the PLC program")
	return cmd
}

// sumWriter writes the items of one command, with one request.
type sumWriter struct {
	table *typeTable
	guard *guard // nil for places
	items []sumItem
	asHex bool
	sent  *bool // set right before the request that writes

	handles []*client.Handle // open, in the order of the items
	single  bool             // the device opens and closes one at a time
	proven  bool             // the device has handles: it gave one
	access  string           // how the variables are reached, once that is decided
}

func (w *sumWriter) load() func(context.Context, string) error {
	if w.asHex {
		return nil
	}
	return w.table.loadToWrite
}

// convert makes the bytes of all items, which are names.
func (w *sumWriter) convert(ctx context.Context) error {
	for n := range w.items {
		i := &w.items[n]
		if i.err != nil {
			return i.err
		}
		if err := i.fit(ctx, w.table, w.asHex); err != nil {
			return err
		}
	}
	return nil
}

// encodePlaces makes the bytes of all items, which are places.
func (w *sumWriter) encodePlaces(ctx context.Context) error {
	for n := range w.items {
		if i := &w.items[n]; !w.asHex {
			var err error
			if i.data, err = w.table.encodePlace(ctx, i.symbol.Type, i.value); err != nil {
				e := *errs.Classify(err)
				e.Message = i.text + ": " + e.Message
				return &e
			}
		}
	}
	return nil
}

// byHandle writes names by handle. The error no_handles comes before anything
// was written.
func (w *sumWriter) byHandle(ctx context.Context) error {
	defer func() { w.release(ctx) }()
	if err := w.guard.start(ctx); err != nil {
		return err
	}
	if err := w.open(ctx, w.load()); err != nil {
		return err
	}
	w.access = accessHandle
	if err := w.convert(ctx); err != nil {
		return err
	}
	if err := w.guard.check(ctx); err != nil {
		return err
	}
	writes := make([]client.HandleWrite, len(w.handles))
	for n, h := range w.handles {
		writes[n] = client.HandleWrite{Handle: h, Data: w.items[n].data}
	}
	*w.sent = true
	results, err := w.table.d.SumWriteHandles(ctx, writes)
	return w.done(ctx, results, err)
}

// byAddress writes names to their addresses, for a device without handles. Such
// a device has no counter of online changes for adsctl to read, and its symbol
// version is no proof that the addresses are right. The revision to compare with
// is still the one from before adsctl asked for handles.
func (w *sumWriter) byAddress(ctx context.Context) error {
	w.access = accessAddress
	if err := resolve(ctx, w.table, w.items, w.load()); err != nil {
		return err
	}
	if err := w.convert(ctx); err != nil {
		return err
	}
	if w.table.types != nil {
		if err := w.guard.same(w.table.types.Revision()); err != nil {
			return err
		}
	}
	if err := w.guard.check(ctx); err != nil {
		return err
	}
	return w.places(ctx)
}

// places writes to the places of the items.
func (w *sumWriter) places(ctx context.Context) error {
	requests := make([]adscodec.WriteRequest, len(w.items))
	for n, i := range w.items {
		requests[n] = adscodec.WriteRequest{Group: i.symbol.Group, Offset: i.symbol.Offset, Data: i.data}
	}
	*w.sent = true
	results, err := w.table.d.SumWrite(ctx, requests)
	return w.done(ctx, results, err)
}

func (w *sumWriter) done(ctx context.Context, results []adscodec.SumResult, err error) error {
	each := make([]error, len(w.items))
	if items, ok := errors.AsType[*client.ItemsError](err); ok { // of --single-requests
		each = items.Errors
	} else if err != nil {
		return errs.Changed(sumError(err, len(w.items), "write"))
	} else {
		for n, r := range results {
			each[n] = r.Err()
		}
	}
	return w.sumWritten(ctx, each)
}

// fit converts the value to the type of the symbol and checks its size.
func (i *sumItem) fit(ctx context.Context, table *typeTable, asHex bool) error {
	if !asHex {
		var err error
		if _, i.data, err = table.symbolText(ctx, i.symbol, i.value); err != nil {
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

func (w *sumWriter) sumWritten(ctx context.Context, each []error) error {
	a, table, items := w.table.a, w.table, w.items
	out := sumWritten{Access: w.access}
	if w.guard != nil {
		out.Detection = &w.guard.revision.HasOnlineChanges
	}
	var lines []string
	for n, i := range items {
		s := i.symbol
		w := sumWrite{located: located{s.Group, s.Offset, table.written(ctx, s, i.data)}}
		w.Outcome, w.Error = out.count(each[n])
		line := w.line() + ": " + w.Outcome
		if w.Error != nil {
			line += ": " + output.Safe(w.Error.Message)
		}
		out.Items = append(out.Items, w)
		lines = append(lines, line)
	}
	return out.print(a, "sum write", len(items), append(lines, out.String()), out)
}
