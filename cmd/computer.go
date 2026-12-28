// SPDX-License-Identifier: MIT

package cmd

import (
	"context"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/ams"
	"github.com/otfabric/go-ads/client"

	"github.com/otfabric/adsctl/internal/errs"
	"github.com/otfabric/adsctl/internal/output"
)

const atSystem = "this request at AMS port 10000, the system service of TwinCAT"

func timeOf(t time.Time) string { return t.UTC().Format("2006-01-02T15:04:05.9999999Z") }

// localTimeOf shows a time whose zone is not known.
func localTimeOf(t time.Time) string { return strings.TrimSuffix(timeOf(t), "Z") }

func newSystemInfoCmd(a *app) *cobra.Command {
	return a.asks(&cobra.Command{
		Use:   "info",
		Short: "Read the name, platform, project, version and clock of the computer (experimental)",
		Long: `Read what the system service says about the computer: its name and platform, the name of
the active TwinCAT project, the version of TwinCAT, and its clock.

Not every device tells each of them. The exit code is 7 then, and the error of the device
when it tells none.`,
		Example: "  adsctl system info -H 192.0.2.10 -t 192.0.2.10.1.1",
		Args:    cobra.NoArgs,
	}, atSystem, func([]string) (asked, error) {
		return func(ctx context.Context, c *client.Client, id ams.NetID) (string, any, error) {
			s, p := c.SystemService(id), &partly{where: atSystem}
			var r struct {
				HostName  *string                `json:"hostName,omitempty"`
				Platform  *string                `json:"platform,omitempty"`
				Project   *string                `json:"project,omitempty"`
				Version   string                 `json:"version,omitempty"`
				Time      string                 `json:"time,omitempty"`
				LocalTime string                 `json:"localTime,omitempty"`
				Errors    map[string]*errs.Error `json:"errors,omitempty"`
			}
			text := func(read func(context.Context) (string, error)) func() (string, error) {
				return func() (string, error) { return read(ctx) }
			}
			r.HostName = ask(p, "Name", "hostName", text(s.HostName), output.Safe)
			r.Platform = ask(p, "Platform", "platform", text(s.Platform), output.Safe)
			r.Project = ask(p, "Project", "project", text(s.Project), output.Safe)
			ask(p, "TwinCAT", "version", func() (string, error) {
				v, err := s.ProductVersion(ctx)
				if err == nil {
					r.Version = v.String()
				}
				return r.Version, err
			}, output.Safe)
			ask(p, "Time", "time", func() (string, error) {
				t, err := s.Time(ctx)
				if err == nil {
					r.Time = timeOf(t)
				}
				return r.Time, err
			}, output.Safe)
			ask(p, "Local time", "localTime", func() (string, error) {
				t, err := s.LocalTime(ctx)
				if err == nil {
					r.LocalTime = localTimeOf(t)
				}
				return r.LocalTime, err
			}, output.Safe)
			r.Errors = p.errors
			return output.Table(p.rows), r, p.err()
		}, nil
	})
}

func newSystemSetTimeCmd(a *app) *cobra.Command {
	var local bool
	cmd := a.changes(&cobra.Command{
		Use:   "set-time <time|now>",
		Short: "Set the clock of the device (experimental)",
		Long: `Set the clock of a device to a time as 2026-12-28T14:30:00Z, or to that of this computer
with now. A program that measures with the clock sees a jump, and certificates and logs go
by it. The request takes some time on its way, for which adsctl does not correct.

One other implementation is all that is known about this request.`,
		Example: "  adsctl system set-time now --yes -H 192.0.2.10 -t 192.0.2.10.1.1",
		Args:    cobra.ExactArgs(1),
	}, atSystem, func(args []string) (asked, error) {
		var at time.Time
		if args[0] != "now" {
			var err error
			if at, err = time.Parse(time.RFC3339Nano, args[0]); err != nil {
				return nil, errs.Invalid("time %q: want one such as 2026-12-28T14:30:00Z or 2026-12-28T15:30:00+01:00, or now", args[0])
			}
		}
		return func(ctx context.Context, c *client.Client, id ams.NetID) (string, any, error) {
			if args[0] == "now" {
				at = time.Now()
			}
			err := c.SystemService(id).SetTime(ctx, client.SetTime{Time: at, Local: local, Confirm: true})
			shown := timeOf(at)
			if local {
				shown = at.Format("2006-01-02T15:04:05.9999999")
			}
			return "set the clock of " + id.String() + " to " + shown, struct {
				Time  string `json:"time"`
				Local bool   `json:"local"`
				outcome
			}{shown, local, accepted}, err
		}, nil
	})
	cmd.Flags().BoolVar(&local, "local", false, "Send the time as it reads in its own time zone, as the local time of the device")
	return cmd
}

