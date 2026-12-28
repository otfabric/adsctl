// SPDX-License-Identifier: MIT

package cmd

import (
	"context"
	"fmt"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/ams"
	"github.com/otfabric/go-ads/client"

	"github.com/otfabric/adsctl/internal/errs"
	"github.com/otfabric/adsctl/internal/output"
)

const atLog = "a logger at AMS port 100"

func newLogCmd(a *app) *cobra.Command {
	cmd := group("log", "Follow the messages of the TwinCAT logger, or write one (experimental)", `The logger of a TwinCAT device, at AMS port 100. No device was tested.`, "  adsctl log watch -H 192.0.2.10 -t 192.0.2.10.1.1")
	cmd.AddCommand(newLogWatchCmd(a), newLogWriteCmd(a))
	return cmd
}

var logKinds = []struct {
	bit  adscodec.LogKind
	name string
}{{adscodec.LogHint, "hint"}, {adscodec.LogWarning, "warning"}, {adscodec.LogError, "error"}}

type logRecord struct {
	Time      string   `json:"time"`
	Kind      uint32   `json:"kind"`
	Levels    []string `json:"levels"`
	Port      uint16   `json:"port"`
	Sender    string   `json:"sender"`
	Text      string   `json:"text"`
	SenderHex string   `json:"senderHex,omitempty"`
	TextHex   string   `json:"textHex,omitempty"`
	Lost      uint64   `json:"lost"`
}

func newLogRecord(m client.LogMessage) (logRecord, string) {
	r := logRecord{Time: timeOf(m.Time), Kind: uint32(m.Kind), Levels: []string{}, Port: m.Port, Lost: m.Lost}
	for _, k := range logKinds {
		if m.Kind&k.bit != 0 {
			r.Levels = append(r.Levels, k.name)
		}
	}
	r.Sender, r.SenderHex = deviceText(m.Sender)
	if r.Text = string(m.Text); m.Kind&adscodec.LogUTF8 == 0 {
		r.Text, r.TextHex = deviceText(m.Text)
	}
	line := fmt.Sprintf("%s %s %s (%d): %s", r.Time, strings.Join(r.Levels, ","), output.Safe(r.Sender), r.Port, output.Safe(r.Text))
	if r.Lost > 0 {
		line += fmt.Sprintf(" [%d lost]", r.Lost)
	}
	return r, line
}

func (a *app) logMessage(m client.LogMessage) error {
	r, line := newLogRecord(m)
	return a.record("message", line, r)
}

func notRead(m client.LogMessage) error { return m.Err }

// limits say when a stream ends that no signal has ended.
type limits struct {
	count    uint64
	duration time.Duration
	what     string // that is counted
}

// stream subscribes, and follows what comes. What failed is a warning, and does not count.
func stream[T any](ctx context.Context, a *app, where string, l limits, subscribe func(ctx context.Context, give func(T)) (*client.Subscription, error), show func(T) error, failed func(T) error) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	all := make(chan T)
	sub, err := subscribe(ctx, func(v T) {
		select {
		case all <- v:
		case <-ctx.Done():
		}
	})
	if err != nil {
		return serviceError(err, where)
	}
	defer func() {
		cancel() // first, so that no handler waits
		release, end := context.WithTimeout(context.WithoutCancel(ctx), a.timeout)
		defer end()
		if err := sub.Unsubscribe(release); err != nil {
			a.logger.Info("subscription not removed", "error", err)
		}
	}()
	return follow(ctx, a, all, sub, l, show, failed)
}

