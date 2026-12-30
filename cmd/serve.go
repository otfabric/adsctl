// SPDX-License-Identifier: MIT

package cmd

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/netip"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/spf13/cobra"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/ams"
	"github.com/otfabric/go-ads/discovery"
	"github.com/otfabric/go-ads/secure"
	"github.com/otfabric/go-ads/server"
	"github.com/otfabric/go-ads/twin"

	"github.com/otfabric/adsctl/internal/errs"
	"github.com/otfabric/adsctl/internal/output"
)

// maxConfig bounds the configuration file.
const maxConfig = 16 << 20

// serveConfig is the file of --config (docs/serve.md). It has one device, or a
// list of them.
type serveConfig struct {
	serveDevice

	Listen  string         `json:"listen"`
	Routes  []serveRoute   `json:"routes"`
	Devices []serveDevice  `json:"devices"`
	Forward []serveForward `json:"forward"`
}

type serveDevice struct {
	Address  string        `json:"address"`
	Name     string        `json:"name"`
	Types    []serveType   `json:"types"`
	Symbols  []serveSymbol `json:"symbols"`
	Areas    []serveArea   `json:"areas"`
	Version  *serveVersion `json:"version"`
	Project  *serveProject `json:"project"`
	Scenario string        `json:"scenario"`
}

func (d serveDevice) empty() bool {
	return d.Address == "" && d.Name == "" && d.Types == nil && d.Symbols == nil && d.Areas == nil && d.Version == nil && d.Project == nil && d.Scenario == ""
}

// defaultName is that of a device without another one.
const defaultName = "adsctl"

// maxDevices bounds the devices of a file.
const maxDevices = 1000

type serveVersion struct {
	Major uint8  `json:"major"`
	Minor uint8  `json:"minor"`
	Build uint16 `json:"build"`
}

type serveRoute struct {
	NetID string `json:"netId"`
	IP    string `json:"ip"`
}

type serveSymbol struct {
	Name     string    `json:"name"`
	Type     string    `json:"type"`
	Value    serveText `json:"value"`
	Hex      string    `json:"hex"` // for types that are not declared
	Writable bool      `json:"writable"`
	Comment  string    `json:"comment"`
	PointsTo string    `json:"pointsTo"` // of a pointer or a reference: the symbol, or a part of one

	VariantType string `json:"variantType"` // of the value of a VARIANT, with [] for an array
	variant     bool   // see findVariants
}

// serveText is the text of a value. In the file it can also be the JSON itself:
// an object, an array, a number or a boolean.
type serveText struct {
	text string
	set  bool // also to the empty text
}

// UnmarshalJSON implements [json.Unmarshaler].
func (t *serveText) UnmarshalJSON(b []byte) error {
	t.set = true
	if b[0] == '"' {
		return json.Unmarshal(b, &t.text)
	}
	t.text = string(b)
	return nil
}

// parseSymbol takes name:type[:rw][=value].
func parseSymbol(s string) (serveSymbol, error) {
	spec, value, set := strings.Cut(s, "=")
	p := strings.Split(spec, ":")
	if len(p) < 2 || len(p) > 3 || len(p) == 3 && p[2] != "rw" {
		return serveSymbol{}, errs.Invalid("--symbol %q: want name:type[:rw][=value]", s)
	}
	return serveSymbol{Name: p[0], Type: p[1], Writable: len(p) == 3, Value: serveText{value, set}}, nil
}

