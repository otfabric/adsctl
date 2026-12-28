// SPDX-License-Identifier: MIT

package cmd

import (
	"bytes"
	"context"
	"encoding/binary"
	"io"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/ams"
	"github.com/otfabric/go-ads/secure"
	"github.com/otfabric/go-ads/server"

	"github.com/otfabric/adsctl/internal/errs"
)

// machine is a router with a PLC and a system service, which takes the programs of its
// machine, and says who it is on UDP.
type machine struct {
	tcp, udp, local, socket string

	mu     sync.Mutex
	system adscodec.SystemState
	asked  []adscodec.State
	silent bool // a request for a restart does nothing
}

var machineID = ams.NetID{192, 0, 2, 10, 1, 1}

func newMachine(t *testing.T, routes ...server.Option) *machine {
	t.Helper()
	m := &machine{system: adscodec.SystemState{DeviceState: adscodec.DeviceState{ADS: adscodec.StateRun}, RestartIndex: 7, Version: 3, Revision: 1, Build: 4026}}
	r, err := server.NewRouter(routes...)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close(); <-r.Done() })
	plc, err := server.New(ams.Addr{NetID: machineID, Port: plcPort})
	if err != nil {
		t.Fatal(err)
	}
	system, err := server.New(ams.Addr{NetID: machineID, Port: adscodec.PortSystemService})
	if err != nil {
		t.Fatal(err)
	}
	system.HandleControl(func(_ context.Context, r server.Request) ([]byte, error) {
		m.mu.Lock()
		defer m.mu.Unlock()
		m.asked = append(m.asked, r.ADSState)
		if m.silent {
			return nil, nil
		}
		m.system.RestartIndex++
		m.system.ADS = adscodec.StateRun
		if r.ADSState == adscodec.StateReconfig {
			m.system.ADS = adscodec.StateConfig
		}
		return nil, nil
	})
	conn, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go identified(conn)
	t.Cleanup(func() { _ = conn.Close() })
	dir, err := os.MkdirTemp("", "ads") // short enough for the path of a socket
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(dir) })
	listen := func(network, address string) net.Listener {
		ln, err := net.Listen(network, address)
		if err != nil {
			t.Fatal(err)
		}
		return ln
	}
	remote, local, socket := listen("tcp", "127.0.0.1:0"), listen("tcp", "127.0.0.1:0"), listen("unix", filepath.Join(dir, "ams"))
	for _, err := range []error{
		r.Add(plc), r.Add(system),
		plc.AddSymbol(server.Symbol{Name: "Main.x", Type: "INT", Writable: true}),
		system.HandleRead(adscodec.GroupSystemState, func(context.Context, server.Request) ([]byte, error) {
			m.mu.Lock()
			defer m.mu.Unlock()
			return m.system.Append(nil), nil
		}),
	} {
		if err != nil {
			t.Fatal(err)
		}
	}
	go func() { _ = r.Serve(remote) }()
	go func() { _ = r.ServeLocal(local, machineID) }()
	go func() { _ = r.ServeLocal(socket, machineID) }()
	m.tcp, m.udp, m.local, m.socket = remote.Addr().String(), conn.LocalAddr().String(), local.Addr().String(), "unix:"+socket.Addr().String()
	return m
}

// identified answers who the machine is, with all the texts that a device can send.
func identified(conn net.PacketConn) {
	b := make([]byte, 1500)
	for {
		n, from, err := conn.ReadFrom(b)
		if err != nil {
			return
		}
		m, err := adscodec.ParseServiceMessage(b[:n])
		if err != nil {
			continue
		}
		m.Service |= adscodec.ServiceAnswer
		m.Source, m.Tags = ams.Addr{NetID: machineID, Port: adscodec.PortSystemService}, nil
		for id, text := range map[adscodec.TagID]string{adscodec.TagHost: "LINE-4", adscodec.TagFQDN: "line-4.example", adscodec.TagDescription: "Filler"} {
			tag, _ := adscodec.TextTag(id, text)
			m.Tags = append(m.Tags, tag)
		}
		answer, _ := m.Append(nil)
		_, _ = conn.WriteTo(answer, from)
	}
}

