// SPDX-License-Identifier: MIT

package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math/rand/v2"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/ams"
	"github.com/otfabric/go-ads/server"

	"github.com/otfabric/adsctl/internal/errs"
)

func TestCompareState(t *testing.T) {
	t.Parallel()
	s, address := plc(t)
	check(t, address, []textCase{
		{0, "Run (device state 0)\n", []string{"state", "--is", "run"}},
		{0, "Run", []string{"state", "--is", "5"}},
		{0, "Run", []string{"state", "--is", "config,RUN"}},
		{0, "Run", []string{"state", "--is", "stop", "--is", "run", "--wait", "5s"}},
		{errs.ExitFindings, "Run (device state 0)\n", []string{"state", "--is", "stop"}},
		{errs.ExitFindings, `"adsStateName": "Run"`, []string{"state", "--is", "99", "--format", "json"}},
		{errs.ExitTimeout, "not Stop or State(99) within 3s: the last state was Run", []string{"state", "--is", "stop,99", "--wait", "3s"}},
		{2, "needs --is", []string{"state", "--wait", "1s"}},
		{2, "negative", []string{"state", "--is", "run", "--wait", "-1s"}},
		{2, "not both", []string{"state", "--is", "run", "--watch"}},
		{3, "want a name such as run", []string{"state", "--is", "running"}},
		{3, "want a name such as run", []string{"state", "--is", "65536"}},
	})
	time.AfterFunc(100*time.Millisecond, func() { s.SetState(adscodec.DeviceState{ADS: adscodec.StateStop, Device: 3}) })
	check(t, address, []textCase{{0, "Stop (device state 3)", []string{"state", "--is", "stop", "--wait", "20s"}}})

	var errOut bytes.Buffer
	if code := Run(t.Context(), append([]string{"state", "--is", "run"}, to(address)...), failingWriter{}, &errOut); code != errs.ExitInternal {
		t.Errorf("exit %d, %q", code, &errOut)
	}
	ctx, cancel := context.WithCancel(t.Context())
	time.AfterFunc(100*time.Millisecond, cancel)
	if code := Run(ctx, append([]string{"state", "--is", "run", "--wait", "1m"}, to(address)...), &errOut, &errOut); code != errs.ExitInterrupted {
		t.Errorf("exit %d, %q", code, &errOut)
	}
}

// TestWaitForRestart has a device that is away at first, then a router without a PLC, and
// then the PLC.
func TestWaitForRestart(t *testing.T) {
	t.Parallel()
	// Not a port that the system gives, which another test could get while the device is away.
	// Linux gives those from 32768 on, and the other systems from 49152 on.
	var address string
	for range 100 {
		ln, err := net.Listen("tcp", fmt.Sprint("127.0.0.1:", 20_000+rand.IntN(12_000)))
		if err != nil {
			continue
		}
		address = ln.Addr().String()
		if err := ln.Close(); err != nil {
			t.Fatal(err)
		}
		break
	}
	check(t, address, []textCase{
		{errs.ExitTransport, "", []string{"state", "--is", "run"}},
		{errs.ExitTimeout, "not Run within 50ms: ", []string{"state", "--is", "run", "--wait", "50ms"}},
	})
	r, err := server.NewRouter(server.InsecureAllowAnyClient())
	if err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	time.AfterFunc(200*time.Millisecond, func() {
		ln, err := net.Listen("tcp", address)
		if err != nil {
			done <- err
			return
		}
		go func() { _ = r.Serve(ln) }()
		// The PLC comes once the router has answered that it has none.
		for begin := time.Now(); r.Stats().Requests == 0 && time.Since(begin) < patience; {
			time.Sleep(5 * time.Millisecond)
		}
		s, err := newServer(ams.Addr{NetID: ams.NetID{127, 0, 0, 1, 1, 1}, Port: 851})
		if err == nil {
			err = r.Add(s)
		}
		done <- err
	})
	t.Cleanup(func() { _ = r.Close() })
	check(t, address, []textCase{{0, "Run", []string{"state", "--is", "run", "--wait", "30s"}}})
	if err := <-done; err != nil {
		t.Error(err)
	}
}

