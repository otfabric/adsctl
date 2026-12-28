// SPDX-License-Identifier: MIT

package cmd

import (
	"context"
	"errors"
	"fmt"
	"net"
	"strings"

	"github.com/spf13/cobra"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/ams"
	"github.com/otfabric/go-ads/client"
	"github.com/otfabric/go-ads/discovery"

	"github.com/otfabric/adsctl/internal/errs"
	"github.com/otfabric/adsctl/internal/output"
)

func newRouteCmd(a *app) *cobra.Command {
	cmd := group("route", "List, add, remove and switch the routes of a device", `The routes of a TwinCAT device say which clients its AMS router answers.

A device that has no route to this machine yet gets one with add-with-password, or with
add-secure when it has Secure ADS. The
other commands use ADS, so they need a route themselves, and send no password. They
go to the system service of the device, AMS port 10000: a port in --target is not
used.`, "  adsctl route list -H 192.0.2.10 -t 192.0.2.10.1.1")
	cmd.AddCommand(newRouteListCmd(a), newRouteAddCmd(a), newRouteRemoveCmd(a), newRouteSwitchCmd(a, true), newRouteSwitchCmd(a, false), newRouteAddWithPasswordCmd(a), newRouteAddSecureCmd(a))
	return cmd
}

// group is a command that only has commands of its own. Without one of them it
// is an error: cobra would print help and exit with 0.
func group(name, short, long, example string) *cobra.Command {
	return &cobra.Command{
		Use: name, Short: short, Long: long, Example: example,
		RunE: func(cmd *cobra.Command, args []string) error {
			var names []string
			for _, c := range cmd.Commands() {
				names = append(names, c.Name())
			}
			got := ""
			if len(args) > 0 {
				got = fmt.Sprintf("unknown command %q: ", args[0])
			}
			return errs.New(errs.Usage, "usage", "%swant adsctl %s %s", got, name, strings.Join(names, ", "))
		},
	}
}

func routeError(err error) error { return systemError(err, "route table") }

// systemError replaces the hints that are about variables. what is what the
// system service was asked for.
func systemError(err error, what string) error {
	code, ok := errors.AsType[adscodec.ReturnCode](err)
	if !ok {
		return err
	}
	e := *errs.Classify(err)
	switch code {
	case adscodec.CodeServiceNotSupported, adscodec.CodeInvalidIndexGroup, adscodec.CodeTargetPortNotFound:
		e.Hint = "the device has no " + what + " at AMS port 10000, the system service of TwinCAT"
	case adscodec.CodeTargetMachineNotFound, adscodec.CodeDeviceTimeout: // the same for every request
	default:
		e.Hint = ""
	}
	return &e
}

type routeInfo struct {
	Name      string `json:"name"`
	NetID     string `json:"netId"`
	Address   string `json:"address"`
	Temporary bool   `json:"temporary"`
}

type tableRoute struct {
	routeInfo
	Transport uint16   `json:"transport"`
	Flags     uint32   `json:"flags"`
	FlagNames []string `json:"flagNames"`
	Timeout   uint32   `json:"timeout"`
}

func newRouteListCmd(a *app) *cobra.Command {
	t := target{system: true}
	cmd := &cobra.Command{
		Use:     "list",
		Short:   "List the routes of a device",
		Example: "  adsctl route list -H 192.0.2.10 -t 192.0.2.10.1.1",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return a.connect(cmd.Context(), &t, func(ctx context.Context, _ *client.Client, d *client.Device) error {
				all, err := d.Routes(ctx)
				if err != nil {
					return routeError(err)
				}
				routes := []tableRoute{}
				rows := [][]string{{"NAME", "NETID", "ADDRESS", "TRANSPORT", "FLAGS"}}
				for _, r := range all {
					temporary := r.Flags&adscodec.RouteFlagTemporary != 0
					transport, flags := fmt.Sprint(r.Transport), fmt.Sprintf("%#x", uint32(r.Flags))
					if r.Transport == adscodec.RouteTransportTCP {
						transport = "tcp"
					}
					if names := r.Flags.Names(); len(names) > 0 {
						flags += " " + strings.Join(names, ", ")
					}
					routes = append(routes, tableRoute{routeInfo{r.Name, r.NetID.String(), r.Address, temporary}, r.Transport, uint32(r.Flags), append([]string{}, r.Flags.Names()...), r.Timeout})
					rows = append(rows, []string{output.Safe(r.Name), r.NetID.String(), output.Safe(r.Address), transport, flags})
				}
				return a.result("route list", output.Table(rows), struct {
					Routes []tableRoute `json:"routes"`
				}{routes})
			})
		},
	}
	t.flags(cmd)
	return cmd
}

