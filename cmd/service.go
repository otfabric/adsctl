// SPDX-License-Identifier: MIT

package cmd

import (
	"cmp"
	"context"
	"errors"
	"strings"

	"github.com/spf13/cobra"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/ams"
	"github.com/otfabric/go-ads/client"

	"github.com/otfabric/adsctl/internal/errs"
	"github.com/otfabric/adsctl/internal/output"
)

// asked does the requests of a command to a service of the system, and returns its text and
// its JSON. With errs.ErrPartial both are printed too.
type asked func(ctx context.Context, c *client.Client, id ams.NetID) (text string, result any, err error)

// outcome is what the JSON of an accepted change has.
type outcome struct {
	Outcome string `json:"outcome"`
}

var accepted = outcome{errs.Accepted}

func commandName(cmd *cobra.Command) string {
	return strings.TrimPrefix(cmd.CommandPath(), cmd.Root().Name()+" ")
}

// asks makes cmd one that reads from a service. where says which one it is, for an error,
// and parse looks at the arguments before there is a connection.
func (a *app) asks(cmd *cobra.Command, where string, parse func(args []string) (asked, error)) *cobra.Command {
	t := target{system: true}
	t.flags(cmd)
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		do, err := parse(args)
		if err != nil {
			return err
		}
		return a.connect(cmd.Context(), &t, func(ctx context.Context, c *client.Client, d *client.Device) error {
			text, result, err := do(ctx, c, d.Addr().NetID)
			if err != nil && !errors.Is(err, errs.ErrPartial) {
				return serviceError(err, where)
			}
			if e := a.result(commandName(cmd), text, result); e != nil {
				return e
			}
			return err
		})
	}
	return cmd
}

// changes makes cmd one that changes something at a service: it needs --yes, and its
// errors have an outcome.
func (a *app) changes(cmd *cobra.Command, where string, parse func(args []string) (asked, error)) *cobra.Command {
	t := target{system: true}
	var yes bool
	t.flags(cmd)
	yesFlag(cmd, &yes)
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		return change(func(sent *bool) error {
			do, err := parse(args)
			if err == nil {
				err = confirmed(yes, commandName(cmd))
			}
			if err != nil {
				return err
			}
			return a.connect(cmd.Context(), &t, func(ctx context.Context, c *client.Client, d *client.Device) error {
				*sent = true
				text, result, err := do(ctx, c, d.Addr().NetID)
				if errors.Is(err, errs.ErrPartial) { // the result has the outcome of each
					if e := a.accepted(commandName(cmd), text, result); e != nil {
						return e
					}
					return err
				}
				if err != nil {
					return errs.Changed(serviceError(err, where))
				}
				if result == (outcome{errs.Unknown}) { // the logger does not answer
					if err := a.result(commandName(cmd), text, result); err != nil {
						return errs.WithOutcome(err, errs.Unknown)
					}
					return nil
				}
				return a.accepted(commandName(cmd), text, result)
			})
		})
	}
	return cmd
}

// serviceError is the error of a request to a service of the system. The usual hints are
// about a PLC.
func serviceError(err error, where string) error {
	code, ok := errors.AsType[adscodec.ReturnCode](err)
	if !ok {
		return err
	}
	e := *errs.Classify(err)
	switch code {
	case adscodec.CodeServiceNotSupported, adscodec.CodeInvalidIndexGroup, adscodec.CodeInvalidIndexOffset, adscodec.CodeTargetPortNotFound:
		e.Hint = "the device may not have " + where
	case adscodec.CodeTargetMachineNotFound, adscodec.CodeDeviceTimeout: // the same for every request
	default:
		e.Hint = ""
	}
	return &e
}

// partly collects answers of which a device may refuse some.
type partly struct {
	rows    [][]string
	errors  map[string]*errs.Error
	answers int
	first   error // that the device answered
	stopped error // any other: nothing more is asked
	where   string
}

// ask reads one item. It returns nil when there is none.
func ask[T any](p *partly, label, key string, read func() (T, error), show func(T) string) *T {
	if p.stopped != nil {
		return nil
	}
	v, err := read()
	if err == nil {
		p.answers++
		p.rows = append(p.rows, []string{label, show(v)})
		return &v
	}
	e := errs.Classify(serviceError(err, p.where))
	if e.ADSError == nil {
		p.stopped = err
		return nil
	}
	if p.errors == nil {
		p.errors = map[string]*errs.Error{}
	}
	p.first, p.errors[key] = cmp.Or(p.first, err), e
	p.rows = append(p.rows, []string{label, "error: " + output.Safe(e.Message)})
	return nil
}

func (p *partly) err() error {
	switch {
	case p.stopped != nil:
		return p.stopped
	case p.answers == 0:
		return p.first
	case p.first != nil:
		return errs.ErrPartial
	}
	return nil
}