func (s serveSymbol) symbol(types *adscodec.Types) (server.Symbol, error) {
	out := server.Symbol{Name: s.Name, Type: s.Type, Comment: s.Comment, Writable: s.Writable}
	var err error
	switch {
	case s.variant:
		if out.Type = adscodec.VariantType; s.Hex != "" || (s.VariantType != "") != s.Value.set {
			err = errs.Invalid("a VARIANT has a value with its variantType, or neither")
		}
	case s.VariantType != "":
		err = errs.Invalid("variantType is for a VARIANT")
	case s.PointsTo != "" && (s.Hex != "" || s.Value.set):
		err = errs.Invalid("pointsTo goes with neither value nor hex")
	case s.Hex != "" && s.Value.text != "":
		err = errs.Invalid("value and hex exclude each other")
	case s.Hex != "":
		out.Data, err = parseHex("hex", s.Hex)
		out.Size = len(out.Data)
	case s.Value.text != "":
		out.Data, err = encodeText(types, s.Type, s.Value.text)
	}
	if err != nil {
		return out, errs.Invalid("symbol %q: %w", s.Name, err)
	}
	return out, nil
}

func readConfig(name string) (c serveConfig, err error) {
	f, err := openNamed(name)
	if err != nil {
		return c, errs.Invalid("--config: %w", err)
	}
	defer func() { _ = f.Close() }()
	b, err := io.ReadAll(io.LimitReader(f, maxConfig+1))
	if err != nil {
		return c, errs.Invalid("--config: %w", err)
	}
	if len(b) > maxConfig {
		return c, errs.Invalid("--config %s: more than %d bytes", name, maxConfig)
	}
	d := json.NewDecoder(bytes.NewReader(b))
	d.DisallowUnknownFields()
	if err := d.Decode(&c); err != nil {
		return c, errs.Invalid("--config %s: %w", name, err)
	}
	if _, err := d.Token(); !errors.Is(err, io.EOF) {
		return c, errs.Invalid("--config %s: text after the document", name)
	}
	c.beside(name)
	for i := range c.Devices {
		c.Devices[i].beside(name)
	}
	for i := range c.Forward {
		c.Forward[i].beside(name)
	}
	return c, nil
}

// beside looks for the project and the scenario next to the configuration file, and not in the directory
// that adsctl was started in.
func (d *serveDevice) beside(config string) {
	if d.Project != nil && !filepath.IsAbs(d.Project.File) {
		d.Project.File = filepath.Join(filepath.Dir(config), d.Project.File)
	}
	if d.Scenario != "" && !filepath.IsAbs(d.Scenario) {
		d.Scenario = filepath.Join(filepath.Dir(config), d.Scenario)
	}
}

type eventRecord struct {
	Time        string  `json:"time"`
	Event       string  `json:"event"`
	Connection  uint64  `json:"connection"`
	Remote      string  `json:"remote,omitempty"`
	Reason      string  `json:"reason,omitempty"`
	Source      string  `json:"source,omitempty"`
	Target      string  `json:"target,omitempty"`
	Command     uint16  `json:"command,omitempty"`
	IndexGroup  *uint32 `json:"indexGroup,omitempty"`
	IndexOffset *uint32 `json:"indexOffset,omitempty"`
	ADSError    uint32  `json:"adsError,omitempty"`
}

func newEvent(e server.Event) (eventRecord, string) {
	r := eventRecord{Time: e.Time.UTC().Format(time.RFC3339Nano), Event: e.Kind.String(), Connection: e.ConnID, Reason: e.Reason}
	remote := "through the broker" // a client there has no address of its own
	if e.Remote.IsValid() {
		r.Remote = e.Remote.String()
		remote = r.Remote
	}
	text := fmt.Sprintf("%s %s #%d %s", r.Time, r.Event, r.Connection, remote)
	switch e.Kind {
	case server.DeviceConnected, server.DeviceLost:
		r.Target = e.Target.NetID.String()
		text = fmt.Sprintf("%s %s %s at %s", r.Time, r.Event, r.Target, remote)
		if e.Source.NetID != (ams.NetID{}) { // what the router there proved with Secure ADS
			r.Source = e.Source.NetID.String()
			text += " by the router " + r.Source
		}
	case server.ForwardRefused:
		r.Source, r.Target, r.Command, r.ADSError = e.Source.String(), e.Target.String(), e.Command, uint32(e.Code)
		text += fmt.Sprintf(" from %s to %s: command %d: %s", r.Source, r.Target, e.Command, e.Code.Error())
	case server.ChangeDone, server.ChangeRefused, server.ChangeUnknown:
		r.Source, r.Target, r.Command, r.IndexGroup, r.IndexOffset, r.ADSError = e.Source.String(), e.Target.String(), e.Command, &e.Group, &e.Offset, uint32(e.Code)
		text += fmt.Sprintf(" from %s to %s: command %d, group %#x, offset %#x", r.Source, r.Target, e.Command, e.Group, e.Offset)
		if e.Code != adscodec.CodeOK {
			text += ": " + e.Code.Error()
		}
	}
	if e.Reason != "" {
		text += ": " + output.Safe(e.Reason)
	}
	return r, text
}

