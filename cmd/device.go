// SPDX-License-Identifier: MIT

package cmd

import (
	"context"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/client"

	"github.com/otfabric/adsctl/internal/errs"
	"github.com/otfabric/adsctl/internal/output"
)

const (
	plcPort    = 851   // the first PLC runtime of TwinCAT 3
	sourcePort = 33000 // the default of go-ads
)

// target holds the flags that name a device.
type target struct {
	host, target, source string
	compat               []string
}

func (t *target) flags(cmd *cobra.Command) {
	f := cmd.PersistentFlags()
	f.StringVarP(&t.host, "host", "H", env("ADSCTL_HOST", ""), "TCP `address` of the AMS router, with an optional port (env ADSCTL_HOST)")
	f.StringVarP(&t.target, "target", "t", env("ADSCTL_TARGET", ""), "AMS `address` of the device, NetID[:port]; port 851 by default (env ADSCTL_TARGET)")
	f.StringVar(&t.source, "source", env("ADSCTL_SOURCE", ""), "AMS `address` of adsctl, NetID[:port], to which the device needs a route; the local IPv4 address with .1.1 by default (env ADSCTL_SOURCE)")
	f.StringSliceVar(&t.compat, "compat", nil, "Accept a known `deviation`: dotnet-notification-length")
	_ = cmd.RegisterFlagCompletionFunc("compat", cobra.FixedCompletions([]string{"dotnet-notification-length"}, cobra.ShellCompDirectiveNoFileComp))
	for _, name := range []string{"host", "target", "source"} {
		_ = cmd.RegisterFlagCompletionFunc(name, cobra.NoFileCompletions)
	}
}

// connect opens the connection and calls do with the device.
func (a *app) connect(ctx context.Context, t *target, do func(context.Context, *client.Client, *client.Device) error) error {
	if t.host == "" || t.target == "" {
		return errs.New(errs.Usage, "usage", "--host and --target are needed: the TCP address of the AMS router and the AMS address of the device")
	}
	addr, err := parseAddr("--target", t.target, plcPort)
	if err != nil {
		return err
	}
	opts := []client.Option{client.WithRequestTimeout(a.timeout), client.WithLogger(a.logger)}
	if t.source != "" {
		source, err := parseAddr("--source", t.source, sourcePort)
		if err != nil {
			return err
		}
		opts = append(opts, client.WithLocalAddr(source))
	}
	for _, c := range t.compat {
		if c != "dotnet-notification-length" {
			return errs.New(errs.Usage, "usage", "--compat %q: want dotnet-notification-length", c)
		}
		opts = append(opts, client.WithCompatibility(client.DotNetNotificationLength))
	}
	dialing, cancel := context.WithTimeout(ctx, a.timeout)
	defer cancel()
	c, err := client.Dial(dialing, t.host, opts...)
	if err != nil {
		return err
	}
	defer func() {
		_ = c.Close()
		flushed, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = c.Wait(flushed) // for the last log records
	}()
	err = do(ctx, c, c.Device(addr))
	if err != nil && c.Stats().Answers == 0 {
		if e := errs.Classify(err); e.Kind == errs.Timeout || e.Kind == errs.Transport {
			hint := *e
			hint.Message += fmt.Sprintf(" (no answer at all: does the device have a route to %s?)", c.LocalAddr())
			return &hint
		}
	}
	return err
}

func newInfoCmd(a *app) *cobra.Command {
	var t target
	cmd := &cobra.Command{
		Use:     "info",
		Short:   "Read the name, version and state of a device",
		Example: "  adsctl info -H 192.0.2.10 -t 192.0.2.10.1.1",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return a.connect(cmd.Context(), &t, func(ctx context.Context, _ *client.Client, d *client.Device) error {
				i, err := d.Info(ctx)
				if err != nil {
					return err
				}
				s, err := d.State(ctx)
				if err != nil {
					return err
				}
				version := fmt.Sprintf("%d.%d.%d", i.Major, i.Minor, i.Build)
				return a.result("info", output.Table([][]string{{"Device", d.Addr().String()}, {"Name", output.Safe(i.Name)}, {"Version", version}, {"State", s.ADS.String()}, {"Device state", strconv.Itoa(int(s.Device))}}),
					struct {
						Target  string `json:"target"`
						Name    string `json:"name"`
						Version string `json:"version"`
						state
					}{d.Addr().String(), i.Name, version, newState(s)})
			})
		},
	}
	t.flags(cmd)
	return cmd
}

type state struct {
	ADSState     uint16 `json:"adsState"`
	ADSStateName string `json:"adsStateName"`
	DeviceState  uint16 `json:"deviceState"`
}