func loopback(id string) server.Option {
	n, err := ams.ParseNetID(id)
	if err != nil {
		panic(err)
	}
	return server.WithRoute(n, netip.MustParseAddr("127.0.0.1"))
}

func TestLocalRouter(t *testing.T) {
	m := newMachine(t)
	target := []string{"-t", machineID.String()}
	for _, at := range []string{m.local, m.socket} {
		code, out, stderr := run(t, append([]string{"write", "Main.x", "5", "--yes", "--local-router=" + at}, target...)...)
		if code != 0 || !strings.Contains(out, "wrote Main.x = 5") {
			t.Errorf("%s: exit %d, %s%s", at, code, out, stderr)
		}
	}
	// The variables for another router do not count.
	t.Setenv("ADSCTL_HOST", "192.0.2.99")
	t.Setenv("ADSCTL_SOURCE", "192.0.2.98.1.1")
	code, out, stderr := run(t, append([]string{"info", "--local-router=" + m.local}, target...)...)
	if code != 0 || !strings.Contains(out, m.local) || !strings.Contains(out, "Source         "+machineID.String()+":") {
		t.Errorf("exit %d, %s%s", code, out, stderr)
	}
	if code, out, stderr := run(t, "watch", "Main.x", "--count", "1", "--reconnect", "--local-router="+m.local, "-t", machineID.String()); code != 0 || !strings.Contains(out, "Main.x = 5") {
		t.Errorf("watch: exit %d, %s%s", code, out, stderr)
	}
	for want, args := range map[string][]string{
		"--local-router= has no address":            {"--local-router="},
		"goes with neither --host nor --source":     {"--local-router=" + m.local, "--host", "192.0.2.1"},
		"with neither --host nor --source":          {"--local-router=" + m.local, "--source", "192.0.2.1.1.1"},
		"--local-router has no Secure ADS":          {"--local-router=" + m.local, "--tls13-only"},
		"leave out the flags and variables for TLS": {"--local-router=" + m.local, "--tls-cert="},
	} {
		if code, _, stderr := run(t, append(append([]string{"state"}, args...), target...)...); code != errs.ExitUsage || !strings.Contains(stderr, want) {
			t.Errorf("%v: exit %d, %s", args, code, stderr)
		}
	}
	if code, _, stderr := run(t, "state", "-t", machineID.String(), "--local-router=127.0.0.1:1"); code != errs.ExitTransport || !strings.Contains(stderr, "no AMS router at 127.0.0.1:1 of this machine") {
		t.Errorf("exit %d, %s", code, stderr)
	}
	if code, _, stderr := run(t, "state", "-t", "192.0.2.77.1.1", "--local-router="+m.local); code == 0 || strings.Contains(stderr, "--source sets") {
		t.Errorf("another device: exit %d, %s", code, stderr)
	}
}

// The router gives an address, and then nothing answers.
func TestLocalRouterSilent(t *testing.T) {
	t.Parallel()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		b := make([]byte, 8)
		if n, err := conn.Read(b); err != nil || n != 8 {
			return
		}
		answer := append([]byte{0, 0x10, 8, 0, 0, 0}, machineID[:]...)
		_, _ = conn.Write(binary.LittleEndian.AppendUint16(answer, 33001))
		_, _ = conn.Read(make([]byte, 1000))
		_, _ = conn.Read(make([]byte, 1000))
	}()
	code, _, stderr := run(t, "state", "--timeout", "300ms", "-t", machineID.String(), "--local-router="+ln.Addr().String())
	if code != errs.ExitTimeout || !strings.Contains(stderr, "the router of this machine gave adsctl an address") {
		t.Errorf("exit %d, %s", code, stderr)
	}
}

