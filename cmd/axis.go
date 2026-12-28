// SPDX-License-Identifier: MIT

package cmd

import (
	"context"
	"encoding/json"
	"fmt"
	"math"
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

const atNC = "an NC at AMS port 500, or an axis with this ID"

func newAxisCmd(a *app) *cobra.Command {
	cmd := group("axis", "Read, reset and stop the axes of the NC (experimental)", `The axes of the NC of a TwinCAT device, at AMS port 500. No command moves an axis. The requests
are those that Beckhoff documents; no device was tested.`, "  adsctl axis list -H 192.0.2.10 -t 192.0.2.10.1.1")
	cmd.AddCommand(newAxisListCmd(a), newAxisStatusCmd(a), newAxisWatchCmd(a), newAxisResetCmd(a), newAxisStopCmd(a))
	return cmd
}

func parseAxis(s string) (uint32, error) {
	n, err := parseUint("axis", s, 32)
	if err == nil && (n == 0 || n > adscodec.MaxAxisID) {
		err = errs.New(errs.Usage, "usage", "axis %d: the ID is from 1 to %d", n, adscodec.MaxAxisID)
	}
	return uint32(n), err
}

type axisInfo struct {
	ID      uint32 `json:"id"`
	Name    string `json:"name"`
	NameHex string `json:"nameHex,omitempty"`
	Type    string `json:"type"`
	Number  uint32 `json:"typeNumber"`
	Cycle   string `json:"cycle"`
	Unit    string `json:"unit"`
	UnitHex string `json:"unitHex,omitempty"`
}

func newAxisInfo(i adscodec.AxisInfo) axisInfo {
	x := axisInfo{ID: i.ID, Type: i.Type.String(), Number: uint32(i.Type), Cycle: i.Cycle.String()}
	x.Name, x.NameHex = deviceText(i.Name)
	x.Unit, x.UnitHex = deviceText(i.Unit)
	return x
}

func newAxisListCmd(a *app) *cobra.Command {
	return a.asks(&cobra.Command{
		Use:     "list",
		Short:   "List the axes with name, type, cycle time and unit (experimental)",
		Long:    `List the axes of the NC. The exit code is 7 when the device did not describe some of them.`,
		Example: "  adsctl axis list -H 192.0.2.10 -t 192.0.2.10.1.1",
		Args:    cobra.NoArgs,
	}, atNC, func([]string) (asked, error) {
		return func(ctx context.Context, c *client.Client, id ams.NetID) (string, any, error) {
			n := c.NC(id)
			ids, err := n.Axes(ctx)
			if err != nil {
				return "", nil, err
			}
			p := &partly{where: atNC, rows: [][]string{{"ID", "NAME\tTYPE\tCYCLE\tUNIT"}}}
			out := struct {
				Axes   []axisInfo             `json:"axes"`
				Errors map[string]*errs.Error `json:"errors,omitempty"`
			}{Axes: []axisInfo{}}
			for _, axis := range ids {
				x := ask(p, numeral(axis), numeral(axis), func() (axisInfo, error) {
					i, err := n.Axis(axis).Info(ctx)
					return newAxisInfo(i), err
				}, func(x axisInfo) string {
					return strings.Join([]string{output.Safe(x.Name), x.Type, x.Cycle, output.Safe(x.Unit)}, "\t")
				})
				if x != nil {
					out.Axes = append(out.Axes, *x)
				}
			}
			out.Errors = p.errors
			if len(ids) == 0 {
				return "no axes", out, nil
			}
			return axisTable(p.rows), out, p.err()
		}, nil
	})
}

// axisTable splits the cells that ask puts into one.
func axisTable(rows [][]string) string {
	for i, r := range rows {
		rows[i] = append(r[:1:1], strings.Split(r[1], "\t")...)
	}
	return output.Table(rows)
}

// real is a number whose JSON is a string when it is none, as for the value of a variable.
type real float64

func (r real) MarshalJSON() ([]byte, error) {
	if f := float64(r); !math.IsNaN(f) && !math.IsInf(f, 0) {
		return json.Marshal(f)
	}
	return json.Marshal(decimal(r))
}

type axisState struct {
	Error           uint32 `json:"error"`
	Position        real   `json:"position"`
	SetPosition     real   `json:"setPosition"`
	Velocity        real   `json:"velocity"`
	SetVelocity     real   `json:"setVelocity"`
	OverridePercent real   `json:"overridePercent"`
	Lag             real   `json:"lag"`
	Torque          real   `json:"torque"`
	SetTorque       real   `json:"setTorque"`
	StatusWord      uint32 `json:"statusWord"`
	ControlWord     uint32 `json:"controlWord"`
}

func newAxisState(s adscodec.AxisState) axisState {
	return axisState{s.Error, real(s.Position), real(s.SetPosition), real(s.Velocity), real(s.SetVelocity), real(s.Override) / 1e4, real(s.Lag), real(s.Torque), real(s.SetTorque), s.Status, s.Control}
}

func decimal(v real) string { return strconv.FormatFloat(float64(v), 'g', -1, 64) }

func ofSet(is, set real) string { return decimal(is) + " (set " + decimal(set) + ")" }

type axisStatus struct {
	Ready      bool     `json:"ready"`
	Failed     bool     `json:"failed"`
	ErrorCode  uint32   `json:"errorCode"`
	Flags      []string `json:"flags"`
	Motion     string   `json:"motion"`
	Number     uint32   `json:"motionNumber"`
	Mode       uint32   `json:"mode"`
	Homing     uint32   `json:"homing"`
	Coupling   uint32   `json:"coupling"`
	Monitoring uint32   `json:"monitoring"`
}

func newAxisStatus(s adscodec.AxisStatus) axisStatus {
	x := axisStatus{s.Ready, s.Failed, s.ErrorCode, []string{}, s.Motion.String(), uint32(s.Motion), s.Mode, s.Homing, s.Coupling, s.Monitoring}
	for _, f := range []struct {
		on   bool
		name string
	}{
		{s.Ready, "ready"}, {s.Referenced, "referenced"}, {s.Protected, "protected"}, {s.Rapid, "rapid"}, {s.InvalidIO, "invalid-io"}, {s.Failed, "failed"},
		{s.MovingUp, "moving-up"}, {s.MovingDown, "moving-down"}, {s.Standstill, "standstill"}, {s.Referencing, "referencing"}, {s.InPositionWindow, "in-position-window"},
		{s.AtTarget, "at-target"}, {s.ConstantVelocity, "constant-velocity"}, {s.ModePending, "mode-pending"}, {s.Busy, "busy"},
	} {
		if f.on {
			x.Flags = append(x.Flags, f.name)
		}
	}
	return x
}

func newAxisStatusCmd(a *app) *cobra.Command {
	return a.asks(&cobra.Command{
		Use:   "status <axis>",
		Short: "Read where an axis is, its flags and its error (experimental)",
		Long: `Read the position, velocity and lag of an axis, its flags and its error. These are several
requests, so the values can be of different cycles.

The numbers of the mode, homing and coupling have no names: Beckhoff does not document them
with the others. The exit code is 7 when the device did not answer all of it.`,
		Example: "  adsctl axis status 1 -H 192.0.2.10 -t 192.0.2.10.1.1",
		Args:    cobra.ExactArgs(1),
	}, atNC, func(args []string) (asked, error) {
		n, err := parseAxis(args[0])
		return func(ctx context.Context, c *client.Client, id ams.NetID) (string, any, error) {
			axis, p := c.NC(id).Axis(n), &partly{where: atNC}
			var out struct {
				Axis   *axisInfo              `json:"axis,omitempty"`
				State  *axisState             `json:"state,omitempty"`
				Status *axisStatus            `json:"status,omitempty"`
				Errors map[string]*errs.Error `json:"errors,omitempty"`
			}
			unit := ""
			out.Axis = ask(p, "Axis", "axis", func() (axisInfo, error) {
				i, err := axis.Info(ctx)
				return newAxisInfo(i), err
			}, func(x axisInfo) string {
				unit = " " + output.Safe(x.Unit)
				return fmt.Sprintf("%d %s, %s, every %s", x.ID, output.Safe(x.Name), x.Type, x.Cycle)
			})
			out.State = ask(p, "Position", "state", func() (axisState, error) {
				s, err := axis.State(ctx)
				return newAxisState(s), err
			}, func(s axisState) string { return ofSet(s.Position, s.SetPosition) + unit })
			if s := out.State; s != nil {
				p.rows = append(p.rows, []string{"Velocity", ofSet(s.Velocity, s.SetVelocity) + unit + "/s"}, []string{"Override", decimal(s.OverridePercent) + " %"},
					[]string{"Lag", decimal(s.Lag) + unit}, []string{"Error of the state", fmt.Sprintf("%#x", s.Error)})
			}
			out.Status = ask(p, "Flags", "status", func() (axisStatus, error) {
				s, err := axis.Status(ctx)
				return newAxisStatus(s), err
			}, func(s axisStatus) string { return strings.Join(s.Flags, ", ") })
			if s := out.Status; s != nil {
				p.rows = append(p.rows, []string{"Motion", s.Motion}, []string{"Error", fmt.Sprintf("%#x", s.ErrorCode)})
			}
			out.Errors = p.errors
			return output.Table(p.rows), out, p.err()
		}, err
	})
}

type axisRecord struct {
	Time string `json:"time"`
	axisState
	Lost uint64 `json:"lost"`
}

func (a *app) axisSample(s client.AxisSample) error {
	r := axisRecord{timeOf(s.Time), newAxisState(s.State), s.Lost}
	line := fmt.Sprintf("%s position %s, velocity %s, lag %s, error %#x", r.Time, ofSet(r.Position, r.SetPosition), ofSet(r.Velocity, r.SetVelocity), decimal(r.Lag), r.Error)
	if r.Lost > 0 {
		line += fmt.Sprintf(" [%d lost]", r.Lost)
	}
	return a.record("sample", line, r)
}

func axisNotRead(s client.AxisSample) error { return s.Err }

func newAxisWatchCmd(a *app) *cobra.Command {
	t := target{system: true}
	var count uint64
	var duration, cycle time.Duration
	cmd := &cobra.Command{
		Use:   "watch <axis>",
		Short: "Print the state of an axis as it changes over time (experimental)",
		Long: `Print a line with the position, velocity, lag and error of an axis in every --cycle, until a
signal ends it.

With --count, the exit code is 5 when --duration ends before.`,
		Example: "  adsctl axis watch 1 --cycle 100ms -H 192.0.2.10 -t 192.0.2.10.1.1",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			n, err := parseAxis(args[0])
			if err != nil {
				return err
			}
			if duration < 0 || cycle <= 0 {
				return errs.New(errs.Usage, "usage", "--duration must not be negative, and --cycle has to be more than 0")
			}
			return a.connect(cmd.Context(), &t, func(ctx context.Context, c *client.Client, d *client.Device) error {
				return stream(ctx, a, atNC, limits{count, duration, "samples"}, func(ctx context.Context, give func(client.AxisSample)) (*client.Subscription, error) {
					return c.NC(d.Addr().NetID).Axis(n).WatchState(ctx, cycle, give)
				}, a.axisSample, axisNotRead)
			})
		},
	}
	t.flags(cmd)
	cmd.Flags().DurationVar(&cycle, "cycle", 100*time.Millisecond, "`Time` between two samples")
	cmd.Flags().Uint64VarP(&count, "count", "n", 0, "End after this many samples")
	cmd.Flags().DurationVar(&duration, "duration", 0, "End after this time")
	return cmd
}

