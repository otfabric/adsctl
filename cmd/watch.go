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
)

// sampled is a sample with the symbol it belongs to.
type sampled struct {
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
}

func newWatchCmd(a *app) *cobra.Command {
	var t target
	var cycle, maxDelay, duration time.Duration
	var cyclic bool
	var count uint64
	cmd := &cobra.Command{
		Use:   "watch name...",
		Short: "Print the values of symbols as they change",
		Long: `Subscribe to symbols and print a line for each sample, until a signal ends it.
A device usually sends the current value first.

The time is that of the device. When adsctl cannot keep up, the oldest samples of
a symbol are dropped, and the next line says how many. A summary at the end counts
the samples printed, those lost, and the malformed frames.`,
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
			a.stream = true
			return a.connect(cmd.Context(), &t, func(ctx context.Context, c *client.Client, d *client.Device) error {
				n, err := a.watch(ctx, c, d, args, r, count, duration)
				if e, ok := errors.AsType[*errs.Error](err); ok && e.Code == "output" {
					return err
				}
				stats := c.Stats()
				s := summary{n, stats.SamplesLost, stats.Malformed, stats.Compatibility}
				if a.json {
					if err := a.record("summary", "", s); err != nil {
						return err
					}
				} else {
					_, _ = fmt.Fprintf(a.errOut, "%d samples, %d lost, %d malformed frames, %d accepted with --compat\n", s.Samples, s.Lost, s.Malformed, s.Compatibility)
				}
				if s.Malformed > 0 && len(t.compat) == 0 {
					a.warn("malformed frames were dropped. The .NET server of Beckhoff needs --compat dotnet-notification-length")
				}
				return err
			})
		},
	}
	t.flags(cmd)
	f := cmd.Flags()
	f.DurationVar(&cycle, "cycle", 100*time.Millisecond, "How often the device looks at the value")
	f.DurationVar(&maxDelay, "max-delay", 0, "How long the device may collect samples")
	f.BoolVar(&cyclic, "cyclic", false, "Get a sample every cycle, not only when the value changed")
	f.Uint64Var(&count, "count", 0, "End after this many samples; 0 means no limit")
	f.DurationVar(&duration, "duration", 0, "End after this time; 0 means no limit")
	return cmd
}

func (a *app) watch(ctx context.Context, c *client.Client, d *client.Device, names []string, r client.SubscribeRequest, count uint64, duration time.Duration) (n uint64, err error) {
	samples, ended := make(chan sampled), make(chan struct{})
	defer close(ended) // before the client closes, so that no handler waits
	for _, name := range names {
		h, err := d.Open(ctx, name)
		if err != nil {
			return 0, err
		}
		defer a.release(ctx, h)
		s := h.Symbol()
		sub, err := h.Subscribe(ctx, r, func(got client.Sample) {
			select {
			case samples <- sampled{s, got}:
			case <-ended:
			}
		})
		if err != nil {
			return 0, fmt.Errorf("symbol %q: %w", name, err)
		}
		defer func() {
			if err := sub.Unsubscribe(context.WithoutCancel(ctx)); err != nil {
				a.logger.Info("subscription not removed", "symbol", s.Name, "error", err)
			}
		}()
	}
	var over <-chan time.Time
	if duration > 0 {
		timer := time.NewTimer(duration)
		defer timer.Stop()
		over = timer.C
	}
	for ; count == 0 || n < count; n++ {
		select {
		case got := <-samples:
			rec := sampleRecord{got.Time.Format(time.RFC3339Nano), newValue(got.symbol, got.Data), got.Lost}
			line := rec.Time + " " + rec.line()
			if got.Lost > 0 {
				line += fmt.Sprintf(" [%d lost]", got.Lost)
			}
			if err := a.record("sample", line, rec); err != nil {
				return n, err
			}
		case <-c.Disconnected():
			return n, c.Err()
		case <-over:
			if count > 0 {
				return n, errs.New(errs.Timeout, "timeout", "%d of %d samples in %v", n, count, duration)
			}
			return n, nil
		case <-ctx.Done():
			if count > 0 {
				return n, fmt.Errorf("%d of %d samples: %w", n, count, ctx.Err())
			}
			return n, nil // the usual end
		}
	}
	return n, nil
}
