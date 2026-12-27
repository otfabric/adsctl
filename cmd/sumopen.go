// SPDX-License-Identifier: MIT

package cmd

import (
	"context"
	"errors"
	"fmt"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/client"

	"github.com/otfabric/adsctl/internal/errs"
)

// How sum write reaches the variables.
const (
	accessHandle  = "handle"
	accessAddress = "address"
)

// lacks tells whether err is the answer of a device that does not have a
// service. Access that is not permitted (0x704) is not: the device may have the
// service and refuse it to us.
func lacks(err error) bool {
	code, ok := errors.AsType[adscodec.ReturnCode](err)
	return ok && (code == adscodec.CodeServiceNotSupported || code == adscodec.CodeInvalidIndexGroup)
}

// noHandles is the error of a device that has no handles for symbols: it said so
// for every symbol, and never gave one.
func noHandles(err error) *errs.Error {
	e := errs.New(errs.Unsupported, "no_handles", "the device has no handles for symbols: %w", err)
	e.ADSError = errs.Classify(err).ADSError
	e.Hint = "--allow-unverified-addresses writes to the addresses of the symbols: only while nobody changes the PLC program"
	return e
}

// open gets a handle for each item, all of which are names, and calls load with
// their types. When that reads the type table, it opens the symbols again: the
// handle and type of an older program do not go with the table. The caller
// calls release, also after an error.
func (w *sumWriter) open(ctx context.Context, load func(context.Context, string) error) error {
	if err := w.openOnce(ctx); err != nil || load == nil {
		return err
	}
	for _, i := range w.items {
		if i.symbol.Type == "" {
			return noType(i.text)
		}
	}
	if err := w.declare(ctx); err != nil {
		return err
	}
	had := w.table.types
	for _, i := range w.items {
		if err := load(ctx, i.needs()); err != nil {
			return err
		}
	}
	if w.table.types == had {
		return nil
	}
	if err := w.guard.same(w.table.types.Revision()); err != nil {
		return err
	}
	// An error of the release can say that the program changed: it stops the
	// write.
	if err := w.close(ctx); err != nil {
		return fmt.Errorf("release the first handles: %w", err)
	}
	if err := w.openOnce(ctx); err != nil {
		return err
	}
	return w.declare(ctx)
}

// declare adds to the symbols what is declared around them.
func (w *sumWriter) declare(ctx context.Context) (err error) {
	for n := range w.items {
		i := &w.items[n]
		if i.symbol, err = w.table.declared(ctx, i.symbol, i.text); err != nil {
			return err
		}
	}
	return nil
}

func (w *sumWriter) openOnce(ctx context.Context) error {
	d := w.table.d
	names := make([]string, len(w.items))
	for n, i := range w.items {
		names[n] = i.text
	}
	results, err := d.SumOpen(ctx, names)
	if errors.Is(err, client.ErrNoHandle) && lacks(err) {
		// No sum read-write, and maybe handles all the same: ask for one after
		// the other. That changes nothing on the device.
		w.single, results, err = true, nil, nil
		for _, name := range names {
			h, err := d.Open(ctx, name)
			results = append(results, client.OpenResult{Handle: h, Err: err})
			if err != nil && !lacks(err) {
				break
			}
		}
	}
	if err != nil {
		return err
	}
	var missing error
	for n, r := range results {
		if r.Err == nil {
			w.handles = append(w.handles, r.Handle)
			w.items[n].symbol = r.Handle.Symbol()
		} else if missing == nil || lacks(missing) { // any other reason comes first
			missing = r.Err
		}
		// Without ErrNoHandle, the device gave a handle and refused the entry.
		w.proven = w.proven || r.Err == nil || !errors.Is(r.Err, client.ErrNoHandle)
	}
	if lacks(missing) && !w.proven {
		return noHandles(missing)
	}
	return missing
}

// release closes the handles, also when ctx has ended. What the device does not
// release then, it does at the end of the connection. An error does not change
// the result of the command.
func (w *sumWriter) release(ctx context.Context) {
	if err := w.close(context.WithoutCancel(ctx)); err != nil {
		w.table.a.logger.Info("symbol handles not released", "error", err)
	}
}

// close closes the handles, and returns the first error.
func (w *sumWriter) close(ctx context.Context) (failed error) {
	handles := w.handles
	w.handles = nil
	if !w.single {
		results, err := w.table.d.SumClose(ctx, handles)
		for _, r := range results {
			if err == nil {
				err = r.Err()
			}
		}
		return err
	}
	for _, h := range handles {
		err := h.Close(ctx)
		if failed == nil {
			failed = err
		}
		if err != nil && errs.Changed(err).Outcome != errs.Refused {
			break // no answer to this one, so do not wait for each of the others
		}
	}
	return failed
}
