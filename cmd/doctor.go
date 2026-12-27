// SPDX-License-Identifier: MIT

package cmd

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"slices"
	"strings"
	"sync"
	"time"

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
	Port   uint16 `json:"port"`
	Name   string `json:"name"`
	Status string `json:"status"`
	*state
	Error *errs.Error `json:"error,omitempty"`
}

// What a port did, for runtimeState.Status.
const (
	portAnswered = "answered"  // with its state
	portMissing  = "no_port"   // the router says that nothing is there
	portRefused  = "refused"   // it does not permit the request
	portError    = "ads_error" // any other error of the device
	portSilent   = "no_answer" // the time ran out, or the connection ended
	portFailed   = "failed"    // an answer that cannot be read
)

// portStatus are the errors of a device that do not count as portError.
var portStatus = map[adscodec.ReturnCode]string{
	adscodec.CodeTargetPortNotFound: portMissing, 0xD: portMissing, 0x748: portMissing, // not connected, not open
	adscodec.CodeAccessDenied: portRefused, adscodec.CodeInvalidAccess: portRefused, 0x1E: portRefused, // by Secure ADS
}

func statusOf(err error) string {
	code, answered := errors.AsType[adscodec.ReturnCode](err)
	switch {
	case err == nil:
		return portAnswered
	case answered:
		return cmp.Or(portStatus[code], portError)
	case errors.Is(err, client.ErrTimeout), errors.Is(err, client.ErrConnectionLost):
		return portSilent
	}
	return portFailed
}

func newDoctorCmd(a *app) *cobra.Command {
	var host, target, source string
	var secured clientTLS
	cmd := &cobra.Command{
		Use:   "doctor <device>",
		Short: "Find out why a device cannot be reached",
		Long: `Go the way to a device step by step, with its network address only: ask for the AMS
NetID on UDP port 48899, connect to the AMS router on TCP port 48898, and read the state
of the system service and of the PLC runtimes, each on its own: one that is missing or
refuses does not hide the others. When a step fails, adsctl says which one and what to
look at. With --target, a device that does not answer on UDP is tried too.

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
	p := prober{ctx: ctx, host: host, id: id, opts: opts, limit: 2 * a.timeout}
	defer p.close()
	if err := p.dial(); err != nil {
		return a.diagnosis(err, id, device, secured)
	}
	source := p.c.LocalAddr().String()
	probes := p.run()
	if err := ctx.Err(); err != nil {
		return err
	}
	if !slices.ContainsFunc(probes, func(p probe) bool { return p.err == nil }) {
		return a.diagnosis(p.failure(probes), id, device, secured)
	}
	rows := [][]string{{"Device", id.String()}}
	if about.Address != "" {
		rows = append(rows, []string{"Name", output.Safe(label(about))}, []string{"TwinCAT", cmp.Or(about.Version, "-")})
	}
	rows = append(rows, []string{"Router", output.Safe(host)}, []string{"Route", "the device answers " + source})
	var states []runtimeState
	for i, r := range runtimes {
		s, text := runtimeState{Port: r.port, Name: r.name, Status: statusOf(probes[i].err)}, probes[i].state.ADS.String()
		if err := probes[i].err; err != nil {
			s.Error = errs.Classify(err)
			text = probes[i].text()
		} else {
			now := newState(probes[i].state)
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

// probe is what one of the runtimes did.
type probe struct {
	state adscodec.DeviceState
	err   error
}

// text says it for people.
func (p probe) text() string {
	says := map[string]string{portMissing: "nothing there: ", portRefused: "there, and refuses the request: ", portError: "answers with an error: ", portSilent: "no answer: "}
	return says[statusOf(p.err)] + p.err.Error()
}

// prober asks the runtimes for their state, and connects again when the connection ended.
type prober struct {
	ctx   context.Context
	host  string
	id    ams.NetID
	opts  []client.Option
	limit time.Duration // for a connection

	c     *client.Client
	heard bool // anything from the device
}

func (p *prober) close() {
	if p.c != nil {
		s := p.c.Stats()
		p.heard = p.heard || s.Answers+s.Notifications+s.Malformed+s.Unmatched > 0
		_ = p.c.Close()
		<-p.c.Done() // the log is written
		p.c = nil
	}
}

func (p *prober) dial() (err error) {
	p.close()
	ctx, cancel := context.WithTimeout(p.ctx, p.limit)
	defer cancel()
	p.c, err = client.Dial(ctx, p.host, p.opts...)
	return err
}

func (p *prober) ask(port uint16) (r probe) {
	r.state, r.err = p.c.Device(ams.Addr{NetID: p.id, Port: port}).State(p.ctx)
	return r
}

// run asks all runtimes at the same time, so that a silent one costs no more than its
// own timeout. A router can end the connection because of one of them: those that lost
// their answer that way are asked once more, each on a connection of its own.
func (p *prober) run() []probe {
	out := make([]probe, len(runtimes))
	var all sync.WaitGroup
	for i, r := range runtimes {
		all.Go(func() { out[i] = p.ask(r.port) })
	}
	all.Wait()
	for i, r := range runtimes {
		if p.ctx.Err() != nil || !errors.Is(out[i].err, client.ErrConnectionLost) {
			continue
		}
		if err := p.dial(); err != nil {
			out[i].err = fmt.Errorf("%w, and no new one: %w", out[i].err, err)
			break
		}
		out[i] = p.ask(r.port)
	}
	p.close()
	return out
}

// failure is the error of a device of which no runtime gave its state.
func (p *prober) failure(probes []probe) error {
	heard := p.heard || slices.ContainsFunc(probes, func(p probe) bool {
		return statusOf(p.err) != portSilent || errors.Is(p.err, io.ErrUnexpectedEOF) // which was a part of something
	})
	if !heard {
		return fmt.Errorf("%w: %w", connect.ErrRouteMissing, probes[0].err)
	}
	// The one that says most: what refuses is there.
	order := []string{portRefused, portError, portFailed, portSilent, portMissing}
	first := slices.MinFunc(probes, func(a, b probe) int {
		return slices.Index(order, statusOf(a.err)) - slices.Index(order, statusOf(b.err))
	})
	if errors.Is(first.err, adscodec.CodeTargetMachineNotFound) {
		return fmt.Errorf("%w: the router does not know %s: %w", client.ErrOtherDevice, p.id, first.err)
	}
	e := *errs.Classify(first.err)
	var each []string
	for i, r := range runtimes {
		each = append(each, fmt.Sprintf("%s (%d): %s", r.name, r.port, probes[i].text()))
	}
	e.Message = "no port gave its state: " + strings.Join(each, "; ")
	return &e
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
