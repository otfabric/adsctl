// SPDX-License-Identifier: MIT

package cmd

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/adsmqtt"
	"github.com/otfabric/go-ads/adsserial"
	"github.com/otfabric/go-ads/ams"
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
	utf8                 bool
	single               bool // a request for each item in place of a sum command
	system               bool // the system service, whatever port target has
	tls                  clientTLS
	mqtt                 mqttFlags
	broker               *adsmqtt.Config // with ADS over MQTT
	serial               serialFlags
	line                 *serialLine // with ADS over a serial line
	local                string      // the router of this machine, in place of host and source
	set                  *pflag.FlagSet
}

// anyRouter is --local-router without an address.
const anyRouter = "default"

func (t *target) flags(cmd *cobra.Command) {
	f := cmd.PersistentFlags()
	t.set = f
	f.StringVar(&t.local, "local-router", "", "Use the AMS router of this machine (experimental), which needs no route, in place of --host and --source; an `address` other than the usual one goes after =, as IP:PORT or unix:PATH")
	f.Lookup("local-router").NoOptDefVal = anyRouter
	f.StringVarP(&t.host, "host", "H", env("ADSCTL_HOST", ""), "TCP `address` of the AMS router, with an optional port (env ADSCTL_HOST)")
	usage := "AMS `address` of the device, NetID[:port]; port 851 by default (env ADSCTL_TARGET)"
	if t.system {
		usage = "AMS `address` of the device, NetID; a port is not used (env ADSCTL_TARGET)"
	}
	f.StringVarP(&t.target, "target", "t", env("ADSCTL_TARGET", ""), usage)
	f.StringVar(&t.source, "source", env("ADSCTL_SOURCE", ""), "AMS `address` of adsctl, NetID[:port], to which the device needs a route; the local IPv4 address with .1.1 by default (env ADSCTL_SOURCE)")
	f.StringSliceVar(&t.compat, "compat", nil, "Accept a known `deviation`: dotnet-notification-length")
	f.BoolVar(&t.utf8, "utf8-strings", false, "Take every STRING for UTF-8, for a PLC project with that setting on a device that does not say so")
	f.BoolVar(&t.single, "single-requests", false, "Send a request for each item in place of an ADS sum command, for a device that has none")
	t.tls.flags(cmd)
	t.mqtt.flags(f, cmd, true)
	t.serial.flags(f, cmd)
	_ = cmd.RegisterFlagCompletionFunc("compat", cobra.FixedCompletions([]string{"dotnet-notification-length"}, cobra.ShellCompDirectiveNoFileComp))
	for _, name := range []string{"host", "target", "source", "local-router"} {
		_ = cmd.RegisterFlagCompletionFunc(name, cobra.NoFileCompletions)
	}
}

// options returns the address of the device and the options of a connection to it.
func (t *target) options(a *app) (ams.Addr, []client.Option, error) {
	local := t.set.Changed("local-router")
	if err := t.atLocalRouter(local); err != nil {
		return ams.Addr{}, nil, err
	}
	if err := cmp.Or(t.atLine(), t.atBroker(a)); err != nil {
		return ams.Addr{}, nil, err
	}
	if t.host == "" || t.target == "" {
		return ams.Addr{}, nil, errs.New(errs.Usage, "usage", "--host and --target are needed: the TCP address of the AMS router and the AMS address of the device")
	}
	addr, err := parseAddr("--target", t.target, plcPort)
	if err != nil {
		return addr, nil, err
	}
	if t.system {
		addr.Port = adscodec.PortSystemService
	}
	opts := []client.Option{client.WithRequestTimeout(a.timeout), client.WithLogger(a.logger)}
	if local {
		opts = append(opts, client.WithRegistration(0))
	} else if t.source != "" {
		source, err := parseAddr("--source", t.source, sourcePort)
		if err != nil {
			return addr, nil, err
		}
		opts = append(opts, client.WithLocalAddr(source))
	}
	for _, c := range t.compat {
		if c != "dotnet-notification-length" {
			return addr, nil, errs.New(errs.Usage, "usage", "--compat %q: want dotnet-notification-length", c)
		}
		opts = append(opts, client.WithCompatibility(client.DotNetNotificationLength))
	}
	if a.utf8 = t.utf8; t.utf8 {
		opts = append(opts, client.WithUTF8Strings())
	}
	if t.single {
		opts = append(opts, client.WithSingleRequests())
	}
	s, err := t.tls.settings()
	if err != nil {
		return addr, nil, err
	}
	if s != nil {
		opts = append(opts, client.WithTLS(*s))
	}
	return addr, opts, nil
}

