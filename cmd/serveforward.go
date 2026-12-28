// SPDX-License-Identifier: MIT

package cmd

import (
	"context"
	"path/filepath"
	"slices"
	"sync/atomic"
	"time"

	"github.com/otfabric/go-ads/adsmqtt"
	"github.com/otfabric/go-ads/ams"
	"github.com/otfabric/go-ads/secure"
	"github.com/otfabric/go-ads/server"

	"github.com/otfabric/adsctl/internal/errs"
	"github.com/otfabric/adsctl/internal/output"
)

// serveForward is a device on another machine that the clients of the simulator can reach.
type serveForward struct {
	Target  string             `json:"target"`
	Address string             `json:"address"`
	Source  string             `json:"source"`
	Wait    string             `json:"wait"`
	TLS     *serveForwardTLS   `json:"tls"`
	Rules   []serveForwardRule `json:"rules"`
}

type serveForwardTLS struct {
	Cert         string   `json:"cert"`
	Key          string   `json:"key"`
	CA           string   `json:"ca"`
	Name         string   `json:"name"`
	Fingerprints []string `json:"fingerprints"`
	TLS13Only    bool     `json:"tls13Only"`
}

type serveForwardRule struct {
	Clients    []string `json:"clients"`
	Ports      []uint16 `json:"ports"`
	Access     string   `json:"access"`
	Groups     []string `json:"groups"`
	SecureOnly bool     `json:"secureOnly"`
}

// beside looks for the files next to the configuration file.
func (f *serveForward) beside(config string) {
	if f.TLS == nil {
		return
	}
	for _, name := range []*string{&f.TLS.Cert, &f.TLS.Key, &f.TLS.CA} {
		if *name != "" && !filepath.IsAbs(*name) {
			*name = filepath.Join(filepath.Dir(config), *name)
		}
	}
}

func (f serveForward) forwarding() (out server.Forwarding, err error) {
	if out.Target, err = ams.ParseNetID(f.Target); err != nil {
		return out, errs.Invalid("target: %w", err)
	}
	if out.Source, err = ams.ParseNetID(f.Source); err != nil {
		return out, errs.Invalid("source: %w", err)
	}
	if out.Address = f.Address; f.Wait != "" {
		if out.Wait, err = time.ParseDuration(f.Wait); err != nil || out.Wait <= 0 {
			return out, errs.Invalid("wait %q: want a time such as 2s", f.Wait)
		}
	}
	for i, r := range f.Rules {
		rule, err := r.rule()
		if err != nil {
			return out, errs.Invalid("rule %d: %w", i+1, err)
		}
		out.Rules = append(out.Rules, rule)
	}
	if f.TLS != nil {
		out.TLS, err = f.TLS.settings()
	}
	return out, err
}

func (r serveForwardRule) rule() (out server.ForwardRule, err error) {
	out.Ports, out.SecureOnly = r.Ports, r.SecureOnly
	switch r.Access { // there is no default: it is a decision
	case "observe":
		out.Access = server.Observe
	case "full":
		out.Access = server.Full
	default:
		return out, errs.Invalid("access %q: want observe or full", r.Access)
	}
	for _, c := range r.Clients {
		id, err := ams.ParseNetID(c)
		if err != nil {
			return out, errs.Invalid("clients: %w", err)
		}
		out.Clients = append(out.Clients, id)
	}
	for _, g := range r.Groups {
		n, err := parseUint("groups", g, 32)
		if err != nil {
			return out, err
		}
		out.Groups = append(out.Groups, uint32(n))
	}
	return out, nil
}

func (t serveForwardTLS) settings() (*secure.Client, error) {
	f := clientTLS{tlsFlags: tlsFlags{cert: t.Cert, key: t.Key, ca: t.CA, only13: t.TLS13Only, inFile: true}, fingerprints: t.Fingerprints, name: t.Name}
	return f.client()
}

// overMQTT serves the router at a broker as well, or only there.
type overMQTT struct {
	config adsmqtt.Config
	only   bool // there is no TCP
	ended  chan struct{}
}

// brokerRecord is something that happened at the broker.
type brokerRecord struct {
	Time   string `json:"time"`
	Event  string `json:"event"`
	Source string `json:"source,omitempty"`
	Reason string `json:"reason,omitempty"`

	text string
}

// brokerEvents prints what happens at the broker. The record that tells that the simulator is
// listening is the first one, so what comes before it waits. No message is received while add
// runs, so it does not wait for stdout.
type brokerEvents struct {
	ready   func() // when the first connection is set up
	waiting chan brokerRecord
	dropped atomic.Uint64
}

// maxWaiting bounds what waits: strangers can send messages that are dropped.
const maxWaiting = 1000

func (b *brokerEvents) add(e adsmqtt.Event) {
	r := brokerRecord{Time: time.Now().UTC().Format(time.RFC3339Nano), Event: mqttEvents[e.Kind], Reason: e.Reason, text: mqttEvent(e)}
	if e.Source != (ams.Addr{}) {
		r.Source = e.Source.String()
	}
	select {
	case b.waiting <- r:
	default:
		b.dropped.Add(1)
	}
	if e.Kind == adsmqtt.Connected {
		b.ready()
	}
}

// print writes the records until end is closed, and then what waits still.
func (b *brokerEvents) print(a *app, end <-chan struct{}, fail func(error)) {
	write := func(r brokerRecord) {
		if err := a.record("broker", r.Time+" "+r.text, r); err != nil {
			fail(err)
		}
	}
	for {
		select {
		case r := <-b.waiting:
			write(r)
		case <-end:
			for {
				select {
				case r := <-b.waiting:
					write(r)
				default:
					return
				}
			}
		}
	}
}

// stationOf returns the one AMS NetID that everything here has: a broker knows a station by it.
func stationOf(devices []servedDevice, forwards []server.Forwarding) (ams.NetID, error) {
	var all []ams.NetID
	for _, d := range devices {
		id, err := parseAddr("address", d.Target, plcPort)
		if err != nil {
			return ams.NetID{}, err
		}
		all = append(all, id.NetID)
	}
	if len(forwards) > 0 {
		return ams.NetID{}, errs.Invalid("a station at a broker has one AMS NetID, and gets no messages for a device behind it: forward does not go with --mqtt")
	}
	slices.SortFunc(all, func(x, y ams.NetID) int { return slices.Compare(x[:], y[:]) })
	if all = slices.Compact(all); len(all) != 1 {
		return ams.NetID{}, errs.Invalid("a station at a broker has one AMS NetID: with --mqtt, all devices need the same one")
	}
	return all[0], nil
}

// serve serves until ctx ends. It returns once the first connection is set up.
func (m *overMQTT) serve(ctx context.Context, router *server.Router, ready <-chan struct{}, served chan<- error) error {
	ended := make(chan error, 1)
	m.ended = make(chan struct{})
	go func() { defer close(m.ended); ended <- adsmqtt.Serve(ctx, m.config, router) }()
	select {
	case <-ready:
		go func() { served <- <-ended }()
		return nil
	case err := <-ended:
		return brokerHint(err)
	}
}

func (m *overMQTT) text() string {
	return "at the MQTT broker " + output.Safe(m.config.Address) + " in the network " + output.Safe(m.config.Network)
}