type changedRoute struct {
	Device string `json:"device"`
	routeInfo
	Outcome string `json:"outcome"`
}

func newRouteAddCmd(a *app) *cobra.Command {
	t := target{system: true}
	var yes, temporary bool
	cmd := &cobra.Command{
		Use:   "add <name> <netid> <address>",
		Short: "Add a route to a device that already has one for this machine",
		Long: `Add a route over ADS, without a password: name it, and give the AMS NetID and the IP
address or host name of the client. The device needs a route to this machine already;
without one, use adsctl route add-with-password.

Whoever has a route can control the device. Read adsctl route list afterwards.`,
		Example: "  adsctl route add engineering 192.0.2.40.1.1 192.0.2.40 --yes -H 192.0.2.10 -t 192.0.2.10.1.1",
		Args:    cobra.ExactArgs(3),
		RunE: func(cmd *cobra.Command, args []string) error {
			return change(func(sent *bool) error {
				id, err := ams.ParseNetID(args[1])
				if err != nil {
					return errs.Invalid("netid: %w", err)
				}
				if err := confirmed(yes, "route add"); err != nil {
					return err
				}
				r := adscodec.RouteEntry{Name: args[0], NetID: id, Address: args[2]}
				if temporary {
					r.Flags = adscodec.RouteFlagTemporary
				}
				return a.connect(cmd.Context(), &t, func(ctx context.Context, _ *client.Client, d *client.Device) error {
					*sent = true
					if err := d.AddRoute(ctx, r); err != nil {
						return errs.Changed(routeError(err))
					}
					return a.accepted("route add", fmt.Sprintf("%s accepted the route %s to %s at %s; adsctl route list shows whether it is there", d.Addr().NetID, output.Safe(r.Name), id, output.Safe(r.Address)),
						changedRoute{d.Addr().NetID.String(), routeInfo{r.Name, id.String(), r.Address, temporary}, errs.Accepted})
				})
			})
		},
	}
	t.flags(cmd)
	yesFlag(cmd, &yes)
	temporaryFlag(cmd, &temporary)
	return cmd
}

func temporaryFlag(cmd *cobra.Command, temporary *bool) {
	cmd.Flags().BoolVar(temporary, "temporary", false, "The route is gone after a restart of TwinCAT")
}

func newRouteRemoveCmd(a *app) *cobra.Command {
	t := target{system: true}
	var yes bool
	cmd := &cobra.Command{
		Use:   "remove <name>",
		Short: "Remove a route from a device",
		Long: `Remove the route with a name. Without the route to this machine, adsctl does not
reach the device any more: compare the NetID in adsctl route list with the source in
adsctl info first.

Some devices were seen to accept the request and keep the route. Read adsctl route
list afterwards.`,
		Example: "  adsctl route remove engineering --yes -H 192.0.2.10 -t 192.0.2.10.1.1",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return change(func(sent *bool) error {
				if err := confirmed(yes, "route remove"); err != nil {
					return err
				}
				return a.connect(cmd.Context(), &t, func(ctx context.Context, _ *client.Client, d *client.Device) error {
					*sent = true
					if err := d.RemoveRoute(ctx, args[0]); err != nil {
						return errs.Changed(routeError(err))
					}
					return a.accepted("route remove", fmt.Sprintf("%s accepted the request to remove the route %s; adsctl route list shows whether it is gone", d.Addr().NetID, output.Safe(args[0])), struct {
						Device  string `json:"device"`
						Name    string `json:"name"`
						Outcome string `json:"outcome"`
					}{d.Addr().NetID.String(), args[0], errs.Accepted})
				})
			})
		},
	}
	t.flags(cmd)
	yesFlag(cmd, &yes)
	return cmd
}

