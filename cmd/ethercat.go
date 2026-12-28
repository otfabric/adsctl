// SPDX-License-Identifier: MIT

package cmd

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/ams"
	"github.com/otfabric/go-ads/client"

	"github.com/otfabric/adsctl/internal/errs"
	"github.com/otfabric/adsctl/internal/output"
)

const (
	atIO     = "an I/O server at AMS port 300"
	atMaster = "an EtherCAT master at this NetID: adsctl ethercat masters shows the NetIDs"
	atSlave  = "a slave with this address, or the slave has no such entry"
)

func newEtherCATCmd(a *app) *cobra.Command {
	cmd := group("ethercat", "Look at EtherCAT masters and slaves, and change their state (experimental)", `The EtherCAT masters of a TwinCAT device and their slaves.

A master has a NetID of its own: adsctl ethercat masters lists them, with the NetID of the
device in --target. Every other command takes the NetID of the master there. A slave is
given by its address, such as 1001.

No device was tested.`, `  adsctl ethercat masters -H 192.0.2.10 -t 192.0.2.10.1.1
  adsctl ethercat slaves -H 192.0.2.10 -t 192.0.2.10.2.1`)
	cmd.AddCommand(newMastersCmd(a), newSlavesCmd(a), newEtherCATStateCmd(a), newSetStateCmd(a), newErrorsCmd(a), newFramesCmd(a), newClocksCmd(a), newDatagramCmd(a), newCoECmd(a), newSoECmd(a))
	return cmd
}

func newMastersCmd(a *app) *cobra.Command {
	return a.asks(&cobra.Command{
		Use:     "masters",
		Short:   "List the I/O devices, such as EtherCAT masters, with their NetIDs (experimental)",
		Long:    "List the I/O devices of TwinCAT. Not every type of device has a NetID, which the commands\nabout an EtherCAT master need.",
		Example: "  adsctl ethercat masters -H 192.0.2.10 -t 192.0.2.10.1.1",
		Args:    cobra.NoArgs,
	}, atIO, func([]string) (asked, error) {
		return func(ctx context.Context, c *client.Client, id ams.NetID) (string, any, error) {
			list, err := c.IO(id).Devices(ctx)
			type device struct {
				ID      uint16      `json:"id"`
				Type    uint16      `json:"type"`
				Name    string      `json:"name"`
				NameHex string      `json:"nameHex,omitempty"`
				NetID   string      `json:"netId,omitempty"`
				Error   *errs.Error `json:"error,omitempty"`
			}
			devices, rows := []device{}, [][]string{{"ID", "TYPE", "NETID", "NAME"}}
			for _, d := range list {
				name, digits := deviceText(d.Name)
				entry, netID := device{ID: d.ID, Type: d.Type, Name: name, NameHex: digits}, "-"
				if d.NoNetID != nil {
					entry.Error = errs.Classify(serviceError(d.NoNetID, "a NetID for this I/O device"))
				} else {
					netID = d.NetID.String()
					entry.NetID = netID
				}
				devices = append(devices, entry)
				rows = append(rows, []string{numeral(d.ID), numeral(d.Type), netID, output.Safe(name)})
			}
			return output.Table(rows), struct {
				Devices []device `json:"devices"`
			}{devices}, err
		}, nil
	})
}

type slaveState struct {
	State string `json:"state"`
	Fault uint8  `json:"fault"`
	Link  string `json:"link"`
}

func newSlaveState(s adscodec.SlaveState) slaveState {
	return slaveState{s.State.String(), uint8(s.Fault), s.Link.String()}
}

func (s slaveState) text() string {
	if s.Fault == 0 {
		return s.State
	}
	return fmt.Sprintf("%s, fault %#02x", s.State, s.Fault)
}

