// SPDX-License-Identifier: MIT

package cmd

import (
	"context"
	"errors"
	"fmt"
	"slices"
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

// sampled is a sample of one of the symbols, or a gap in its samples.
type sampled struct {
	index int // of the name on the command line
	client.Sample
	gap   *client.Gap
	again bool // it could not be shown before
}

type sampleRecord struct {
	Time string `json:"time"`
	value
	Lost uint64 `json:"lost,omitempty"`
}

// gapRecord says that samples of a symbol may be missing.
type gapRecord struct {
	Time   string      `json:"time"` // when adsctl noticed, by the clock of this machine
	Name   string      `json:"name"`
	Since  string      `json:"since,omitempty"` // the time of the last sample, by the device
	Reason *errs.Error `json:"reason"`
}

// summary ends the output of watch: whether the samples are complete. It has the
// sum over all connections.
type summary struct {
	Samples       uint64 `json:"samples"`
	Lost          uint64 `json:"lost"`
	Malformed     uint64 `json:"malformed"`
	Compatibility uint64 `json:"compatibility"`

	// Only when it can connect again.
	Connections  uint64 `json:"connections,omitempty"`
	Gaps         uint64 `json:"gaps,omitempty"`
	Unverified   uint64 `json:"unverified,omitempty"`
	Unattributed uint64 `json:"unattributed,omitempty"` // of Lost: nothing says of which symbol

	Subscriptions []*subscription `json:"subscriptions"`
}

// subscription is what became of one of the symbols.
type subscription struct {
	Name        string      `json:"name"`
	Samples     uint64      `json:"samples"`
	Lost        uint64      `json:"lost"`
	Gaps        uint64      `json:"gaps,omitempty"`
	Unverified  uint64      `json:"unverified,omitempty"`
	Interrupted bool        `json:"interrupted,omitempty"` // no sample came after the last gap
	Error       *errs.Error `json:"error,omitempty"`

	sub interface {
		Unsubscribe(context.Context) error
		Done() <-chan struct{}
		Err() error
	}
	losses func() uint64
	view   *view // of a session
}

// reconnecting are the flags of watch about the end of a connection.
type reconnecting struct {
	on, failOnGap bool
	wait          client.Reconnect
}

func (r *reconnecting) check(cmd *cobra.Command) error {
	switch waits := cmd.Flags().Changed("reconnect-min-wait") || cmd.Flags().Changed("reconnect-max-wait"); {
	case waits && !r.on:
		return errs.New(errs.Usage, "usage", "--reconnect-min-wait and --reconnect-max-wait need --reconnect")
	case r.wait.MinWait <= 0 || r.wait.MaxWait < r.wait.MinWait:
		return errs.New(errs.Usage, "usage", "--reconnect-min-wait must be positive, and --reconnect-max-wait not less")
	}
	return nil
}

func newWatchCmd(a *app) *cobra.Command {
	var t target
	var cycle, maxDelay, duration time.Duration
	var cyclic, failOnOverflow bool
	var count uint64
	var again reconnecting
	cmd := &cobra.Command{
		Use:   "watch name...",
		Short: "Print the values of symbols as they change",
		Long: `Subscribe to symbols and print a line for each sample, until a signal ends it.
A device usually sends the current value first.

A name can be an address of the PLC, as for adsctl read: %MW10 or %MD4:REAL.

The time is that of the device. When adsctl cannot keep up, the oldest samples of
a symbol are dropped, and the next line says how many. A summary at the end counts
the samples of every symbol, printed and lost, and the malformed frames. When every
sample matters, --fail-on-overflow ends the command at the first loss.

Structures and arrays are printed as adsctl read does. When the symbol version of
the device changes, the command ends with an error, at the first sample of a
structure, an array or an enumeration that comes a second or more after the last
check. An online change of the PLC program does not change that version: start the
command again after one.

A lost connection ends the command. With --reconnect it connects again, and prints
a gap for each symbol before its next sample: samples may be missing there. A
structure, an array or an enumeration comes back only when the device describes it
as before. The first connection has to work. With --fail-on-gap the command ends at
the first gap instead.`,
		Example: "  adsctl watch Main.counter --cycle 50ms -H 192.0.2.10 -t 192.0.2.10.1.1\n  adsctl watch Main.speed --count 10 --duration 1m --format json -H 192.0.2.10 -t 192.0.2.10.1.1\n  adsctl watch Main.speed --reconnect --format json -H 192.0.2.10 -t 192.0.2.10.1.1",
		Args:    cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if cycle <= 0 || maxDelay < 0 || duration < 0 {
				return errs.New(errs.Usage, "usage", "--cycle must be positive, --max-delay and --duration must not be negative")
			}
			if err := again.check(cmd); err != nil {
				return err
			}
			r := client.SubscribeRequest{Cycle: cycle, MaxDelay: maxDelay, Mode: adscodec.TransOnChange}
			if cyclic {
				r.Mode = adscodec.TransCyclic
			}
			if failOnOverflow {
				r.Overflow = client.FailOnOverflow
			}
			args, err := expand(args)
			if err != nil {
				return err
			}
			if err := checkAddresses(args); err != nil {
				return err
			}
			if (again.on || again.failOnGap) && slices.ContainsFunc(args, isAddress) {
				return errs.New(errs.Usage, "usage", "--reconnect and --fail-on-gap need names: after a new connection, nothing tells whether an address still belongs to the same variable")
			}
			a.stream = true
			if again.on || again.failOnGap {
				return a.connectAgain(cmd.Context(), &t, again.wait, func(ctx context.Context, s *session) error {
					subs, watchErr := a.watch(ctx, s, args, r, again.failOnGap, count, duration)
					_ = s.s.Close()
					<-s.s.Done() // the output has taken the last sample, and nothing is counted any more
					stats := s.s.Stats()
					return a.finish(&t, summary{Connections: stats.Connections}, stats.Total, subs, failOnOverflow, watchErr)
				})
			}
			return a.connect(cmd.Context(), &t, func(ctx context.Context, c *client.Client, d *client.Device) error {
				subs, watchErr := a.watch(ctx, &connection{a: a, c: c, d: d, table: &typeTable{a: a, d: d}}, args, r, false, count, duration)
				return a.finish(&t, summary{}, c.Stats(), subs, failOnOverflow, watchErr)
			})
		},
	}
	t.flags(cmd)
	f := cmd.Flags()
	f.DurationVar(&cycle, "cycle", 100*time.Millisecond, "How often the device looks at the value")
	f.DurationVar(&maxDelay, "max-delay", 0, "How long the device may collect samples")
	f.BoolVar(&cyclic, "cyclic", false, "Get a sample every cycle, not only when the value changed")
	f.BoolVar(&failOnOverflow, "fail-on-overflow", false, "End with an error when a sample is lost, instead of dropping the oldest")
	f.BoolVar(&again.on, "reconnect", false, "Connect again when the connection is lost, and print a gap for each symbol")
	f.DurationVar(&again.wait.MinWait, "reconnect-min-wait", time.Second, "Wait before the first attempt to connect again; it doubles after each that fails")
	f.DurationVar(&again.wait.MaxWait, "reconnect-max-wait", 30*time.Second, "Longest wait between two attempts")
	f.BoolVar(&again.failOnGap, "fail-on-gap", false, "End with an error at the first gap, when samples may be missing")
	f.Uint64Var(&count, "count", 0, "End after this many samples; 0 means no limit")
	f.DurationVar(&duration, "duration", 0, "End after this time; 0 means no limit")
	return cmd
}

