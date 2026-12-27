// SPDX-License-Identifier: MIT

package cmd

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"net"

	"github.com/spf13/cobra"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/ams"
	"github.com/otfabric/go-ads/client"
	"github.com/otfabric/go-ads/connect"

	"github.com/otfabric/adsctl/internal/errs"
	"github.com/otfabric/adsctl/internal/output"
)

// runtimes are the AMS ports that doctor asks for their state.
var runtimes = []struct {
	port uint16
	name string
}{{adscodec.PortSystemService, "System service"}, {plcPort, "PLC, TwinCAT 3"}, {801, "PLC, TwinCAT 2"}}

type runtimeState struct {
	Port uint16 `json:"port"`
	Name string `json:"name"`
	*state
	Error *errs.Error `json:"error,omitempty"`
}

func newDoctorCmd(a *app) *cobra.Command {
	var host, target, source string
	var secured clientTLS
	cmd := &cobra.Command{
		Use:   "doctor <device>",
		Short: "Find out why a device cannot be reached",
		Long: `Go the way to a device step by step, with its network address only: ask for the AMS
NetID on UDP port 48899, connect to the AMS router on TCP port 48898, and read the state
of the device and of its PLC runtimes. When a step fails, adsctl says which one and what
to look at. With --target, a device that does not answer on UDP is tried too.

It changes nothing on the device and adds no route.`,
		Example: "  adsctl doctor 192.0.2.10",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			opts := []client.Option{client.WithRequestTimeout(a.timeout), client.WithLogger(a.logger)}
			var id ams.NetID
			if target != "" {
				addr, err := parseAddr("--target", target, plcPort)
				if err != nil {
					return err
				}
				id = addr.NetID
			}
			if source != "" {
				addr, err := parseAddr("--source", source, sourcePort)
				if err != nil {
					return err
				}
				opts = append(opts, client.WithLocalAddr(addr))
			}
			s, err := secured.settings()
			if err != nil {
				return err
			}
			if s != nil {
				opts = append(opts, client.WithTLS(*s))
			}
			if host == "" {
				if host = args[0]; hasPort(host) { // that of the discovery
					host, _, _ = net.SplitHostPort(host)
				}
			}
			return a.doctor(cmd.Context(), args[0], host, id, opts, s != nil)
		},
	}
	f := cmd.Flags()
	f.StringVarP(&host, "host", "H", "", "TCP `address` of the AMS router, with an optional port, when it is not that of the device")
	f.StringVarP(&target, "target", "t", "", "AMS `address` that the device has to have, NetID; a port is not used")
	f.StringVar(&source, "source", env("ADSCTL_SOURCE", ""), "AMS `address` of adsctl, NetID[:port], to which the device needs a route; the local IPv4 address with .1.1 by default (env ADSCTL_SOURCE)")
	secured.flags(cmd)
	for _, n := range []string{"host", "target", "source"} {
		_ = cmd.RegisterFlagCompletionFunc(n, cobra.NoFileCompletions)
	}
	return cmd
}

func hasPort(address string) bool {
	_, _, err := net.SplitHostPort(address)
	return err == nil
}

func (a *app) doctor(ctx context.Context, device, host string, id ams.NetID, opts []client.Option, secured bool) error {
	var about found
	d, err := a.identify(ctx, device)
	switch {
	case err == nil:
		about = newFound(d)
		if id == (ams.NetID{}) {
			id = d.Addr.NetID
		} else if id != d.Addr.NetID {
			return fmt.Errorf("%w: %s says it is %s, and --target is %s", client.ErrOtherDevice, output.Safe(device), d.Addr.NetID, id)
		}
	case id == (ams.NetID{}) || errors.Is(err, context.Canceled):
		return err
	default:
		a.warn("the device does not say who it is: %s", output.Safe(err.Error()))
	}
	dialing, cancel := context.WithTimeout(ctx, 2*a.timeout)
	defer cancel()
	c, err := connect.Dial(dialing, host, connect.Options{NetID: id, Client: opts})
	if err != nil {
		return a.diagnosis(err, id, device, secured)
	}
	defer func() { _ = c.Client.Close() }()
	source := c.Client.LocalAddr().String()
	rows := [][]string{{"Device", id.String()}}
	if about.Address != "" {
		rows = append(rows, []string{"Name", output.Safe(label(about))}, []string{"TwinCAT", cmp.Or(about.Version, "-")})
	}
	rows = append(rows, []string{"Router", output.Safe(host)}, []string{"Route", "the device answers " + source})
	var states []runtimeState
	for _, r := range runtimes {
		s := runtimeState{Port: r.port, Name: r.name}
		got, err := c.Client.Device(ams.Addr{NetID: id, Port: r.port}).State(ctx)
		text := got.ADS.String()
		if err != nil {
			if s.Error = errs.Classify(err); s.Error.ADSError == nil { // the connection, and not only this port
				return err
			}
			text = "nothing there: " + s.Error.Message
		} else {
			now := newState(got)
			s.state = &now
		}
		states = append(states, s)
		rows = append(rows, []string{fmt.Sprintf("%s (%d)", r.name, r.port), output.Safe(text)})
	}
	return a.result("doctor", output.Table(rows), struct {
		Device   found          `json:"device"`
		Target   string         `json:"target"`
		Router   string         `json:"router"`
		Source   string         `json:"source"`
		Runtimes []runtimeState `json:"runtimes"`
	}{about, id.String(), host, source, states})
}

// diagnosis says what to look at when the device was not reached.
func (a *app) diagnosis(err error, id ams.NetID, device string, secured bool) error {
	e := *errs.Classify(err)
	switch {
	case errors.Is(err, connect.ErrRouteMissing) && secured:
		e.Hint = "the router took the certificate and did not answer: does it have a Secure ADS route to the AMS NetID of this machine?"
	case errors.Is(err, connect.ErrRouteMissing):
		e.Hint = fmt.Sprintf("the router of %s took the connection and did not answer: most likely it has no route to this machine. Add one on the device, or with adsctl route add-with-password %s. When it has one, compare its AMS NetID with --source, and its address with that of this machine", id, output.Safe(device))
	case e.Hint == "" && (e.Kind == errs.Timeout || e.Kind == errs.Transport):
		e.Hint = "the AMS router takes no connection: check a firewall on TCP port 48898, or 8016 with Secure ADS, and that TwinCAT runs"
	}
	return &e
}
