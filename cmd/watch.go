// SPDX-License-Identifier: MIT

package cmd

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/spf13/cobra"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/client"

	"github.com/otfabric/adsctl/internal/errs"
	"github.com/otfabric/adsctl/internal/output"
)

// typesAge is how long watch trusts the type table before it asks the device
// again whether its program is still the same.
const typesAge = time.Second

// sampled is a sample with the symbol it belongs to.
type sampled struct {
	index  int // of the name on the command line
	symbol adscodec.Symbol
	client.Sample
}

type sampleRecord struct {
	Time string `json:"time"`
	value
	Lost uint64 `json:"lost,omitempty"`
}

// summary ends the output of watch: whether the samples are complete.
type summary struct {
	Samples       uint64 `json:"samples"`
	Lost          uint64 `json:"lost"`
	Malformed     uint64 `json:"malformed"`
	Compatibility uint64 `json:"compatibility"`

	Subscriptions []subscription `json:"subscriptions"`
}

// subscription is what became of one of the symbols.
type subscription struct {
	Name    string      `json:"name"`
	Samples uint64      `json:"samples"`
	Lost    uint64      `json:"lost"`
	Error   *errs.Error `json:"error,omitempty"`

	sub *client.Subscription
}

func newWatchCmd(a *app) *cobra.Command {
	var t target
	var cycle, maxDelay, duration time.Duration
	var cyclic, failOnOverflow bool
	var count uint64
	cmd := &cobra.Command{
		Use:   "watch name...",
		Short: "Print the values of symbols as they change",
		Long: `Subscribe to symbols and print a line for each sample, until a signal ends it.
A device usually sends the current value first.

The time is that of the device. When adsctl cannot keep up, the oldest samples of
a symbol are dropped, and the next line says how many. A summary at the end counts
the samples of every symbol, printed and lost, and the malformed frames. When every
sample matters, --fail-on-overflow ends the command at the first loss.

Structures and arrays are printed as adsctl read does. When the symbol version of
the device changes, the command ends with an error, at the first sample of a
structure, an array or an enumeration that comes a second or more after the last
check. An online change of the PLC program does not change that version: start the
command again after one.`,
		Example: "  adsctl watch Main.counter --cycle 50ms -H 192.0.2.10 -t 192.0.2.10.1.1\n  adsctl watch Main.speed --count 10 --duration 1m --format json -H 192.0.2.10 -t 192.0.2.10.1.1",
		Args:    cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if cycle <= 0 || maxDelay < 0 || duration < 0 {
				return errs.New(errs.Usage, "usage", "--cycle must be positive, --max-delay and --duration must not be negative")
			}
			r := client.SubscribeRequest{Cycle: cycle, MaxDelay: maxDelay, Mode: adscodec.TransOnChange}
			if cyclic {
				r.Mode = adscodec.TransCyclic
			}
			if failOnOverflow {
				r.Overflow = client.FailOnOverflow
			}
			a.stream = true
			return a.connect(cmd.Context(), &t, func(ctx context.Context, c *client.Client, d *client.Device) error {
				subs, watchErr := a.watch(ctx, c, d, args, r, count, duration)
				if e, ok := errors.AsType[*errs.Error](watchErr); ok && e.Code == "output" {
					return watchErr
				}
				stats := c.Stats()
				s := summary{Lost: stats.SamplesLost, Malformed: stats.Malformed, Compatibility: stats.Compatibility, Subscriptions: subs}
				for i, sub := range subs {
					s.Samples += sub.Samples
					subs[i].Lost = sub.sub.Lost()
					if err := sub.sub.Err(); err != nil {
						subs[i].Error = errs.Classify(err)
						// A loss counts too when a limit or a signal ended the
						// watch before the loss was seen.
						if errors.Is(err, client.ErrOverflow) && limited(watchErr) {
							watchErr = fmt.Errorf("symbol %q: %w", sub.Name, err)
						}
					}
				}
				if a.json {
					if err := a.record("summary", "", s); err != nil {
						return err
					}
				} else {
					for _, sub := range subs {
						if sub.Lost > 0 {
							a.warn("%s: %d samples lost", output.Safe(sub.Name), sub.Lost)
						}
					}
					_, _ = fmt.Fprintf(a.errOut, "%d samples, %d lost, %d malformed frames, %d accepted with --compat\n", s.Samples, s.Lost, s.Malformed, s.Compatibility)
				}
				if s.Malformed > 0 && len(t.compat) == 0 {
					a.warn("malformed frames were dropped. The .NET server of Beckhoff needs --compat dotnet-notification-length")
				}
				return watchErr
			})
		},
	}
	t.flags(cmd)
	f := cmd.Flags()
	f.DurationVar(&cycle, "cycle", 100*time.Millisecond, "How often the device looks at the value")
	f.DurationVar(&maxDelay, "max-delay", 0, "How long the device may collect samples")
	f.BoolVar(&cyclic, "cyclic", false, "Get a sample every cycle, not only when the value changed")
	f.BoolVar(&failOnOverflow, "fail-on-overflow", false, "End with an error when a sample is lost, instead of dropping the oldest")
	f.Uint64Var(&count, "count", 0, "End after this many samples; 0 means no limit")
	f.DurationVar(&duration, "duration", 0, "End after this time; 0 means no limit")
	return cmd
}