func newAxisResetCmd(a *app) *cobra.Command {
	return a.axisFunction("reset", "Reset the error of an axis (experimental)", `Reset an axis, which ends its error when the cause is gone. **An error can be what keeps a
machine still**: look at the machine first. The answer of the device says that it took the
request, and not that the axis is ready: read "axis status" after it.`, (*client.Axis).Reset)
}

func newAxisStopCmd(a *app) *cobra.Command {
	return a.axisFunction("stop", "Stop an axis (experimental)", `Stop an axis, as the NC does it for a program. **This is no emergency stop and no safety function**: it comes late,
or not at all when the connection fails. The answer of the device says that it took the
request, and not that the axis stands still.`, (*client.Axis).Stop)
}

func (a *app) axisFunction(name, short, long string, do func(*client.Axis, context.Context) error) *cobra.Command {
	return a.changes(&cobra.Command{
		Use:     name + " <axis>",
		Short:   short,
		Long:    long,
		Example: "  adsctl axis " + name + " 1 --yes -H 192.0.2.10 -t 192.0.2.10.1.1",
		Args:    cobra.ExactArgs(1),
	}, atNC, func(args []string) (asked, error) {
		n, err := parseAxis(args[0])
		return func(ctx context.Context, c *client.Client, id ams.NetID) (string, any, error) {
			return name + " of axis " + numeral(n) + ": the NC took the request", struct {
				Axis uint32 `json:"axis"`
				outcome
			}{n, accepted}, do(c.NC(id).Axis(n), ctx)
		}, err
	})
}
