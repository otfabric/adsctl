// SPDX-License-Identifier: MIT

package cmd

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/client"

	"github.com/otfabric/adsctl/internal/errs"
)

// stateInterval is the time between two questions for a state that is waited for.
const stateInterval = 500 * time.Millisecond

// parseState takes the name of an ADS state or its number, which can be one without a name.
func parseState(s string) (adscodec.State, error) {
	for n := adscodec.StateInvalid; n <= adscodec.StateException; n++ {
		if strings.EqualFold(n.String(), s) {
			return n, nil
		}
	}
	n, err := parseUint("state", s, 16)
	if err != nil {
		return 0, errs.Invalid("state %q: want a name such as run or config, or a number of at most 16 bits", s)
	}
	return adscodec.State(n), nil
}

func parseStates(list []string) ([]adscodec.State, error) {
	var states []adscodec.State
	for _, s := range list {
		n, err := parseState(s)
		if err != nil {
			return nil, err
		}
		states = append(states, n)
	}
	return states, nil
}

// reached returns the state when it is one of want. With wait it asks again until then,
// also over a new connection: a device that restarts ends the first one.
func (a *app) reached(ctx context.Context, t *target, want []adscodec.State, wait time.Duration) (s adscodec.DeviceState, ok bool, err error) {
	ask := func(ctx context.Context, _ *client.Client, d *client.Device) error {
		s, err = d.State(ctx)
		ok = err == nil && slices.Contains(want, s.ADS)
		return err
	}
	if wait == 0 {
		err = a.connect(ctx, t, ask)
		return s, ok, err
	}
	waiting, cancel := context.WithTimeout(ctx, wait)
	defer cancel()
	last := errors.New("no answer")
	for {
		err := a.connect(waiting, t, func(ctx context.Context, c *client.Client, d *client.Device) error {
			for {
				if err := ask(ctx, c, d); err != nil || ok {
					return err
				}
				last = fmt.Errorf("the last state was %s", s.ADS)
				if err := pause(ctx); err != nil {
					return err
				}
			}
		})
		switch {
		case ok, ctx.Err() != nil:
			return s, ok, err
		case waiting.Err() != nil:
			return s, false, errs.New(errs.Timeout, "timeout", "not %s within %s: %w", stateList(want), wait, last)
		case !comesBack(err):
			return s, false, err
		}
		last = err
		_ = pause(waiting) // the next connection finds out
	}
}

func pause(ctx context.Context) error {
	timer := time.NewTimer(stateInterval)
	defer timer.Stop()
	select {
	case <-timer.C:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// comesBack reports whether an error is one that a device gives while it starts.
func comesBack(err error) bool {
	e := errs.Classify(err)
	return e.Kind == errs.Timeout || e.Kind == errs.Transport && !strings.HasPrefix(e.Code, "tls_") ||
		errors.Is(err, adscodec.CodeTargetPortNotFound) || errors.Is(err, adscodec.CodeTargetMachineNotFound) || errors.Is(err, adscodec.CodeNotReady)
}

func stateList(states []adscodec.State) string {
	names := make([]string, len(states))
	for i, s := range states {
		names[i] = s.String()
	}
	return strings.Join(names, " or ")
}