func TestDoctor(t *testing.T) {
	const us = "192.0.2.40.1.1"
	m := newMachine(t, loopback(us))
	code, out, stderr := run(t, "doctor", m.udp, "-H", m.tcp, "--source", us)
	for _, want := range []string{machineID.String(), "LINE-4 (line-4.example), Filler", "the device answers " + us, "PLC, TwinCAT 3 (851)    Run", "PLC, TwinCAT 2 (801)    nothing there: "} {
		if code != 0 || !strings.Contains(out, want) {
			t.Errorf("no %q: exit %d, %s%s", want, code, out, stderr)
		}
	}
	_, out, _ = run(t, "doctor", m.udp, "-H", m.tcp, "--source", us, "--format", "json")
	var doc struct {
		Result struct {
			Target   string
			Device   found
			Runtimes []struct {
				Port         int
				ADSStateName string
				Error        *struct{ Code string }
			}
		}
	}
	decode(t, out, &doc)
	if r := doc.Result; r.Target != machineID.String() || r.Device.FQDN != "line-4.example" || len(r.Runtimes) != 3 || r.Runtimes[1].ADSStateName != "Run" || r.Runtimes[2].Error == nil {
		t.Errorf("%+v", r)
	}
	quiet, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = quiet.Close() })
	nobody := quiet.LocalAddr().String()
	for name, c := range map[string]struct {
		code int
		want string
		args []string
	}{
		"no route":            {errs.ExitTransport, "adsctl route add-with-password " + m.udp, []string{m.udp, "-H", m.tcp, "--source", "192.0.2.41.1.1"}},
		"no router":           {errs.ExitTransport, "check a firewall on TCP port 48898", []string{m.udp, "-H", "127.0.0.1:1"}},
		"no answer on UDP":    {errs.ExitTimeout, "no answer on UDP", []string{nobody, "-H", m.tcp, "--timeout", "300ms"}},
		"with the NetID":      {0, "the device does not say who it is", []string{nobody, "-H", m.tcp, "--timeout", "300ms", "--source", us, "-t", machineID.String()}},
		"another device":      {errs.ExitProtocol, "says it is " + machineID.String(), []string{m.udp, "-H", m.tcp, "-t", "192.0.2.11.1.1"}},
		"its own port":        {errs.ExitTransport, "check a firewall", []string{m.udp, "-H", "127.0.0.1:1", "-t", machineID.String()}},
		"a target":            {errs.ExitInvalidInput, "--target", []string{m.udp, "-t", "1.2"}},
		"a source":            {errs.ExitInvalidInput, "--source", []string{m.udp, "--source", "1.2"}},
		"half a TLS setting":  {errs.ExitUsage, "--tls-cert is needed", []string{m.udp, "--tls13-only"}},
		"host of the address": {errs.ExitTransport, "", []string{m.udp, "--timeout", "1s"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			code, out, stderr := run(t, append([]string{"doctor"}, c.args...)...)
			if name == "host of the address" { // whatever is at port 48898 here, it is not this device
				if code == 0 {
					t.Error(out)
				}
				return
			}
			if code != c.code || !strings.Contains(stderr, c.want) {
				t.Errorf("exit %d, %s%s; want %d with %q", code, out, stderr, c.code, c.want)
			}
		})
	}
}

// A device with a PLC and no system service: the PLC is found all the same.
func TestDoctorWithoutSystemService(t *testing.T) {
	const us = "192.0.2.40.1.1"
	plc, err := server.New(ams.Addr{NetID: machineID, Port: plcPort}, loopback(us))
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = plc.Serve(ln) }()
	t.Cleanup(func() { _ = plc.Close(); <-plc.Done() })
	args := []string{"doctor", "127.0.0.1:1", "-H", ln.Addr().String(), "--source", us, "-t", machineID.String(), "--timeout", "1s"}
	code, out, stderr := run(t, args...)
	for _, want := range []string{"System service (10000)  nothing there: ", "PLC, TwinCAT 3 (851)    Run", "PLC, TwinCAT 2 (801)    nothing there: "} {
		if code != 0 || !strings.Contains(out, want) {
			t.Errorf("no %q: exit %d, %s%s", want, code, out, stderr)
		}
	}
}

// What a scripted router does with a request for the state of a port. A positive number
// is the error of the router.
const (
	answers = -iota
	mute
	hangsUp
	stops // and takes no connection any more
	garbage
	badFrame
	badAnswer
)