// limited reports whether a limit or a signal ended a watch, and not a failure.
func limited(err error) bool {
	if e, ok := errors.AsType[*errs.Error](err); ok {
		return e.Kind == errs.Timeout // fewer samples than --count within --duration
	}
	return err == nil || errors.Is(err, context.Canceled)
}

// watch prints samples until one of the ends that the flags, a signal or a
// failure give. It returns the subscriptions it had, which have ended.
func (a *app) watch(ctx context.Context, c *client.Client, d *client.Device, names []string, r client.SubscribeRequest, count uint64, duration time.Duration) (subs []subscription, err error) {
	table := &typeTable{a: a, d: d}
	samples, failed, ended := make(chan sampled), make(chan error), make(chan struct{})
	// One time limit for all that has to be released at the device.
	var release context.Context
	cancel := func() {}
	defer func() { cancel() }()
	var handles []*client.Handle
	defer func() {
		close(ended) // first, so that no handler waits
		release, cancel = context.WithTimeout(context.WithoutCancel(ctx), a.timeout)
		for _, s := range subs {
			if err := s.sub.Unsubscribe(release); err != nil {
				a.logger.Info("subscription not removed", "symbol", s.Name, "error", err)
			}
		}
		for _, h := range handles {
			_ = a.release(release, h) // its samples were shown
		}
	}()
	for i, name := range names {
		h, err := table.open(ctx, name, table.loadToShow)
		if err != nil {
			return subs, err
		}
		handles = append(handles, h)
		s := h.Symbol()
		sub, err := h.Subscribe(ctx, r, func(got client.Sample) {
			select {
			case samples <- sampled{i, s, got}:
			case <-ended:
			}
		})
		if err != nil {
			return subs, fmt.Errorf("symbol %q: %w", name, err)
		}
		subs = append(subs, subscription{Name: s.Name, sub: sub})
		go func() {
			<-sub.Done()
			select {
			case failed <- fmt.Errorf("symbol %q: %w", s.Name, sub.Err()):
			case <-ended:
			}
		}()
	}
	var over <-chan time.Time
	if duration > 0 {
		timer := time.NewTimer(duration)
		defer timer.Stop()
		over = timer.C
	}
	for n := uint64(0); count == 0 || n < count; n++ {
		select {
		case got := <-samples:
			if !elementary(got.symbol.Type) {
				if err := table.check(ctx, typesAge); err != nil {
					if ctx.Err() != nil {
						n-- // it was not printed: the end is handled above
						continue
					}
					return subs, err
				}
			}
			rec := sampleRecord{got.Time.Format(time.RFC3339Nano), table.value(got.symbol, got.Data), got.Lost}
			line := rec.Time + " " + rec.line()
			if got.Lost > 0 {
				line += fmt.Sprintf(" [%d lost]", got.Lost)
			}
			if err := a.record("sample", line, rec); err != nil {
				return subs, err
			}
			subs[got.index].Samples++
		case err := <-failed: // an overflow, or the connection
			return subs, err
		case <-c.Disconnected():
			return subs, c.Err()
		case <-over:
			if count > 0 {
				return subs, errs.New(errs.Timeout, "timeout", "%d of %d samples in %v", n, count, duration)
			}
			return subs, nil
		case <-ctx.Done():
			if count > 0 {
				return subs, fmt.Errorf("%d of %d samples: %w", n, count, ctx.Err())
			}
			return subs, nil // the usual end
		}
	}
	return subs, nil
}
