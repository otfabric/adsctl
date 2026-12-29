// SPDX-License-Identifier: MIT

package cmd

import (
	"bytes"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/eclipse/paho.mqtt.golang/packets"

	"github.com/otfabric/go-ads/adsmqtt"

	"github.com/otfabric/adsctl/internal/errs"
)

const (
	mqttClient = "192.0.2.20.1.1"
	mqttDevice = "192.0.2.1.1.1"
)

// atBroker are the flags of a client.
func (b *broker) flags(args ...string) []string {
	return append(args, "--mqtt", b.ln.Addr().String(), "--mqtt-network", "Line1", "--mqtt-insecure-plain")
}

func (b *broker) client(args ...string) []string {
	return b.flags(append(args, "--source", mqttClient, "-t", mqttDevice)...)
}

func (b *broker) serveDevice(t *testing.T, args ...string) (string, func() string) {
	t.Helper()
	return serveWith(t, b.flags(append(args, "--address", mqttDevice+":851", "--mqtt-peer", mqttClient, "--symbol", "Main.x:INT:rw=7")...)...)
}

func TestMQTT(t *testing.T) {
	t.Parallel()
	b := startBroker(t)
	b.serveDevice(t)
	want := func(wanted int, text string, args ...string) {
		t.Helper()
		if code, out, stderr := run(t, args...); code != wanted || !strings.Contains(out+stderr, text) {
			t.Errorf("%v: %d %s%s", args, code, out, stderr)
		}
	}
	want(0, "Main.x = 7", b.client("read", "Main.x")...)
	want(0, "Main.x", b.client("write", "Main.x", "8", "--yes")...)
	want(0, "Main.x = 8", b.client("watch", "Main.x", "--count", "1")...)
	want(0, "Main.x = 8", b.client("watch", "Main.x", "--count", "1", "--reconnect")...)
	want(0, "Router         "+b.ln.Addr().String(), b.client("info")...)
	eventually(t, "--timeout", growing, func(code int, out, _ string) bool { return code == 0 && strings.Contains(out, mqttDevice) }, b.flags("discover")...)
	want(5, "is the device on the network Line1", b.flags("state", "--source", "192.0.2.77.1.1", "-t", mqttDevice, "--timeout", "300ms")...)
	b.serveNothing(t)
	want(4, "no connection to the MQTT broker", "state", "--mqtt", "127.0.0.1:1", "--mqtt-network", "n", "--mqtt-insecure-plain", "--source", mqttClient, "-t", mqttDevice)
	want(4, "no connection to the MQTT broker", "discover", "--mqtt", "127.0.0.1:1", "--mqtt-network", "n", "--mqtt-insecure-plain")
	want(4, "no connection to the MQTT broker", "serve", "--mqtt", "127.0.0.1:1", "--mqtt-network", "n", "--mqtt-insecure-plain", "--mqtt-peer", mqttClient)
}

// serveNothing has a network on which nobody is.
func (b *broker) serveNothing(t *testing.T) {
	t.Helper()
	code, out, _ := run(t, "discover", "--mqtt", b.ln.Addr().String(), "--mqtt-network", "Empty", "--mqtt-insecure-plain", "--timeout", "50ms", "--format", "json")
	var doc struct {
		Result struct{ Stations []mqttStation }
	}
	if err := json.Unmarshal([]byte(out), &doc); code != 0 || err != nil || doc.Result.Stations == nil || len(doc.Result.Stations) != 0 {
		t.Errorf("%d %s %v", code, out, err)
	}
	if code, out, _ := run(t, "discover", "--mqtt", b.ln.Addr().String(), "--mqtt-network", "Empty", "--mqtt-insecure-plain", "--timeout", "50ms"); code != 0 || !strings.Contains(out, "no station") {
		t.Error(code, out)
	}
}

func TestMQTTVariables(t *testing.T) {
	b := startBroker(t)
	b.serveDevice(t)
	t.Setenv("ADSCTL_MQTT", b.ln.Addr().String())
	t.Setenv("ADSCTL_MQTT_NETWORK", "Line1")
	if code, out, stderr := run(t, "read", "Main.x", "--mqtt-insecure-plain", "--source", mqttClient, "-t", mqttDevice); code != 0 || !strings.Contains(out, "= 7") {
		t.Error(code, out, stderr)
	}
	// --host on the command line is the other way to a device.
	if code, _, stderr := run(t, "state", "-H", "127.0.0.1:1", "-t", mqttDevice); code != 4 || !strings.Contains(stderr, "no TCP connection") {
		t.Error(code, stderr)
	}
	t.Setenv("ADSCTL_MQTT", "")
	if code, _, stderr := run(t, "state", "--source", mqttClient, "-t", mqttDevice); code != 2 {
		t.Error("an empty variable is not another way:", code, stderr)
	}
}