// newRouteSwitchCmd makes route enable and route disable.
func newRouteSwitchCmd(a *app, enable bool) *cobra.Command {
	name, short, past := "disable", "Disable", "disabled"
	to, untilRestart := adscodec.RouteDisable, adscodec.RouteDisableTemporary
	if enable {
		name, short, past = "enable", "Enable", "enabled"
		to, untilRestart = adscodec.RouteEnable, adscodec.RouteEnableTemporary
	}
	t := target{system: true}
	var yes, temporary bool
	var topic string
	cmd := &cobra.Command{
		Use:   name + " <broker>",
		Short: short + " a route over MQTT that a device has (experimental)",
		Long: short + ` a route over MQTT that is in the configuration of a device. The broker is the
name that the route has there, or with --topic the address of the broker.

Without the route that adsctl uses itself, it does not reach the device any more.
No request is known that reads whether such a route is enabled.`,
		Example: "  adsctl route " + name + " broker.example --topic Line1 --yes -H 192.0.2.10 -t 192.0.2.10.1.1",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return change(func(sent *bool) error {
				if args[0] == "" {
					return errs.Invalid("the broker is empty")
				}
				if err := confirmed(yes, "route "+name); err != nil {
					return err
				}
				route := adscodec.MQTTRoute(args[0], topic)
				if temporary {
					to = untilRestart
				}
				return a.connect(cmd.Context(), &t, func(ctx context.Context, _ *client.Client, d *client.Device) error {
					*sent = true
					if err := d.SwitchRoute(ctx, route, to); err != nil {
						return errs.Changed(systemError(err, "switch for routes over MQTT"))
					}
					return a.accepted("route "+name, fmt.Sprintf("%s accepted that the route %s is %s", d.Addr().NetID, output.Safe(route), past), struct {
						Device    string `json:"device"`
						Route     string `json:"route"`
						Temporary bool   `json:"temporary"`
						Outcome   string `json:"outcome"`
					}{d.Addr().NetID.String(), route, temporary, errs.Accepted})
				})
			})
		},
	}
	t.flags(cmd)
	yesFlag(cmd, &yes)
	cmd.Flags().StringVar(&topic, "topic", "", "`Topic` of the route, when the argument is the address of the broker")
	cmd.Flags().BoolVar(&temporary, "temporary", false, "Only until TwinCAT starts again")
	_ = cmd.RegisterFlagCompletionFunc("topic", cobra.NoFileCompletions)
	return cmd
}

// optIn is the flag that lets a password go over the network.
const optIn = "insecure-send-password-in-clear"

