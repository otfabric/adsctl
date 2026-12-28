// SPDX-License-Identifier: MIT

package cmd

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/ams"
	"github.com/otfabric/go-ads/client"

	"github.com/otfabric/adsctl/internal/errs"
	"github.com/otfabric/adsctl/internal/output"
)

const (
	atRealtime = "a real-time system at AMS port 200"
	atTask     = "a task at this AMS port"
	atRouter   = "this request at AMS port 1, the router"
	atLicenses = "a licence server at AMS port 30"
)

func numeral[T ~uint8 | ~uint16 | ~uint32 | ~uint64](n T) string {
	return strconv.FormatUint(uint64(n), 10)
}

func newRealtimeCmd(a *app) *cobra.Command {
	cmd := group("realtime", "Read the load, latency and tasks of the real-time system (experimental)", `The real-time system of a TwinCAT device, at AMS port 200, and its tasks, which have ports
of their own. Beckhoff does not publish these requests.`, "  adsctl realtime status -H 192.0.2.10 -t 192.0.2.10.1.1")
	cmd.AddCommand(newRealtimeStatusCmd(a), newRealtimeResetLatencyCmd(a), newRealtimeTaskCmd(a), newRealtimeResetExceededCmd(a))
	return cmd
}

type latency struct {
	Processor uint32 `json:"processor"`
	Current   uint32 `json:"current"`
	Maximum   uint32 `json:"maximum"`
	Limit     uint32 `json:"limit"`
}

func (l latency) String() string {
	return fmt.Sprintf("now %d, maximum %d, limit %d", l.Current, l.Maximum, l.Limit)
}

func newRealtimeStatusCmd(a *app) *cobra.Command {
	return a.asks(&cobra.Command{
		Use:   "status",
		Short: "Read the load, the processor cores and the latency (experimental)",
		Long: `Read how much of the processor the real-time system uses and may use, how the processor
cores are divided, and how late it starts on each of its cores. No source gives the unit
of the latency; TwinCAT shows microseconds.

Not every device tells each of them. The exit code is 7 then, and the error of the device
when it tells none.`,
		Example: "  adsctl realtime status -H 192.0.2.10 -t 192.0.2.10.1.1",
		Args:    cobra.NoArgs,
	}, atRealtime, func([]string) (asked, error) {
		return func(ctx context.Context, c *client.Client, id ams.NetID) (string, any, error) {
			r, p := c.Realtime(id), &partly{where: atRealtime}
			type cores struct {
				Shared   uint32   `json:"shared"`
				Isolated uint32   `json:"isolated"`
				Realtime []uint32 `json:"realtime"`
				Type     uint32   `json:"type"`
				Family   uint32   `json:"family"`
				Clock    uint32   `json:"clock"`
			}
			var out struct {
				Load    *uint32                `json:"loadPercent,omitempty"`
				Limit   *uint32                `json:"loadLimitPercent,omitempty"`
				Cores   *cores                 `json:"cores,omitempty"`
				Latency []latency              `json:"latency"`
				Errors  map[string]*errs.Error `json:"errors,omitempty"`
			}
			percent := func(n uint32) string { return numeral(n) + " %" }
			out.Latency = []latency{}
			out.Load = ask(p, "Load", "load", func() (uint32, error) { return r.Load(ctx) }, percent)
			out.Limit = ask(p, "Load limit", "loadLimit", func() (uint32, error) { return r.LoadLimit(ctx) }, percent)
			out.Cores = ask(p, "Processor cores", "cores", func() (cores, error) {
				s, err := r.Settings(ctx)
				return cores{s.Shared, s.Isolated, append([]uint32{}, s.Processors()...), s.Type, s.Family, s.Clock}, err
			}, func(c cores) string {
				return fmt.Sprintf("%d shared, %d isolated; real-time on %s", c.Shared, c.Isolated, strings.Trim(fmt.Sprint(c.Realtime), "[]"))
			})
			if out.Cores != nil {
				for _, n := range out.Cores.Realtime {
					l := ask(p, "Latency of core "+numeral(n), "latency"+numeral(n), func() (latency, error) {
						l, err := r.Latency(ctx, n)
						return latency{n, l.Current, l.Maximum, l.Limit}, err
					}, latency.String)
					if l != nil {
						out.Latency = append(out.Latency, *l)
					}
				}
			}
			out.Errors = p.errors
			return output.Table(p.rows), out, p.err()
		}, nil
	})
}