func newState(s adscodec.DeviceState) state { return state{uint16(s.ADS), s.ADS.String(), s.Device} }

func newStateCmd(a *app) *cobra.Command {
	var t target
	cmd := &cobra.Command{
		Use:     "state",
		Short:   "Read the ADS state of a device",
		Example: "  adsctl state -H 192.0.2.10 -t 192.0.2.10.1.1:851",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return a.connect(cmd.Context(), &t, func(ctx context.Context, _ *client.Client, d *client.Device) error {
				s, err := d.State(ctx)
				if err != nil {
					return err
				}
				return a.result("state", fmt.Sprintf("%s (device state %d)", s.ADS, s.Device), newState(s))
			})
		},
	}
	t.flags(cmd)
	return cmd
}

// controlStates are the states a device can be asked for.
func controlStates() map[string]adscodec.State {
	m := map[string]adscodec.State{}
	for _, s := range []adscodec.State{adscodec.StateRun, adscodec.StateStop, adscodec.StateReset, adscodec.StateConfig, adscodec.StateReconfig} {
		m[strings.ToLower(s.String())] = s
	}
	return m
}

func newControlCmd(a *app) *cobra.Command {
	var t target
	var yes bool
	var deviceState uint16
	cmd := &cobra.Command{
		Use:   "control run|stop|reset|config|reconfig",
		Short: "Ask a device to change its ADS state",
		Long: `Send a WriteControl request, which asks the device to change its ADS state.
It can stop a machine. A device that accepts the request may take a while to
reach the state: read it with adsctl state.`,
		Example:   "  adsctl control stop --yes -H 192.0.2.10 -t 192.0.2.10.1.1:851",
		Args:      cobra.ExactArgs(1),
		ValidArgs: []string{"run", "stop", "reset", "config", "reconfig"},
		RunE: func(cmd *cobra.Command, args []string) error {
			s, ok := controlStates()[strings.ToLower(args[0])]
			if !ok {
				return errs.New(errs.Usage, "usage", "state %q: want run, stop, reset, config or reconfig", args[0])
			}
			if err := confirmed(yes, "control "+args[0]); err != nil {
				return err
			}
			return a.connect(cmd.Context(), &t, func(ctx context.Context, _ *client.Client, d *client.Device) error {
				if err := d.WriteControl(ctx, s, deviceState, nil); err != nil {
					return err
				}
				return a.result("control", fmt.Sprintf("%s accepted %s", d.Addr(), s), newState(adscodec.DeviceState{ADS: s, Device: deviceState}))
			})
		},
	}
	t.flags(cmd)
	cmd.Flags().BoolVar(&yes, "yes", false, "Do it: without this flag nothing is sent")
	cmd.Flags().Uint16Var(&deviceState, "device-state", 0, "Device state to send with it")
	return cmd
}

type symbol struct {
	Name        string `json:"name"`
	Type        string `json:"type"`
	Size        uint32 `json:"size"`
	IndexGroup  uint32 `json:"indexGroup"`
	IndexOffset uint32 `json:"indexOffset"`
	Comment     string `json:"comment"`
}

func newSymbolsCmd(a *app) *cobra.Command {
	var t target
	cmd := &cobra.Command{
		Use:     "symbols [text]",
		Short:   "List the symbols of a device",
		Long:    "List the symbols of a device: all, or those with the text in their name, in upper or lower case.",
		Example: "  adsctl symbols motor -H 192.0.2.10 -t 192.0.2.10.1.1",
		Args:    cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.connect(cmd.Context(), &t, func(ctx context.Context, _ *client.Client, d *client.Device) error {
				all, err := d.Symbols(ctx)
				if err != nil {
					return err
				}
				found := []symbol{}
				rows := [][]string{{"NAME", "TYPE", "SIZE", "GROUP", "OFFSET", "COMMENT"}}
				for _, s := range all {
					if len(args) == 1 && !strings.Contains(strings.ToLower(s.Name), strings.ToLower(args[0])) {
						continue
					}
					found = append(found, symbol{s.Name, s.Type, s.Size, s.Group, s.Offset, s.Comment})
					rows = append(rows, []string{output.Safe(s.Name), output.Safe(s.Type), strconv.Itoa(int(s.Size)), fmt.Sprintf("%#x", s.Group), fmt.Sprintf("%#x", s.Offset), output.Safe(s.Comment)})
				}
				return a.result("symbols", output.Table(rows), struct {
					Symbols []symbol `json:"symbols"`
				}{found})
			})
		},
	}
	t.flags(cmd)
	return cmd
}

type readItem struct {
	Name string `json:"name"`
	*value
	Error *errs.Error `json:"error,omitempty"`
}

