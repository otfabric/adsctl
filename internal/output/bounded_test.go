// SPDX-License-Identifier: MIT

package output

import (
	"bytes"
	"context"
	"errors"
	"io"
	"testing"
	"testing/synctest"
	"time"
)

func TestBounded(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		var b bytes.Buffer
		if n, err := NewBounded(ctx, &b, time.Second).Write([]byte("abc")); n != 3 || err != nil || b.String() != "abc" {
			t.Errorf("%d, %v, %q", n, err, &b)
		}
		r, w := io.Pipe()
		o := NewBounded(ctx, w, time.Second)
		// While the process runs, a slow reader is waited for.
		go func() { time.Sleep(time.Hour); _, _ = r.Read(make([]byte, 8)) }()
		if _, err := o.Write([]byte("slow")); err != nil {
			t.Error(err)
		}
		time.AfterFunc(time.Minute, cancel)
		start := time.Now()
		for range 2 { // the second fails at once
			if _, err := o.Write([]byte("blocked")); !errors.Is(err, ErrBlocked) {
				t.Error(err)
			}
		}
		if d := time.Since(start); d != time.Minute+time.Second {
			t.Errorf("ended after %v", d)
		}
		// Within the grace period, output is still written.
		if _, err := NewBounded(ctx, &b, time.Second).Write([]byte("d")); err != nil || b.String() != "abcd" {
			t.Errorf("%v, %q", err, &b)
		}
		_ = r.Close()
	})
}