func newRealtimeResetLatencyCmd(a *app) *cobra.Command {
	return a.changes(&cobra.Command{
		Use:   "reset-latency <core>|all",
		Short: "Start the maximum of the latency of processor cores anew (experimental)",
		Long: `Start the maximum latency of a processor core anew, also for others who read it. The output
is what the device answers.

With all, adsctl reads which cores the real-time system has, and sends one request for
each. The exit code is 7 when some failed. After a request without an answer it sends no
more.`,
		Example: "  adsctl realtime reset-latency 1 --yes -H 192.0.2.10 -t 192.0.2.10.1.1",
		Args:    cobra.ExactArgs(1),
	}, atRealtime, func(args []string) (asked, error) {
		if args[0] == "all" {
			return resetLatencies, nil
		}
		n, err := parseUint("core", args[0], 32)
		return func(ctx context.Context, c *client.Client, id ams.NetID) (string, any, error) {
			l, err := c.Realtime(id).ResetLatency(ctx, uint32(n))
			shown := latency{uint32(n), l.Current, l.Maximum, l.Limit}
			return "reset the latency of core " + args[0] + ": " + shown.String(), struct {
				latency
				outcome
			}{shown, accepted}, err
		}, err
	})
}

// resetLatencies resets each core of the real-time system, as adstool does.
func resetLatencies(ctx context.Context, c *client.Client, id ams.NetID) (string, any, error) {
	type item struct {
		Processor uint32 `json:"processor"`
		Current   uint32 `json:"current"`
		Maximum   uint32 `json:"maximum"`
		Limit     uint32 `json:"limit"`
		outcome
		Error *errs.Error `json:"error,omitempty"`
	}
	result := struct {
		Cores []item `json:"cores"`
	}{}
	r := c.Realtime(id)
	settings, err := r.Settings(ctx)
	if err != nil {
		return "", nil, fmt.Errorf("%w: the processor cores: %w", client.ErrNotSent, err)
	}
	cores := settings.Processors()
	if len(cores) == 0 {
		return "", nil, errs.New(errs.Unsupported, "unsupported", "%w: the device names no core of its real-time system", client.ErrNotSent)
	}
	var failed error
	lost := false
	rows := [][]string{}
	for _, n := range cores {
		i := item{Processor: n, outcome: outcome{errs.NotSent}}
		text := "not sent"
		if !lost {
			l, err := r.ResetLatency(ctx, n)
			i.Current, i.Maximum, i.Limit, i.outcome = l.Current, l.Maximum, l.Limit, accepted
			text = latency{n, l.Current, l.Maximum, l.Limit}.String()
			if err != nil {
				failed = errs.ErrPartial
				i.Error = errs.Changed(serviceError(err, atRealtime))
				i.Outcome, i.Error.Outcome = i.Error.Outcome, ""
				lost = i.Outcome != errs.Refused
				text = i.Outcome + ": " + output.Safe(i.Error.Message)
			}
		}
		result.Cores = append(result.Cores, i)
		rows = append(rows, []string{"Core " + numeral(n), text})
	}
	if ctx.Err() != nil && failed != nil {
		failed = errs.ErrStopped
	}
	return output.Table(rows), result, failed
}

func taskPort(s string) (uint16, error) {
	n, err := parseUint("port", s, 16)
	if err == nil && n == 0 {
		err = errs.Invalid("port 0: want the AMS port of a task, such as 350")
	}
	return uint16(n), err
}