func newReadCmd(a *app) *cobra.Command {
	var t target
	cmd := &cobra.Command{
		Use:   "read name...",
		Short: "Read symbols by name",
		Long: `Read the values of symbols. Elementary types and strings are decoded; of
structures, arrays and other types you get the bytes in hex.

With several names, a symbol that the device refuses does not stop the others:
the exit code is then 7.`,
		Example: "  adsctl read Main.counter Main.speed -H 192.0.2.10 -t 192.0.2.10.1.1",
		Args:    cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.connect(cmd.Context(), &t, func(ctx context.Context, _ *client.Client, d *client.Device) error {
				var lines []string
				var items []readItem
				var first error
				failed := 0
				for _, name := range args {
					v, err := a.read(ctx, d, name)
					if err != nil {
						e := errs.Classify(err)
						if e.Outcome != errs.Refused { // the connection, not the symbol
							return err
						}
						if failed++; first == nil {
							first = err
						}
						items = append(items, readItem{Name: name, Error: e})
						lines = append(lines, output.Safe(name)+": "+output.Safe(e.Message))
						continue
					}
					items = append(items, readItem{Name: v.Name, value: &v})
					lines = append(lines, v.line())
				}
				if failed == len(args) {
					return first
				}
				if err := a.result("read", strings.Join(lines, "\n"), struct {
					Symbols []readItem `json:"symbols"`
				}{items}); err != nil {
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

func (a *app) read(ctx context.Context, d *client.Device, name string) (value, error) {
	h, err := d.Open(ctx, name)
	if err != nil {
		return value{}, err
	}
	defer a.release(ctx, h)
	b, err := h.Read(ctx)
	if err != nil {
		return value{}, fmt.Errorf("symbol %q: %w", name, err)
	}
	return newValue(h.Symbol(), b), nil
}

// release closes a handle also when ctx has ended.
func (a *app) release(ctx context.Context, h *client.Handle) {
	if err := h.Close(context.WithoutCancel(ctx)); err != nil {
		a.logger.Info("symbol handle not released", "symbol", h.Symbol().Name, "error", err)
	}
}

func newWriteCmd(a *app) *cobra.Command {
	var t target
	var yes, asHex bool
	cmd := &cobra.Command{
		Use:   "write name value",
		Short: "Write a symbol by name",
		Long: `Write the value of a symbol. adsctl reads the type of the symbol and converts
the value: true or false for BOOL, a decimal or 0x number for integers, a decimal
number for REAL and LREAL, and the text itself for STRING. With --hex the value is
the bytes of the symbol, of any type.

A timeout does not prove that nothing was written: the error says whether the
request was sent. Read the symbol before you repeat it.`,
		Example: "  adsctl write Main.setpoint 21.5 --yes -H 192.0.2.10 -t 192.0.2.10.1.1\n  adsctl write --yes -H 192.0.2.10 -t 192.0.2.10.1.1 -- Main.offset -5",
		Args:    cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := confirmed(yes, "write"); err != nil {
				return err
			}
			var data []byte
			if asHex {
				var err error
				if data, err = parseHex("value", args[1]); err != nil {
					return err
				}
			}
			return a.connect(cmd.Context(), &t, func(ctx context.Context, _ *client.Client, d *client.Device) error {
				h, err := d.Open(ctx, args[0])
				if err != nil {
					return notWritten(err)
				}
				defer a.release(ctx, h)
				s := h.Symbol()
				if !asHex {
					if data, err = encodeText(s.Type, args[1]); err != nil {
						return notWritten(err)
					}
				}
				if uint64(len(data)) != uint64(s.Size) {
					return notWritten(errs.Invalid("%s has %d bytes, the value has %d", s.Name, s.Size, len(data)))
				}
				if err := h.Write(ctx, data); err != nil {
					return fmt.Errorf("symbol %q: %w", s.Name, err)
				}
				v := newValue(s, data)
				return a.result("write", "wrote "+v.line(), v)
			})
		},
	}
	t.flags(cmd)
	cmd.Flags().BoolVar(&yes, "yes", false, "Do it: without this flag nothing is sent")
	cmd.Flags().BoolVar(&asHex, "hex", false, "The value is the bytes of the symbol in hex")
	return cmd
}

// notWritten marks a failure before the write: whatever happened to the
// requests before it, the value was not sent.
func notWritten(err error) error {
	e := *errs.Classify(err)
	if e.Outcome == errs.Unknown {
		e.Message += "; nothing was written"
	}
	if e.Outcome != errs.Refused {
		e.Outcome = errs.NotSent
	}
	return &e
}

func newRawCmd(a *app) *cobra.Command {
	var t target
	cmd := &cobra.Command{
		Use:   "raw",
		Short: "Read and write by index group and offset",
		Args:  cobra.NoArgs,
	}
	t.flags(cmd)
	var group, offset, length, data string
	var yes bool
	address := func(sub *cobra.Command) {
		sub.Flags().StringVarP(&group, "group", "g", "", "Index group, decimal or 0x")
		sub.Flags().StringVarP(&offset, "offset", "o", "", "Index offset, decimal or 0x")
	}
	size := func(sub *cobra.Command) {
		sub.Flags().StringVarP(&length, "length", "l", "", "Bytes to read at most, decimal or 0x")
	}
	change := func(sub *cobra.Command) {
		sub.Flags().StringVarP(&data, "data", "d", "", "Bytes to write, in hex")
		sub.Flags().BoolVar(&yes, "yes", false, "Do it: without this flag nothing is sent")
	}
	type numbers struct{ group, offset, length uint32 }
	parse := func(withLength bool) (n numbers, err error) {
		for _, f := range []struct {
			flag, s string
			n       *uint32
		}{{"--group", group, &n.group}, {"--offset", offset, &n.offset}, {"--length", length, &n.length}} {
			if f.flag == "--length" && !withLength {
				continue
			}
			if f.s == "" {
				return n, errs.New(errs.Usage, "usage", "%s is needed", f.flag)
			}
			v, err := parseUint(f.flag, f.s, 32)
			if err != nil {
				return n, err
			}
			*f.n = uint32(v)
		}
		return n, nil
	}
	type result struct {
		IndexGroup  uint32 `json:"indexGroup"`
		IndexOffset uint32 `json:"indexOffset"`
		Length      int    `json:"length"`
		Hex         string `json:"hex"`
	}
	read := &cobra.Command{
		Use:     "read",
		Short:   "Read bytes",
		Example: "  adsctl raw read -g 0x4020 -o 0 -l 4 -H 192.0.2.10 -t 192.0.2.10.1.1",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			n, err := parse(true)
			if err != nil {
				return err
			}
			return a.connect(cmd.Context(), &t, func(ctx context.Context, _ *client.Client, d *client.Device) error {
				b, err := d.Read(ctx, n.group, n.offset, int(n.length))
				if err != nil {
					return err
				}
				return a.result("raw read", hex.EncodeToString(b), result{n.group, n.offset, len(b), hex.EncodeToString(b)})
			})
		},
	}
	address(read)
	size(read)
	write := &cobra.Command{
		Use:     "write",
		Short:   "Write bytes",
		Example: "  adsctl raw write -g 0x4020 -o 0 -d 2a00 --yes -H 192.0.2.10 -t 192.0.2.10.1.1",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if err := confirmed(yes, "raw write"); err != nil {
				return err
			}
			n, err := parse(false)
			if err != nil {
				return err
			}
			b, err := parseHex("--data", data)
			if err != nil {
				return err
			}
			return a.connect(cmd.Context(), &t, func(ctx context.Context, _ *client.Client, d *client.Device) error {
				if err := d.Write(ctx, n.group, n.offset, b); err != nil {
					return err
				}
				return a.result("raw write", fmt.Sprintf("wrote %d bytes", len(b)), result{n.group, n.offset, len(b), hex.EncodeToString(b)})
			})
		},
	}
	address(write)
	change(write)
	readWrite := &cobra.Command{
		Use:   "readwrite",
		Short: "Write bytes and read the answer, in one request",
		Long: `Send a ReadWrite request. Whether it changes the device depends on the index
group: adsctl cannot know, so it always needs --yes.`,
		Example: "  adsctl raw readwrite -g 0xf003 -o 0 -l 4 -d 4d61696e2e7800 --yes -H 192.0.2.10 -t 192.0.2.10.1.1",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if !yes {
				return errs.New(errs.Usage, "confirmation_required", "raw readwrite can change the device: add --yes to do it")
			}
			n, err := parse(true)
			if err != nil {
				return err
			}
			b, err := parseHex("--data", data)
			if err != nil {
				return err
			}
			return a.connect(cmd.Context(), &t, func(ctx context.Context, _ *client.Client, d *client.Device) error {
				got, err := d.ReadWrite(ctx, n.group, n.offset, int(n.length), b)
				if err != nil {
					return err
				}
				return a.result("raw readwrite", hex.EncodeToString(got), result{n.group, n.offset, len(got), hex.EncodeToString(got)})
			})
		},
	}
	address(readWrite)
	size(readWrite)
	change(readWrite)
	cmd.AddCommand(read, write, readWrite)
	return cmd
}
