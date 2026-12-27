// SPDX-License-Identifier: MIT

package cmd

import (
	"context"
	"errors"
	"fmt"
	"reflect"
	"strings"
	"time"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/ams"
	"github.com/otfabric/go-ads/client"

	"github.com/otfabric/adsctl/internal/errs"
)

// source is where watch gets its samples from.
type source interface {
	// subscribe calls put for each sample, until put returns at once because the
	// watch has ended. index is that of the next symbol, from 0.
	subscribe(ctx context.Context, index int, name string, r client.SubscribeRequest, put func(sampled)) (*subscription, error)
	// show returns the value of a sample. When it cannot be told what the bytes mean,
	// ok is false, and an error ends the watch.
	show(ctx context.Context, got sampled) (v value, ok bool, err error)
	// pending returns a sample that waits to be shown, or nil, and how long until its
	// time is over. Then show gets it again, and shows it or fails.
	pending() (got *sampled, wait time.Duration)
	// lost is closed when nothing will come any more, for the reason that err returns.
	lost() <-chan struct{}
	err() error
	// release gives back what the device still has after the subscriptions.
	release(ctx context.Context)
}

// connection is one connection: the watch ends with it.
type connection struct {
	a       *app
	c       *client.Client
	d       *client.Device
	table   *typeTable
	symbols []adscodec.Symbol
	handles []*client.Handle
}

func (s *connection) subscribe(ctx context.Context, index int, name string, r client.SubscribeRequest, put func(sampled)) (*subscription, error) {
	if isAddress(name) {
		return s.subscribeAddress(ctx, index, name, r, put)
	}
	h, symbol, err := s.table.open(ctx, name)
	if err != nil {
		return nil, err
	}
	s.handles, s.symbols = append(s.handles, h), append(s.symbols, symbol)
	sub, err := h.Subscribe(ctx, r, func(got client.Sample) { put(sampled{index: index, Sample: got}) })
	if err != nil {
		return nil, fmt.Errorf("symbol %q: %w", name, err)
	}
	return &subscription{Name: symbol.Name, sub: sub, losses: sub.Lost}, nil
}

// subscribeAddress is subscribe for a place, which has no handle.
func (s *connection) subscribeAddress(ctx context.Context, index int, text string, r client.SubscribeRequest, put func(sampled)) (*subscription, error) {
	var sub *client.Subscription
	symbol, err := parseAddress(text)
	if err == nil {
		r.Group, r.Offset, r.Length = symbol.Group, symbol.Offset, int(symbol.Size)
		s.handles, s.symbols = append(s.handles, nil), append(s.symbols, symbol)
		sub, err = s.d.Subscribe(ctx, r, func(got client.Sample) { put(sampled{index: index, Sample: got}) })
	}
	if err != nil {
		return nil, fmt.Errorf("address %s: %w", text, err)
	}
	return &subscription{Name: symbol.Name, sub: sub, losses: sub.Lost}, nil
}

func (s *connection) show(ctx context.Context, got sampled) (value, bool, error) {
	symbol := s.symbols[got.index]
	// The type that the device declares, and not the one that the table made of it: for
	// INT16 of TwinCAT 2 that is INT, which holds as long as the table does.
	if h := s.handles[got.index]; h != nil && !elementary(h.Symbol().Type) {
		if err := s.table.check(ctx, typesAge); err != nil {
			return value{}, false, err
		}
	}
	v, err := s.table.value(ctx, symbol, got.Data)
	return v, err == nil, err
}

func (s *connection) pending() (*sampled, time.Duration) { return nil, 0 }

func (s *connection) lost() <-chan struct{} { return s.c.Disconnected() }
func (s *connection) err() error            { return s.c.Err() }

func (s *connection) release(ctx context.Context) {
	for _, h := range s.handles {
		if h != nil {
			_ = s.a.release(ctx, h) // its samples were shown
		}
	}
}

// session is one connection after the other, for --reconnect. go-ads subscribes
// again, and only when the definition of the type is the same.
type session struct {
	a     *app
	s     *client.Session
	addr  ams.Addr
	table *typeTable // the last one that was read
	views []*view
}

// view is what is needed to show the samples of a symbol.
type view struct {
	symbol     adscodec.Symbol
	declared   string     // the type as the device declares it: symbol has what the table made of it
	table      *typeTable // nil after a gap: it is from another connection or program
	failing    time.Time  // since when samples cannot be shown; zero when they can
	last       sampled    // the last one of those
	unverified uint64     // samples that could not be shown
}