func newRealtimeTaskCmd(a *app) *cobra.Command {
	var cycle, interval time.Duration
	cmd := a.asks(&cobra.Command{
		Use:   "task <port>",
		Short: "Read what a task counts, or its load with --cycle (experimental)",
		Long: `Read the counters of a task by its AMS port, which the TwinCAT project shows: its cycles, the
time that it computed, and how many cycles took too long.

With the cycle time of the task in --cycle, adsctl reads the counters twice with --interval
in between, and prints the load in that time. The device does not tell the cycle time.`,
		Example: "  adsctl realtime task 350 --cycle 10ms -H 192.0.2.10 -t 192.0.2.10.1.1",
		Args:    cobra.ExactArgs(1),
	}, atTask, func(args []string) (asked, error) {
		port, err := taskPort(args[0])
		if err == nil && (cycle < 0 || interval <= 0 || interval > 5*time.Minute) {
			err = errs.New(errs.Usage, "usage", "--cycle must be positive, and --interval at most 5m")
		}
		return func(ctx context.Context, c *client.Client, id ams.NetID) (string, any, error) {
			t := c.Task(ams.Addr{NetID: id, Port: port})
			type load struct {
				Cycles uint32  `json:"cycles"`
				CPU    float64 `json:"cpuMicroseconds"`
				Total  float64 `json:"totalMicroseconds"`
				Load   float64 `json:"loadPercent"`
			}
			var out struct {
				Cycles   uint32  `json:"cycles"`
				CPU      uint32  `json:"cpu100ns"`
				Total    uint32  `json:"total100ns"`
				Exceeded *uint32 `json:"exceeded,omitempty"`
				Load     *load   `json:"load,omitempty"`
			}
			now, err := t.Counters(ctx)
			if err != nil {
				return "", nil, err
			}
			if cycle > 0 {
				before := now
				select {
				case <-ctx.Done():
					return "", nil, ctx.Err()
				case <-time.After(interval):
				}
				if now, err = t.Counters(ctx); err != nil {
					return "", nil, err
				}
				l := client.LoadOf(before, now, cycle)
				out.Load = &load{l.Cycles, float64(l.CPU) / 1e3, float64(l.Total) / 1e3, 100 * l.Load}
			}
			out.Cycles, out.CPU, out.Total = now.Cycles, now.CPU, now.Total
			rows := [][]string{{"Cycles", numeral(now.Cycles)}, {"Computed", (time.Duration(now.CPU) * 100).String()}, {"From start to end", (time.Duration(now.Total) * 100).String()}}
			exceeded, err := t.Exceeded(ctx)
			if _, refused := errors.AsType[adscodec.ReturnCode](err); err != nil && !refused {
				return "", nil, err
			}
			if err == nil {
				out.Exceeded = &exceeded
				rows = append(rows, []string{"Cycles that took too long", numeral(exceeded)})
			}
			if l := out.Load; l != nil {
				rows = append(rows, []string{"Load", fmt.Sprintf("%.1f %%, %.1f µs of each cycle, over %d cycles", l.Load, l.CPU, l.Cycles)})
			}
			return output.Table(rows), out, nil
		}, err
	})
	cmd.Flags().DurationVar(&cycle, "cycle", 0, "Cycle time of the task, to work out its load")
	cmd.Flags().DurationVar(&interval, "interval", time.Second, "Time between the two readings for the load")
	return cmd
}

func newRealtimeResetExceededCmd(a *app) *cobra.Command {
	return a.changes(&cobra.Command{
		Use:     "reset-exceeded <port>",
		Short:   "Set the count of cycles that took too long to 0 (experimental)",
		Long:    "Set the count of cycles that took too long to 0 for a task, also for others who read it.",
		Example: "  adsctl realtime reset-exceeded 350 --yes -H 192.0.2.10 -t 192.0.2.10.1.1",
		Args:    cobra.ExactArgs(1),
	}, atTask, func(args []string) (asked, error) {
		port, err := taskPort(args[0])
		return func(ctx context.Context, c *client.Client, id ams.NetID) (string, any, error) {
			return "reset the count of task " + args[0], struct {
				Port uint16 `json:"port"`
				outcome
			}{port, accepted}, c.Task(ams.Addr{NetID: id, Port: port}).ResetExceeded(ctx)
		}, err
	})
}

