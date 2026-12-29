// SPDX-License-Identifier: MIT

package cmd

import (
	"bytes"
	"fmt"
	"strings"
	"sync"
	"testing"

	"github.com/otfabric/adsctl/internal/errs"
)

// The connection of watch --reconnect is lost once, with Secure ADS, at an MQTT
// broker and at the router of the machine: one gap is reported, no sample is
// counted as lost, and the subscription of the new connection is the one that
// gets the next change of the device.
func TestWatchReconnectByTransport(t *testing.T) {
	t.Parallel()
	for name, set := range map[string]func(t *testing.T) (watch, direct []string, cut func()){
		"Secure ADS": func(t *testing.T) ([]string, []string, func()) {
			ours, theirs := newIdentity(t, nil, nil), newIdentity(t, nil, nil)
			address, _ := serve(t, "--route", secureClient+"=127.0.0.1", "--symbol", "Main.x:INT:rw=5", "--tls-cert", theirs.both, "--tls-peer", secureClient+"="+ours.print)
			r := newRelay(t, address)
			conn := func(host string) []string {
				return []string{"-H", host, "-t", "127.0.0.1.1.1", "--source", secureClient, "--tls-cert", ours.both, "--tls-fingerprint", theirs.print}
			}
			return conn(r.address), conn(address), func() { r.cut(false) }
		},
		"MQTT": func(t *testing.T) ([]string, []string, func()) {
			b := startBroker(t)
			// Two stations with one AMS NetID would hear the answers of each other,
			// and take the end of one for their own: the writer has another one.
			const writer = "192.0.2.21.1.1"
			b.serveDevice(t, "--mqtt-peer", writer)
			return b.client("--mqtt-client-id", "watcher"), b.flags("--source", writer, "-t", mqttDevice), func() { b.drop("watcher") }
		},
		"local router": func(t *testing.T) ([]string, []string, func()) {
			m := newMachine(t)
			r := newRelay(t, m.local)
			return []string{"--local-router=" + r.address, "-t", machineID.String()}, []string{"--local-router=" + m.local, "-t", machineID.String()}, func() { r.cut(false) }
		},
	} {
		t.Run(name, func(t *testing.T) {
			watch, direct, cut := set(t)
			if code, _, stderr := run(t, append([]string{"write", "Main.x", "5", "--yes"}, direct...)...); code != errs.ExitOK {
				t.Fatalf("write: exit %d, %s", code, stderr)
			}
			out := &script{steps: []step{
				{`"type":"sample"`, cut},
				{`"type":"gap"`, func() {}},
				// The value that the new subscription gave. The device changes now.
				{`"type":"sample"`, func() {
					if code, _, stderr := run(t, append([]string{"write", "Main.x", "9", "--yes"}, direct...)...); code != errs.ExitOK {
						t.Errorf("write: exit %d, %s", code, stderr)
					}
				}},
			}}
			var errOut bytes.Buffer
			code := Run(t.Context(), append(append([]string{"watch", "Main.x", "--count", "3"}, again...), watch...), out, &errOut)
			types, end := out.lines(t)
			if code != errs.ExitOK || types != "sample gap sample summary" {
				t.Fatalf("exit %d, %s\n%s%s", code, types, out, &errOut)
			}
			if end.Samples != 3 || end.Gaps != 1 || end.Connections != 2 || end.Lost != 0 || end.Unattributed != 0 || len(end.Subscriptions) != 1 || end.Subscriptions[0].Gaps != 1 || end.Subscriptions[0].Interrupted {
				t.Errorf("%+v\n%s", end, out)
			}
			var values []string
			for line := range strings.Lines(out.String()) {
				if _, v, ok := strings.Cut(line, `"name":"Main.x","type":"INT","value":`); ok {
					v, _, _ = strings.Cut(v, ",")
					values = append(values, v)
				}
			}
			if got := strings.Join(values, " "); got != "5 5 9" {
				t.Errorf("samples %s, want 5, 5 again after the gap, and 9", got)
			}
			if code, got, stderr := run(t, append([]string{"read", "Main.x"}, direct...)...); code != errs.ExitOK || got != "Main.x = 9 (INT)\n" {
				t.Errorf("read: exit %d, %q, %s", code, got, stderr)
			}
		})
	}
}

// Two commands at the same time against one device, many times: each writes a
// symbol of its own and reads it back, and neither sees the value of the other.
func TestCommandsTogether(t *testing.T) {
	conn, stop := device(t)
	const rounds = 20
	var both sync.WaitGroup
	for _, name := range []string{"Main.x", "Main.big"} {
		both.Go(func() {
			for i := range rounds {
				v := fmt.Sprint(100 + i)
				if code, out, stderr := run(t, append([]string{"write", name, v, "--yes"}, conn...)...); code != errs.ExitOK || !strings.HasPrefix(out, "wrote "+name+" = "+v+" ") {
					t.Errorf("write %s %s: exit %d, %q, %s", name, v, code, out, stderr)
				}
				if code, out, stderr := run(t, append([]string{"read", name}, conn...)...); code != errs.ExitOK || !strings.HasPrefix(out, name+" = "+v+" ") {
					t.Errorf("read %s after %s: exit %d, %q, %s", name, v, code, out, stderr)
				}
			}
		})
	}
	both.Wait()
	last := fmt.Sprint(100 + rounds - 1)
	if code, out, stderr := run(t, append([]string{"read", "Main.x", "Main.big"}, conn...)...); code != errs.ExitOK || out != "Main.x = "+last+" (INT)\nMain.big = "+last+" (ULINT)\n" {
		t.Errorf("exit %d, %q, %s", code, out, stderr)
	}
	// Each write was one change at the device, and every connection ended.
	events := stop()
	if n := strings.Count(events, `"event":"ChangeDone"`); n != 2*rounds {
		t.Errorf("%d changes, want %d", n, 2*rounds)
	}
	if opened, closed := strings.Count(events, `"event":"ConnectionAccepted"`), strings.Count(events, `"event":"ConnectionClosed"`); opened != 4*rounds+1 || closed != opened {
		t.Errorf("%d connections, %d ended, want %d", opened, closed, 4*rounds+1)
	}
}