func newServeCmd(a *app) *cobra.Command {
	var listen, discover, address, name, config, tmcFile, scenario string
	var symbols, routes, compat, peers []string
	var protect serverTLS
	var mqtt mqttFlags
	var anyClient, allowControl, writable, check bool
	cmd := &cobra.Command{
		Use:   "serve",
		Short: "Play an ADS device with virtual symbols",
		Long: `Run an ADS device for development and tests, and print its connections and the
changes clients make. A signal ends it. It is a simulator: it runs no PLC program.

It lets in only the clients named with --route: an AMS NetID and the IP address it
connects from. ADS cannot prove either. Clients can write symbols with rw only, and
change the ADS state with --allow-control only.

Symbols come from --symbol name:type[:rw][=value], from the .tmc file of a TwinCAT
project with --project, or from the JSON file of --config, which can also declare
structures and enumerations, and several devices behind one address (docs/serve.md).
The values of a project are its start values. They change by themselves, methods answer,
and faults and restarts happen, as a --scenario says.

With --check it serves nothing, and waits for at most --timeout until another adsctl
serve accepts connections at --listen: for a health check, or for a job.`,
		Example: `  adsctl serve --route 127.0.0.1.1.1=127.0.0.1 --symbol Main.counter:INT:rw=5
  adsctl serve --route 127.0.0.1.1.1=127.0.0.1 --project Plc.tmc --project-writable
  adsctl serve --route 127.0.0.1.1.1=127.0.0.1 --project Plc.tmc --scenario scenario.json
  adsctl serve --config device.json --listen 192.0.2.10:48898
  adsctl serve --check`,
		Args: cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			c := serveConfig{}
			if config != "" {
				var err error
				if c, err = readConfig(config); err != nil {
					return err
				}
			}
			tcp := cmd.Flags().Changed("listen") || c.Listen != ""
			switch {
			case cmd.Flags().Changed("listen") || c.Listen == "" && protect.cert == "":
				c.Listen = listen
			case c.Listen == "":
				c.Listen = server.DefaultSecureAddress
			}
			if check {
				return a.checkServe(cmd.Context(), c.Listen)
			}
			described := !c.empty() || len(c.Devices) > 0 || slices.ContainsFunc([]string{"address", "name", "symbol", "project"}, cmd.Flags().Changed)
			broker, err := mqtt.wanted()
			if err != nil {
				return err
			}
			var over *overMQTT
			if broker {
				over = &overMQTT{only: !tcp}
				if over.config, err = mqtt.config(a, ams.NetID{}); err != nil {
					return err
				}
				if over.only && protect.cert != "" {
					return errs.New(errs.Usage, "usage", "ADS over MQTT has no Secure ADS: add --listen to serve it on TCP too, or leave out the flags with tls")
				}
			}
			if len(c.Devices) > 0 {
				if !c.empty() {
					return errs.Invalid("--config %s: devices, or one device next to the routes, not both", config)
				}
				for _, n := range []string{"address", "name", "symbol", "project", "scenario"} {
					if cmd.Flags().Changed(n) {
						return errs.New(errs.Usage, "usage", "--%s is for one device, and the file has a list of devices", n)
					}
				}
			}
			if c.Address == "" || cmd.Flags().Changed("address") {
				c.Address = address
			}
			if c.Name == "" || cmd.Flags().Changed("name") {
				c.Name = name
			}
			if cmd.Flags().Changed("project") {
				c.Project = &serveProject{File: tmcFile}
			}
			if cmd.Flags().Changed("scenario") {
				if c.Project == nil {
					return errs.New(errs.Usage, "usage", "--scenario needs a project")
				}
				c.Scenario = scenario
			}
			if writable {
				if c.Project == nil {
					return errs.New(errs.Usage, "usage", "--project-writable needs a project")
				}
				c.Project.Writable = true
			}
			for _, s := range symbols {
				sym, err := parseSymbol(s)
				if err != nil {
					return err
				}
				c.Symbols = append(c.Symbols, sym)
			}
			for _, s := range routes {
				id, ip, _ := strings.Cut(s, "=")
				c.Routes = append(c.Routes, serveRoute{id, ip})
			}
			if len(c.Routes) == 0 && len(peers) == 0 && !anyClient {
				return errs.New(errs.Usage, "usage", "nobody could connect: name the clients with --route netid=ip, or use --insecure-allow-any-client")
			}
			var shared, opts []server.Option // of the router, and of each device
			if anyClient {
				shared = append(shared, server.InsecureAllowAnyClient())
			}
			for _, p := range peers {
				id, err := ams.ParseNetID(p)
				if err != nil {
					return errs.Invalid("--mqtt-peer: %w", err)
				}
				shared = append(shared, server.WithPeer(id))
			}
			for _, s := range compat {
				if s != "dotnet-add-notification" {
					return errs.New(errs.Usage, "usage", "--compat %q: want dotnet-add-notification", s)
				}
				opts = append(opts, server.WithCompatibility(server.DotNetAddNotification))
			}
			return a.serve(cmd.Context(), served{discover: discover, config: c, protect: protect, shared: shared, opts: opts, control: allowControl, mqtt: over, noDevice: !described && len(c.Forward) > 0})
		},
	}
	protect.flags(cmd)
	f := cmd.Flags()
	mqtt.flags(f, cmd, false)
	f.StringArrayVar(&peers, "mqtt-peer", nil, "Client to let in through the broker, its AMS `netid`; repeatable. Only the rights at the broker protect this")
	f.StringVar(&listen, "listen", server.DefaultAddress, "TCP `address` to listen on; port 8016 by default with --tls-cert")
	f.StringVar(&discover, "discovery", "", "Also answer adsctl discover, at this UDP `address`, such as 127.0.0.1:48899")
	f.StringVar(&address, "address", "127.0.0.1.1.1:851", "AMS `address` of the device, NetID[:port]")
	f.StringVar(&name, "name", defaultName, "Name of the device, at most 16 bytes")
	f.StringVar(&config, "config", "", "JSON `file` with the device, or with several")
	f.StringVar(&tmcFile, "project", "", "Types and symbols of a TwinCAT project, from its .tmc `file`")
	f.StringVar(&scenario, "scenario", "", "What the values of the project do and what goes wrong, from a JSON `file`")
	f.BoolVar(&check, "check", false, "Serve nothing: wait until adsctl serve accepts connections at --listen, for at most --timeout")
	f.BoolVar(&writable, "project-writable", false, "Let clients write the symbols of the project")
	f.StringArrayVar(&symbols, "symbol", nil, "Symbol `name:type[:rw][=value]`; repeatable")
	f.StringArrayVar(&routes, "route", nil, "Client to let in, `netid=ip`; repeatable")
	f.StringSliceVar(&compat, "compat", nil, "Accept a known `deviation`: dotnet-add-notification")
	f.BoolVar(&anyClient, "insecure-allow-any-client", false, "Let every client in that can reach the server")
	f.BoolVar(&allowControl, "allow-control", false, "Let clients change the ADS state")
	_ = cmd.RegisterFlagCompletionFunc("compat", cobra.FixedCompletions([]string{"dotnet-add-notification"}, cobra.ShellCompDirectiveNoFileComp))
	_ = cmd.RegisterFlagCompletionFunc("config", cobra.FixedCompletions([]string{"json"}, cobra.ShellCompDirectiveFilterFileExt))
	_ = cmd.RegisterFlagCompletionFunc("scenario", cobra.FixedCompletions([]string{"json"}, cobra.ShellCompDirectiveFilterFileExt))
	_ = cmd.RegisterFlagCompletionFunc("project", cobra.FixedCompletions([]string{"tmc"}, cobra.ShellCompDirectiveFilterFileExt))
	for _, n := range []string{"listen", "discovery", "address", "name", "symbol", "route", "mqtt-peer"} {
		_ = cmd.RegisterFlagCompletionFunc(n, cobra.NoFileCompletions)
	}
	return cmd
}