func newSlavesCmd(a *app) *cobra.Command {
	return a.asks(&cobra.Command{
		Use:   "slaves",
		Short: "List the slaves of an EtherCAT master with their states (experimental)",
		Long: `List the slaves of a master. The list takes several requests, and is no snapshot: when the
slaves are not the same before and after, adsctl ends with an error.`,
		Example: "  adsctl ethercat slaves -H 192.0.2.10 -t 192.0.2.10.2.1",
		Args:    cobra.NoArgs,
	}, atMaster, func([]string) (asked, error) {
		return func(ctx context.Context, c *client.Client, id ams.NetID) (string, any, error) {
			list, err := c.EtherCATMaster(id).Slaves(ctx)
			if errors.Is(err, client.ErrSlavesChanged) {
				err = errs.New(errs.Protocol, "slaves_changed", "%w: run the command again", err)
			}
			type slave struct {
				Address  uint16      `json:"address"`
				Vendor   uint32      `json:"vendor"`
				Product  uint32      `json:"product"`
				Revision uint32      `json:"revision"`
				Serial   uint32      `json:"serial"`
				Error    *errs.Error `json:"error,omitempty"`
				slaveState
			}
			slaves, rows := []slave{}, [][]string{{"ADDRESS", "STATE", "LINK", "VENDOR", "PRODUCT", "REVISION", "SERIAL"}}
			for _, s := range list {
				i := s.Identity
				entry := slave{Address: s.Address, Vendor: i.Vendor, Product: i.Product, Revision: i.Revision, Serial: i.Serial, slaveState: newSlaveState(s.SlaveState)}
				identity := []string{fmt.Sprintf("%#x", i.Vendor), fmt.Sprintf("%#x", i.Product), fmt.Sprintf("%#x", i.Revision), numeral(i.Serial)}
				if s.NoIdentity != nil {
					entry.Error = errs.Classify(serviceError(s.NoIdentity, "the identity of this slave"))
					identity = []string{"-", "-", "-", "-"}
				}
				slaves = append(slaves, entry)
				rows = append(rows, append([]string{numeral(s.Address), entry.text(), entry.Link}, identity...))
			}
			return output.Table(rows), struct {
				Slaves []slave `json:"slaves"`
			}{slaves}, err
		}, nil
	})
}

func slaveAddress(s string) (uint16, error) {
	n, err := parseUint("address", s, 16)
	if err == nil && n == 0 {
		err = errs.Invalid("address 0: want that of a slave, such as 1001")
	}
	return uint16(n), err
}

func newEtherCATStateCmd(a *app) *cobra.Command {
	return a.asks(&cobra.Command{
		Use:     "state [address]",
		Short:   "Read the state of an EtherCAT master, or of one slave (experimental)",
		Example: "  adsctl ethercat state 1001 -H 192.0.2.10 -t 192.0.2.10.2.1",
		Args:    cobra.MaximumNArgs(1),
	}, atMaster, func(args []string) (asked, error) {
		if len(args) == 0 {
			return func(ctx context.Context, c *client.Client, id ams.NetID) (string, any, error) {
				s, err := c.EtherCATMaster(id).State(ctx)
				return s.String(), struct {
					State string `json:"state"`
				}{s.String()}, err
			}, nil
		}
		address, err := slaveAddress(args[0])
		return func(ctx context.Context, c *client.Client, id ams.NetID) (string, any, error) {
			s, err := c.EtherCATMaster(id).SlaveState(ctx, address)
			r := newSlaveState(s)
			return r.text() + ", link " + r.Link, struct {
				Address uint16 `json:"address"`
				slaveState
			}{address, r}, err
		}, err
	})
}

var etherCATStates = map[string]adscodec.EtherCATState{
	"init": adscodec.EtherCATInit, "preop": adscodec.EtherCATPreOp, "boot": adscodec.EtherCATBootstrap,
	"safeop": adscodec.EtherCATSafeOp, "op": adscodec.EtherCATOp,
}

func newSetStateCmd(a *app) *cobra.Command {
	return a.changes(&cobra.Command{
		Use:   "set-state <init|preop|boot|safeop|op> [address]",
		Short: "Ask an EtherCAT master, or one slave, for another state (experimental)",
		Long: `Ask a master for another state, and with it all its slaves, or one slave with its address.
Outputs can change or go off, and with them a machine. The device took the request then:
adsctl ethercat state tells when the state is there.`,
		Example: "  adsctl ethercat set-state safeop 1001 --yes -H 192.0.2.10 -t 192.0.2.10.2.1",
		Args:    cobra.RangeArgs(1, 2),
	}, atMaster, func(args []string) (asked, error) {
		state, ok := etherCATStates[strings.ToLower(args[0])]
		if !ok {
			return nil, errs.New(errs.Usage, "usage", "state %q: want init, preop, boot, safeop or op", args[0])
		}
		var address uint16
		if len(args) == 2 {
			var err error
			if address, err = slaveAddress(args[1]); err != nil {
				return nil, err
			}
		}
		return func(ctx context.Context, c *client.Client, id ams.NetID) (string, any, error) {
			m, what := c.EtherCATMaster(id), "the master"
			var err error
			if address == 0 {
				err = m.SetState(ctx, client.SetEtherCATState{State: state, Confirm: true})
			} else {
				what = "slave " + numeral(address)
				err = m.SetSlaveState(ctx, address, state)
			}
			return "asked " + what + " for " + state.String(), struct {
				State   string `json:"state"`
				Address uint16 `json:"address,omitempty"`
				outcome
			}{state.String(), address, accepted}, err
		}, nil
	})
}

