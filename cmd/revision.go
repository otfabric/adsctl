// SPDX-License-Identifier: MIT

package cmd

import (
	"context"
	"errors"

	"github.com/spf13/cobra"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/client"

	"github.com/otfabric/adsctl/internal/errs"
	"github.com/otfabric/adsctl/internal/output"
)

// guard compares the revision of the PLC program before adsctl looks up the
// variables of a write with the one right before it writes. That finds a change
// in between, if the device tells about it. It is best effort: a change after
// the second look is not noticed.
type guard struct {
	a       *app
	d       *client.Device
	require bool // --require-online-change-detection

	revision client.Revision
	known    bool // the device has a revision
	warned   bool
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

// read asks for the revision. known is false when the device answers that it has
// none. With handles, that includes access that is not permitted (0x704): the
// device still protects the write as far as its handles do. Without them, only
// a device that lacks the service counts.
func (g *guard) read(ctx context.Context, handles bool) (r client.Revision, known bool, refused, err error) {
	r, err = g.d.Revision(ctx)
	if err == nil {
		return r, true, nil, nil
	}
	code, _ := errors.AsType[adscodec.ReturnCode](err)
	if lacks(err) || handles && code == adscodec.CodeInvalidAccess {
		return r, false, err, nil
	}
	return r, false, nil, err
}

// start is called before the variables are looked up. It says when the device
// does not tell about online changes, and with --require-online-change-detection
// that is an error.
func (g *guard) start(ctx context.Context, handles bool) error {
	var refused, err error
	if g.revision, g.known, refused, err = g.read(ctx, handles); err != nil {
		return err
	}
	if g.revision.HasOnlineChanges {
		return nil
	}
	if g.require {
		return noDetection(refused)
	}
	if !g.warned {
		g.warned = true
		reason := ""
		if refused != nil {
			reason = ": " + output.Safe(refused.Error())
		}
		g.a.warn("the device does not tell about online changes, so adsctl cannot notice one before it writes%s", reason)
	}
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

// adopt goes on with the revision of a type table that was read after start. The
// caller opens the symbols again.
func (g *guard) adopt(types *client.Types) error {
	g.revision, g.known = types.Revision(), true
	if g.require && !g.revision.HasOnlineChanges {
		return noDetection(nil)
	}
	return nil
}

// check is called right before the write.
func (g *guard) check(ctx context.Context, handles bool) error {
	now, known, _, err := g.read(ctx, handles)
	switch {
	case err != nil:
		return err
	case known != g.known:
		return errs.New(errs.Protocol, "stale_types", "the device gave a symbol version only before or only after adsctl looked up the symbols")
	case now != g.revision:
		return errs.New(errs.Protocol, "stale_types", "the PLC program changed after adsctl looked up the symbols: %v, now %v", g.revision, now)
	}
	return nil
}