// atLine puts a serial line in the place of host, when one is asked for.
func (t *target) atLine() error {
	line, err := t.serial.line()
	if err != nil || line == nil {
		return err
	}
	if wanted, err := t.tls.wanted(); wanted || err != nil {
		return errs.New(errs.Usage, "usage", "--serial has no Secure ADS: leave out the flags and variables for TLS")
	}
	if t.source == "" {
		return errs.New(errs.Usage, "usage", "--serial needs --source, the AMS address of adsctl: a line has no IP address to make one from")
	}
	t.host, t.line = t.serial.port, line
	return nil
}

// atBroker puts an MQTT broker in the place of host, when one is asked for.
func (t *target) atBroker(a *app) error {
	mqtt, err := t.mqtt.wanted("host", "local-router", "serial")
	if err != nil || !mqtt {
		return err
	}
	if wanted, err := t.tls.wanted(); wanted || err != nil {
		return errs.New(errs.Usage, "usage", "ADS over MQTT has no Secure ADS: leave out the flags and variables with tls, and use --mqtt-ca")
	}
	if t.source == "" {
		return errs.New(errs.Usage, "usage", "--mqtt needs --source, an AMS address that nobody else on the network has: messages to it would reach both")
	}
	source, err := parseAddr("--source", t.source, sourcePort)
	if err != nil {
		return err
	}
	c, err := t.mqtt.config(a, source.NetID)
	t.host, t.broker = t.mqtt.broker, &c
	return err
}

// dial connects to the router, to the broker, or over the serial line.
func (t *target) dial(ctx context.Context, opts []client.Option) (*client.Client, error) {
	if t.line != nil {
		return adsserial.Dial(ctx, t.line.open, t.line.Config, opts...)
	}
	if t.broker != nil {
		return adsmqtt.Dial(ctx, *t.broker, opts...)
	}
	return client.Dial(ctx, t.host, opts...)
}

func (t *target) dialSession(ctx context.Context, wait client.Reconnect, opts []client.Option) (*client.Session, error) {
	if t.line != nil {
		return adsserial.DialSession(ctx, t.line.open, t.line.Config, wait, opts...)
	}
	if t.broker != nil {
		return adsmqtt.DialSession(ctx, *t.broker, wait, opts...)
	}
	return client.DialSession(ctx, t.host, wait, opts...)
}

// atLocalRouter puts the router of this machine in the place of host. The variables
// ADSCTL_HOST and ADSCTL_SOURCE do not count then, and the flags are an error. So is
// everything that asks for TLS: a local router has none.
func (t *target) atLocalRouter(local bool) error {
	if !local {
		return nil
	}
	wanted, err := t.tls.wanted()
	switch {
	case t.local == "":
		return errs.New(errs.Usage, "usage", "--local-router= has no address")
	case t.set.Changed("host") || t.set.Changed("source"):
		return errs.New(errs.Usage, "usage", "--local-router goes with neither --host nor --source: the router gives adsctl its address")
	case wanted || err != nil:
		return errs.New(errs.Usage, "usage", "--local-router has no Secure ADS: leave out the flags and variables for TLS")
	}
	if t.host = t.local; t.local == anyRouter {
		t.host = client.LocalRouterAddress()
	}
	return nil
}

// notConnected adds a hint to the error of a first connection.
func (t *target) notConnected(err error) error {
	if t.line != nil {
		return serialHint(err, t.host)
	}
	if t.broker != nil {
		return brokerHint(err)
	}
	e := *errs.Classify(err)
	switch {
	case e.Hint != "" || e.Kind != errs.Timeout && e.Kind != errs.Transport:
	case t.set.Changed("local-router"):
		e.Hint = "no AMS router at " + t.host + " of this machine: is TwinCAT started? For a router somewhere else, use --host, or --local-router=ADDRESS for another place on this machine"
	case t.tls.cert != "":
		e.Hint = "no Secure ADS connection to the AMS router: check --host, the network, a firewall on port 8016, and that Secure ADS is on in the router"
	default:
		e.Hint = "no TCP connection to the AMS router: check --host, the network, and a firewall on port 48898"
	}
	return &e
}

// notAnswered adds a hint to an error when the first connection had no answer.
func (t *target) notAnswered(err error, c *client.Client) error {
	if err != nil && c != nil && c.Stats().Answers == 0 {
		if e := errs.Classify(err); e.Kind == errs.Timeout || e.Kind == errs.Transport {
			hinted := *e
			if t.set.Changed("local-router") {
				hinted.Hint = "the router of this machine gave adsctl an address, and there was no answer at all: does --target exist, and is there a route to it?"
				return &hinted
			}
			if t.line != nil {
				hinted.Hint = "opened the serial port, and there was no answer at all: does the device speak ADS on this line, with the same speed, format and addresses?"
				return &hinted
			}
			if t.broker != nil {
				hinted.Hint = fmt.Sprintf("connected to the broker, and there was no answer at all: is the device on the network %s, does it have a route to %s, and may the login write to its topics?", t.mqtt.network, c.LocalAddr())
				return &hinted
			}
			hinted.Hint = fmt.Sprintf("connected, but there was no answer at all: does the device have a route to %s at the IP address of this machine? --source sets another AMS address", c.LocalAddr())
			return &hinted
		}
	}
	return err
}