func TestMQTTWrong(t *testing.T) {
	dir := t.TempDir()
	file := func(name, text string) string {
		name = filepath.Join(dir, name)
		if err := os.WriteFile(name, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		return name
	}
	garbage, empty, long := file("garbage", "x"), file("empty", ""), file("long", strings.Repeat("x", maxPassword+1))
	two := file("two.json", `{"devices":[{"address":"192.0.2.1.1.1:851"},{"address":"192.0.2.2.1.1:851"}]}`)
	good := file("password", "secret\n")
	client := func(args ...string) []string {
		return append([]string{"state", "-t", mqttDevice, "--source", mqttClient}, args...)
	}
	broker := func(args ...string) []string {
		return client(append([]string{"--mqtt", "127.0.0.1:1", "--mqtt-network", "n"}, args...)...)
	}
	plain := func(args ...string) []string { return broker(append(args, "--mqtt-insecure-plain")...) }
	device := func(args ...string) []string {
		return append([]string{"serve", "--mqtt", "127.0.0.1:1", "--mqtt-network", "n", "--mqtt-insecure-plain", "--mqtt-peer", mqttClient}, args...)
	}
	for _, c := range []struct {
		code int
		text string
		args []string
	}{
		{2, "two ways", plain("--host", "127.0.0.1")},
		{2, "two ways", append([]string{"state", "-t", mqttDevice, "--local-router"}, "--mqtt", "x")},
		{2, "needs --mqtt", client("--mqtt-user", "x")},
		{2, "--mqtt-network", client("--mqtt", "x")},
		{2, "--mqtt-ca", broker()},
		{2, "has no TLS", plain("--mqtt-ca", "x")},
		{2, "--mqtt-cert", broker("--mqtt-ca", garbage, "--mqtt-key", "x")},
		{2, "--mqtt-password-file", plain("--mqtt-user", "x")},
		{3, "--mqtt-password-file", plain("--mqtt-user", "x", "--mqtt-password-file", "/nowhere")},
		{3, "--mqtt-password-file", plain("--mqtt-user", "x", "--mqtt-password-file", empty)},
		{3, "--mqtt-password-file", plain("--mqtt-user", "x", "--mqtt-password-file", long)},
		{3, "--mqtt-ca", broker("--mqtt-ca", "/nowhere")},
		{3, "no certificate", broker("--mqtt-ca", garbage)},
		{2, "no Secure ADS", plain("--tls-cert", "x")},
		{3, "network name", append(client("--mqtt", "x", "--mqtt-insecure-plain"), "--mqtt-network", "a+b")},
		{2, "--source", []string{"state", "-t", mqttDevice, "--mqtt", "x", "--mqtt-network", "n", "--mqtt-insecure-plain"}},
		{3, "--source", []string{"state", "-t", mqttDevice, "--mqtt", "x", "--mqtt-network", "n", "--mqtt-insecure-plain", "--source", "x"}},
		{2, "want an address or --mqtt", []string{"discover", "192.0.2.1", "--mqtt", "x", "--mqtt-network", "n"}},
		{2, "two ways", []string{"discover", "--broadcast", "192.0.2.1", "--mqtt", "x", "--mqtt-network", "n"}},
		{2, "--mqtt-ca", []string{"discover", "--mqtt", "x", "--mqtt-network", "n"}},
		{2, "--mqtt-peer needs --mqtt", []string{"serve", "--mqtt-peer", mqttClient}},
		{2, "--mqtt-network", []string{"serve", "--mqtt", "x"}},
		{2, "needs --mqtt", []string{"serve", "--mqtt-user", "x"}},
		{2, "--mqtt-ca", []string{"serve", "--mqtt", "x", "--mqtt-network", "n"}},
		{3, "--mqtt-peer", device("--mqtt-peer", "x")},
		{2, "add --listen", device("--tls-cert", "x")},
		{3, "the same one", device("--config", two)},
		{3, "forward does not go", device("--config", file("f.json", `{"forward":[{"target":"192.0.2.9.1.1","address":"127.0.0.1:1","source":"192.0.2.8.1.1","rules":[{"clients":["192.0.2.20.1.1"],"ports":[851],"access":"full"}]}]}`))},
	} {
		if code, _, stderr := run(t, c.args...); code != c.code || !strings.Contains(stderr, c.text) {
			t.Errorf("%v: %d %s; want %d %s", c.args, code, stderr, c.code, c.text)
		}
	}
	if code, out, stderr := run(t, append(plain("--mqtt-user", "x", "--mqtt-password-file", good), "-v")...); code != 4 || strings.Contains(out+stderr, "secret") {
		t.Error(code, out, stderr)
	}
}

// The simulator on TCP and at a broker at the same time, and a broker that is lost.
func TestServeBothWays(t *testing.T) {
	t.Parallel()
	b := startBroker(t)
	address, stop := b.serveDevice(t, "--listen", "127.0.0.1:0", "--route", "127.0.0.1.1.1=127.0.0.1")
	if code, out, stderr := run(t, "read", "Main.x", "-H", address, "-t", mqttDevice, "--source", "127.0.0.1.1.1"); code != 0 || !strings.Contains(out, "= 7") {
		t.Error(code, out, stderr)
	}
	if code, out, stderr := run(t, b.client("read", "Main.x")...); code != 0 || !strings.Contains(out, "= 7") {
		t.Error(code, out, stderr)
	}
	b.cut()
	for end := time.Now().Add(10 * time.Second); ; time.Sleep(20 * time.Millisecond) {
		if code, _, _ := run(t, append(b.client("state"), "--timeout", "300ms")...); code == 0 {
			break
		}
		if time.Now().After(end) {
			t.Fatal("the simulator does not come back")
		}
	}
	if out := stop(); !strings.Contains(out, "BrokerConnected") || !strings.Contains(out, "BrokerLost") {
		t.Error(out)
	}
}

// The others hear that the simulator goes, also when it ends in an orderly way.
func TestServeSaysGoodbye(t *testing.T) {
	t.Parallel()
	b := startBroker(t)
	_, stop := b.serveDevice(t)
	for _, online := range []string{"yes", "no"} {
		eventually(t, "--timeout", growing, func(code int, out, _ string) bool {
			rest, ok := strings.CutPrefix(strings.Join(strings.Fields(out), " "), "NETID ONLINE NAME TWINCAT SYSTEM "+mqttDevice+" ")
			return code == 0 && ok && strings.HasPrefix(rest, online+" ")
		}, b.flags("discover")...)
		stop()
	}
}

// A simulator that cannot print ends, on TCP and at a broker.
func TestServeCannotPrint(t *testing.T) {
	b := startBroker(t)
	for _, args := range [][]string{b.flags("serve", "--mqtt-peer", mqttClient), {"serve", "--listen", "127.0.0.1:0", "--route", route}} {
		if code := Run(t.Context(), args, failingWriter{}, io.Discard); code != errs.ExitInternal {
			t.Errorf("%v: %d", args, code)
		}
	}
	// Later, with one record after the other.
	out := &failsLater{left: 1}
	done := make(chan int, 1)
	go func() { done <- Run(t.Context(), b.flags("serve", "--mqtt-peer", mqttClient), out, io.Discard) }()
	select {
	case code := <-done:
		if code != errs.ExitInternal {
			t.Error(code)
		}
	case <-time.After(10 * time.Second):
		t.Error("it goes on")
	}
}

// The first record is printed, and the one of the first client is not.
func TestServeCannotPrintEvent(t *testing.T) {
	r, w := io.Pipe()
	done := make(chan int, 1)
	go func() {
		done <- Run(t.Context(), []string{"serve", "--listen", "127.0.0.1:0", "--route", route, "--format", "json"}, w, io.Discard)
	}()
	var first struct{ Record struct{ Address string } }
	if err := json.NewDecoder(r).Decode(&first); err != nil {
		t.Fatal(err)
	}
	_ = r.CloseWithError(errors.New("disk full"))
	run(t, "state", "-H", first.Record.Address, "-t", "127.0.0.1.1.1")
	select {
	case code := <-done:
		if code != errs.ExitInternal {
			t.Error(code)
		}
	case <-time.After(10 * time.Second):
		t.Error("it goes on")
	}
}

type failsLater struct{ left int }

func (w *failsLater) Write(b []byte) (int, error) {
	if w.left--; w.left < 0 {
		return 0, errors.New("disk full")
	}
	return len(b), nil
}

// Client and simulator meet at a broker with TLS that wants a certificate of each.
func TestMQTTWithTLS(t *testing.T) {
	t.Parallel()
	ca := newIdentity(t, nil, func(c *x509.Certificate) { c.IsCA, c.BasicConstraintsValid = true, true })
	at := newIdentity(t, &ca, func(c *x509.Certificate) { c.IPAddresses = []net.IP{net.IPv4(127, 0, 0, 1)} })
	own, other := newIdentity(t, &ca, nil), newIdentity(t, nil, nil)
	cert, err := tls.LoadX509KeyPair(at.cert, at.key)
	if err != nil {
		t.Fatal(err)
	}
	pool := x509.NewCertPool()
	pool.AddCert(ca.leaf)
	b := startBrokerTLS(t, &tls.Config{Certificates: []tls.Certificate{cert}, ClientAuth: tls.RequireAndVerifyClientCert, ClientCAs: pool, MinVersion: tls.VersionTLS12})
	secured := func(args ...string) []string {
		return append(args, "--mqtt", b.ln.Addr().String(), "--mqtt-network", "Line1")
	}
	serveWith(t, secured("--address", mqttDevice+":851", "--mqtt-peer", mqttClient, "--symbol", "Main.x:INT=7", "--mqtt-ca", ca.cert, "--mqtt-cert", own.both)...)
	read := secured("read", "Main.x", "--source", mqttClient, "-t", mqttDevice, "--timeout", "5s")
	for _, c := range []struct {
		code int
		text string
		args []string
	}{
		{0, "Main.x = 7", []string{"--mqtt-ca", ca.cert, "--mqtt-cert", own.cert, "--mqtt-key", own.key}},
		{4, "", []string{"--mqtt-ca", ca.cert}},                                                              // no certificate
		{4, "tls_untrusted", []string{"--format", "json", "--mqtt-ca", other.cert, "--mqtt-cert", own.both}}, // the broker is not trusted
		{3, "--mqtt-cert", []string{"--mqtt-ca", ca.cert, "--mqtt-cert", "/nowhere"}},
		{3, "--mqtt-key", []string{"--mqtt-ca", ca.cert, "--mqtt-cert", own.cert, "--mqtt-key", "/nowhere"}},
		{3, "--mqtt-cert", []string{"--mqtt-ca", ca.cert, "--mqtt-cert", own.cert, "--mqtt-key", other.key}},
	} {
		if code, out, stderr := run(t, append(read[:len(read):len(read)], c.args...)...); code != c.code || !strings.Contains(out+stderr, c.text) {
			t.Errorf("%v: %d %s%s; want %d %s", c.args, code, out, stderr, c.code, c.text)
		}
	}
}

// What happens at the broker while nobody can print is bounded, and printed at the end.
func TestBrokerEventsWait(t *testing.T) {
	t.Parallel()
	b := brokerEvents{ready: func() {}, waiting: make(chan brokerRecord, 3)}
	for range 5 {
		b.add(adsmqtt.Event{Kind: adsmqtt.Connected})
	}
	if n := b.dropped.Load(); n != 2 {
		t.Errorf("%d dropped", n)
	}
	var out bytes.Buffer
	end := make(chan struct{})
	close(end)
	b.print(&app{out: &out, errOut: io.Discard}, end, func(err error) { t.Error(err) })
	if n := strings.Count(out.String(), "\n"); n != 3 {
		t.Errorf("%d records: %s", n, &out)
	}
	if _, err := stationOf([]servedDevice{{Target: "x"}}, nil); err == nil {
		t.Error("no address")
	}
}

// A broker that refuses is no fault of adsctl, and tells more than a lost connection.
func TestMQTTRefused(t *testing.T) {
	t.Parallel()
	for answer, want := range map[byte]struct {
		code int
		text string
	}{
		packets.ErrRefusedNotAuthorised:         {errs.ExitPermission, "broker_refused"},
		packets.ErrRefusedBadUsernameOrPassword: {errs.ExitPermission, "--mqtt-user"},
		packets.ErrRefusedServerUnavailable:     {errs.ExitTransport, "no connection to the MQTT broker"},
	} {
		b := startBroker(t)
		b.login = func(*packets.ConnectPacket) byte { return answer }
		if code, out, _ := run(t, b.client("state", "--format", "json")...); code != want.code || !strings.Contains(out, want.text) {
			t.Errorf("%d: exit %d, %s; want %d with %s", answer, code, out, want.code, want.text)
		}
	}
}