func newSystemShutdownCmd(a *app) *cobra.Command {
	var how client.ShutDown
	cmd := a.changes(&cobra.Command{
		Use:   "shutdown",
		Short: "Shut down or restart the computer (experimental)",
		Long: `Ask a device to shut down its computer, or to restart it with --restart. Every program on
it ends, also the PLC, and with it possibly a machine. After a shutdown somebody has to
switch the device on again.

adsctl does not wait: the device took the request, and no more is known. When it goes down
before it answers, the outcome is unknown. To start only TwinCAT again, use adsctl system
restart. One other implementation is all that is known about this request.`,
		Example: "  adsctl system shutdown --restart --after 10s --yes -H 192.0.2.10 -t 192.0.2.10.1.1",
		Args:    cobra.NoArgs,
	}, atSystem, func([]string) (asked, error) {
		if how.After < 0 || how.After%time.Second != 0 {
			return nil, errs.New(errs.Usage, "usage", "--after must be whole seconds")
		}
		how.Confirm = true
		return func(ctx context.Context, c *client.Client, id ams.NetID) (string, any, error) {
			what := "shut down"
			if how.Restart {
				what = "restart"
			}
			return fmt.Sprintf("%s will %s after %v", id, what, how.After), struct {
				Restart bool    `json:"restart"`
				After   float64 `json:"afterSeconds"`
				outcome
			}{how.Restart, how.After.Seconds(), accepted}, c.SystemService(id).ShutDown(ctx, how)
		}, nil
	})
	cmd.Flags().BoolVar(&how.Restart, "restart", false, "Start the computer again afterwards")
	cmd.Flags().DurationVar(&how.After, "after", 0, "Time that the device waits before, in whole seconds")
	return cmd
}

func newSystemStartProgramCmd(a *app) *cobra.Command {
	var p client.StartProgram
	cmd := a.changes(&cobra.Command{
		Use:   "start-program <path>",
		Short: "Start a program on the computer (experimental)",
		Long: `Start a program on the computer of a device, with a path of the device. The program can do
anything there. The device tells whether it started it, and not what became of it. Only
printable ASCII can be sent.`,
		Example: `  adsctl system start-program 'C:\Tools\backup.exe' --arguments '/quiet' --yes -H 192.0.2.10 -t 192.0.2.10.1.1`,
		Args:    cobra.ExactArgs(1),
	}, atSystem, func(args []string) (asked, error) {
		p.Path, p.Confirm = args[0], true
		if _, err := (adscodec.ProgramStart{Path: p.Path, Directory: p.Directory, Arguments: p.Arguments}).Append(nil); err != nil {
			return nil, errs.Invalid("program %q: %w", p.Path, err)
		}
		return func(ctx context.Context, c *client.Client, id ams.NetID) (string, any, error) {
			return "started " + output.Safe(p.Path) + " on " + id.String(), struct {
				Path string `json:"path"`
				outcome
			}{p.Path, accepted}, c.SystemService(id).StartProgram(ctx, p)
		}, nil
	})
	cmd.Flags().StringVar(&p.Arguments, "arguments", "", "Arguments of the program, as one text")
	cmd.Flags().StringVar(&p.Directory, "directory", "", "Directory of the device in which it runs")
	cmd.Flags().BoolVar(&p.Hidden, "hidden", false, "Start it without a window")
	return cmd
}

func newSystemSharedCoresCmd(a *app) *cobra.Command {
	return a.changes(&cobra.Command{
		Use:   "shared-cores <count|reset>",
		Short: "Set how many processor cores the operating system uses (experimental)",
		Long: `Set the number of processor cores that the operating system uses too. The others are for
TwinCAT only. With reset the operating system gets all of them back. It holds from the next
start of the computer on: adsctl realtime status shows it then. With too few cores the
operating system may not work.`,
		Example: "  adsctl system shared-cores 3 --yes -H 192.0.2.10 -t 192.0.2.10.1.1",
		Args:    cobra.ExactArgs(1),
	}, atSystem, func(args []string) (asked, error) {
		cores := client.SharedCores{Reset: args[0] == "reset", Confirm: true}
		if !cores.Reset {
			n, err := parseUint("cores", args[0], 16)
			if err != nil {
				return nil, err
			}
			if n == 0 {
				return nil, errs.Invalid("cores 0: the operating system needs one")
			}
			cores.Count = uint32(n)
		}
		return func(ctx context.Context, c *client.Client, id ams.NetID) (string, any, error) {
			return "shared cores of " + id.String() + ": " + args[0] + ", from the next start of the computer on", struct {
				Cores uint32 `json:"cores,omitempty"`
				Reset bool   `json:"reset"`
				outcome
			}{cores.Count, cores.Reset, accepted}, c.SystemService(id).SetSharedCores(ctx, cores)
		}, nil
	})
}