// scripted is a router that does one thing for each port, and nothing for others.
func scripted(t *testing.T, does map[uint16]int) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	var conns sync.WaitGroup
	t.Cleanup(func() { _ = ln.Close(); conns.Wait() })
	serve := func(conn net.Conn) {
		defer func() { _ = conn.Close() }()
		for b := make([]byte, 38); ; { // a request for the state has no data
			if _, err := io.ReadFull(conn, b); err != nil {
				return
			}
			what, ok := does[binary.LittleEndian.Uint16(b[12:])]
			if !ok {
				what = mute
			}
			data := []byte{0, 0, 0, 0, 5, 0, 0, 0}
			switch what {
			case mute:
				continue
			case stops:
				_ = ln.Close()
				return
			case hangsUp:
				return
			case garbage:
				_, _ = conn.Write([]byte("HTTP/1.1 400 Bad Request\r\n\r\n"))
				return
			case badFrame:
				_, _ = conn.Write(bytes.Repeat([]byte{0xFF}, 100))
				return
			case badAnswer:
				data = data[:5]
			}
			if what > 0 {
				data = nil
			}
			a := append([]byte{0, 0}, binary.LittleEndian.AppendUint32(nil, uint32(32+len(data)))...)
			a = append(append(append(a, b[14:22]...), b[6:14]...), b[22:24]...)
			a = append(a, 5, 0) // an answer
			a = binary.LittleEndian.AppendUint32(a, uint32(len(data)))
			a = binary.LittleEndian.AppendUint32(a, uint32(max(what, 0)))
			_, _ = conn.Write(append(append(a, b[34:38]...), data...))
		}
	}
	conns.Go(func() {
		for {
			conn, err := ln.Accept()
			if err != nil {
				return
			}
			conns.Go(func() { serve(conn) })
		}
	})
	return ln.Addr().String()
}

func TestDoctorPorts(t *testing.T) {
	const system, tc3, tc2 = adscodec.PortSystemService, plcPort, 801
	for name, c := range map[string]struct {
		does     map[uint16]int
		code     int
		statuses string // of the system service and both runtimes
		want     string // on stderr
	}{
		"access denied":       {map[uint16]int{system: 0x723, tc3: answers, tc2: 6}, 0, "refused answered no_port", ""},
		"not permitted":       {map[uint16]int{system: 0x704, tc3: answers, tc2: 0x748}, 0, "refused answered no_port", ""},
		"another error":       {map[uint16]int{system: 0x707, tc3: 0xD, tc2: answers}, 0, "ads_error no_port answered", ""},
		"silent":              {map[uint16]int{system: mute, tc3: answers, tc2: 6}, 0, "no_answer answered no_port", ""},
		"hangs up":            {map[uint16]int{system: hangsUp, tc3: answers, tc2: 6}, 0, "no_answer answered no_port", ""},
		"a wrong answer":      {map[uint16]int{system: badAnswer, tc3: answers, tc2: 6}, 0, "failed answered no_port", ""},
		"PLC refuses":         {map[uint16]int{system: answers, tc3: 0x723, tc2: 6}, 0, "answered refused no_port", ""},
		"nothing there":       {map[uint16]int{system: 6, tc3: 6, tc2: 6}, errs.ExitProtocol, "", "no port gave its state: System service (10000): nothing there: "},
		"refused and missing": {map[uint16]int{system: 6, tc3: 0x723, tc2: 6}, errs.ExitPermission, "", "PLC, TwinCAT 3 (851): there, and refuses the request: "},
		"silent and missing":  {map[uint16]int{system: 6, tc3: mute, tc2: 6}, errs.ExitTimeout, "", "PLC, TwinCAT 3 (851): no answer: "},
		"another device":      {map[uint16]int{system: 7, tc3: 7, tc2: 7}, errs.ExitProtocol, "", "the router does not know " + machineID.String()},
		"all silent":          {nil, errs.ExitTransport, "", "most likely it has no route"},
		"all hang up":         {map[uint16]int{system: hangsUp, tc3: hangsUp, tc2: hangsUp}, errs.ExitTransport, "", "most likely it has no route"},
		"stops":               {map[uint16]int{system: stops, tc3: stops, tc2: stops}, errs.ExitTransport, "", "and no new one"},
		"not a router":        {map[uint16]int{system: garbage, tc3: garbage, tc2: garbage}, errs.ExitTransport, "", "no port gave its state"},
		"another protocol":    {map[uint16]int{system: badFrame, tc3: badFrame, tc2: badFrame}, errs.ExitTransport, "", "no port gave its state"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			code, out, stderr := run(t, "doctor", "127.0.0.1:1", "-H", scripted(t, c.does), "-t", machineID.String(), "--source", "192.0.2.40.1.1", "--timeout", "500ms", "--format", "json")
			var doc struct {
				Result struct {
					Runtimes []struct {
						Status       string
						ADSStateName string
						Error        *struct{ Code string }
					}
				}
			}
			var got []string
			decode(t, out, &doc)
			for _, r := range doc.Result.Runtimes {
				got = append(got, r.Status)
				if there := r.Status == "answered"; there != (r.ADSStateName == "Run") || there != (r.Error == nil) {
					t.Errorf("%+v", r)
				}
			}
			if code != c.code || strings.Join(got, " ") != c.statuses || !strings.Contains(out+stderr, c.want) {
				t.Errorf("exit %d, %q, %s%s", code, got, out, stderr)
			}
		})
	}
}