// device makes one of the devices, and returns how many symbols it has.
func (a *app) device(ctx context.Context, d serveDevice, opts []server.Option, control bool) (*server.Server, int, error) {
	s, p, err := d.server(ctx, opts, control)
	if err != nil {
		return nil, 0, err
	}
	n := len(d.Symbols)
	if p != nil {
		n += len(p.symbols)
		p.warn(a)
	}
	for _, v := range d.Symbols {
		if v.Type == "" { // a value for one of the project, or for a part of one
			n--
		}
	}
	return s, n, nil
}

func (d serveDevice) server(ctx context.Context, opts []server.Option, control bool) (*server.Server, *project, error) {
	s, p, err := d.described(ctx, opts)
	if err == nil && control {
		s.HandleControl(func(_ context.Context, r server.Request) ([]byte, error) {
			s.SetState(adscodec.DeviceState{ADS: r.ADSState, Device: r.DeviceState})
			return nil, nil
		})
	}
	return s, p, err
}

// described makes the device with its types, symbols and areas.
func (d serveDevice) described(ctx context.Context, opts []server.Option) (*server.Server, *project, error) {
	addr, err := parseAddr("address", d.Address, plcPort)
	if err != nil {
		return nil, nil, err
	}
	s, err := server.New(addr, append([]server.Option{server.WithInfo(d.info())}, opts...)...)
	if err != nil {
		return nil, nil, errs.Invalid("%w", err)
	}
	entries, err := layoutTypes(d.Types, d.Symbols)
	if err != nil {
		return nil, nil, err
	}
	if d.findVariants() {
		entries = withVariants(entries)
	}
	var p *project
	if d.Project != nil {
		if p, err = readProject(d.Project.File); err != nil {
			return nil, nil, err
		}
		entries = p.typesWith(entries)
	}
	types, err := adscodec.NewTypes(entries, adscodec.TypeLimits{})
	if err = errors.Join(err, s.AddTypes(entries...)); err != nil {
		return nil, nil, errs.Invalid("types: %w", err)
	}
	var whole []adscodec.Symbol
	if p != nil {
		whole = append(whole, p.symbols...)
		if err := s.AddSymbols(p.symbols, d.Project.Writable); err != nil {
			return nil, nil, errs.Invalid("project: %w", err)
		}
		if err := s.SetValues(p.values...); err != nil {
			return nil, nil, errs.Invalid("project: %w", err)
		}
	}
	var pointers, members []serveSymbol // what they need may come after them
	for _, sym := range d.Symbols {
		if sym.PointsTo != "" {
			pointers = append(pointers, sym)
			if p != nil && sym.Type == "" {
				if sym.Value.set || sym.Hex != "" || sym.Comment != "" || sym.Writable {
					return nil, nil, errs.Invalid("symbol %q: for one of the project, pointsTo goes with nothing else", sym.Name)
				}
				continue
			}
		}
		if sym.Type == "" && sym.VariantType != "" { // of a member that is a VARIANT
			if sym.Hex != "" || !sym.Value.set || sym.Comment != "" || sym.Writable || sym.PointsTo != "" {
				return nil, nil, errs.Invalid("symbol %q: an entry without a type has only a value and its variantType, for a VARIANT in a structure", sym.Name)
			}
			members = append(members, sym)
			continue
		}
		if p != nil && sym.Type == "" {
			if err := p.setValue(s, types, sym); err != nil {
				return nil, nil, err
			}
			continue
		}
		v, err := sym.symbol(types)
		if err != nil {
			return nil, nil, err
		}
		whole = append(whole, adscodec.Symbol{Name: v.Name, Type: v.Type})
		if err = s.AddSymbol(v); err == nil && sym.VariantType != "" {
			err = sym.setVariant(s, types)
		}
		if err != nil {
			return nil, nil, errs.Invalid("%w", err)
		}
	}
	if err := emptyVariants(ctx, s, whole, types); err != nil {
		return nil, nil, err
	}
	for _, sym := range members {
		if err := sym.setVariant(s, types); err != nil {
			return nil, nil, errs.Invalid("%w", err)
		}
	}
	for _, sym := range pointers {
		if err := s.SetPointer(sym.Name, sym.PointsTo); err != nil {
			return nil, nil, errs.Invalid("symbol %q: %w", sym.Name, err)
		}
	}
	for _, area := range d.Areas {
		if err := area.add(s); err != nil {
			return nil, nil, errs.Invalid("area %q: %w", area.Area, err)
		}
	}
	return s, p, nil
}