func newErrorsCmd(a *app) *cobra.Command {
	return a.asks(&cobra.Command{
		Use:     "errors <address>",
		Short:   "Read the CRC errors of each port of a slave (experimental)",
		Example: "  adsctl ethercat errors 1001 -H 192.0.2.10 -t 192.0.2.10.2.1",
		Args:    cobra.ExactArgs(1),
	}, atMaster, func(args []string) (asked, error) {
		address, err := slaveAddress(args[0])
		return func(ctx context.Context, c *client.Client, id ams.NetID) (string, any, error) {
			n, err := c.EtherCATMaster(id).Errors(ctx, address)
			return output.Table([][]string{{"Port A", numeral(n[0])}, {"Port B", numeral(n[1])}, {"Port C", numeral(n[2])}, {"Port D", numeral(n[3])}}), struct {
				Address uint16    `json:"address"`
				Ports   [4]uint32 `json:"ports"`
			}{address, n}, err
		}, err
	})
}

func newFramesCmd(a *app) *cobra.Command {
	cmd := a.asks(&cobra.Command{
		Use:     "frames",
		Short:   "Read how many frames a master sent and lost (experimental)",
		Example: "  adsctl ethercat frames -H 192.0.2.10 -t 192.0.2.10.2.1",
		Args:    cobra.NoArgs,
	}, atMaster, func([]string) (asked, error) {
		return func(ctx context.Context, c *client.Client, id ams.NetID) (string, any, error) {
			f, err := c.EtherCATMaster(id).Frames(ctx)
			return output.Table([][]string{{"FRAMES", "SENT", "LOST"}, {"cyclic", numeral(f.Cyclic), numeral(f.LostCyclic)}, {"acyclic", numeral(f.Acyclic), numeral(f.LostAcyclic)}}), struct {
				Time        uint32 `json:"time"`
				Cyclic      uint32 `json:"cyclic"`
				LostCyclic  uint32 `json:"lostCyclic"`
				Acyclic     uint32 `json:"acyclic"`
				LostAcyclic uint32 `json:"lostAcyclic"`
			}{f.Time, f.Cyclic, f.LostCyclic, f.Acyclic, f.LostAcyclic}, err
		}, nil
	})
	cmd.AddCommand(a.changes(&cobra.Command{
		Use:     "reset",
		Short:   "Set the counters to 0, also for others who read them (experimental)",
		Example: "  adsctl ethercat frames reset --yes -H 192.0.2.10 -t 192.0.2.10.2.1",
		Args:    cobra.NoArgs,
	}, atMaster, func([]string) (asked, error) {
		return func(ctx context.Context, c *client.Client, id ams.NetID) (string, any, error) {
			return "reset the counters of " + id.String(), accepted, c.EtherCATMaster(id).ResetFrames(ctx)
		}, nil
	}))
	return cmd
}