func newRouteAddWithPasswordCmd(a *app) *cobra.Command {
	var source, name, address, user string
	var yes, inClear, temporary bool
	var secret passwordFile
	cmd := &cobra.Command{
		Use:   "add-with-password <device>",
		Short: "Add the first route to a device, with a user name and password in clear",
		Long: `Ask the device at an address, on UDP port 48899, to add a route to this machine. The
device wants a user who may do that. The user name and password are NOT encrypted:
everyone on the path to the device can read them. So this needs two flags: --yes for
the change and --insecure-send-password-in-clear for the password. Where that is not
acceptable, add the route on the device itself.

adsctl asks for the password on the terminal, or reads it from the first line of
the file in --password-file or ADSCTL_PASSWORD_FILE, or of stdin with
--password-file -. It takes no password as an argument or in a variable.

The request is sent once. When no answer comes, the device may have the route: try
adsctl info. TwinCAT 3 was seen to store the address the request came from in place of
--route-address.`,
		Example: "  adsctl route add-with-password 192.0.2.10 --user Administrator --insecure-send-password-in-clear --yes",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return change(func(sent *bool) error {
				device := args[0]
				if user == "" {
					return errs.New(errs.Usage, "usage", "--user is needed: a user of the device who may add routes")
				}
				if err := confirmed(yes, "route add-with-password"); err != nil {
					return err
				}
				if !inClear {
					return errs.New(errs.Usage, "password_in_clear", "the user name and password would go over the network in clear, where others can read them: add --%s to send them anyway", optIn)
				}
				r := discovery.Route{Name: name, Address: address, UserName: user, Temporary: temporary}
				if source != "" {
					s, err := parseAddr("--source", source, sourcePort)
					if err != nil {
						return err
					}
					r.NetID = s.NetID
				}
				if source == "" || address == "" {
					ip, err := localIP(cmd.Context(), device)
					if err != nil {
						return err
					}
					if source == "" {
						r.NetID = ams.NetID{ip[0], ip[1], ip[2], ip[3], 1, 1}
					}
					if address == "" {
						r.Address = ip.String()
					}
				}
				if r.Name == "" {
					r.Name = r.Address
				}
				var err error
				if r.Password, err = a.password(cmd.Context(), &secret, fmt.Sprintf("Password of %s on %s: ", user, device)); err != nil {
					return err
				}
				*sent = true
				if err := discovery.AddRoute(cmd.Context(), device, r, discovery.WithTimeout(a.timeout), discovery.InsecureSendPasswordInClear()); err != nil {
					return passwordError(err)
				}
				return a.accepted("route add-with-password", fmt.Sprintf("%s accepted the route %s to %s at %s; adsctl info shows whether it works", output.Safe(device), output.Safe(r.Name), r.NetID, output.Safe(r.Address)),
					changedRoute{device, routeInfo{r.Name, r.NetID.String(), r.Address, temporary}, errs.Accepted})
			})
		},
	}
	f := cmd.Flags()
	f.StringVarP(&user, "user", "u", "", "User `name` of the device, such as Administrator")
	f.StringVar(&source, "source", env("ADSCTL_SOURCE", ""), "AMS `address` the route is for, NetID[:port]; the local IPv4 address with .1.1 by default (env ADSCTL_SOURCE)")
	f.StringVar(&address, "route-address", "", "IP `address` or host name the route is for; the local IPv4 address by default")
	f.StringVar(&name, "name", "", "`Name` of the route; the address by default")
	secret.flags(cmd)
	f.BoolVar(&inClear, optIn, false, "Send the user name and password without encryption")
	yesFlag(cmd, &yes)
	temporaryFlag(cmd, &temporary)
	for _, n := range []string{"user", "source", "route-address", "name"} {
		_ = cmd.RegisterFlagCompletionFunc(n, cobra.NoFileCompletions)
	}
	return cmd
}

// passwordError says what the answer to a password usually means.
func passwordError(err error) error {
	e := errs.Changed(err) // a copy
	code, answered := errors.AsType[adscodec.ReturnCode](err)
	switch {
	case answered && code == adscodec.CodeInvalidAccess:
		// For a request with a login, this answer is about the login.
		e.Kind, e.Code = errs.Permission, "login_refused"
		e.Hint = "the user name or the password is wrong, or this user may not add routes"
	case answered:
		e.Hint = ""
	case errors.Is(err, discovery.ErrInvalidAnswer):
		e.Hint = "devices were seen to answer a wrong password with an invalid message: check the user name and the password, and with adsctl info whether the route is there"
	case e.Kind == errs.Timeout:
		e.Hint = "no answer on UDP: check the address, and a firewall on UDP port 48899; adsctl info shows whether the route is there"
	}
	return e
}

// localIP returns the IPv4 address this machine uses towards a device. It
// sends nothing: connecting a UDP socket only selects a route.
func localIP(ctx context.Context, device string) (net.IP, error) {
	if _, _, err := net.SplitHostPort(device); err != nil {
		device = net.JoinHostPort(device, discovery.DefaultPort)
	}
	conn, err := new(net.Dialer).DialContext(ctx, "udp4", device)
	if err != nil {
		return nil, err
	}
	defer func() { _ = conn.Close() }()
	a, ok := conn.LocalAddr().(*net.UDPAddr)
	if !ok || a.IP.To4() == nil {
		return nil, errs.New(errs.Transport, "network", "no local IPv4 address towards %s: give --source and --route-address", device)
	}
	return a.IP.To4(), nil
}