func newRouterCmd(a *app) *cobra.Command {
	cmd := group("router", "Read the memory and ports of the AMS router, or find PCI devices (experimental)", `The AMS router of a TwinCAT device, at AMS port 1. Its routes are with adsctl route.
Beckhoff does not publish these requests.`, "  adsctl router status -H 192.0.2.10 -t 192.0.2.10.1.1")
	cmd.AddCommand(newRouterStatusCmd(a), newRouterPortsCmd(a), newRouterPCICmd(a))
	return cmd
}

func newRouterStatusCmd(a *app) *cobra.Command {
	return a.asks(&cobra.Command{
		Use:     "status",
		Short:   "Read the memory of the router (experimental)",
		Example: "  adsctl router status -H 192.0.2.10 -t 192.0.2.10.1.1",
		Args:    cobra.NoArgs,
	}, atRouter, func([]string) (asked, error) {
		return func(ctx context.Context, c *client.Client, id ams.NetID) (string, any, error) {
			s, err := c.RouterService(id).Status(ctx)
			text := output.Table([][]string{
				{"Memory", numeral(s.Memory) + " bytes"},
				{"Available", numeral(s.Available) + " bytes"},
				{"Ports", numeral(s.Ports)},
				{"Drivers", numeral(s.Drivers)},
				{"Transports", numeral(s.Transports)},
				{"Records messages", strconv.FormatBool(s.Debugging)},
				{"Mailbox", numeral(s.MailboxUsed) + " of " + numeral(s.MailboxSize)},
			})
			return text, struct {
				Memory      uint64 `json:"memory"`
				Available   uint64 `json:"available"`
				Ports       uint32 `json:"ports"`
				Drivers     uint32 `json:"drivers"`
				Transports  uint32 `json:"transports"`
				Debugging   bool   `json:"debugging"`
				MailboxSize uint32 `json:"mailboxSize"`
				MailboxUsed uint32 `json:"mailboxUsed"`
			}{s.Memory, s.Available, s.Ports, s.Drivers, s.Transports, s.Debugging, s.MailboxSize, s.MailboxUsed}, err
		}, nil
	})
}

// deviceText shows a text of a device, with its bytes when it has other characters than ASCII.
func deviceText(b []byte) (text, digits string) {
	if text = string(b); text != "" && adscodec.CheckFilePath(text, true) != nil {
		digits = fmt.Sprintf("%x", b)
	}
	return text, digits
}

func newRouterPortsCmd(a *app) *cobra.Command {
	return a.asks(&cobra.Command{
		Use:     "ports",
		Short:   "List the ports that are registered at the router (experimental)",
		Example: "  adsctl router ports -H 192.0.2.10 -t 192.0.2.10.1.1",
		Args:    cobra.NoArgs,
	}, atRouter, func([]string) (asked, error) {
		return func(ctx context.Context, c *client.Client, id ams.NetID) (string, any, error) {
			list, err := c.RouterService(id).Ports(ctx)
			type port struct {
				Port       uint16   `json:"port"`
				Name       string   `json:"name"`
				NameHex    string   `json:"nameHex,omitempty"`
				Fixed      bool     `json:"fixed"`
				Type       uint32   `json:"type"`
				Queue      uint16   `json:"queue"`
				Attributes uint32   `json:"attributes"`
				Properties []string `json:"properties"`
			}
			ports, rows := []port{}, [][]string{{"PORT", "NAME", "PROPERTIES"}}
			for _, p := range list {
				known := []string{}
				for _, k := range []struct {
					bit  adscodec.PortAttributes
					name string
				}{{adscodec.PortADS, "ads"}, {adscodec.PortServer, "server"}, {adscodec.PortClient, "client"}, {adscodec.PortSymbols, "symbols"}, {adscodec.PortSecure, "secure"}} {
					if p.Attributes&k.bit != 0 {
						known = append(known, k.name)
					}
				}
				name, digits := deviceText(p.Name)
				ports = append(ports, port{p.Port, name, digits, p.Fixed, p.Type, p.Queue, uint32(p.Attributes), known})
				rows = append(rows, []string{numeral(p.Port), output.Safe(name), strings.Join(known, ", ")})
			}
			return output.Table(rows), struct {
				Ports []port `json:"ports"`
			}{ports}, err
		}, nil
	})
}