// netID returns the NetID of the device, which is that of the router for TLS.
func (d serveDevice) netID() (ams.NetID, error) {
	if d.Address == "" {
		return ams.NetID{}, errs.Invalid("device 1 of the file has no address")
	}
	a, err := parseAddr("address", d.Address, plcPort)
	return a.NetID, err
}

func (d serveDevice) info() adscodec.DeviceInfo {
	info := adscodec.DeviceInfo{Name: d.Name}
	if v := d.Version; v != nil {
		info.Major, info.Minor, info.Build = v.Major, v.Minor, v.Build
	}
	return info
}

type servedDevice struct {
	Target  string `json:"target"`
	Name    string `json:"name"`
	Symbols int    `json:"symbols"`

	info adscodec.DeviceInfo
}

// served is what the command line and the file ask for.
type served struct {
	discover     string
	config       serveConfig
	protect      serverTLS
	shared, opts []server.Option // of the router, and of each device
	control      bool
	mqtt         *overMQTT // or nil
	noDevice     bool      // only those on other machines
}

func (a *app) serve(ctx context.Context, r served) error {
	c, shared := r.config, r.shared
	devices := c.Devices
	if len(devices) == 0 && !r.noDevice {
		devices = []serveDevice{c.serveDevice}
	}
	if len(devices) > maxDevices {
		return errs.Invalid("%d devices: at most %d", len(devices), maxDevices)
	}
	for _, r := range c.Routes {
		id, err := ams.ParseNetID(r.NetID)
		if err != nil {
			return errs.Invalid("route: %w", err)
		}
		ip, err := netip.ParseAddr(r.IP)
		if err != nil {
			return errs.Invalid("route of %s: %w", r.NetID, err)
		}
		shared = append(shared, server.WithRoute(id, ip.Unmap()))
	}
	fingerprint := ""
	var forwards []server.Forwarding
	for _, f := range c.Forward {
		v, err := f.forwarding()
		if err != nil {
			return errs.Invalid("forward to %s: %w", f.Target, err)
		}
		forwards = append(forwards, v)
	}
	var id ams.NetID // of the router
	if len(devices) > 0 {
		var err error
		if id, err = devices[0].netID(); err != nil {
			return err
		}
	} else {
		id = forwards[0].Source
	}
	s, err := r.protect.settings(id)
	if err != nil {
		return err
	}
	if s != nil {
		shared, fingerprint = append(shared, server.WithTLS(*s)), secure.FingerprintOf(s.Certificate.Leaf).String()
	}
	// The first failed write to stdout ends the server.
	failed := make(chan error, 1)
	var once sync.Once
	fail := func(err error) { once.Do(func() { failed <- err }) }
	router, err := server.NewRouter(append(shared, server.WithEvents(func(e server.Event) {
		r, text := newEvent(e)
		if err := a.record("event", text, r); err != nil {
			fail(err)
		}
	}))...)
	if err != nil {
		return errs.Invalid("%w", err)
	}
	defer func() { _ = router.Close(); <-router.Done() }()
	var first ams.Addr
	list := []servedDevice{}
	var names []string
	symbols := 0
	var twins []*twin.Twin
	defer func() {
		for _, t := range twins {
			if err := closeTwin(t); err != nil {
				a.warn("a device did not end: %v", err)
			}
			if n := t.EventsDropped(); n > 0 {
				a.warn("%d events of a scenario were not printed", n)
			}
		}
	}()
	for i, d := range devices {
		d.Name = cmp.Or(d.Name, defaultName)
		if d.Address == "" { // --address is the default of a single one
			return errs.Invalid("device %d of the file has no address", i+1)
		}
		var s *server.Server
		var n int
		var err error
		if d.Scenario != "" {
			var t *twin.Twin
			var p *project
			if t, p, err = d.twin(r.opts, r.control, func(target ams.Addr, e twin.Event) {
				r, text := newTwinEvent(time.Now(), target, e)
				if err := a.record("event", text, r); err != nil {
					fail(err)
				}
			}); err == nil {
				twins = append(twins, t)
				s, n = t.Server(), len(p.symbols)
				p.warn(a)
			}
		} else {
			s, n, err = a.device(ctx, d, r.opts, r.control)
		}
		if err == nil {
			err = router.Add(s)
		}
		if err != nil {
			if len(devices) > 1 {
				return errs.Invalid("device %s: %w", d.Address, err)
			}
			return errs.Invalid("%w", err)
		}
		if i == 0 {
			first = s.Addr()
		}
		symbols += n
		list, names = append(list, servedDevice{s.Addr().String(), d.Name, n, d.info()}), append(names, s.Addr().String())
	}
	for _, f := range forwards {
		if err := router.Forward(f); err != nil {
			return errs.Invalid("forward to %s: %w", f.Target, err)
		}
	}
	return a.serveOn(ctx, r, router, servedAs{devices: list, names: names, symbols: symbols, first: first, forwards: forwards, router: id, fingerprint: fingerprint}, failed, fail)
}