func newClocksCmd(a *app) *cobra.Command {
	cmd := a.asks(&cobra.Command{
		Use:   "clocks",
		Short: "Read how far the distributed clocks are apart (experimental)",
		Long: `Read the statistics of the distributed clocks. A master counts after adsctl ethercat clocks
start, and gives an error before. No source gives the units and the limits of the classes.`,
		Example: "  adsctl ethercat clocks -H 192.0.2.10 -t 192.0.2.10.2.1",
		Args:    cobra.NoArgs,
	}, atMaster, func([]string) (asked, error) {
		return func(ctx context.Context, c *client.Client, id ams.NetID) (string, any, error) {
			s, err := c.EtherCATMaster(id).Clocks(ctx)
			rows := [][]string{{"DIFFERENCES", "POSITIVE", "NEGATIVE"}, {"all", numeral(s.Positive), numeral(s.Negative)}}
			for i := range s.PositiveClasses {
				rows = append(rows, []string{"class " + strconv.Itoa(i+1), numeral(s.PositiveClasses[i]), numeral(s.NegativeClasses[i])})
			}
			return fmt.Sprintf("%d differences, %d at most\n", s.Count, s.MaxDifference) + output.Table(rows), struct {
				Count    uint32   `json:"count"`
				Positive uint32   `json:"positive"`
				Negative uint32   `json:"negative"`
				Maximum  uint32   `json:"maximum"`
				Above    []uint32 `json:"positiveClasses"`
				Below    []uint32 `json:"negativeClasses"`
			}{s.Count, s.Positive, s.Negative, s.MaxDifference, s.PositiveClasses[:], s.NegativeClasses[:]}, err
		}, nil
	})
	for _, k := range []struct {
		name, short string
		do          func(*client.EtherCATMaster, context.Context) error
	}{
		{"start", "Start the statistics", (*client.EtherCATMaster).StartClocks},
		{"stop", "Stop the statistics", (*client.EtherCATMaster).StopClocks},
		{"clear", "Set the statistics to 0", (*client.EtherCATMaster).ClearClocks},
	} {
		cmd.AddCommand(a.changes(&cobra.Command{
			Use:     k.name,
			Short:   k.short + " (experimental)",
			Example: "  adsctl ethercat clocks " + k.name + " --yes -H 192.0.2.10 -t 192.0.2.10.2.1",
			Args:    cobra.NoArgs,
		}, atMaster, func([]string) (asked, error) {
			return func(ctx context.Context, c *client.Client, id ams.NetID) (string, any, error) {
				return "clock statistics of " + id.String() + ": " + k.name, accepted, k.do(c.EtherCATMaster(id), ctx)
			}, nil
		}))
	}
	return cmd
}

var datagramTypes = map[string]adscodec.EtherCATCommandType{
	"APRD": adscodec.EtherCATAPRD, "APWR": adscodec.EtherCATAPWR, "APRW": adscodec.EtherCATAPRW,
	"FPRD": adscodec.EtherCATFPRD, "FPWR": adscodec.EtherCATFPWR, "FPRW": adscodec.EtherCATFPRW,
	"BRD": adscodec.EtherCATBRD, "BWR": adscodec.EtherCATBWR, "BRW": adscodec.EtherCATBRW,
	"LRD": adscodec.EtherCATLRD, "LWR": adscodec.EtherCATLWR, "LRW": adscodec.EtherCATLRW,
}

// newDatagramCmd always needs --yes: some registers change when they are read.
func newDatagramCmd(a *app) *cobra.Command {
	return a.changes(&cobra.Command{
		Use:   "datagram <type> <position> <register> [hex]",
		Short: "Send an EtherCAT datagram with 4 bytes to the bus (experimental)",
		Long: `Send a datagram to the bus while the machine runs, and print it as it came back with its
working counter. The type is that of EtherCAT: APRD, FPRD, BRD or LRD to read, and APWR,
APRW, FPWR, FPRW, BWR, BRW, LWR or LRW, which write the 4 bytes in hex. A write can change
any register of a slave. Some registers also change when they are read, so every type
needs --yes.

For a logical address, position is its lower half and register its upper half.`,
		Example: "  adsctl ethercat datagram BRD 0 0x130 --yes -H 192.0.2.10 -t 192.0.2.10.2.1",
		Args:    cobra.RangeArgs(3, 4),
	}, atMaster, func(args []string) (asked, error) {
		var d adscodec.EtherCATCommand
		name := strings.ToUpper(args[0])
		if d.Type = datagramTypes[name]; d.Type == 0 {
			return nil, errs.New(errs.Usage, "usage", "type %q: want one of EtherCAT, such as BRD or FPWR", args[0])
		}
		if d.Type.OnlyReads() == (len(args) == 4) {
			return nil, errs.New(errs.Usage, "usage", "%s: a type that writes takes 4 bytes in hex, and one that reads takes none", name)
		}
		position, err := parseUint("position", args[1], 16)
		if err != nil {
			return nil, err
		}
		register, err := parseUint("register", args[2], 16)
		if err != nil {
			return nil, err
		}
		d.Position, d.Offset = uint16(position), uint16(register)
		if len(args) == 4 {
			b, err := parseHex("bytes", args[3])
			if err == nil && len(b) != len(d.Data) {
				err = errs.Invalid("bytes %q: want 4", args[3])
			}
			if err != nil {
				return nil, err
			}
			copy(d.Data[:], b)
		}
		return func(ctx context.Context, c *client.Client, id ams.NetID) (string, any, error) {
			m, got := c.EtherCATMaster(id), adscodec.EtherCATCommand{}
			var err error
			if d.Type.OnlyReads() {
				got, err = m.Command(ctx, d)
			} else {
				got, err = m.ChangeCommand(ctx, client.EtherCATChange{EtherCATCommand: d, Confirm: true})
			}
			return fmt.Sprintf("%s %d %#04x: 0x%x, working counter %d", name, got.Position, got.Offset, got.Data, got.Counter), struct {
				Type     string `json:"type"`
				Position uint16 `json:"position"`
				Register uint16 `json:"register"`
				Hex      string `json:"hex"`
				Counter  uint16 `json:"workingCounter"`
				outcome
			}{name, got.Position, got.Offset, hex.EncodeToString(got.Data[:]), got.Counter, accepted}, err
		}, nil
	})
}

