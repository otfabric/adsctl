// SPDX-License-Identifier: MIT

package output

import (
	"bytes"
	"context"
	"errors"
	"io"
	"runtime"
	"strings"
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

// writing counts the goroutines in which a Bounded writes.
func writing() int {
	buf := make([]byte, 1<<20)
	return strings.Count(string(buf[:runtime.Stack(buf, true)]), "output.(*Bounded).Write.func")
}

// held is a writer that takes nothing until it is released.
type held struct{ release chan struct{} }

func (h held) Write(b []byte) (int, error) {
	<-h.release
	return len(b), nil
}

// The goroutine of a write ends with the write. Only one that nobody reads
// stays, until the reader takes it or the process ends.
func TestBoundedGoroutines(t *testing.T) {
	gone := func(what string) {
		t.Helper()
		for begin := time.Now(); writing() != 0; time.Sleep(time.Millisecond) {
			if time.Since(begin) > 10*time.Second {
				t.Fatalf("%s: %d goroutines of Bounded are left", what, writing())
			}
		}
	}
	ctx, cancel := context.WithCancel(t.Context())
	var out bytes.Buffer
	o := NewBounded(ctx, &out, time.Millisecond)
	for range 100 {
		if _, err := o.Write([]byte("x")); err != nil {
			t.Fatal(err)
		}
	}
	gone("writes that were taken")
	if out.Len() != 100 {
		t.Errorf("%d bytes", out.Len())
	}

	h := held{make(chan struct{})}
	o = NewBounded(ctx, h, time.Millisecond)
	cancel()
	if _, err := o.Write([]byte("x")); !errors.Is(err, ErrBlocked) {
		t.Fatal(err)
	}
	if _, err := o.Write([]byte("y")); !errors.Is(err, ErrBlocked) { // and it starts no other
		t.Fatal(err)
	}
	if n := writing(); n != 1 {
		t.Errorf("%d goroutines wait for the reader, want the one of the write that was blocked", n)
	}
	close(h.release)
	gone("a write that the reader took in the end")
}