// follow prints what comes until a limit, a signal, or the end of the subscription.
func follow[T any](ctx context.Context, a *app, all <-chan T, sub interface {
	Done() <-chan struct{}
	Err() error
}, l limits, show func(T) error, failed func(T) error) error {
	var over <-chan time.Time
	if l.duration > 0 {
		over = time.After(l.duration)
	}
	for n := uint64(0); l.count == 0 || n < l.count; {
		select {
		case v := <-all:
			if err := failed(v); err != nil {
				a.warn("%s", output.Safe(err.Error()))
				continue
			}
			if err := show(v); err != nil {
				return err
			}
			n++
		case <-sub.Done():
			return sub.Err()
		case <-over:
			if l.count > 0 {
				return errs.New(errs.Timeout, "timeout", "%d of %d %s in %v", n, l.count, l.what, l.duration)
			}
			return nil
		case <-ctx.Done():
			if l.count > 0 {
				return fmt.Errorf("%d of %d %s: %w", n, l.count, l.what, ctx.Err())
			}
			return nil // the usual end
		}
	}
	return nil
}

func newLogWatchCmd(a *app) *cobra.Command {
	t := target{system: true}
	var count uint64
	var duration time.Duration
	cmd := &cobra.Command{
		Use:   "watch",
		Short: "Print the messages of the logger as they come (experimental)",
		Long: `Print a line for each message that the logger gets, until a signal ends it. Messages from
before are not there. They can have names and values of the application.

With --count, the exit code is 5 when --duration ends before.`,
		Example: "  adsctl log watch -H 192.0.2.10 -t 192.0.2.10.1.1",
		Args:    cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			if duration < 0 {
				return errs.New(errs.Usage, "usage", "--duration must not be negative")
			}
			return a.connect(cmd.Context(), &t, func(ctx context.Context, c *client.Client, d *client.Device) error {
				return stream(ctx, a, atLog, limits{count, duration, "messages"}, func(ctx context.Context, give func(client.LogMessage)) (*client.Subscription, error) {
					return c.Log(d.Addr().NetID).Subscribe(ctx, give)
				}, a.logMessage, notRead)
			})
		},
	}
	t.flags(cmd)
	cmd.Flags().Uint64VarP(&count, "count", "n", 0, "End after this many messages")
	cmd.Flags().DurationVar(&duration, "duration", 0, "End after this time")
	return cmd
}

func newLogWriteCmd(a *app) *cobra.Command {
	var kind, sender string
	var box bool
	cmd := a.changes(&cobra.Command{
		Use:   "write <text>",
		Short: "Write a message to the logger (experimental)",
		Long: `Write a message to the logger. The logger does not answer: the outcome is unknown, also
when nothing went wrong, and nobody knows whether the logger took it. With --message-box a
window opens on the device.`,
		Example: "  adsctl log write 'Recipe 4 loaded' --kind hint --yes -H 192.0.2.10 -t 192.0.2.10.1.1",
		Args:    cobra.ExactArgs(1),
	}, atLog, func(args []string) (asked, error) {
		line := adscodec.LogLine{Kind: adscodec.LogString | adscodec.LogFile, Sender: sender, Text: args[0]}
		known := false
		for _, k := range logKinds {
			if k.name == kind {
				line.Kind, known = line.Kind|k.bit, true
			}
		}
		if !known {
			return nil, errs.New(errs.Usage, "usage", "--kind %q: want hint, warning or error", kind)
		}
		if box {
			line.Kind |= adscodec.LogMessageBox
		}
		if _, err := line.Append(nil); err != nil {
			return nil, errs.Invalid("message: %w", err)
		}
		return func(ctx context.Context, c *client.Client, id ams.NetID) (string, any, error) {
			return "sent to the logger of " + id.String() + ", which does not answer", outcome{errs.Unknown}, c.Log(id).Write(ctx, line)
		}, nil
	})
	cmd.Flags().StringVar(&kind, "kind", "hint", "Level of the message: hint, warning or error")
	cmd.Flags().StringVar(&sender, "sender", "adsctl", "Name of the sender, at most 19 bytes")
	cmd.Flags().BoolVar(&box, "message-box", false, "Open a window with the message on the device")
	_ = cmd.RegisterFlagCompletionFunc("kind", cobra.FixedCompletions([]string{"hint", "warning", "error"}, cobra.ShellCompDirectiveNoFileComp))
	return cmd
}