func newCoECmd(a *app) *cobra.Command {
	cmd := group("coe", "Read and write objects of a slave, CANopen over EtherCAT (experimental)", `The object dictionary of an EtherCAT slave. An object is index:subindex, such as 0x1018:1;
the subindex is 0 without one.`, "  adsctl ethercat coe read 1001 0x1018:1 --type UDINT -H 192.0.2.10 -t 192.0.2.10.2.1")
	cmd.AddCommand(newCoEListCmd(a), newCoEReadCmd(a), newCoEWriteCmd(a))
	return cmd
}

func newCoEListCmd(a *app) *cobra.Command {
	return a.asks(&cobra.Command{
		Use:     "list <address>",
		Short:   "List the indexes of the objects of a slave (experimental)",
		Example: "  adsctl ethercat coe list 1001 -H 192.0.2.10 -t 192.0.2.10.2.1",
		Args:    cobra.ExactArgs(1),
	}, atSlave, func(args []string) (asked, error) {
		address, err := slaveAddress(args[0])
		return func(ctx context.Context, c *client.Client, id ams.NetID) (string, any, error) {
			list, err := c.EtherCATMaster(id).Slave(address).Objects(ctx)
			lines := make([]string, len(list))
			for i, n := range list {
				lines[i] = fmt.Sprintf("%#04x", n)
			}
			return strings.Join(lines, "\n"), struct {
				Address uint16   `json:"address"`
				Objects []uint16 `json:"objects"`
			}{address, append([]uint16{}, list...)}, err
		}, err
	})
}

func newCoEReadCmd(a *app) *cobra.Command {
	o := object{}
	cmd := o.reads(a, &cobra.Command{
		Use:     "read <address> <index:subindex>",
		Short:   "Read an object of a slave (experimental)",
		Example: "  adsctl ethercat coe read 1001 0x1008 --type 'STRING(20)' -H 192.0.2.10 -t 192.0.2.10.2.1",
		Args:    cobra.ExactArgs(2),
	}, atSlave)
	completeFlag(cmd, &o)
	return cmd
}

func newCoEWriteCmd(a *app) *cobra.Command {
	o := object{}
	cmd := o.writes(a, &cobra.Command{
		Use:     "write <address> <index:subindex> <value>",
		Short:   "Write an object of a slave (experimental)",
		Long:    "Write an object. It can configure a drive or an output that is in use.",
		Example: "  adsctl ethercat coe write 1001 0x8010:1 4000 --type UINT --yes -H 192.0.2.10 -t 192.0.2.10.2.1",
		Args:    cobra.ExactArgs(3),
	}, atSlave)
	completeFlag(cmd, &o)
	return cmd
}

func completeFlag(cmd *cobra.Command, o *object) {
	cmd.Flags().BoolVar(&o.complete, "complete", false, "All subindexes at once, from the given one on")
}

func newSoECmd(a *app) *cobra.Command {
	cmd := group("soe", "Read and write parameters of a servo drive, SoE (experimental)", `The parameters (IDN) of a servo drive over EtherCAT, such as S-0-0036, P-0-0100, or the
number 36.`, "  adsctl ethercat soe read 1001 S-0-0036 --type INT -H 192.0.2.10 -t 192.0.2.10.2.1")
	cmd.AddCommand(newSoEReadCmd(a), newSoEWriteCmd(a))
	return cmd
}