// look looks a symbol up on the connection there is now.
func (s *session) look(ctx context.Context, name string) (*view, error) {
	c, err := s.s.Client()
	if err != nil {
		return nil, err
	}
	if s.table == nil || s.table.c != c || s.table.check(ctx, 0) != nil {
		s.table = &typeTable{a: s.a, d: c.Device(s.addr), c: c}
	}
	h, symbol, err := s.table.open(ctx, name)
	if err != nil {
		return nil, err
	}
	if err := s.a.release(ctx, h); err != nil { // the session has its own
		return nil, fmt.Errorf("symbol %q: %w", name, err)
	}
	return &view{symbol: symbol, declared: h.Symbol().Type, table: s.table}, nil
}

func (s *session) subscribe(ctx context.Context, index int, name string, r client.SubscribeRequest, put func(sampled)) (*subscription, error) {
	v, err := s.look(ctx, name)
	if err != nil {
		return nil, err
	}
	sub, err := s.s.Subscribe(ctx, s.addr, name, r, func(u client.Update) {
		put(sampled{index: index, Sample: u.Sample, gap: u.Gap})
	})
	if err != nil {
		return nil, fmt.Errorf("symbol %q: %w", name, err)
	}
	s.views = append(s.views, v)
	result := &subscription{Name: v.symbol.Name, sub: sub, losses: func() uint64 { return sub.Stats().Lost }, view: v}
	// The table was read before the session looked at the type. When the program is
	// still the same, both have the same definition.
	return result, v.table.check(ctx, 0)
}

func (s *session) show(ctx context.Context, got sampled) (value, bool, error) {
	v := s.views[got.index]
	if got.gap != nil {
		v.table, v.failing = nil, time.Time{}
		return value{}, false, nil
	}
	// The session has compared the type. For another one, the table is needed, also when
	// it said that the type is INT, and for a text what is around it can say how it is
	// encoded.
	if elementary(v.declared) && !strings.Contains(strings.ToUpper(v.symbol.Type), "STRING") {
		return (&typeTable{a: s.a}).shown(nil, v.symbol, got.Data), true, nil
	}
	var shown value
	err := s.verify(ctx, v)
	if err == nil {
		shown, err = v.table.value(ctx, v.symbol, got.Data)
	}
	if err != nil {
		if ctx.Err() != nil { // the end, and no sample that is missing
			return value{}, false, err
		}
		// After the end of the connection or a change of the program, a gap is on its
		// way. Until then nobody knows what the bytes mean.
		if !got.again {
			v.unverified++
		}
		v.last, v.last.again = got, true
		if v.failing.IsZero() {
			v.failing = time.Now()
		}
		if _, final := errors.AsType[*errs.Error](err); final || time.Since(v.failing) > s.a.timeout {
			return value{}, false, err
		}
		return value{}, false, nil
	}
	if got.again {
		v.unverified--
	}
	v.failing = time.Time{}
	return shown, true, nil
}

// verify makes sure that the table is that of the program there is now.
func (s *session) verify(ctx context.Context, v *view) error {
	if v.table != nil {
		return v.table.check(ctx, typesAge)
	}
	now, err := s.look(ctx, v.symbol.Name)
	if err != nil {
		return err
	}
	if was := v.symbol; was.Type != now.symbol.Type || was.Size != now.symbol.Size || !reflect.DeepEqual(was.Attributes, now.symbol.Attributes) {
		return errs.New(errs.Protocol, "stale_types", "symbol %q: %w: its declaration changed", was.Name, client.ErrStaleTypes)
	}
	v.table, v.declared = now.table, now.declared
	return nil
}

func (s *session) pending() (*sampled, time.Duration) {
	var first *view // that could not be shown for the longest time
	for _, v := range s.views {
		if !v.failing.IsZero() && (first == nil || v.failing.Before(first.failing)) {
			first = v
		}
	}
	if first == nil {
		return nil, 0
	}
	return &first.last, s.a.timeout - time.Since(first.failing) + time.Millisecond // after it, not at it
}

func (s *session) lost() <-chan struct{}   { return nil }
func (s *session) err() error              { return nil }
func (s *session) release(context.Context) {}