// Waiting does not help against an error that stays.
func TestWaitGivesUp(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer func() { _ = c.Close() }()
		q := make([]byte, 38) // the headers of a request for the state, which has no data
		if _, err := io.ReadFull(c, q); err != nil {
			return
		}
		body := []byte{0x01, 0x07, 0, 0, 0, 0, 0, 0} // 0x701
		a := []byte{0, 0, 40, 0, 0, 0}
		a = append(a, q[14:22]...)
		a = append(a, q[6:14]...)
		a = append(a, q[22], q[23], 5, 0, 8, 0, 0, 0, 0, 0, 0, 0)
		a = append(append(a, q[34:38]...), body...)
		_, _ = c.Write(a)
		_, _ = io.Copy(io.Discard, c)
	}()
	check(t, ln.Addr().String(), []textCase{{errs.ExitUnsupported, "0x701", []string{"state", "--is", "run", "--wait", "15s"}}})
}

func TestControlNumber(t *testing.T) {
	asked := make(chan adscodec.DeviceState, 4)
	s, address := plc(t)
	s.HandleControl(func(_ context.Context, r server.Request) ([]byte, error) {
		asked <- adscodec.DeviceState{ADS: r.ADSState, Device: r.DeviceState}
		return nil, nil
	})
	check(t, address, []textCase{
		{2, "add --yes", []string{"control", "10"}},
		{2, "a number of at most 16 bits", []string{"control", "65536", "--yes"}},
		{2, "a number of at most 16 bits", []string{"control", "suspend", "--yes"}},
	})
	if len(asked) != 0 {
		t.Error("something was sent")
	}
	check(t, address, []textCase{
		{0, "accepted the request for PowerGood", []string{"control", "10", "--yes"}},
		{0, `"requestedAdsState": 200`, []string{"control", "0xC8", "--yes", "--device-state", "7", "--format", "json"}},
	})
	if a, b := <-asked, <-asked; a.ADS != adscodec.StatePowerGood || b != (adscodec.DeviceState{ADS: 200, Device: 7}) {
		t.Error(a, b)
	}
}

func TestFingerprint(t *testing.T) {
	conn, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	want := strings.Repeat("3e", 32)
	go func() {
		buf := make([]byte, 1500)
		for {
			n, from, err := conn.ReadFrom(buf)
			if err != nil {
				return
			}
			m, err := adscodec.ParseServiceMessage(buf[:n])
			if err != nil {
				continue
			}
			m.Service |= adscodec.ServiceAnswer
			m.Source = ams.Addr{NetID: ams.NetID{127, 0, 0, 1, 1, 1}, Port: adscodec.PortSystemService}
			m.Tags = []adscodec.ServiceTag{{ID: adscodec.TagHost, Data: []byte("BOX\x00")}, {ID: adscodec.TagFingerprint, Data: []byte(want + "\x00")}}
			b, _ := m.Append(nil)
			_, _ = conn.WriteTo(b, from)
		}
	}()
	address := conn.LocalAddr().String()
	if code, out, errOut := run(t, "fingerprint", address); code != 0 || out != want+"\n" {
		t.Errorf("exit %d, %q, %q", code, out, errOut)
	}
	_, out, _ := run(t, "fingerprint", address, "--format=json")
	var doc struct {
		Command string
		Result  struct{ Address, NetID, Fingerprint string }
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil || doc.Command != "fingerprint" || doc.Result.Address != address || doc.Result.NetID != "127.0.0.1.1.1" || doc.Result.Fingerprint != want {
		t.Errorf("%s, %v", out, err)
	}
	b := newBox(t)
	if code, out, errOut := run(t, "fingerprint", b.udp); code != errs.ExitUnsupported || out != "" || !strings.Contains(errOut, "did not give a fingerprint") {
		t.Errorf("without one: exit %d, %q, %q", code, out, errOut)
	}
	if code, _, _ := run(t, "fingerprint", "127.0.0.1:x"); code != errs.ExitInvalidInput {
		t.Errorf("exit %d", code)
	}
}
