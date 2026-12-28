// SPDX-License-Identifier: MIT

package cmd

import (
	"context"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/otfabric/go-ads/client"

	"github.com/otfabric/adsctl/internal/errs"
	"github.com/otfabric/adsctl/internal/output"
)

func newSystemCmd(a *app) *cobra.Command {
	cmd := group("system", "Read the state of the TwinCAT system and its computer, restart it, or change it", `What the system service of TwinCAT, at AMS port 10000, says about the device. A port in
--target is not used. adsctl info and adsctl state ask the ADS device in --target.`, "  adsctl system state -H 192.0.2.10 -t 192.0.2.10.1.1")
	cmd.AddCommand(newSystemInfoCmd(a), newSystemStateCmd(a), newSystemDescriptionCmd(a), newSystemRestartCmd(a), newSystemSetTimeCmd(a), newSystemSharedCoresCmd(a), newSystemStartProgramCmd(a), newSystemShutdownCmd(a))
	return cmd
}

func newSystemStateCmd(a *app) *cobra.Command {
	t := target{system: true}
	cmd := &cobra.Command{
		Use:   "state",
		Short: "Read the state and the version of the TwinCAT system",
		Long: `Read the state of the system service, with the version of TwinCAT and an index that
changes when TwinCAT starts again. Not every device has it.`,
		Example: "  adsctl system state -H 192.0.2.10 -t 192.0.2.10.1.1",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return a.connect(cmd.Context(), &t, func(ctx context.Context, c *client.Client, d *client.Device) error {
				s, err := c.SystemService(d.Addr().NetID).State(ctx)
				if err != nil {
					return systemError(err, "state of the system")
				}
				version := fmt.Sprintf("%d.%d.%d", s.Version, s.Revision, s.Build)
				return a.result("system state", output.Table([][]string{{"State", s.ADS.String()}, {"Device state", strconv.Itoa(int(s.Device))}, {"TwinCAT", version},
					{"Restart index", strconv.Itoa(int(s.RestartIndex))}, {"Platform", strconv.Itoa(int(s.Platform))}, {"OS", strconv.Itoa(int(s.OS))}, {"Flags", strings.TrimSpace(fmt.Sprintf("%#x %s", uint16(s.Flags), strings.Join(s.Flags.Names(), ", ")))}}),
					struct {
						state
						Version      string   `json:"version"`
						RestartIndex uint16   `json:"restartIndex"`
						Platform     uint8    `json:"platform"`
						OS           uint8    `json:"os"`
						Flags        uint16   `json:"flags"`
						FlagNames    []string `json:"flagNames"`
					}{newState(s.DeviceState), version, s.RestartIndex, s.Platform, s.OS, uint16(s.Flags), append([]string{}, s.Flags.Names()...)})
			})
		},
	}
	t.flags(cmd)
	return cmd
}

func newSystemDescriptionCmd(a *app) *cobra.Command {
	t := target{system: true}
	cmd := &cobra.Command{
		Use:   "description",
		Short: "Read what a device says about its hardware and system, as XML",
		Long: `Read the description of the target: an XML text of the device, as it sends it. Beckhoff
does not publish the request or the text.`,
		Example: "  adsctl system description -H 192.0.2.10 -t 192.0.2.10.1.1",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return a.connect(cmd.Context(), &t, func(ctx context.Context, c *client.Client, d *client.Device) error {
				text, err := c.SystemService(d.Addr().NetID).TargetDescription(ctx)
				if err != nil {
					return systemError(err, "description")
				}
				lines := strings.Split(strings.ReplaceAll(text, "\r\n", "\n"), "\n")
				for i, l := range lines {
					lines[i] = output.Safe(l)
				}
				return a.result("system description", strings.Join(lines, "\n"), struct {
					Description string `json:"description"`
				}{text})
			})
		},
	}
	t.flags(cmd)
	return cmd
}

func newSystemRestartCmd(a *app) *cobra.Command {
	t := target{system: true}
	var yes, config bool
	var wait time.Duration
	cmd := &cobra.Command{
		Use:   "restart",
		Short: "Start TwinCAT again and wait until it runs (experimental)",
		Long: `Ask the system service of a device to start TwinCAT again, in run mode, or in config
mode with --config. That stops every PLC program and every axis of the device, and with
them possibly a machine. Then adsctl waits, over a lost connection too, until the device
says that it started and is in that mode.

A device that does not count its starts is not asked: nothing would tell that it
restarted. The request is sent once. When --wait ends first, the outcome is unknown: read
adsctl system state.`,
		Example: "  adsctl system restart --yes -H 192.0.2.10 -t 192.0.2.10.1.1",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return change(func(sent *bool) error {
				if wait <= 0 {
					return errs.New(errs.Usage, "usage", "--wait must be positive")
				}
				if err := confirmed(yes, "system restart"); err != nil {
					return err
				}
				return a.connectAgain(cmd.Context(), &t, client.Reconnect{}, func(ctx context.Context, s *session) error {
					*sent = true
					ctx, cancel := context.WithTimeout(ctx, wait)
					defer cancel()
					start := time.Now()
					now, err := s.s.Restart(ctx, s.addr.NetID, config)
					if err != nil {
						return errs.Changed(systemError(err, "state of the system"))
					}
					took := time.Since(start).Round(time.Millisecond)
					return a.accepted("system restart", fmt.Sprintf("%s restarted in %v, and is in %s", s.addr.NetID, took, now.ADS), struct {
						Device string `json:"device"`
						state
						RestartIndex uint16  `json:"restartIndex"`
						Seconds      float64 `json:"seconds"`
						Outcome      string  `json:"outcome"`
					}{s.addr.NetID.String(), newState(now.DeviceState), now.RestartIndex, took.Seconds(), errs.Accepted})
				})
			})
		},
	}
	t.flags(cmd)
	yesFlag(cmd, &yes)
	cmd.Flags().BoolVar(&config, "config", false, "Start in config mode, in which no PLC program runs")
	cmd.Flags().DurationVar(&wait, "wait", 3*time.Minute, "Time limit of the whole restart")
	return cmd
}