var soeElements = map[string]adscodec.SoEElement{
	"status": adscodec.SoEDataStatus, "name": adscodec.SoEName, "attribute": adscodec.SoEAttribute, "unit": adscodec.SoEUnit,
	"minimum": adscodec.SoEMinimum, "maximum": adscodec.SoEMaximum, "value": adscodec.SoEValue, "default": adscodec.SoEDefault,
}

// driveParameter is a parameter of a drive as it is given on the command line.
type driveParameter struct {
	given
	drive   uint8
	element string
}

func (p *driveParameter) flags(cmd *cobra.Command, write bool) {
	p.given.flags(cmd, write)
	cmd.Flags().Uint8Var(&p.drive, "drive", 0, "Number of the drive in a slave with several, 0 to 7")
	if !write {
		cmd.Flags().StringVar(&p.element, "element", "value", "Part of the parameter: value, name, attribute, unit, minimum, maximum, default or status")
	}
}

// parseIDN takes S-0-0036, P-0-0100 or a number. The parts are a bit for S or P, 3 for the
// parameter set and 12 for the number.
func parseIDN(s string) (uint16, error) {
	parts := strings.Split(strings.ToUpper(s), "-")
	if len(parts) != 3 || parts[0] != "S" && parts[0] != "P" {
		n, err := parseUint("parameter", s, 16)
		return uint16(n), err
	}
	set, err := strconv.ParseUint(parts[1], 10, 3)
	n, err2 := strconv.ParseUint(parts[2], 10, 12)
	if err != nil || err2 != nil {
		return 0, errs.Invalid("parameter %q: want one from S-0-0000 to P-7-4095", s)
	}
	idn := uint16(set<<12 | n)
	if parts[0] == "P" {
		idn |= 1 << 15
	}
	return idn, nil
}

func (p *driveParameter) parse(args []string) (address uint16, idn client.Parameter, err error) {
	if address, err = slaveAddress(args[0]); err != nil {
		return 0, idn, err
	}
	if idn.IDN, err = parseIDN(args[1]); err != nil {
		return 0, idn, err
	}
	if p.drive > adscodec.MaxSoEDrive {
		return 0, idn, errs.New(errs.Usage, "usage", "--drive %d: want 0 to %d", p.drive, adscodec.MaxSoEDrive)
	}
	idn.Drive = p.drive
	if p.element == "" { // a write
		return address, idn, nil
	}
	if idn.Element = soeElements[p.element]; idn.Element == 0 {
		return 0, idn, errs.New(errs.Usage, "usage", "--element %q: want value, name, attribute, unit, minimum, maximum, default or status", p.element)
	}
	return address, idn, p.check()
}

func newSoEReadCmd(a *app) *cobra.Command {
	p := driveParameter{}
	cmd := a.asks(&cobra.Command{
		Use:     "read <address> <parameter>",
		Short:   "Read a parameter of a drive, or a part of it (experimental)",
		Example: "  adsctl ethercat soe read 1001 S-0-0036 --type INT -H 192.0.2.10 -t 192.0.2.10.2.1",
		Args:    cobra.ExactArgs(2),
	}, atSlave, func(args []string) (asked, error) {
		address, idn, err := p.parse(args)
		return func(ctx context.Context, c *client.Client, id ams.NetID) (string, any, error) {
			b, err := c.EtherCATMaster(id).Slave(address).ReadParameter(ctx, idn, maxObject)
			if err != nil {
				return "", nil, err
			}
			v, err := p.show(args[1], b)
			return v.line(), v, err
		}, err
	})
	p.flags(cmd, false)
	return cmd
}

func newSoEWriteCmd(a *app) *cobra.Command {
	p := driveParameter{}
	cmd := a.changes(&cobra.Command{
		Use:     "write <address> <parameter> <value>",
		Short:   "Write a parameter of a drive (experimental)",
		Long:    "Write the value of a parameter. It can configure a drive that is moving.",
		Example: "  adsctl ethercat soe write 1001 S-0-0036 100 --type INT --yes -H 192.0.2.10 -t 192.0.2.10.2.1",
		Args:    cobra.ExactArgs(3),
	}, atSlave, func(args []string) (asked, error) {
		address, idn, err := p.parse(args)
		if err != nil {
			return nil, err
		}
		b, err := p.given.parse(args[2])
		return func(ctx context.Context, c *client.Client, id ams.NetID) (string, any, error) {
			return wrote(args[1], b, c.EtherCATMaster(id).Slave(address).WriteParameter(ctx, idn, b))
		}, err
	})
	p.flags(cmd, true)
	return cmd
}
