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
	Version     string `json:"version,omitempty"`
	OSVersion   string `json:"osVersion,omitempty"`
	Fingerprint string `json:"fingerprint,omitempty"`
}

func newFound(d discovery.Device) found {
	f := found{Address: d.Remote.String(), NetID: d.Addr.NetID.String(), Name: d.Name, Fingerprint: d.Fingerprint}
	if d.Version != (discovery.Version{}) {
		f.Version = d.Version.String()
	}
	if d.OS != (adscodec.OSVersion{}) {
		f.OSVersion = fmt.Sprintf("%d.%d.%d", d.OS.Major, d.OS.Minor, d.OS.Build)
	}
	return f
}

func newDiscoverCmd(a *app) *cobra.Command {
	var broadcasts []string
	cmd := &cobra.Command{
		Use:   "discover [address]",
		Short: "Find devices on the network, or ask one who it is",
		Long: `Find the TwinCAT devices of the networks this machine is connected to, with a
broadcast on UDP port 48899, or ask the one device at an address. It gives the AMS
NetID that --target needs. A device answers without a route.

A search waits the whole --timeout for answers. Routers do not pass a broadcast on:
for another network, give the address of the device. Nothing proves who sent an
answer.`,
		Example: "  adsctl discover\n  adsctl discover 192.0.2.10\n  adsctl discover --broadcast 192.0.2.255 --timeout 2s",
		Args:    cobra.MaximumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if len(args) == 1 {
				if len(broadcasts) > 0 {
					return errs.New(errs.Usage, "usage", "want an address or --broadcast, not both")
				}
				d, err := discovery.Identify(cmd.Context(), args[0], discovery.WithTimeout(a.timeout))
				if err != nil {
					e := *errs.Classify(err)
					if e.Kind == errs.Timeout || e.Kind == errs.Transport {
						e.Hint = "no answer on UDP: check the address, and a firewall on UDP port 48899"
					}
					return &e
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
	_ = cmd.RegisterFlagCompletionFunc("broadcast", cobra.NoFileCompletions)
	return cmd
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
		rows = append(rows, []string{f.Address, f.NetID, cmp.Or(f.Version, "-"), cmp.Or(f.OSVersion, "-"), output.Safe(f.Name)})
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
