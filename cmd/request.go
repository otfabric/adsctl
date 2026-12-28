// SPDX-License-Identifier: MIT

package cmd

import (
	"context"
	"encoding/hex"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/otfabric/go-ads/client"

	"github.com/otfabric/adsctl/internal/errs"
)

func newRequestCmd(a *app) *cobra.Command {
	var t target
	var group, offset, length, data string
	var yes bool
	cmd := &cobra.Command{
		Use:   "request",
		Short: "Send bytes to an index group and offset, and read the answer, in one request",
		Long: `Send one ADS ReadWrite request: bytes in hex, and the most bytes to read. What it does
depends on the index group, and it can change the device, so it needs --yes. The device
can send fewer bytes than --length.

For a request that only reads or only writes, use adsctl read and adsctl write with
--group and --offset.`,
		Example: "  adsctl request --group 0xF003 --offset 0 --length 4 --hex 4d61696e2e7800 --yes -H 192.0.2.10 -t 192.0.2.10.1.1",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			return change(func(sent *bool) error {
				g, o, err := (&location{group: group, offset: offset}).parse()
				if err != nil {
					return err
				}
				n, err := parseUint("--length", length, 32)
				if err != nil {
					return err
				}
				var b []byte
				if data != "" {
					if b, err = parseHex("--hex", data); err != nil {
						return err
					}
				}
				if err := confirmed(yes, "request"); err != nil {
					return err
				}
				return a.connect(cmd.Context(), &t, func(ctx context.Context, _ *client.Client, d *client.Device) error {
					*sent = true
					got, err := d.ReadWrite(ctx, g, o, int(n), b)
					if err != nil {
						return errs.Changed(err)
					}
					digits := hex.EncodeToString(got)
					return a.accepted("request", fmt.Sprintf("0x%s (%d bytes)", digits, len(got)), struct {
						Group  uint32 `json:"indexGroup"`
						Offset uint32 `json:"indexOffset"`
						Hex    string `json:"hex"`
						outcome
					}{g, o, digits, accepted})
				})
			})
		},
	}
	t.flags(cmd)
	yesFlag(cmd, &yes)
	f := cmd.Flags()
	f.StringVarP(&group, "group", "g", "", "Index group, decimal or 0x")
	f.StringVarP(&offset, "offset", "o", "", "Index offset, decimal or 0x")
	f.StringVarP(&length, "length", "l", "0", "Bytes to read at most, decimal or 0x")
	f.StringVar(&data, "hex", "", "Bytes to send, in hex; none without it")
	for _, name := range []string{"group", "offset", "length", "hex"} {
		_ = cmd.RegisterFlagCompletionFunc(name, cobra.NoFileCompletions)
	}
	return cmd
}