const atDiagnosis = "a hardware diagnosis (MDP) at AMS port 10000, which industrial PCs of Beckhoff have"

func newDiagnosisCmd(a *app) *cobra.Command {
	cmd := group("diagnosis", "Read the hardware diagnosis of an industrial PC (experimental)", `The hardware diagnosis of an industrial PC of Beckhoff, the modular device profile (MDP):
temperatures, fans, memory, network and more. Beckhoff documents the tables of each module.

This is experimental: no device was tested.`, "  adsctl diagnosis list -H 192.0.2.10 -t 192.0.2.10.1.1")
	cmd.AddCommand(newDiagnosisListCmd(a), newDiagnosisReadCmd(a), newDiagnosisWriteCmd(a))
	return cmd
}

func newDiagnosisListCmd(a *app) *cobra.Command {
	return a.asks(&cobra.Command{
		Use:     "list",
		Short:   "List the modules of the hardware diagnosis (experimental)",
		Long:    "List the modules with their type and ID. An ID can be another one after a start of the\ndevice. TABLES is the index of the first table of the module, for adsctl diagnosis read.",
		Example: "  adsctl diagnosis list -H 192.0.2.10 -t 192.0.2.10.1.1",
		Args:    cobra.NoArgs,
	}, atDiagnosis, func([]string) (asked, error) {
		return func(ctx context.Context, c *client.Client, id ams.NetID) (string, any, error) {
			list, err := c.SystemService(id).Diagnosis().Modules(ctx)
			type module struct {
				Type  uint16  `json:"type"`
				ID    uint16  `json:"id"`
				Index *uint16 `json:"index,omitempty"`
			}
			modules, rows := []module{}, [][]string{{"TYPE", "ID", "TABLES"}}
			for _, m := range list {
				entry, tables := module{Type: m.Type, ID: m.ID}, "-"
				if o, err := m.Object(0, 0); err == nil {
					entry.Index, tables = &o.Index, fmt.Sprintf("%#04x", o.Index)
				}
				modules = append(modules, entry)
				rows = append(rows, []string{fmt.Sprintf("%#04x", m.Type), fmt.Sprintf("%#04x", m.ID), tables})
			}
			return output.Table(rows), struct {
				Modules []module `json:"modules"`
			}{modules}, err
		}, nil
	})
}

func newDiagnosisReadCmd(a *app) *cobra.Command {
	o := object{}
	return o.reads(a, &cobra.Command{
		Use:     "read <index:subindex>",
		Short:   "Read an entry of a table of the hardware diagnosis (experimental)",
		Example: "  adsctl diagnosis read 0xF9F0:2 --type UINT -H 192.0.2.10 -t 192.0.2.10.1.1",
		Args:    cobra.ExactArgs(1),
	}, atDiagnosis)
}

func newDiagnosisWriteCmd(a *app) *cobra.Command {
	o := object{}
	return o.writes(a, &cobra.Command{
		Use:     "write <index:subindex> <value>",
		Short:   "Write an entry of a table of the hardware diagnosis (experimental)",
		Long:    "Write an entry. Some configure the computer, such as its IP address.",
		Example: "  adsctl diagnosis write 0x8011:2 01 --hex --yes -H 192.0.2.10 -t 192.0.2.10.1.1",
		Args:    cobra.ExactArgs(2),
	}, atDiagnosis)
}

// objects are those of an EtherCAT slave, or of the hardware diagnosis.
type objects interface {
	ReadObject(ctx context.Context, o client.Object, length int) ([]byte, error)
	WriteObject(ctx context.Context, o client.Object, data []byte) error
}

type diagnosis struct{ *client.Diagnosis }

func (d diagnosis) ReadObject(ctx context.Context, o client.Object, length int) ([]byte, error) {
	return d.Read(ctx, o, length)
}

func (d diagnosis) WriteObject(ctx context.Context, o client.Object, data []byte) error {
	return d.Write(ctx, o, data)
}

// given is bytes that are shown and given as a value of an elementary type, or as hex.
type given struct {
	typ      string
	digits   bool
	complete bool
}

// maxObject is the most that is read of an object or a parameter.
const maxObject = 1 << 16

