// SPDX-License-Identifier: MIT

package cmd

import (
	"context"
	"errors"
	"math"
	"net"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/ams"
	"github.com/otfabric/go-ads/client"
	"github.com/otfabric/go-ads/server"
)

// newNC serves an NC with these axes, and returns how to reach it.
func newNC(t *testing.T, axes ...server.NCAxis) []string {
	t.Helper()
	r, err := server.NewRouter(server.InsecureAllowAnyClient())
	if err != nil {
		t.Fatal(err)
	}
	s, err := server.New(ams.Addr{NetID: ams.NetID{127, 0, 0, 1, 1, 1}, Port: adscodec.PortNC})
	if err := errors.Join(err, r.Add(s), s.ServeNC(server.NCService{SAF: 2 * time.Millisecond, SVB: 10 * time.Millisecond, Axes: axes})); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = r.Serve(ln) }()
	t.Cleanup(func() { _ = r.Close(); <-r.Done() })
	return []string{"-H", ln.Addr().String(), "-t", "127.0.0.1.1.1"}
}

func TestAxis(t *testing.T) {
	c := &computer{}
	conn := newNC(t,
		server.NCAxis{
			Info:   adscodec.AxisInfo{ID: 1, Name: []byte("X\x1b"), Type: 1, Cycle: 2 * time.Millisecond, Unit: []byte("mm")},
			State:  adscodec.AxisState{Error: 0x4550, Position: 12.5, SetPosition: 12.75, Velocity: math.NaN(), Override: 500000, Status: 3},
			Status: adscodec.AxisStatus{Ready: true, Failed: true, ErrorCode: 0x4550, Mode: 7},
			Reset:  func(context.Context) error { return c.did("reset 1") },
			Stop:   func(context.Context) error { return c.did("stop 1") },
		},
		server.NCAxis{Info: adscodec.AxisInfo{ID: 2, Name: []byte{0xE9}, Unit: []byte("mm"), Cycle: 2 * time.Millisecond}})
	for _, s := range []tried{
		{0, `X\x1b`, []string{"axis", "list"}},
		{0, `"nameHex": "e9"`, []string{"axis", "list", "--format=json"}},
		{0, "12.5 (set 12.75) mm", []string{"axis", "status", "1"}},
		{0, "ready, failed", []string{"axis", "status", "1"}},
		{0, "50 %", []string{"axis", "status", "1"}},
		{0, "0x4550", []string{"axis", "status", "1"}},
		{0, `"velocity": "NaN"`, []string{"axis", "status", "1", "--format=json"}},
		{0, `"mode": 7`, []string{"axis", "status", "1", "--format=json"}},
		{0, "position 12.5 (set 12.75)", []string{"axis", "watch", "1", "-n", "2", "--cycle", "10ms"}},
		{0, `"position":12.5`, []string{"axis", "watch", "1", "-n", "1", "--format=json"}},
		{5, "samples in 1ms", []string{"axis", "watch", "1", "-n", "100", "--duration", "1ms"}},
		{2, "from 1 to 255", []string{"axis", "status", "0"}},
		{2, "from 1 to 255", []string{"axis", "watch", "256"}},
		{2, "--cycle", []string{"axis", "watch", "1", "--cycle", "0"}},
		{2, "not_sent", []string{"axis", "stop", "1"}},
		{2, "not_sent", []string{"axis", "reset", "300", "--yes"}},
		{6, "AMS port 500", []string{"axis", "status", "3"}},
		{6, "AMS port 500", []string{"axis", "watch", "3"}},
		{6, "outcome: refused", []string{"axis", "stop", "2", "--yes"}},
		{0, "the NC took the request", []string{"axis", "stop", "1", "--yes"}},
		{0, `"outcome": "accepted"`, []string{"axis", "reset", "1", "--yes", "--format=json"}},
	} {
		s.run(t, conn)
	}
	if got := c.changes(); !slices.Equal(got, []string{"stop 1", "reset 1"}) {
		t.Errorf("%q", got)
	}

	none := newNC(t)
	tried{0, "no axes", []string{"axis", "list"}}.run(t, none)
	tried{6, "AMS port 500", []string{"axis", "list"}}.run(t, newComputer(t).conn)
}

func TestAxisRecord(t *testing.T) {
	var out strings.Builder
	a := &app{out: &out}
	if err := a.axisSample(client.AxisSample{Lost: 3}); err != nil || !strings.HasSuffix(out.String(), "error 0x0 [3 lost]\n") {
		t.Errorf("%v, %q", err, &out)
	}
	if err := axisNotRead(client.AxisSample{Err: context.Canceled}); !errors.Is(err, context.Canceled) {
		t.Error(err)
	}
}
