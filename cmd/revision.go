// SPDX-License-Identifier: MIT

package cmd

import (
	"bytes"
	"context"
	"fmt"

	"github.com/spf13/cobra"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/client"

	"github.com/otfabric/adsctl/internal/errs"
	"github.com/otfabric/adsctl/internal/output"
)

// guard compares the revision of the PLC program before adsctl looks up the
// variables of a write with every later one: that of the type table, and the one
// right before the write. That finds a change in between, if the device tells
// about it. It is best effort: a change after the last look is not noticed.
type guard struct {
	a       *app
	d       *client.Device
	require bool // --require-online-change-detection

	revision client.Revision // the first one; nothing replaces it
	known    bool            // the device has a revision
}

func requireFlag(cmd *cobra.Command, require *bool) {
	cmd.Flags().BoolVar(require, "require-online-change-detection", false, "Write only when the device has a counter of online changes, so that adsctl can notice one before it writes. Names only")
}

// needsNames is the error of --require-online-change-detection without names.
func needsNames(require bool) error {
	if !require {
		return nil
	}
	return errs.New(errs.Usage, "usage", "--require-online-change-detection needs the names of symbols: by index group and offset, nothing tells which variable is there")
}

// supported asks for the symbol version alone, to tell a device that does not
// have it from one whose revision could not be read. Only this answer says so:
// 0x701 or 0x702 to a later request is an error in the middle of a look.
func (g *guard) supported(ctx context.Context) (version []byte, refused, err error) {
	version, err = g.d.Read(ctx, adscodec.GroupSymbolVersion, 0, 1)
	if lacks(err) {
		return nil, err, nil
	}
	if err != nil {
		return nil, nil, unknown(err)
	}
	return version, nil, nil
}

func unknown(err error) error {
	return fmt.Errorf("cannot tell whether the PLC program changed: %w", err)
}

// start is called once, before the variables are looked up. It says when the
// device does not tell about online changes, and with
// --require-online-change-detection that is an error.
func (g *guard) start(ctx context.Context) error {
	version, refused, err := g.supported(ctx)
	if err != nil {
		return err
	}
	if refused == nil {
		if g.revision, err = g.d.Revision(ctx); err != nil {
			return unknown(err)
		}
		if !bytes.Equal(version, []byte{g.revision.SymbolVersion}) {
			return errs.New(errs.Protocol, "stale_types", "the PLC program changed while adsctl asked for its revision: symbol version %x, then %02x", version, g.revision.SymbolVersion)
		}
		g.known = true
	}
	if g.revision.HasOnlineChanges {
		return nil
	}
	if g.require {
		return noDetection(refused)
	}
	reason := ""
	if refused != nil {
		reason = ": " + output.Safe(refused.Error())
	}
	g.a.warn("the device does not tell about online changes, so adsctl cannot notice one before it writes%s", reason)
	return nil
}

func noDetection(cause error) error {
	e := errs.New(errs.Unsupported, "no_online_change_detection", "the device does not tell about online changes")
	if cause != nil {
		e = errs.New(errs.Unsupported, "no_online_change_detection", "the device does not tell about online changes: %w", cause)
		e.ADSError = errs.Classify(cause).ADSError
	}
	e.Hint = "without --require-online-change-detection adsctl writes all the same: only while nobody changes the PLC program"
	return e
}

// same compares a later revision with the first one. When there was none, a
// later one is a change, also when all its fields are zero.
func (g *guard) same(now client.Revision) error {
	if !g.known {
		return errs.New(errs.Protocol, "stale_types", "the device gave no symbol version before adsctl looked up the symbols, and gives one now")
	}
	if now != g.revision {
		return errs.New(errs.Protocol, "stale_types", "the PLC program changed after adsctl began to look up the symbols: %v, now %v", g.revision, now)
	}
	return nil
}

// check is called right before the write.
func (g *guard) check(ctx context.Context) error {
	if !g.known {
		_, refused, err := g.supported(ctx)
		if err == nil && refused == nil {
			err = g.same(client.Revision{})
		}
		return err
	}
	now, err := g.d.Revision(ctx)
	if err != nil {
		return unknown(err)
	}
	return g.same(now)
}
