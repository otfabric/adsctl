// SPDX-License-Identifier: MIT

package cmd

import (
	"errors"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/otfabric/go-ads/client"
	"github.com/otfabric/go-ads/secure"

	"github.com/otfabric/adsctl/internal/errs"
)

func newRouteAddSecureCmd(a *app) *cobra.Command {
	var target, source, user string
	var yes, fromStdin bool
	var secured clientTLS
	cmd := &cobra.Command{
		Use:   "add-secure <device>",
		Short: "Add the first route to a device with Secure ADS, with a user name and password in TLS",
		Long: `Log in once at a device with Secure ADS (experimental), so that it adds a route for the
certificate in --tls-cert. After that, the other commands connect with that certificate
and without a password.

The device is known by --tls-fingerprint. adsctl compares it before it sends the user
name and the password, which are encrypted then: read the fingerprint on the device
itself, and not from adsctl discover, because nothing proves who answers that. --tls-ca
is not enough for this command.

adsctl asks for the password on the terminal, or reads it from the first line of stdin
with --password-stdin. It takes no password as an argument.

The request is sent once. When no answer comes, the device may have the route: try
adsctl info with the same certificate.`,
		Example: "  adsctl route add-secure 192.0.2.10 -t 192.0.2.10.1.1 --user Administrator --tls-cert me.pem --tls-fingerprint 5F:... --yes",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return change(func(sent *bool) error {
				if user == "" || target == "" {
					return errs.New(errs.Usage, "usage", "--user and --target are needed: a user of the device who may add routes, and the AMS NetID of the device")
				}
				id, err := parseAddr("--target", target, plcPort)
				if err != nil {
					return err
				}
				opts := []client.Option{client.WithRequestTimeout(a.timeout), client.WithLogger(a.logger)}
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
				if s == nil || len(s.Fingerprints) == 0 {
					return errs.New(errs.Usage, "usage", "--tls-cert and --tls-fingerprint are needed: the password goes only to the router with that certificate")
				}
				if err := confirmed(yes, "route add-secure"); err != nil {
					return err
				}
				password, err := a.password(cmd.Context(), fromStdin, fmt.Sprintf("Password of %s on %s: ", user, args[0]))
				if err != nil {
					return err
				}
				*sent = true
				about, err := client.RegisterSecure(cmd.Context(), args[0], id.NetID, secure.NewLogin(user, password), append(opts, client.WithTLS(*s))...)
				if err != nil {
					return loginError(err)
				}
				return a.accepted("route add-secure", fmt.Sprintf("%s accepted the login and has a route for the certificate; adsctl info shows whether it works", id.NetID), struct {
					Device  string   `json:"device"`
					TLS     *tlsInfo `json:"tls"`
					Outcome string   `json:"outcome"`
				}{id.NetID.String(), newTLSInfo(about), errs.Accepted})
			})
		},
	}
	f := cmd.Flags()
	f.StringVarP(&user, "user", "u", "", "User `name` of the device, such as Administrator")
	f.StringVarP(&target, "target", "t", env("ADSCTL_TARGET", ""), "AMS `address` of the device, NetID; a port is not used (env ADSCTL_TARGET)")
	f.StringVar(&source, "source", env("ADSCTL_SOURCE", ""), "AMS `address` the route is for, NetID[:port]; the local IPv4 address with .1.1 by default (env ADSCTL_SOURCE)")
	f.BoolVar(&fromStdin, "password-stdin", false, "Read the password from the first line of stdin, unless stdin is a terminal")
	yesFlag(cmd, &yes)
	secured.flags(cmd)
	for _, n := range []string{"user", "target", "source"} {
		_ = cmd.RegisterFlagCompletionFunc(n, cobra.NoFileCompletions)
	}
	return cmd
}

// loginError says what the answer to a login means.
func loginError(err error) error {
	e := errs.Changed(err) // a copy
	why, refused := errors.AsType[secure.Refusal](err)
	if errors.Is(err, secure.ErrRefused) && !errors.Is(err, client.ErrOutcomeUnknown) && !errors.Is(err, client.ErrNotSent) {
		e.Outcome = errs.Refused
	}
	switch {
	case errors.Is(err, client.ErrOtherDevice):
		e.Outcome = errs.Accepted
		e.Hint = "the login went to the router with that certificate, which has a route now, and its AMS NetID is not that of --target"
	case refused && why == secure.RefusedLogin:
		e.Hint = "the user name or the password is wrong, or this user may not add routes"
	case e.Outcome == errs.Unknown:
		e.Hint = "the device may have the route: adsctl info with the same certificate shows it"
	}
	return e
}
