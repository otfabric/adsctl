// SPDX-License-Identifier: MIT

package cmd

import (
	"context"
	"fmt"
	"time"

	"github.com/otfabric/go-ads/client"

	"github.com/otfabric/adsctl/internal/errs"
)

type stateRecord struct {
	Time string `json:"time"`
	state
	Lost uint64 `json:"lost,omitempty"`
}

func newStateRecord(s client.StateSample) (stateRecord, error) {
	if s.Unknown {
		return stateRecord{}, errs.New(errs.Protocol, "no_state", "the device ended the subscription: its state is not known")
	}
	return stateRecord{s.Time.Format(time.RFC3339Nano), newState(s.State), s.Lost}, nil
}

func (r stateRecord) line() string {
	line := fmt.Sprintf("%s %s (device state %d)", r.Time, r.ADSStateName, r.DeviceState)
	if r.Lost > 0 {
		line += fmt.Sprintf(" [%d lost]", r.Lost)
	}
	return line
}

// watchState prints the state of the device, and each other one.
func (a *app) watchState(ctx context.Context, d *client.Device, count uint64, duration time.Duration) error {
	samples, ended := make(chan client.StateSample), make(chan struct{})
	sub, err := d.SubscribeState(ctx, func(s client.StateSample) {
		select {
		case samples <- s:
		case <-ended:
		}
	})
	if err != nil {
		return err
	}
	defer func() {
		close(ended)
		release, cancel := context.WithTimeout(context.WithoutCancel(ctx), a.timeout)
		defer cancel()
		if err := sub.Unsubscribe(release); err != nil {
			a.logger.Info("subscription not removed", "error", err)
		}
	}()
	var over <-chan time.Time
	if duration > 0 {
		timer := time.NewTimer(duration)
		defer timer.Stop()
		over = timer.C
	}
	for n := uint64(0); count == 0 || n < count; n++ {
		select {
		case s := <-samples:
			r, err := newStateRecord(s)
			if err != nil {
				return err
			}
			if err := a.record("state", r.line(), r); err != nil {
				return err
			}
		case <-sub.Done(): // the connection was lost
			return sub.Err()
		case <-over:
			if count > 0 {
				return errs.New(errs.Timeout, "timeout", "%d of %d states in %s", n, count, duration)
			}
			return nil
		case <-ctx.Done():
			if count > 0 {
				return fmt.Errorf("%d of %d states: %w", n, count, ctx.Err())
			}
			return nil // the usual end
		}
	}
	return nil
}