// connect opens the connection and calls do with the device.
func (a *app) connect(ctx context.Context, t *target, do func(context.Context, *client.Client, *client.Device) error) error {
	addr, opts, err := t.options(a)
	if err != nil {
		return err
	}
	dialing, cancel := context.WithTimeout(ctx, a.timeout)
	defer cancel()
	c, err := t.dial(dialing, opts)
	if err != nil {
		return t.notConnected(err)
	}
	defer func() {
		_ = c.Close()
		flushed, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = c.Wait(flushed) // for the last log records
	}()
	return t.notAnswered(do(ctx, c, c.Device(addr)), c)
}

// connectAgain is connect with a session, which connects again.
func (a *app) connectAgain(ctx context.Context, t *target, wait client.Reconnect, do func(context.Context, *session) error) error {
	addr, opts, err := t.options(a)
	if err != nil {
		return err
	}
	dialing, cancel := context.WithTimeout(ctx, a.timeout)
	defer cancel()
	s, err := t.dialSession(dialing, wait, opts)
	if err != nil {
		return t.notConnected(err)
	}
	defer func() {
		_ = s.Close()
		flushed, cancel := context.WithTimeout(context.Background(), time.Second)
		defer cancel()
		_ = s.Wait(flushed)
	}()
	first, _ := s.Client() // nil when it is lost already, which do finds out
	return t.notAnswered(do(ctx, &session{a: a, s: s, addr: addr}), first)
}