// limited reports whether a limit or a signal ended a watch, and not a failure.
func limited(err error) bool {
	if e, ok := errors.AsType[*errs.Error](err); ok {
		// Fewer samples than --count within --duration. An ADS error of a device
		// that says that it had a timeout is a failure.
		return e.Kind == errs.Timeout && !e.Answered()
	}
	return err == nil || errors.Is(err, context.Canceled)
}

// finish prints the summary, and returns the error of the command.
func (a *app) finish(t *target, s summary, stats client.Stats, subs []*subscription, failOnOverflow bool, watchErr error) error {
	if e, ok := errors.AsType[*errs.Error](watchErr); ok && e.Code == "output" {
		return watchErr
	}
	s.Lost, s.Malformed, s.Compatibility, s.Subscriptions = stats.SamplesLost, stats.Malformed, stats.Compatibility, subs
	var known uint64
	for _, sub := range subs {
		if sub.Lost = sub.losses(); sub.view != nil {
			sub.Unverified = sub.view.unverified
		}
		s.Samples, s.Gaps, s.Unverified, known = s.Samples+sub.Samples, s.Gaps+sub.Gaps, s.Unverified+sub.Unverified, known+sub.Lost
		err := sub.sub.Err()
		if err == nil && failOnOverflow && sub.Lost > 0 {
			// A subscription that is removed right after a loss does not say so.
			err = client.ErrOverflow
		}
		if err != nil {
			sub.Error = errs.Classify(err)
			// A loss counts too when a limit or a signal ended the watch before the
			// loss was seen.
			if errors.Is(err, client.ErrOverflow) && limited(watchErr) {
				watchErr = fmt.Errorf("symbol %q: %w", sub.Name, err)
			}
		}
	}
	if s.Connections > 0 && s.Lost > known {
		s.Unattributed = s.Lost - known
	}
	if failOnOverflow && s.Lost > 0 && limited(watchErr) {
		watchErr = fmt.Errorf("%d samples lost: %w", s.Lost, client.ErrOverflow)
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
			if sub.Unverified > 0 {
				a.warn("%s: %d samples not shown, because the connection or the program they came from had ended", output.Safe(sub.Name), sub.Unverified)
			}
			if sub.Interrupted {
				a.warn("%s: no sample came after the last gap", output.Safe(sub.Name))
			}
		}
		if s.Unattributed > 0 {
			a.warn("%d samples lost: of which symbol is not known", s.Unattributed)
		}
		line := fmt.Sprintf("%d samples, %d lost, %d malformed frames, %d accepted with --compat", s.Samples, s.Lost, s.Malformed, s.Compatibility)
		if s.Connections > 0 {
			line += fmt.Sprintf(", %d connections, %d gaps", s.Connections, s.Gaps)
		}
		_, _ = fmt.Fprintln(a.errOut, line)
	}
	if s.Malformed > 0 && len(t.compat) == 0 {
		a.warn("malformed frames were dropped. The .NET server of Beckhoff needs --compat dotnet-notification-length")
	}
	return watchErr
}