// servedAs is what the record says that tells that the devices are there.
type servedAs struct {
	devices     []servedDevice
	names       []string
	symbols     int
	first       ams.Addr
	forwards    []server.Forwarding
	router      ams.NetID
	fingerprint string
}

// serveOn serves the router until ctx ends or a record cannot be written.
func (a *app) serveOn(ctx context.Context, r served, router *server.Router, as servedAs, failed <-chan error, fail func(error)) error {
	served := make(chan error, 2)
	where, tcp, udp := []string{}, "", ""
	var ln net.Listener
	a.stream = true
	if r.mqtt == nil || !r.mqtt.only {
		var err error
		if ln, err = new(net.ListenConfig).Listen(ctx, "tcp", r.config.Listen); err != nil {
			return err
		}
		defer func() { _ = ln.Close() }()
		tcp = ln.Addr().String()
		where = append(where, "on "+tcp)
		if at, _ := netip.ParseAddrPort(tcp); !at.Addr().IsLoopback() {
			a.warn("%s is not a loopback address: other machines can reach this simulator", tcp)
		}
	}
	var broker *mqttPlace
	var events *brokerEvents
	if r.mqtt != nil {
		station, err := stationOf(as.devices, as.forwards)
		if err != nil {
			return err
		}
		ready := make(chan struct{})
		r.mqtt.config.NetID = station
		events = &brokerEvents{ready: sync.OnceFunc(func() { close(ready) }), waiting: make(chan brokerRecord, maxWaiting)}
		r.mqtt.config.Events = events.add
		here, stop := context.WithCancel(ctx)
		defer func() { stop(); <-r.mqtt.ended }() // it tells the others that it goes
		if err := r.mqtt.serve(here, router, ready, served); err != nil {
			return err
		}
		broker = &mqttPlace{r.mqtt.config.Address, r.mqtt.config.Network}
		where = append(where, r.mqtt.text())
	}
	names, forwards := as.names, []servedForward{}
	for _, f := range as.forwards {
		names = append(names, "a way to "+f.Target.String())
		forwards = append(forwards, servedForward{f.Target.String(), f.Address, f.Source.String()})
	}
	text := fmt.Sprintf("listening %s as %s", strings.Join(where, " and "), strings.Join(names, ", "))
	if as.fingerprint != "" {
		text += ", Secure ADS with the certificate " + as.fingerprint
	}
	if r.discover != "" {
		name, info := defaultName, adscodec.DeviceInfo{}
		if len(as.devices) > 0 {
			name, info = as.devices[0].Name, as.devices[0].info
		}
		conn, answers, err := responder(ctx, r.discover, as.router, name, as.fingerprint, info)
		if err != nil {
			return err
		}
		done := make(chan struct{})
		go func() { defer close(done); a.discoveryEnded(answers.Serve(conn)) }()
		defer func() { _ = answers.Close(); <-done }()
		udp = conn.LocalAddr().String()
		text += ", discovery on " + udp
	}
	target := ""
	if len(as.devices) > 0 {
		target = as.first.String()
	}
	if err := a.record("listening", text, struct {
		Address   string          `json:"address,omitempty"`
		MQTT      *mqttPlace      `json:"mqtt,omitempty"`
		Discovery string          `json:"discovery,omitempty"`
		Target    string          `json:"target,omitempty"`
		Symbols   int             `json:"symbols"`
		Devices   []servedDevice  `json:"devices"`
		Forward   []servedForward `json:"forward,omitempty"`

		Fingerprint string `json:"fingerprint,omitempty"`
	}{tcp, broker, udp, target, as.symbols, as.devices, forwards, as.fingerprint}); err != nil {
		return err
	}
	if events != nil {
		end, printed := make(chan struct{}), make(chan struct{})
		go func() { defer close(printed); events.print(a, end, fail) }()
		defer func() { close(end); <-printed }()
	}
	if ln != nil {
		go func() { served <- router.Serve(ln) }()
	}
	var err error
	select {
	case <-ctx.Done():
	case err = <-failed:
		return err
	case err = <-served:
		if ctx.Err() == nil {
			return err
		}
	}
	_ = router.Close()
	<-router.Done()
	select {
	case err := <-failed:
		return err
	default:
	}
	n := router.Stats().EventsDropped
	if events != nil {
		n += events.dropped.Load()
	}
	if n > 0 {
		a.warn("%d events were not printed", n)
	}
	return nil
}

type mqttPlace struct {
	Broker  string `json:"broker"`
	Network string `json:"network"`
}

type servedForward struct {
	Target  string `json:"target"`
	Address string `json:"address"`
	Source  string `json:"source"`
}

// discoveryEnded warns when the answers to a search ended and the simulator
// goes on: only Close, at the end of serve, is the usual end.
func (a *app) discoveryEnded(err error) {
	if !errors.Is(err, discovery.ErrClosed) {
		a.logger.Warn("serve: discovery ended, and no search finds the simulator any more", "error", err)
	}
}

// responder answers discovery requests for the device. It refuses requests for
// routes: the server takes its routes when it starts.
func responder(ctx context.Context, address string, id ams.NetID, name, fingerprint string, i adscodec.DeviceInfo) (net.PacketConn, *discovery.Responder, error) {
	r, err := discovery.NewResponder(discovery.Info{NetID: id, Name: name, Version: discovery.Version{Major: i.Major, Minor: i.Minor, Build: i.Build}, Fingerprint: fingerprint}, nil)
	if err != nil {
		return nil, nil, err
	}
	conn, err := new(net.ListenConfig).ListenPacket(ctx, "udp4", address)
	return conn, r, err
}
