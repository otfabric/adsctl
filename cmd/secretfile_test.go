// SPDX-License-Identifier: MIT

package cmd

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/eclipse/paho.mqtt.golang/packets"

	"github.com/otfabric/go-ads/ams"
	"github.com/otfabric/go-ads/secure"
	"github.com/otfabric/go-ads/server"

	"github.com/otfabric/adsctl/internal/errs"
)

// writtenFile makes a file with a text and returns its name.
func writtenFile(t *testing.T, text string) string {
	t.Helper()
	name := filepath.Join(t.TempDir(), "file")
	if err := os.WriteFile(name, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return name
}

// The password of a route from a file: by the flag, by the variable, the flag
// before the variable. What cannot be read sends nothing, and no message, log
// or result has the password.
func TestPasswordFile(t *testing.T) {
	b := newBox(t)
	good, wrong := writtenFile(t, secret+"\nnot this line\n"), writtenFile(t, "wr0ng-pw\n")
	empty, long := writtenFile(t, ""), writtenFile(t, strings.Repeat("y", maxPassword+1))
	missing := filepath.Join(t.TempDir(), "none")
	nobody := &fakeTerminal{read: func() (string, error) { t.Error("the terminal was asked"); return "", nil }}
	for _, c := range []struct {
		name     string
		exit     int
		code     string // of the error
		outcome  string
		sent     int32
		variable string // ADSCTL_PASSWORD_FILE
		args     []string
		text     string // in the message
	}{
		{"the flag", 0, "", "accepted", 1, "", []string{"--password-file", good}, ""},
		{"the variable", 0, "", "accepted", 1, good, nil, ""},
		{"the flag before the variable", 0, "", "accepted", 1, missing, []string{"--password-file", good}, ""},
		{"the flag, and not the variable", 3, "invalid_value", "not_sent", 0, good, []string{"--password-file", missing}, "--password-file: open " + missing},
		{"a variable without its file", 3, "invalid_value", "not_sent", 0, missing, nil, "ADSCTL_PASSWORD_FILE: open " + missing},
		{"an empty file", 3, "invalid_value", "not_sent", 0, "", []string{"--password-file", empty}, "--password-file " + empty + ": no password"},
		{"a long line", 3, "invalid_value", "not_sent", 0, long, nil, "ADSCTL_PASSWORD_FILE " + long + ": no password"},
		{"another password", 9, "login_refused", "refused", 1, "", []string{"--password-file", wrong}, ""},
		{"both flags", 2, "usage", "not_sent", 0, "", []string{"--password-file", good, "--password-stdin"}, "are two places for the password"},
	} {
		t.Run(c.name, func(t *testing.T) {
			t.Setenv("ADSCTL_PASSWORD_FILE", c.variable)
			for _, format := range []string{"json", "text"} {
				b.requests.Store(0)
				var out, errOut bytes.Buffer
				args := append([]string{"route", "add-with-password", b.udp, "--user", "admin", "--yes", "--" + optIn, "-v", "--format", format}, c.args...)
				// Neither stdin nor the terminal is used when a file is named.
				exit := runWith(t.Context(), args, strings.NewReader("from-stdin\n"), nobody, &out, &errOut)
				all := out.String() + errOut.String()
				if exit != c.exit || !strings.Contains(all, c.text) {
					t.Fatalf("exit %d, want %d with %q: %q, %q", exit, c.exit, c.text, &out, &errOut)
				}
				for _, never := range []string{secret, "wr0ng-pw", "not this line", "from-stdin", "yyyy", "Password of"} {
					if strings.Contains(all, never) {
						t.Errorf("%q is in the output: %s", never, all)
					}
				}
				if n := b.requests.Load(); n != c.sent {
					t.Errorf("%d requests, want %d", n, c.sent)
				}
				if format == "text" {
					if c.exit != 0 && !strings.Contains(errOut.String(), "outcome: "+c.outcome) {
						t.Errorf("%q", &errOut)
					}
					continue
				}
				var doc struct {
					failure
					Result struct{ Outcome string }
				}
				decode(t, out.String(), &doc)
				if doc.Error.Code != c.code || doc.Error.Outcome+doc.Result.Outcome != c.outcome {
					t.Errorf("%s", &out)
				}
			}
		})
	}
}

// The same file for the login of route add-secure, which the router checks.
func TestPasswordFileSecure(t *testing.T) {
	theirs, ours := newIdentity(t, nil, nil), newIdentity(t, nil, nil)
	own, _, err := (&tlsFlags{cert: theirs.both}).load()
	if err != nil {
		t.Fatal(err)
	}
	logins := make(chan bool, 10)
	s, err := server.New(ams.Addr{NetID: machineID, Port: plcPort}, server.WithTLS(secure.Server{NetID: machineID, Certificate: own, Login: func(_ context.Context, r secure.LoginRequest) bool {
		ok := r.Login.Is("admin", secret)
		logins <- ok
		return ok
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
	args := []string{"route", "add-secure", ln.Addr().String(), "-t", machineID.String(), "--user", "admin", "--yes", "-v",
		"--tls-cert", ours.both, "--tls-fingerprint", theirs.print, "--source", secureClient}
	add := func(want int, text string, more ...string) {
		t.Helper()
		code, out, stderr := run(t, append(args, more...)...)
		if all := out + stderr; code != want || !strings.Contains(all, text) || strings.Contains(all, secret) || strings.Contains(all, "wr0ng-pw") {
			t.Errorf("%v: exit %d, want %d with %q: %s", more, code, want, text, all)
		}
	}
	add(errs.ExitUsage, "use --password-file, with - for stdin") // the tests have no terminal
	add(errs.ExitPermission, "outcome: refused", "--password-file", writtenFile(t, "wr0ng-pw\n"))
	if ok := <-logins; ok {
		t.Error("the router took another password")
	}
	// --password-stdin is --password-file -, and stdin wins over the variable.
	t.Setenv("ADSCTL_PASSWORD_FILE", writtenFile(t, secret))
	var out, stderr bytes.Buffer
	if code := runWith(t.Context(), append(args, "--password-stdin"), strings.NewReader("wr0ng-pw\n"), nil, &out, &stderr); code != errs.ExitPermission || strings.Contains(out.String()+stderr.String(), "wr0ng-pw") {
		t.Errorf("exit %d, %s%s", code, &out, &stderr)
	}
	if ok := <-logins; ok {
		t.Error("the router took another password")
	}
	add(errs.ExitOK, "accepted the login")
	if ok := <-logins; !ok || len(logins) != 0 {
		t.Errorf("the router got the password of the file: %v, and %d more logins", ok, len(logins))
	}
	if code, _, stderr := run(t, "state", "-H", ln.Addr().String(), "-t", machineID.String(), "--tls-cert", ours.both, "--tls-fingerprint", theirs.print, "--source", secureClient); code != errs.ExitOK {
		t.Errorf("no route after the login: exit %d, %s", code, stderr)
	}
}

// The files and the login for a broker from variables: the broker gets the
// user and the password of the file, a flag wins over its variable, and an
// error names the variable and never the password.
func TestMQTTVariablesForFiles(t *testing.T) {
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
	b.login = func(p *packets.ConnectPacket) byte {
		if p.Username != "line" || string(p.Password) != secret {
			return packets.ErrRefusedBadUsernameOrPassword
		}
		return packets.Accepted
	}
	password, wrong := writtenFile(t, secret+"\n"), writtenFile(t, "wr0ng-pw\n")
	place := []string{"--mqtt", b.ln.Addr().String(), "--mqtt-network", "Line1"}
	// The simulator has no variables: its flags name everything.
	serveWith(t, append([]string{"--address", mqttDevice + ":851", "--mqtt-peer", mqttClient, "--symbol", "Main.x:INT=7",
		"--mqtt-ca", ca.cert, "--mqtt-cert", own.both, "--mqtt-user", "line", "--mqtt-password-file", password}, place...)...)

	t.Setenv("ADSCTL_MQTT", b.ln.Addr().String())
	t.Setenv("ADSCTL_MQTT_NETWORK", "Line1")
	t.Setenv("ADSCTL_MQTT_CA", ca.cert)
	t.Setenv("ADSCTL_MQTT_CERT", own.cert)
	t.Setenv("ADSCTL_MQTT_KEY", own.key)
	t.Setenv("ADSCTL_MQTT_USER", "line")
	t.Setenv("ADSCTL_MQTT_PASSWORD_FILE", password)
	read := []string{"read", "Main.x", "--source", mqttClient, "-t", mqttDevice, "-v"}
	try := func(want int, text string, more ...string) {
		t.Helper()
		code, out, stderr := run(t, append(append([]string{}, read...), more...)...)
		if all := out + stderr; code != want || !strings.Contains(all, text) || strings.Contains(all, secret) || strings.Contains(all, "wr0ng-pw") {
			t.Errorf("%v: exit %d, want %d with %q: %s", more, code, want, text, all)
		}
	}
	try(errs.ExitOK, "Main.x = 7 (INT)\n")
	b.mu.Lock()
	last := b.logins[len(b.logins)-1]
	b.mu.Unlock()
	if last.Username != "line" || string(last.Password) != secret {
		t.Errorf("the broker got the user %q and another password than that of the file", last.Username)
	}
	// A flag wins over its variable.
	try(errs.ExitPermission, "hint: the MQTT broker does not accept --mqtt-user", "--mqtt-password-file", wrong)
	try(errs.ExitPermission, "hint: the MQTT broker does not accept --mqtt-user", "--mqtt-user", "nobody")
	try(errs.ExitTransport, "hint: compare --mqtt-ca", "--mqtt-ca", other.cert)
	try(errs.ExitInvalidInput, "ADSCTL_MQTT_CERT "+own.cert+": tls: private key does not match", "--mqtt-key", other.key)
	try(errs.ExitOK, "Main.x = 7 (INT)\n", "--mqtt-cert", own.both, "--mqtt-key", own.key)
	// --host is another way to a device: the variables for a broker do not count then.
	try(errs.ExitTransport, "no TCP connection to the AMS router", "-H", "127.0.0.1:1")
	try(errs.ExitUsage, "--mqtt-insecure-plain has no TLS", "--mqtt-insecure-plain")

	// An error names the variable that has the wrong value.
	for variable, c := range map[string]struct {
		value string
		code  int
		text  string
	}{
		"ADSCTL_MQTT_CA":            {"/nowhere", errs.ExitInvalidInput, "ADSCTL_MQTT_CA: open /nowhere"},
		"ADSCTL_MQTT_CERT":          {"/nowhere", errs.ExitInvalidInput, "ADSCTL_MQTT_CERT: open /nowhere"},
		"ADSCTL_MQTT_KEY":           {"/nowhere", errs.ExitInvalidInput, "ADSCTL_MQTT_KEY: open /nowhere"},
		"ADSCTL_MQTT_PASSWORD_FILE": {"/nowhere", errs.ExitInvalidInput, "ADSCTL_MQTT_PASSWORD_FILE: open /nowhere"},
		"ADSCTL_MQTT_USER":          {"", errs.ExitUsage, "a login needs --mqtt-user and --mqtt-password-file, or their variables"},
	} {
		t.Run(variable, func(t *testing.T) {
			t.Setenv(variable, c.value)
			try(c.code, c.text)
		})
	}
	t.Run("a key without a certificate", func(t *testing.T) {
		t.Setenv("ADSCTL_MQTT_CERT", "")
		try(errs.ExitUsage, "ADSCTL_MQTT_KEY needs --mqtt-cert")
	})
	t.Run("a wrong password in the file of the variable", func(t *testing.T) {
		t.Setenv("ADSCTL_MQTT_PASSWORD_FILE", wrong)
		try(errs.ExitPermission, `"code": "broker_refused"`, "--format", "json")
	})
}

// The most that a password can have does not count the end of its line.
func TestPasswordLineLength(t *testing.T) {
	longest := strings.Repeat("y", maxPassword)
	for _, end := range []string{"", "\n", "\r\n", "\nnot this line\n"} {
		if got, err := (&app{in: strings.NewReader(longest + end)}).passwordLine(); err != nil || got != longest {
			t.Errorf("%q: %d bytes, %v", end, len(got), err)
		}
		if got, err := (&app{in: strings.NewReader(longest + "y" + end)}).passwordLine(); err == nil || got != "" {
			t.Errorf("one more, %q: %d bytes, %v", end, len(got), err)
		}
		if got, err := readPassword("--password-file", writtenFile(t, longest+end)); err != nil || got != longest {
			t.Errorf("a file, %q: %d bytes, %v", end, len(got), err)
		}
	}
}