// watch prints samples until one of the ends that the flags, a signal or a
// failure give. It returns the subscriptions it had, which have ended.
func (a *app) watch(ctx context.Context, src source, names []string, r client.SubscribeRequest, failOnGap bool, count uint64, duration time.Duration) (subs []*subscription, err error) {
	samples, failed, ended := make(chan sampled), make(chan error), make(chan struct{})
	defer func() {
		close(ended) // first, so that no handler waits
		// One time limit for all that has to be released at the device.
		release, cancel := context.WithTimeout(context.WithoutCancel(ctx), a.timeout)
		defer cancel()
		for _, s := range subs {
			if err := s.sub.Unsubscribe(release); err != nil {
				a.logger.Info("subscription not removed", "symbol", s.Name, "error", err)
			}
		}
		src.release(release)
	}()
	put := func(got sampled) {
		select {
		case samples <- got:
		case <-ended:
		}
	}
	for i, name := range names {
		s, err := src.subscribe(ctx, i, name, r, put)
		if s != nil {
			subs = append(subs, s)
		}
		if err != nil {
			return subs, err
		}
		go func() {
			<-s.sub.Done()
			select {
			case failed <- fmt.Errorf("symbol %q: %w", s.Name, s.sub.Err()):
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
	n := uint64(0)
	show := func(got sampled) error {
		v, ok, err := src.show(ctx, got)
		if err != nil && ctx.Err() == nil {
			return err
		}
		s := subs[got.index]
		if got.gap != nil {
			s.Gaps, s.Interrupted = s.Gaps+1, true
			if err := a.gap(s.Name, got.gap); err != nil {
				return err
			}
			if failOnGap {
				return errs.New(errs.Partial, "gap", "symbol %q: samples may be missing: %w", s.Name, got.gap.Reason)
			}
		}
		if !ok {
			return nil // not printed. When ctx has ended, that is handled below
		}
		rec := sampleRecord{got.Time.Format(time.RFC3339Nano), v, got.Lost}
		line := rec.Time + " " + rec.line()
		if got.Lost > 0 {
			line += fmt.Sprintf(" [%d lost]", got.Lost)
		}
		if err := a.record("sample", line, rec); err != nil {
			return err
		}
		s.Samples, s.Interrupted = s.Samples+1, false
		n++
		return nil
	}
	for count == 0 || n < count {
		var again <-chan time.Time // no other sample may ever come
		waiting, wait := src.pending()
		if waiting != nil {
			again = time.After(wait)
		}
		select {
		case got := <-samples:
			if err := show(got); err != nil {
				return subs, err
			}
		case <-again:
			if err := show(*waiting); err != nil {
				return subs, err
			}
		case err := <-failed: // an overflow, or the connection
			return subs, err
		case <-src.lost():
			return subs, src.err()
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

func (a *app) gap(name string, g *client.Gap) error {
	rec := gapRecord{Time: time.Now().UTC().Format(time.RFC3339Nano), Name: name, Reason: errs.Classify(g.Reason)}
	line := fmt.Sprintf("%s %s: gap, samples may be missing", rec.Time, output.Safe(name))
	if !g.Since.IsZero() {
		rec.Since = g.Since.Format(time.RFC3339Nano)
		line += " since " + rec.Since
	}
	return a.record("gap", line+": "+output.Safe(rec.Reason.Message), rec)
}
