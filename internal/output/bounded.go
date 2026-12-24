// SPDX-License-Identifier: MIT

package output

import (
	"bytes"
	"context"
	"errors"
	"io"
	"sync"
	"time"
)

// ErrBlocked reports that nobody read the output when the process had to end.
var ErrBlocked = errors.New("the reader of the output does not read")

// Bounded is a writer that cannot keep the process alive: once ctx has ended, a
// write that takes longer than the grace period fails, and so do all after it.
// It is safe for concurrent use.
type Bounded struct {
	ctx   context.Context
	w     io.Writer
	grace time.Duration
	mu    sync.Mutex
	err   error
}

// NewBounded returns a Bounded for w.
func NewBounded(ctx context.Context, w io.Writer, grace time.Duration) *Bounded {
	return &Bounded{ctx: ctx, w: w, grace: grace}
}

// Write writes b. After [ErrBlocked], the write that was blocked may still
// complete.
func (o *Bounded) Write(b []byte) (int, error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.err != nil {
		return 0, o.err
	}
	type result struct {
		n   int
		err error
	}
	done := make(chan result, 1)
	b = bytes.Clone(b) // the caller may use it again after ErrBlocked
	go func() {
		n, err := o.w.Write(b)
		done <- result{n, err}
	}()
	select {
	case r := <-done:
		return r.n, r.err
	case <-o.ctx.Done():
	}
	timer := time.NewTimer(o.grace)
	defer timer.Stop()
	select {
	case r := <-done:
		return r.n, r.err
	case <-timer.C:
		o.err = ErrBlocked
		return 0, o.err
	}
}