// requests returns the states that the machine was asked for.
func (m *machine) requests() []adscodec.State {
	m.mu.Lock()
	defer m.mu.Unlock()
	return slices.Clone(m.asked)
}

func (m *machine) set(change func()) {
	m.mu.Lock()
	defer m.mu.Unlock()
	change()
}

func TestSystemRestart(t *testing.T) {
	t.Parallel()
	const us = "192.0.2.40.1.1"
	m := newMachine(t, loopback(us))
	conn := []string{"-H", m.tcp, "-t", machineID.String(), "--source", us}
	restart := func(args ...string) (int, string, string) {
		t.Helper()
		return run(t, append(append([]string{"system", "restart"}, args...), conn...)...)
	}
	if code, _, stderr := restart(); code != errs.ExitUsage || len(m.requests()) != 0 || !strings.Contains(stderr, "outcome: not_sent") {
		t.Errorf("without --yes: exit %d, %v, %s", code, m.requests(), stderr)
	}
	if code, _, _ := restart("--yes", "--wait", "0s"); code != errs.ExitUsage {
		t.Errorf("exit %d", code)
	}
	if code, out, stderr := restart("--yes"); code != 0 || !strings.Contains(out, "and is in Run") {
		t.Errorf("exit %d, %s%s", code, out, stderr)
	}
	code, out, _ := restart("--yes", "--config", "--format", "json")
	var doc struct {
		Result struct {
			Device, ADSStateName, Outcome string
			RestartIndex                  int
		}
	}
	decode(t, out, &doc)
	if r := doc.Result; code != 0 || r.ADSStateName != "Config" || r.Outcome != "accepted" || r.RestartIndex != 9 || r.Device != machineID.String() {
		t.Errorf("exit %d, %+v", code, r)
	}
	if len(m.requests()) != 2 || m.requests()[1] != adscodec.StateReconfig {
		t.Errorf("asked for %v", m.requests())
	}
	m.set(func() { m.silent = true })
	if code, _, stderr := restart("--yes", "--wait", "1s"); code != errs.ExitTimeout || !strings.Contains(stderr, "outcome: unknown") || len(m.requests()) != 3 {
		t.Errorf("exit %d, %v, %s", code, m.requests(), stderr)
	}
	m.set(func() { m.system.RestartIndex, m.system.Flags = 0, 0 })
	if code, _, stderr := restart("--yes"); code != errs.ExitUnsupported || !strings.Contains(stderr, "outcome: not_sent") || len(m.requests()) != 3 {
		t.Errorf("exit %d, %v, %s", code, m.requests(), stderr)
	}
}