func newRouterPCICmd(a *app) *cobra.Command {
	return a.asks(&cobra.Command{
		Use:   "pci <vendor:device[:subvendor:subsystem]>",
		Short: "Find the PCI devices of a kind (experimental)",
		Long: `Find the PCI devices with a vendor and device number, such as 0x15EC:0x5000 for the EtherCAT
master of Beckhoff, and optionally a subsystem. A device reports a limited number of them:
found is how many there are.`,
		Example: "  adsctl router pci 0x15EC:0x5000 -H 192.0.2.10 -t 192.0.2.10.1.1",
		Args:    cobra.ExactArgs(1),
	}, atRouter, func(args []string) (asked, error) {
		parts := strings.Split(args[0], ":")
		if len(parts) != 2 && len(parts) != 4 {
			return nil, errs.Invalid("%q: want vendor:device, such as 0x15EC:0x5000, or vendor:device:subvendor:subsystem", args[0])
		}
		var kind [4]uint16
		for i, p := range parts {
			n, err := parseUint("PCI number", p, 16)
			if err != nil {
				return nil, err
			}
			kind[i] = uint16(n)
		}
		return func(ctx context.Context, c *client.Client, id ams.NetID) (string, any, error) {
			list, found, err := c.RouterService(id).SearchPCI(ctx, adscodec.PCIID{Vendor: kind[0], Device: kind[1], SubVendor: kind[2], SubSystem: kind[3]})
			type device struct {
				Bus       uint32    `json:"bus"`
				Slot      uint32    `json:"slot"`
				Address   uint64    `json:"address"`
				Interrupt uint16    `json:"interrupt"`
				Bases     [6]uint32 `json:"baseAddresses"`
				Sizes     [6]uint32 `json:"sizes"`
			}
			devices, rows := []device{}, [][]string{{"BUS", "SLOT", "ADDRESS"}}
			for _, d := range list {
				devices = append(devices, device{d.Bus, d.Slot, d.Address(), d.Interrupt, d.Addresses, d.Sizes})
				rows = append(rows, []string{numeral(d.Bus), numeral(d.Slot), fmt.Sprintf("%#x", d.Address())})
			}
			if int64(found) > int64(len(list)) && err == nil {
				a.warn("the device found %d and reports %d", found, len(list))
			}
			return output.Table(rows), struct {
				Found   uint32   `json:"found"`
				Devices []device `json:"devices"`
			}{found, devices}, err
		}, nil
	})
}

func newLicenseCmd(a *app) *cobra.Command {
	cmd := group("license", "Read the licences and the system ID of a device (experimental)", `The licence server of a TwinCAT device, at AMS port 30. The IDs identify the device, so treat
the output as private.`, "  adsctl license list -H 192.0.2.10 -t 192.0.2.10.1.1")
	cmd.AddCommand(newLicenseListCmd(a), newLicenseSystemCmd(a))
	return cmd
}

func licenseStatus(s adscodec.LicenseStatus) string {
	switch s {
	case adscodec.LicenseValid:
		return "valid"
	case adscodec.LicensePending:
		return "pending"
	case adscodec.LicenseTrial:
		return "valid (trial)"
	case adscodec.LicenseOEM:
		return "valid (OEM)"
	}
	return adscodec.ReturnCode(s).Error()
}

