// SPDX-License-Identifier: MIT

package cmd

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/discovery"

	"github.com/otfabric/adsctl/internal/errs"
	"github.com/otfabric/adsctl/internal/output"
)

type found struct {
	Address     string `json:"address"`
	NetID       string `json:"netId"`
	Name        string `json:"name"`
	FQDN        string `json:"fqdn,omitempty"`
	Description string `json:"description,omitempty"`
	Version     string `json:"version,omitempty"`
	OSVersion   string `json:"osVersion,omitempty"`
	Fingerprint string `json:"fingerprint,omitempty"`
}

func newFound(d discovery.Device) found {
	f := found{Address: d.Remote.String(), NetID: d.Addr.NetID.String(), Name: d.Name, FQDN: d.FQDN, Description: d.Description, Fingerprint: d.Fingerprint}
	if d.Version != (discovery.Version{}) {
		f.Version = d.Version.String()
	}
	if d.OS != (adscodec.OSVersion{}) {
		f.OSVersion = fmt.Sprintf("%d.%d.%d", d.OS.Major, d.OS.Minor, d.OS.Build)
	}
	return f
}

// label is the name of a device with what else the device says about itself.
func label(f found) string {
	name := f.Name
	if f.FQDN != "" && f.FQDN != f.Name {
		name += " (" + f.FQDN + ")"
	}
	if f.Description != "" {
		name += ", " + f.Description
	}
	return name
}

func newDiscoverCmd(a *app) *cobra.Command {
	var broadcasts []string
	var mqtt mqttFlags
	cmd := &cobra.Command{
		Use:   "discover [address]",
		Short: "Find devices on the network, or ask one who it is",
		Long: `Find the TwinCAT devices of the networks this machine is connected to, with a
broadcast on UDP port 48899, or ask the one device at an address. It gives the AMS
NetID that --target needs. A device answers without a route.

A search waits the whole --timeout for answers. Routers do not pass a broadcast on:
for another network, give the address of the device. Nothing proves who sent an
answer.

With --mqtt, listen for the whole --timeout at a broker, and list the stations of the
network that said that they are there, or that they have gone. adsctl says nothing
itself, so a station that leaves no document at the broker is not found.`,
		Example: "  adsctl discover\n  adsctl discover 192.0.2.10\n  adsctl discover --broadcast 192.0.2.255 --timeout 2s\n  adsctl discover --mqtt broker.example --mqtt-network Line1 --mqtt-ca ca.pem",
		Args:    cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			broker, err := mqtt.wanted("broadcast")
			if err != nil {
				return err
			}
			if broker {
				if len(args) == 1 {
					return errs.New(errs.Usage, "usage", "want an address or --mqtt, not both")
				}
				return a.stations(cmd.Context(), &mqtt)
			}
			if len(args) == 1 {
				if len(broadcasts) > 0 {
					return errs.New(errs.Usage, "usage", "want an address or --broadcast, not both")
				}
				d, err := a.identify(cmd.Context(), args[0])
				if err != nil {
					return err
				}
				return a.devices([]discovery.Device{d}, nil)
			}
			if len(broadcasts) == 0 {
				var err error
				if broadcasts, err = discovery.Broadcasts(); err != nil {
					return errs.New(errs.Transport, "network", "cannot list the networks of this machine: %w", err)
				}
				if len(broadcasts) == 0 {
					return errs.New(errs.Transport, "network", "this machine is in no IPv4 network that has a broadcast address: give the address of a device")
				}
			}
			devices, err := discovery.Search(cmd.Context(), broadcasts, discovery.WithTimeout(a.timeout))
			if err != nil && (len(devices) == 0 || errors.Is(err, context.Canceled)) {
				return err
			}
			if len(devices) == 0 {
				a.warn("no device answered within %v at %s", a.timeout, output.Safe(strings.Join(broadcasts, ", ")))
			}
			return a.devices(devices, err)
		},
	}
	cmd.Flags().StringSliceVar(&broadcasts, "broadcast", nil, "Broadcast `address` to search, instead of those of every network of this machine; repeatable")
	mqtt.flags(cmd.Flags(), cmd, false)
	_ = cmd.RegisterFlagCompletionFunc("broadcast", cobra.NoFileCompletions)
	return cmd
}

func newFingerprintCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "fingerprint <address>",
		Short: "Ask a device for the fingerprint of its certificate for Secure ADS",
		Long: `Ask the device at an address, on UDP port 48899, for the fingerprint of its certificate,
which --tls-fingerprint takes. A device without Secure ADS has none: exit code 8.

Nothing proves who sent the answer. Compare the fingerprint with the one that the device
shows before you trust it.`,
		Example: "  adsctl fingerprint 192.0.2.10",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			d, err := a.identify(cmd.Context(), args[0])
			if err != nil {
				return err
			}
			if d.Fingerprint == "" {
				return errs.New(errs.Unsupported, "no_fingerprint", "%s did not give a fingerprint", d.Addr.NetID)
			}
			return a.result("fingerprint", output.Safe(d.Fingerprint), struct {
				Address     string `json:"address"`
				NetID       string `json:"netId"`
				Fingerprint string `json:"fingerprint"`
			}{d.Remote.String(), d.Addr.NetID.String(), d.Fingerprint})
		},
	}
}

// identify asks one device who it is.
func (a *app) identify(ctx context.Context, device string) (discovery.Device, error) {
	d, err := discovery.Identify(ctx, device, discovery.WithTimeout(a.timeout))
	if err != nil {
		e := *errs.Classify(err)
		if e.Kind == errs.Timeout || e.Kind == errs.Transport {
			e.Hint = "no answer on UDP: check the address, and a firewall on UDP port 48899"
		}
		return d, &e
	}
	return d, nil
}

// devices prints what a search found. A search that failed in part has err.
func (a *app) devices(devices []discovery.Device, err error) error {
	slices.SortFunc(devices, func(x, y discovery.Device) int {
		return cmp.Or(x.Remote.Compare(y.Remote), strings.Compare(x.Addr.String(), y.Addr.String()))
	})
	result := struct {
		Devices []found     `json:"devices"`
		Error   *errs.Error `json:"error,omitempty"`
	}{Devices: []found{}}
	rows := [][]string{{"ADDRESS", "NETID", "VERSION", "OS", "NAME"}}
	for _, d := range devices {
		f := newFound(d)
		result.Devices = append(result.Devices, f)
		rows = append(rows, []string{f.Address, f.NetID, cmp.Or(f.Version, "-"), cmp.Or(f.OSVersion, "-"), output.Safe(label(f))})
	}
	if err != nil {
		result.Error = errs.Classify(err)
		a.warn("the search is not complete: %s", output.Safe(result.Error.Message))
	}
	if err := a.result("discover", output.Table(rows), result); err != nil {
		return err
	}
	if err != nil {
		return errs.ErrPartial
	}
	return nil
}