func newInfoCmd(a *app) *cobra.Command {
	var t target
	cmd := &cobra.Command{
		Use:     "info",
		Short:   "Read the name, version and state of a device, and how it is reached",
		Example: "  adsctl info -H 192.0.2.10 -t 192.0.2.10.1.1",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return a.connect(cmd.Context(), &t, func(ctx context.Context, c *client.Client, d *client.Device) error {
				i, err := d.Info(ctx)
				if err != nil {
					return err
				}
				start := time.Now()
				s, err := d.State(ctx)
				if err != nil {
					return err
				}
				took := time.Since(start).Round(time.Microsecond)
				version := fmt.Sprintf("%d.%d.%d", i.Major, i.Minor, i.Build)
				rows := [][]string{{"Device", d.Addr().String()}, {"Name", output.Safe(i.Name)}, {"Version", version}, {"State", s.ADS.String()}, {"Device state", strconv.Itoa(int(s.Device))},
					{"Router", t.host}, {"Source", c.LocalAddr().String()}, {"Response time", took.String()}}
				text := a.textInfo(ctx, d)
				if text.Encoding != "" {
					rows = append(rows, []string{"STRING", text.Encoding}, []string{"Code page", strconv.Itoa(int(text.CodePage))})
				}
				var protected *tlsInfo
				if about, ok := c.Secure(); ok {
					protected = newTLSInfo(about)
					rows = append(rows, []string{"Secure ADS", protected.Version + ", " + protected.CipherSuite}, []string{"Router NetID", protected.RouterNetID},
						[]string{"Router name", output.Safe(protected.Hostname)}, []string{"Certificate", protected.Fingerprint})
				}
				return a.result("info", output.Table(rows),
					struct {
						Target  string `json:"target"`
						Name    string `json:"name"`
						Version string `json:"version"`
						state
						Router       string  `json:"router"`
						Source       string  `json:"source"`
						ResponseTime float64 `json:"responseTimeMs"`
						textInfo

						TLS *tlsInfo `json:"tls,omitempty"`
					}{d.Addr().String(), i.Name, version, newState(s), t.host, c.LocalAddr().String(), float64(took.Microseconds()) / 1000, text, protected})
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
	var watch bool
	var count uint64
	var duration, wait time.Duration
	var is []string
	cmd := &cobra.Command{
		Use:   "state",
		Short: "Read the ADS state of a device, compare it, wait for it or watch it",
		Long: `Read the ADS state of a device. With --watch, print the state of now and then each
other one, until a signal, --count or --duration ends it.

A PLC runtime sends its state. The system service of TwinCAT, a router and an EtherCAT
master do not. The device looks every 100 ms, so a state that ends sooner can be missed,
and a lost connection ends the command.

With --is, the exit code is 11 when the state is another one. With --wait too, adsctl
asks twice a second until the device has the state, and connects again as often as it has
to: a device that restarts does not answer for a while. The exit code is 5 when the time
is over. Nothing is changed by asking.`,
		Example: "  adsctl state -H 192.0.2.10 -t 192.0.2.10.1.1:851\n  adsctl state --is run --wait 2m -H 192.0.2.10 -t 192.0.2.10.1.1:851\n  adsctl state --watch --duration 1h -H 192.0.2.10 -t 192.0.2.10.1.1:851",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if !watch && (cmd.Flags().Changed("count") || cmd.Flags().Changed("duration")) {
				return errs.New(errs.Usage, "usage", "--count and --duration need --watch")
			}
			if duration < 0 {
				return errs.New(errs.Usage, "usage", "--duration must not be negative")
			}
			if wait < 0 || cmd.Flags().Changed("wait") && len(is) == 0 {
				return errs.New(errs.Usage, "usage", "--wait must not be negative, and needs --is")
			}
			if watch && len(is) > 0 {
				return errs.New(errs.Usage, "usage", "want --is or --watch, not both")
			}
			want, err := parseStates(is)
			if err != nil {
				return err
			}
			if len(want) > 0 {
				s, ok, err := a.reached(cmd.Context(), &t, want, wait)
				if err != nil {
					return err
				}
				if err := a.showState(s); err != nil || ok {
					return err
				}
				return errs.ErrOther
			}
			if watch {
				a.stream = true
				return a.connect(cmd.Context(), &t, func(ctx context.Context, _ *client.Client, d *client.Device) error {
					return a.watchState(ctx, d, count, duration)
				})
			}
			return a.connect(cmd.Context(), &t, func(ctx context.Context, _ *client.Client, d *client.Device) error {
				s, err := d.State(ctx)
				if err != nil {
					return err
				}
				return a.showState(s)
			})
		},
	}
	t.flags(cmd)
	cmd.Flags().StringSliceVar(&is, "is", nil, "Exit code 11 unless the device has this `state`, a name or a number; repeatable")
	cmd.Flags().DurationVar(&wait, "wait", 0, "With --is, how long to wait for the state")
	_ = cmd.RegisterFlagCompletionFunc("is", cobra.FixedCompletions([]string{"run", "stop", "config"}, cobra.ShellCompDirectiveNoFileComp))
	cmd.Flags().BoolVar(&watch, "watch", false, "Print each change of the state")
	cmd.Flags().Uint64Var(&count, "count", 0, "With --watch, end after this many states; 0 means no limit")
	cmd.Flags().DurationVar(&duration, "duration", 0, "With --watch, end after this time; 0 means no limit")
	return cmd
}

func (a *app) showState(s adscodec.DeviceState) error {
	return a.result("state", fmt.Sprintf("%s (device state %d)", s.ADS, s.Device), newState(s))
}

// controlled returns a state that a device can be asked for: one of these names, or any number.
func controlled(name string) (adscodec.State, error) {
	for _, s := range []adscodec.State{adscodec.StateRun, adscodec.StateStop, adscodec.StateReset, adscodec.StateConfig, adscodec.StateReconfig} {
		if strings.EqualFold(s.String(), name) {
			return s, nil
		}
	}
	n, err := parseUint("state", name, 16)
	if err != nil {
		return 0, errs.New(errs.Usage, "usage", "state %q: want run, stop, reset, config or reconfig, or a number of at most 16 bits", name)
	}
	return adscodec.State(n), nil
}

func newControlCmd(a *app) *cobra.Command {
	var t target
	var yes bool
	var deviceState uint16
	cmd := &cobra.Command{
		Use:   "control run|stop|reset|config|reconfig|<number>",
		Short: "Ask a device to change its ADS state",
		Long: `Send a WriteControl request, which asks the device to change its ADS state.
It can stop a machine. A device that accepts the request may take a while to
reach the state: wait for it with adsctl state --is run --wait 1m.

A number is sent as it is. Beckhoff documents what a few states do; the device decides
about all others.`,
		Example:   "  adsctl control stop --yes -H 192.0.2.10 -t 192.0.2.10.1.1:851",
		Args:      cobra.ExactArgs(1),
		ValidArgs: []string{"run", "stop", "reset", "config", "reconfig"},
		RunE: func(cmd *cobra.Command, args []string) error {
			return change(func(sent *bool) error {
				s, err := controlled(args[0])
				if err != nil {
					return err
				}
				if err := confirmed(yes, "control "+args[0]); err != nil {
					return err
				}
				return a.connect(cmd.Context(), &t, func(ctx context.Context, _ *client.Client, d *client.Device) error {
					*sent = true
					if err := d.WriteControl(ctx, s, deviceState, nil); err != nil {
						return errs.Changed(err)
					}
					return a.accepted("control", fmt.Sprintf("%s accepted the request for %s; adsctl state shows whether it got there", d.Addr(), s), struct {
						State       uint16 `json:"requestedAdsState"`
						StateName   string `json:"requestedAdsStateName"`
						DeviceState uint16 `json:"requestedDeviceState"`
						Outcome     string `json:"outcome"`
					}{uint16(s), s.String(), deviceState, errs.Accepted})
				})
			})
		},
	}
	t.flags(cmd)
	yesFlag(cmd, &yes)
	cmd.Flags().Uint16Var(&deviceState, "device-state", 0, "Device state to send with it")
	return cmd
}

type symbol struct {
	Name        string `json:"name"`
	Type        string `json:"type"`
	Size        uint32 `json:"size"`
	IndexGroup  uint32 `json:"indexGroup"`
	IndexOffset uint32 `json:"indexOffset"`
	ReadOnly    bool   `json:"readOnly"`
	Persistent  bool   `json:"persistent"`
	Flags       uint32 `json:"flags"`
	Comment     string `json:"comment"`
}

func newSymbolsCmd(a *app) *cobra.Command {
	var t target
	cmd := &cobra.Command{
		Use:   "symbols [text or pattern]",
		Short: "List the symbols of a device",
		Long: `List the symbols of a device: all, or those with the text in their name, in upper or
lower case.

With * or ? the text is a pattern for the whole name, and finds members of structures
and elements of arrays too: Main.*.speed, or Main.motors[*].on. Between two dots, * is
any text and ? one character; ** is any number of names. For a pattern adsctl reads the
type table of the device.`,
		Example: "  adsctl symbols motor -H 192.0.2.10 -t 192.0.2.10.1.1\n  adsctl symbols 'Main.*.speed' -H 192.0.2.10 -t 192.0.2.10.1.1",
		Args:    cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.connect(cmd.Context(), &t, func(ctx context.Context, _ *client.Client, d *client.Device) error {
				pattern := len(args) == 1 && strings.ContainsAny(args[0], "*?")
				var all []adscodec.Symbol
				var err error
				if pattern {
					var types *client.Types
					if types, err = d.Types(ctx); err == nil {
						all, err = types.Find(ctx, args[0])
					}
				} else {
					all, err = d.Symbols(ctx)
				}
				if err != nil {
					return err
				}
				found := []symbol{}
				rows := [][]string{{"NAME", "TYPE", "SIZE", "GROUP", "OFFSET", "FLAGS", "COMMENT"}}
				for _, s := range all {
					if len(args) == 1 && !pattern && !strings.Contains(strings.ToLower(s.Name), strings.ToLower(args[0])) {
						continue
					}
					readOnly, persistent := s.Flags&adscodec.SymbolFlagReadOnly != 0, s.Flags&adscodec.SymbolFlagPersistent != 0
					flags := "-"
					switch {
					case readOnly && persistent:
						flags = "read-only,persistent"
					case readOnly:
						flags = "read-only"
					case persistent:
						flags = "persistent"
					}
					found = append(found, symbol{s.Name, s.Type, s.Size, s.Group, s.Offset, readOnly, persistent, s.Flags, s.Comment})
					rows = append(rows, []string{output.Safe(s.Name), output.Safe(s.Type), strconv.Itoa(int(s.Size)), fmt.Sprintf("%#x", s.Group), fmt.Sprintf("%#x", s.Offset), flags, output.Safe(s.Comment)})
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

// location is an index group and offset, in place of a name.
type location struct{ group, offset, typ string }

func (l *location) flags(cmd *cobra.Command, usage string) {
	f := cmd.Flags()
	f.StringVarP(&l.group, "group", "g", "", "Index group, decimal or 0x, instead of a name")
	f.StringVarP(&l.offset, "offset", "o", "", "Index offset, decimal or 0x")
	f.StringVar(&l.typ, "type", "", usage)
	for _, name := range []string{"group", "offset"} {
		_ = cmd.RegisterFlagCompletionFunc(name, cobra.NoFileCompletions)
	}
	_ = cmd.RegisterFlagCompletionFunc("type", cobra.FixedCompletions([]string{"BOOL", "BYTE", "WORD", "DWORD", "LWORD", "SINT", "USINT", "INT", "UINT", "DINT", "UDINT", "LINT", "ULINT", "REAL", "LREAL"}, cobra.ShellCompDirectiveNoFileComp))
}

func (l *location) used() bool { return l.group != "" || l.offset != "" || l.typ != "" }

func (l *location) parse() (group, offset uint32, err error) {
	if l.group == "" || l.offset == "" {
		return 0, 0, errs.New(errs.Usage, "usage", "--group and --offset go together")
	}
	g, err := parseUint("--group", l.group, 32)
	if err != nil {
		return 0, 0, err
	}
	o, err := parseUint("--offset", l.offset, 32)
	return uint32(g), uint32(o), err
}

// located is the value at an index group and offset.
type located struct {
	Group  uint32 `json:"indexGroup"`
	Offset uint32 `json:"indexOffset"`
	value
}

func (a *app) readLocation(cmd *cobra.Command, t *target, l *location, length string) error {
	group, offset, err := l.parse()
	if err != nil {
		return err
	}
	if (l.typ == "") == (length == "") {
		return errs.New(errs.Usage, "usage", "--group and --offset need --type or --length, not both")
	}
	var n int
	if l.typ != "" {
		if n, err = adscodec.SizeOf(l.typ); err != nil {
			return errs.New(errs.Unsupported, "unsupported_type", "%w: read the bytes with --length", err)
		}
	} else {
		u, err := parseUint("--length", length, 31)
		if err != nil {
			return err
		}
		n = int(u)
	}
	return a.connect(cmd.Context(), t, func(ctx context.Context, _ *client.Client, d *client.Device) error {
		b, err := d.Read(ctx, group, offset, n)
		if err != nil {
			return err
		}
		if l.typ != "" && len(b) != n {
			return errs.New(errs.Protocol, "invalid_answer", "%s has %d bytes, the device sent %d", l.typ, n, len(b))
		}
		v, err := (&typeTable{a: a, d: d}).value(ctx, atPlace(group, offset, l.typ), b)
		if err != nil {
			return err
		}
		return a.result("read", v.line(), struct {
			Symbols []located `json:"symbols"`
		}{[]located{{group, offset, v}}})
	})
}

func newReadCmd(a *app) *cobra.Command {
	var t target
	var l location
	var length string
	cmd := &cobra.Command{
		Use:   "read [name...]",
		Short: "Read symbols by name, or a value by address or by index group and offset",
		Long: `Read the values of symbols. A structure or an array is printed as JSON, with the
names of enumerations. For them adsctl first reads the type table of the device; a
type that is not in it is printed as bytes in hex. A VARIANT is printed with the type
that its value has.

'Main.list[1..4]' stands for four elements of an array. 'Main.list[]' stands for those
that are in use, when the PLC program says with the attribute TcArrayLengthIs which
variable has their number.

A name can also be an address of the PLC: %MW10, %IX2.7 or %QD0, with the number of a
byte. %MD4:REAL says what the bytes are. Without that, a bit is a BOOL, and anything
else a BYTE, WORD, DWORD or LWORD. Nothing tells which variable is at an address.

With several names, a symbol that the device refuses does not stop the others:
the exit code is then 7.

Without a name, --group and --offset say where to read, and --type or --length
how much.`,
		Example: "  adsctl read Main.counter Main.speed -H 192.0.2.10 -t 192.0.2.10.1.1\n  adsctl read %MW10 %IX2.7 %MD4:REAL -H 192.0.2.10 -t 192.0.2.10.1.1\n  adsctl read --group 0x4020 --offset 0 --type INT -H 192.0.2.10 -t 192.0.2.10.1.1",
		RunE: func(cmd *cobra.Command, args []string) error {
			byLocation := l.used() || length != ""
			if byLocation == (len(args) > 0) {
				return errs.New(errs.Usage, "usage", "want names, or --group and --offset")
			}
			if byLocation {
				return a.readLocation(cmd, &t, &l, length)
			}
			args, err := expand(args)
			if err != nil {
				return err
			}
			if err := checkAddresses(args); err != nil {
				return err
			}
			return a.connect(cmd.Context(), &t, func(ctx context.Context, _ *client.Client, d *client.Device) error {
				var lines []string
				var items []readItem
				var first error
				failed := 0
				table := &typeTable{a: a, d: d}
				args, err := table.inUse(ctx, args)
				if err != nil {
					return err
				}
				items = make([]readItem, 0, len(args))
				for _, name := range args {
					v, err := a.read(ctx, table, name)
					if err != nil {
						e := errs.Classify(err)
						if e.ADSError == nil || table.broken != nil || programChanged(err) { // not only this symbol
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
				if failed > 0 && failed == len(args) {
					return first
				}
				if err := table.check(ctx, 0); err != nil {
					return err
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
	l.flags(cmd, "Type of the value at the offset, such as INT or STRING(80)")
	cmd.Flags().StringVarP(&length, "length", "l", "", "Bytes to read at most at the offset, decimal or 0x")
	_ = cmd.RegisterFlagCompletionFunc("length", cobra.NoFileCompletions)
	return cmd
}

func (a *app) read(ctx context.Context, table *typeTable, name string) (value, error) {
	if isAddress(name) {
		return a.readAddress(ctx, table, name)
	}
	h, s, err := table.open(ctx, name)
	if err != nil {
		return value{}, err
	}
	var inside value // of a VARIANT
	var known bool
	var b []byte
	if table.types != nil && table.codec.IsVariant(s.Type) {
		inside, known, err = table.readVariant(ctx, s, name)
	}
	if err == nil && !known {
		if b, err = h.Read(ctx); err == nil && table.types != nil {
			inside, known, err = table.readParts(ctx, s, name, b)
		}
	}
	// Nothing was shown yet, so this release can still tell that the value, and
	// those before it, may not go with their types.
	if changed := a.release(context.WithoutCancel(ctx), h); changed != nil {
		err = fmt.Errorf("release the handle: %w", changed)
	}
	if err != nil {
		return value{}, fmt.Errorf("symbol %q: %w", name, err)
	}
	if known {
		return inside, nil
	}
	return table.value(ctx, s, b)
}

// release closes a handle. ctx must not have ended. It returns an error only
// when the device answers that the program changed; any other is logged.
func (a *app) release(ctx context.Context, h *client.Handle) error {
	err := h.Close(ctx)
	if err == nil {
		return nil
	}
	a.logger.Info("symbol handle not released", "symbol", h.Symbol().Name, "error", err)
	if programChanged(err) {
		return err
	}
	return nil
}

// programChanged tells whether the device answered that a handle is from before
// a change of the program. No type table read before that is of use any more.
func programChanged(err error) bool { return errors.Is(err, adscodec.CodeSymbolVersionInvalid) }

func newWriteCmd(a *app) *cobra.Command {
	var t target
	var l location
	var yes, asHex, require, members, pointer bool
	cmd := &cobra.Command{
		Use:   "write [name] value",
		Short: "Write a symbol by name, or a value by address or by index group and offset",
		Long: `Write the value of a symbol. adsctl reads the type of the symbol and converts
the value: true or false for BOOL, a decimal or 0x number for integers, a decimal
number for REAL and LREAL, the text itself for STRING, a name or a number for an
enumeration, and JSON for a structure or an array. With --hex the value is the
bytes of the symbol, of any type.

A structure needs a value for every member, because all of it is written, also
members that the PLC changed since you read them. To change one member, write
that: adsctl write Main.motor.speed 5 --yes. With --members the JSON has only the
members to write, and adsctl writes each by its own name with one sum command. That
also works for a function block. It is NOT atomic: every member is printed with its
outcome, and the exit code is 7 when any was not accepted. Of a union, the JSON names
one member.

A VARIANT needs the type of the value: --type INT, or --type INT[] for a JSON array.

adsctl does not write an address in a pointer, a PVOID or an interface: a wrong one
stops the PLC, or makes it change memory of anything else. --pointer does it.

The name can be an address of the PLC, as for adsctl read: %MW10, %QX2.7 or
%MD4:REAL.

Without a name, --group and --offset say where to write, and --type what the value
is. Nothing checks that a value for such a place or for an address fits the variable
that is there.

A timeout does not prove that nothing was written: the error says whether the
request was sent. Read the symbol before you repeat it.

For a name, adsctl also asks for the revision of the PLC program before it opens the
symbol and right before it writes, and writes nothing when the program changed. That
is best effort: a change after that is not noticed, and a device without a counter of
online changes does not tell about them. adsctl then warns; with
--require-online-change-detection it writes nothing. When the revision cannot be
read, it writes nothing either way.`,
		Example: "  adsctl write Main.setpoint 21.5 --yes -H 192.0.2.10 -t 192.0.2.10.1.1\n  adsctl write Main.motor '{\"speed\": 21.5, \"state\": \"Running\"}' --yes -H 192.0.2.10 -t 192.0.2.10.1.1\n  adsctl write Main.motor '{\"speed\": 21.5}' --members --yes -H 192.0.2.10 -t 192.0.2.10.1.1\n  adsctl write Main.any 5 --type INT --yes -H 192.0.2.10 -t 192.0.2.10.1.1\n  adsctl write %MW10 5 --yes -H 192.0.2.10 -t 192.0.2.10.1.1\n  adsctl write --yes -H 192.0.2.10 -t 192.0.2.10.1.1 -- Main.offset -5\n  adsctl write 21.5 --group 0x4020 --offset 4 --type REAL --yes -H 192.0.2.10 -t 192.0.2.10.1.1",
		Args:    cobra.RangeArgs(1, 2),
		RunE: func(cmd *cobra.Command, args []string) error {
			return change(func(sent *bool) error {
				text := args[len(args)-1]
				special := specialWrite{text: text, members: members, pointer: pointer}
				if len(args) == 2 {
					special.name, special.variant = args[0], l.typ
				}
				byName, byAddress := len(args) == 2 && l.group == "" && l.offset == "", len(args) == 2 && isAddress(args[0])
				if !byName && (len(args) == 2 || !l.used()) {
					return errs.New(errs.Usage, "usage", "want a name and a value, or a value with --group and --offset")
				}
				if !byName && (l.typ != "") == asHex {
					return errs.New(errs.Usage, "usage", "--group and --offset need --type or --hex, not both")
				}
				if (!byName || byAddress) && special.used() {
					return errs.New(errs.Usage, "usage", "--members, --pointer and --type for a VARIANT need the name of a symbol; an address has its type after a colon, as %%MD4:REAL")
				}
				if !byName || byAddress {
					if err := needsNames(require); err != nil {
						return err
					}
				}
				if err := special.check(asHex); err != nil {
					return err
				}
				if err := confirmed(yes, "write"); err != nil {
					return err
				}
				if special.used() {
					return a.writeSpecial(cmd, &t, special, require, sent)
				}
				if !byName || byAddress {
					place, err := l.place(byAddress, args[0])
					if err != nil {
						return err
					}
					return a.writePlace(cmd, &t, place, text, asHex, sent)
				}
				var data []byte
				var err error
				if asHex {
					if data, err = parseHex("value", text); err != nil {
						return err
					}
				}
				return a.connect(cmd.Context(), &t, func(ctx context.Context, _ *client.Client, d *client.Device) error {
					g := &guard{a: a, d: d, require: require}
					if err := g.start(ctx); err != nil {
						return err
					}
					h, err := d.Open(ctx, args[0])
					if err != nil {
						return err
					}
					defer func() { _ = a.release(context.WithoutCancel(ctx), h) }() // the write was answered
					table := &typeTable{a: a, d: d}
					var bound *client.Variable[any] // for a type that needs the table
					if !asHex {
						typ := h.Symbol().Type
						if typ == "" {
							return noType(args[0])
						}
						if !ascii(text) {
							s, err := table.declared(ctx, h.Symbol(), args[0])
							if err != nil {
								return err
							}
							if unclear(s) {
								typ = anyType
							}
						}
						if err := table.loadToWrite(ctx, typ); err != nil {
							return err
						}
						if table.types != nil {
							if err := g.same(table.types.Revision()); err != nil {
								return err
							}
							// Again, together with the table: the first handle and
							// type may be from an older program. An error of the
							// release can say so, and stops the write.
							if err := h.Close(ctx); err != nil {
								return fmt.Errorf("symbol %q: release the first handle: %w", args[0], err)
							}
							if bound, err = client.Open[any](ctx, table.types, args[0]); err != nil {
								return unsupported(err)
							}
							h = bound.Raw()
						}
					}
					s := h.Symbol()
					var typed any
					if !asHex {
						if s, err = table.declared(ctx, s, args[0]); err != nil {
							return err
						}
						if typed, data, err = table.symbolText(ctx, s, text); err != nil {
							return err
						}
					}
					if uint64(len(data)) != uint64(s.Size) {
						return errs.Invalid("%s has %d bytes, the value has %d", s.Name, s.Size, len(data))
					}
					if bound == nil {
						if err := g.check(ctx); err != nil {
							return err
						}
						*sent = true
						err = h.Write(ctx, data)
					} else {
						*sent = true
						err = bound.Write(ctx, typed) // it checks the revision first
					}
					if err != nil {
						return errs.Changed(fmt.Errorf("symbol %q: %w", s.Name, err))
					}
					v := table.written(ctx, s, data)
					return a.accepted("write", "wrote "+v.line(), struct {
						value
						Outcome   string `json:"outcome"`
						Detection bool   `json:"onlineChangeDetection"`
					}{v, errs.Accepted, g.revision.HasOnlineChanges})
				})
			})
		},
	}
	t.flags(cmd)
	l.flags(cmd, "Type of the value at the offset, such as INT or STRING(80); with a name, the type of the value for a VARIANT")
	yesFlag(cmd, &yes)
	cmd.Flags().BoolVar(&members, "members", false, "Write only the members that the JSON names, each by its own name")
	cmd.Flags().BoolVar(&pointer, "pointer", false, "Write an address, decimal or 0x, in a variable that is a pointer")
	requireFlag(cmd, &require)
	cmd.Flags().BoolVar(&asHex, "hex", false, "The value is the bytes of the symbol in hex")
	return cmd
}

// place is where to write without a name, or at the address of the PLC in text.
func (l *location) place(byAddress bool, text string) (adscodec.Symbol, error) {
	if byAddress {
		return parseAddress(text)
	}
	group, offset, err := l.parse()
	return atPlace(group, offset, l.typ), err
}

// writePlace writes a value where nothing tells which variable is there.
func (a *app) writePlace(cmd *cobra.Command, t *target, s adscodec.Symbol, text string, asHex bool, sent *bool) error {
	var data []byte
	var err error
	if asHex {
		data, err = parseHex("value", text)
		if err == nil && s.Size > 0 && len(data) != int(s.Size) {
			err = errs.Invalid("%s has %d bytes, the value has %d", s.Name, s.Size, len(data))
		}
	} else {
		err = checkPlace(s.Type, text)
	}
	if err != nil {
		return err
	}
	return a.connect(cmd.Context(), t, func(ctx context.Context, _ *client.Client, d *client.Device) error {
		table := &typeTable{a: a, d: d}
		if !asHex {
			if data, err = table.encodePlace(ctx, s.Type, text); err != nil {
				return err
			}
		}
		*sent = true
		if err := d.Write(ctx, s.Group, s.Offset, data); err != nil {
			return errs.Changed(err)
		}
		v := located{s.Group, s.Offset, table.written(ctx, s, data)}
		return a.accepted("write", "wrote "+v.line(), struct {
			located
			Outcome string `json:"outcome"`
		}{v, errs.Accepted})
	})
}