func newLicenseListCmd(a *app) *cobra.Command {
	return a.asks(&cobra.Command{
		Use:     "list",
		Short:   "List the licences of a device (experimental)",
		Long:    "List the licences, with the name and order number of each product. A name that the device\ndoes not tell is not shown.",
		Example: "  adsctl license list -H 192.0.2.10 -t 192.0.2.10.1.1",
		Args:    cobra.NoArgs,
	}, atLicenses, func([]string) (asked, error) {
		return func(ctx context.Context, c *client.Client, id ams.NetID) (string, any, error) {
			l := c.Licenses(id)
			list, err := l.List(ctx)
			if err != nil {
				return "", nil, err
			}
			type license struct {
				ID        string `json:"id"`
				Name      string `json:"name,omitempty"`
				Order     string `json:"orderNumber,omitempty"`
				Status    uint32 `json:"status"`
				Valid     bool   `json:"valid"`
				Expires   string `json:"expires,omitempty"`
				Instances uint32 `json:"instances"`
				Used      uint32 `json:"used"`
				Volume    uint32 `json:"volume"`
			}
			// text is a text that not every licence has.
			text := func(read func(context.Context, adscodec.GUID) (string, error), id adscodec.GUID) (string, error) {
				s, err := read(ctx, id)
				if _, refused := errors.AsType[adscodec.ReturnCode](err); refused {
					return "", nil
				}
				return s, err
			}
			licenses, rows := []license{}, [][]string{{"ORDER NUMBER", "NAME", "STATUS", "EXPIRES", "ID"}}
			for _, v := range list {
				entry := license{ID: v.ID.String(), Status: uint32(v.Status), Valid: v.Status.Valid(), Instances: v.Instances, Used: v.Used, Volume: v.Volume}
				if entry.Name, err = text(l.Name, v.ID); err == nil {
					entry.Order, err = text(l.OrderNumber, v.ID)
				}
				if err != nil {
					return "", nil, err
				}
				expires := "-"
				if !v.Expires.IsZero() {
					entry.Expires = timeOf(v.Expires)
					expires = entry.Expires
				}
				licenses = append(licenses, entry)
				rows = append(rows, []string{output.Safe(entry.Order), output.Safe(entry.Name), licenseStatus(v.Status), expires, entry.ID})
			}
			return output.Table(rows), struct {
				Licenses []license `json:"licenses"`
			}{licenses}, nil
		}, nil
	})
}

func newLicenseSystemCmd(a *app) *cobra.Command {
	return a.asks(&cobra.Command{
		Use:     "system",
		Short:   "Read the system ID, platform level and volume licence (experimental)",
		Long:    "Read the ID that licences of a device are made for, the number of its platform level and\nthat of its volume licence. The exit code is 7 when the device tells only some of them.",
		Example: "  adsctl license system -H 192.0.2.10 -t 192.0.2.10.1.1",
		Args:    cobra.NoArgs,
	}, atLicenses, func([]string) (asked, error) {
		return func(ctx context.Context, c *client.Client, id ams.NetID) (string, any, error) {
			l, p := c.Licenses(id), &partly{where: atLicenses}
			var out struct {
				SystemID *string                `json:"systemId,omitempty"`
				Platform *uint16                `json:"platform,omitempty"`
				Volume   *uint32                `json:"volume,omitempty"`
				Errors   map[string]*errs.Error `json:"errors,omitempty"`
			}
			out.SystemID = ask(p, "System ID", "systemId", func() (string, error) { id, err := l.SystemID(ctx); return id.String(), err }, output.Safe)
			out.Platform = ask(p, "Platform level", "platform", func() (uint16, error) { return l.Platform(ctx) }, numeral[uint16])
			out.Volume = ask(p, "Volume licence", "volume", func() (uint32, error) { return l.Volume(ctx) }, numeral[uint32])
			out.Errors = p.errors
			return output.Table(p.rows), out, p.err()
		}, nil
	})
}