func TestRouteAddSecure(t *testing.T) {
	theirs, ours, other := newIdentity(t, nil, nil), newIdentity(t, nil, nil), newIdentity(t, nil, nil)
	var mu sync.Mutex
	var seen []string
	start := func(router ams.NetID, login func(secure.LoginRequest) bool) string {
		own, _, err := (&tlsFlags{cert: theirs.both}).load()
		if err != nil {
			t.Fatal(err)
		}
		s, err := server.New(ams.Addr{NetID: machineID, Port: plcPort}, server.WithTLS(secure.Server{NetID: router, Certificate: own, Login: func(_ context.Context, r secure.LoginRequest) bool {
			mu.Lock()
			defer mu.Unlock()
			seen = append(seen, r.Login.User())
			return login(r)
		}}))
		if err != nil {
			t.Fatal(err)
		}
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		go func() { _ = s.Serve(ln) }()
		t.Cleanup(func() { _ = s.Close(); <-s.Done() })
		return ln.Addr().String()
	}
	check := func(r secure.LoginRequest) bool { return r.Login.Is("admin", secret) }
	device, stranger := start(machineID, check), start(ams.NetID{192, 0, 2, 11, 1, 1}, check)
	pinned := []string{"--tls-cert", ours.both, "--tls-fingerprint", theirs.print, "--source", secureClient}
	add := func(password, address string, args ...string) (int, string, string) {
		t.Helper()
		ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
		defer cancel()
		var out, stderr bytes.Buffer
		args = append([]string{"route", "add-secure", address, "--password-file", "-", "-t", machineID.String()}, args...)
		code := runWith(ctx, args, strings.NewReader(password+"\n"), nil, &out, &stderr)
		if strings.Contains(out.String()+stderr.String(), password) {
			t.Errorf("the password is in the output: %s%s", &out, &stderr)
		}
		return code, out.String(), stderr.String()
	}
	good := append([]string{"--user", "admin", "--yes"}, pinned...)
	for name, c := range map[string]struct {
		code int
		want string
		args []string
	}{
		"no user":             {errs.ExitUsage, "--user and --target are needed", append([]string{"--yes"}, pinned...)},
		"no --yes":            {errs.ExitUsage, "add --yes", append([]string{"--user", "admin"}, pinned...)},
		"no TLS":              {errs.ExitUsage, "--tls-cert and --tls-fingerprint are needed", []string{"--user", "admin", "--yes"}},
		"a CA":                {errs.ExitUsage, "--tls-cert and --tls-fingerprint are needed", []string{"--user", "admin", "--yes", "--tls-cert", ours.both, "--tls-ca", other.cert}},
		"half a TLS setting":  {errs.ExitUsage, "--tls-cert is needed", []string{"--user", "admin", "--yes", "--tls13-only"}},
		"a target":            {errs.ExitInvalidInput, "--target", append([]string{"-t", "1.2"}, good...)},
		"a source":            {errs.ExitInvalidInput, "--source", append(append([]string{}, good...), "--source", "1.2")},
		"another certificate": {errs.ExitTransport, "outcome: not_sent", []string{"--user", "admin", "--yes", "--tls-cert", ours.both, "--tls-fingerprint", other.print, "--source", secureClient}},
	} {
		if code, _, stderr := add(secret, device, c.args...); code != c.code || !strings.Contains(stderr, c.want) || !strings.Contains(stderr, "outcome: not_sent") {
			t.Errorf("%s: exit %d, %s", name, code, stderr)
		}
	}
	if len(seen) != 0 {
		t.Errorf("logins of %v", seen)
	}
	state := append([]string{"state", "-H", device, "-t", machineID.String()}, pinned...)
	if code, _, _ := run(t, state...); code == 0 {
		t.Error("connected without a route")
	}
	if code, _, stderr := add("n0t-it", device, good...); code != errs.ExitPermission || !strings.Contains(stderr, "outcome: refused") || !strings.Contains(stderr, "the password is wrong") {
		t.Errorf("exit %d, %s", code, stderr)
	}
	if code, out, stderr := add(secret, device, good...); code != 0 || !strings.Contains(out, "accepted the login") {
		t.Errorf("exit %d, %s%s", code, out, stderr)
	}
	if code, out, stderr := run(t, state...); code != 0 {
		t.Errorf("exit %d, %s%s", code, out, stderr)
	}
	if code, _, stderr := add(secret, stranger, good...); code != errs.ExitProtocol || !strings.Contains(stderr, "outcome: accepted") {
		t.Errorf("another NetID: exit %d, %s", code, stderr)
	}
}