func (t *given) check() error {
	if t.typ == "" {
		return nil
	}
	if _, err := adscodec.SizeOf(t.typ); err != nil {
		return errs.New(errs.Unsupported, "unsupported_type", "%w: want an elementary type", err)
	}
	return nil
}

// show returns what to print for the bytes of name.
func (t *given) show(name string, b []byte) (value, error) {
	v := value{Name: name, Hex: hex.EncodeToString(b), text: "0x" + hex.EncodeToString(b)}
	if t.typ == "" {
		return v, nil
	}
	if n, _ := adscodec.SizeOf(t.typ); n != len(b) {
		return v, errs.New(errs.Protocol, "invalid_answer", "%s has %d bytes, and %s has %d", name, len(b), t.typ, n)
	}
	return newValue(nil, adscodec.Symbol{Name: name, Type: t.typ, Size: uint32(len(b))}, b), nil
}

// parse returns the bytes for the text of a value.
func (t *given) parse(text string) ([]byte, error) {
	if t.digits == (t.typ != "") {
		return nil, errs.New(errs.Usage, "usage", "want --type for a value, or --hex for bytes")
	}
	if t.digits {
		return parseHex("value", text)
	}
	if err := t.check(); err != nil {
		return nil, err
	}
	return encodeText(nil, t.typ, text)
}

func (t *given) flags(cmd *cobra.Command, write bool) {
	cmd.Flags().StringVar(&t.typ, "type", "", "Elementary `type` of the value, such as UINT or STRING(20)")
	if write {
		cmd.Flags().BoolVar(&t.digits, "hex", false, "The value is bytes in hex")
	}
	_ = cmd.RegisterFlagCompletionFunc("type", cobra.NoFileCompletions)
}

// object is an entry of an object dictionary: that of an EtherCAT slave, whose address is
// the first argument, or that of the hardware diagnosis.
type object struct{ given }

// dictionary returns what has the object, and the arguments after it.
func (o *object) dictionary(where string, args []string) (func(*client.Client, ams.NetID) objects, []string, error) {
	if where == atDiagnosis {
		return func(c *client.Client, id ams.NetID) objects { return diagnosis{c.SystemService(id).Diagnosis()} }, args, nil
	}
	address, err := slaveAddress(args[0])
	return func(c *client.Client, id ams.NetID) objects { return c.EtherCATMaster(id).Slave(address) }, args[1:], err
}

func (o *object) name(text string) (client.Object, string, error) {
	index, sub, found := strings.Cut(text, ":")
	i, err := parseUint("index", index, 16)
	if err != nil {
		return client.Object{}, "", err
	}
	s := uint64(0)
	if found {
		if s, err = parseUint("subindex", sub, 8); err != nil {
			return client.Object{}, "", err
		}
	}
	return client.Object{Index: uint16(i), Subindex: uint8(s), Complete: o.complete}, fmt.Sprintf("%#04x:%02x", i, s), nil
}

func (o *object) reads(a *app, cmd *cobra.Command, where string) *cobra.Command {
	a.asks(cmd, where, func(args []string) (asked, error) {
		at, args, err := o.dictionary(where, args)
		if err != nil {
			return nil, err
		}
		entry, name, err := o.name(args[0])
		if err == nil {
			err = o.check()
		}
		return func(ctx context.Context, c *client.Client, id ams.NetID) (string, any, error) {
			b, err := at(c, id).ReadObject(ctx, entry, maxObject)
			if err != nil {
				return "", nil, err
			}
			v, err := o.show(name, b)
			return v.line(), v, err
		}, err
	})
	o.flags(cmd, false)
	return cmd
}

func (o *object) writes(a *app, cmd *cobra.Command, where string) *cobra.Command {
	a.changes(cmd, where, func(args []string) (asked, error) {
		at, args, err := o.dictionary(where, args)
		if err != nil {
			return nil, err
		}
		entry, name, err := o.name(args[0])
		if err != nil {
			return nil, err
		}
		b, err := o.parse(args[1])
		return func(ctx context.Context, c *client.Client, id ams.NetID) (string, any, error) {
			return wrote(name, b, at(c, id).WriteObject(ctx, entry, b))
		}, err
	})
	o.flags(cmd, true)
	return cmd
}

func wrote(name string, b []byte, err error) (string, any, error) {
	return fmt.Sprintf("wrote %s = 0x%x (%d bytes)", name, b, len(b)), struct {
		Name string `json:"name"`
		Hex  string `json:"hex"`
		outcome
	}{name, hex.EncodeToString(b), accepted}, err
}
