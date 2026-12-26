// SPDX-License-Identifier: MIT

package cmd

import (
	"context"
	"fmt"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/otfabric/go-ads/client"

	"github.com/otfabric/adsctl/internal/output"
)

func newSystemCmd(a *app) *cobra.Command {
	cmd := group("system", "Read the state and the description of the TwinCAT system", `What the system service of TwinCAT, at AMS port 10000, says about the device. A port in
--target is not used. adsctl info and adsctl state ask the ADS device in --target.`, "  adsctl system state -H 192.0.2.10 -t 192.0.2.10.1.1")
	cmd.AddCommand(newSystemStateCmd(a), newSystemDescriptionCmd(a))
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
					{"Restart index", strconv.Itoa(int(s.RestartIndex))}, {"Platform", strconv.Itoa(int(s.Platform))}, {"OS", strconv.Itoa(int(s.OS))}, {"Flags", fmt.Sprintf("%#x", s.Flags)}}),
					struct {
						state
						Version      string `json:"version"`
						RestartIndex uint16 `json:"restartIndex"`
						Platform     uint8  `json:"platform"`
						OS           uint8  `json:"os"`
						Flags        uint16 `json:"flags"`
					}{newState(s.DeviceState), version, s.RestartIndex, s.Platform, s.OS, s.Flags})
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
