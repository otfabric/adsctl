// SPDX-License-Identifier: MIT

package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"time"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/ams"
	"github.com/otfabric/go-ads/server"
	"github.com/otfabric/go-ads/twin"

	"github.com/otfabric/adsctl/internal/errs"
	"github.com/otfabric/adsctl/internal/output"
)

// maxScenario bounds a scenario, as package twin does.
const maxScenario = 1 << 20

func readScenario(name string) (*twin.Scenario, error) {
	f, err := openNamed(name)
	if err != nil {
		return nil, errs.Invalid("scenario: %w", err)
	}
	defer func() { _ = f.Close() }()
	b, err := io.ReadAll(io.LimitReader(f, maxScenario+1))
	if err != nil {
		return nil, errs.Invalid("scenario: %w", err)
	}
	s, err := twin.ParseScenario(b, twin.ScenarioLimits{})
	if err != nil {
		return nil, errs.Invalid("scenario %s: %w", name, err)
	}
	return s, nil
}

// twin makes a device from a project and a scenario. What the configuration adds to a
// project would be gone after a restart, which the scenario can have: it says so instead.
func (d serveDevice) twin(opts []server.Option, control bool, events func(ams.Addr, twin.Event)) (*twin.Twin, *project, error) {
	switch {
	case d.Project == nil:
		return nil, nil, errs.Invalid("a scenario needs a project")
	case len(d.Symbols)+len(d.Types) > 0:
		return nil, nil, errs.Invalid("a scenario goes with the symbols of the project alone, without other symbols and types: put values under \"values\" of the scenario")
	}
	addr, err := parseAddr("address", d.Address, plcPort)
	if err != nil {
		return nil, nil, err
	}
	scenario, err := readScenario(d.Scenario)
	if err != nil {
		return nil, nil, err
	}
	p, err := readProject(d.Project.File)
	if err != nil {
		return nil, nil, err
	}
	t, err := twin.New(p.file, twin.Options{
		Addr:     addr,
		Server:   append([]server.Option{server.WithInfo(d.info())}, opts...),
		Writable: d.Project.Writable,
		Scenario: scenario,
		Events:   func(e twin.Event) { events(addr, e) },
	})
	if err != nil {
		return nil, nil, errs.Invalid("scenario %s: %w", d.Scenario, err)
	}
	for _, area := range d.Areas {
		if err := area.add(t.Server()); err != nil {
			return nil, nil, errors.Join(errs.Invalid("area %q: %w", area.Area, err), closeTwin(t))
		}
	}
	if control {
		t.Server().HandleControl(func(_ context.Context, r server.Request) ([]byte, error) { return nil, controlTwin(t, r) })
	}
	return t, p, nil
}

// controlTwin does what a client asks for with WriteControl. In Stop the values stand still.
func controlTwin(t *twin.Twin, r server.Request) error {
	switch r.ADSState {
	case adscodec.StateStop:
		return t.Stop()
	case adscodec.StateRun:
		return t.Start()
	}
	t.Server().SetState(adscodec.DeviceState{ADS: r.ADSState, Device: r.DeviceState})
	return nil
}

func closeTwin(t *twin.Twin) error {
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	return t.Close(ctx)
}

// twinEnded warns about what the output does not have.
func (a *app) twinEnded(err error, dropped uint64) {
	if err != nil {
		a.warn("a device did not end: %v", err)
	}
	if dropped > 0 {
		a.warn("%d events of a scenario were not printed", dropped)
	}
}

// twinRecord is something that happened because of a scenario.
type twinRecord struct {
	Time    string `json:"time"`
	Event   string `json:"event"`
	Target  string `json:"target"`
	Elapsed string `json:"elapsed"` // since the start of the scenario
	Fault   string `json:"fault,omitempty"`
	Source  string `json:"source,omitempty"`
	Reason  string `json:"reason,omitempty"`
}

func newTwinEvent(now time.Time, target ams.Addr, e twin.Event) (twinRecord, string) {
	r := twinRecord{Time: now.UTC().Format(time.RFC3339Nano), Event: e.Kind.String(), Target: target.String(), Elapsed: e.Time.String(), Fault: e.Fault}
	text := fmt.Sprintf("%s %s: %s at %s", r.Time, r.Event, r.Target, r.Elapsed)
	if e.Kind == twin.FaultHappened {
		r.Source = e.Client.String()
		text += fmt.Sprintf(", %q for %s", output.Safe(r.Fault), r.Source)
	}
	if e.Err != nil {
		r.Reason = e.Err.Error()
		text += ": " + output.Safe(r.Reason)
	}
	return r, text
}

// checkServe waits until something accepts connections where serve listens, for as long as
// --timeout says.
func (a *app) checkServe(ctx context.Context, listen string) error {
	host, port, err := net.SplitHostPort(listen)
	if err != nil {
		return errs.Invalid("--listen: %w", err)
	}
	if port == "0" {
		return errs.New(errs.Usage, "usage", "--check needs the port on which serve listens: name it with --listen")
	}
	if ip, err := netip.ParseAddr(host); host == "" || err == nil && ip.IsUnspecified() {
		host = "127.0.0.1"
		if err == nil && ip.Is6() {
			host = "::1"
		}
	}
	limited, cancel := context.WithTimeout(ctx, a.timeout)
	defer cancel()
	address := net.JoinHostPort(host, port)
	for {
		conn, err := new(net.Dialer).DialContext(limited, "tcp", address)
		if err == nil {
			_ = conn.Close()
			break
		}
		select {
		case <-limited.Done():
			if ctx.Err() != nil { // interrupted
				return ctx.Err()
			}
			// The same exit code whether the last try was refused or had no time left.
			return errs.New(errs.Transport, "network", "nothing accepts connections at %s within %v: %v", address, a.timeout, err)
		case <-time.After(50 * time.Millisecond):
		}
	}
	return a.result("serve", address+" accepts connections", struct {
		Address string `json:"address"`
	}{address})
}
