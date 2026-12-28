// SPDX-License-Identifier: MIT

package e2e

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"math/big"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/otfabric/go-ads/secure"
)

// identity is a self-signed certificate with its key in one file.
type identity struct{ file, print string }

func newIdentity(t *testing.T) identity {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	c := &x509.Certificate{SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: "adsctl"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
	der, err := x509.CreateCertificate(rand.Reader, c, c, key.Public(), key)
	if err != nil {
		t.Fatal(err)
	}
	private, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	leaf, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	i := identity{filepath.Join(t.TempDir(), "both.pem"), secure.FingerprintOf(leaf).String()}
	both := append(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: private})...)
	if err := os.WriteFile(i.file, both, 0o600); err != nil {
		t.Fatal(err)
	}
	return i
}

// Three processes in a row: adsctl, a router that forwards, and a device with
// Secure ADS. Every value is read at the device itself, over TLS, and not
// through the router that carried the write.
func TestSecureAndForwarded(t *testing.T) {
	const (
		device   = "192.0.2.1.1.1"
		gate     = "192.0.2.8.1.1" // the router, as the device knows it
		direct   = "192.0.2.30.1.1"
		operator = "192.0.2.20.1.1"
		observer = "192.0.2.21.1.1"
	)
	ours, theirs, of, other := newIdentity(t), newIdentity(t), newIdentity(t), newIdentity(t)
	plc := serve(t, "--address", device+":851", "--route", direct+"=127.0.0.1", "--route", gate+"=127.0.0.1", "--symbol", "Main.x:INT:rw=5", "--tls-cert", theirs.file,
		"--tls-peer", direct+"="+ours.print, "--tls-peer", gate+"="+of.print)
	config := filepath.Join(t.TempDir(), "router.json")
	if err := os.WriteFile(config, []byte(`{"forward": [{"target": "`+device+`", "address": "`+plc.address+`", "source": "`+gate+`", "wait": "5s",
		"tls": {"cert": "`+filepath.ToSlash(of.file)+`", "fingerprints": ["`+theirs.print+`"]},
		"rules": [{"clients": ["`+operator+`"], "ports": [851], "access": "full"},
			{"clients": ["`+observer+`"], "ports": [851], "access": "observe", "groups": ["0x4020"]}]}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	router := serve(t, "--route", operator+"=127.0.0.1", "--route", observer+"=127.0.0.1", "--config", config)

	overTLS := []string{"-H", plc.address, "-t", device, "--source", direct, "--tls-cert", ours.file, "--tls-fingerprint", theirs.print}
	through := func(source string) []string { return []string{"-H", router.address, "-t", device, "--source", source} }
	atDevice := func(want string) {
		t.Helper()
		if code, out, stderr := run(t, append([]string{"read", "Main.x"}, overTLS...)...); code != 0 || out != "Main.x = "+want+" (INT)\n" || stderr != "" {
			t.Errorf("the device has %q (exit %d, stderr %q), want %s", out, code, stderr, want)
		}
	}
	atDevice("5")
	if code, out, stderr := run(t, append([]string{"write", "Main.x", "6", "--yes"}, overTLS...)...); code != 0 || out != "wrote Main.x = 6 (INT)\n" || strings.Contains(stderr, "error") {
		t.Errorf("write over TLS: exit %d, %q, stderr %q", code, out, stderr)
	}
	if code, out, stderr := run(t, append([]string{"watch", "Main.x", "--count", "1"}, overTLS...)...); code != 0 || !strings.HasSuffix(out, " Main.x = 6 (INT)\n") || !strings.HasPrefix(stderr, "1 samples, 0 lost") {
		t.Errorf("watch over TLS: exit %d, %q, stderr %q", code, out, stderr)
	}
	// Another certificate than the one that was named: nothing is sent, also not in clear.
	wrong := append(slices.Clone(overTLS[:len(overTLS)-1]), other.print)
	if code, e := runJSON(t, append([]string{"write", "Main.x", "9", "--yes"}, wrong...)...); code != 4 || e.Kind != "transport" || e.Code != "tls_untrusted" || e.Outcome != "not_sent" {
		t.Errorf("another fingerprint: exit %d, %+v", code, e)
	}
	if code, e := runJSON(t, "write", "Main.x", "9", "--yes", "-H", plc.address, "-t", device, "--source", direct); code != 4 || e.Kind != "transport" || e.Code != "connection_lost" || e.Outcome != "not_sent" {
		t.Errorf("without TLS: exit %d, %+v", code, e)
	}
	atDevice("6")

	// Through the router, which speaks TLS to the device.
	if code, out, stderr := run(t, append([]string{"read", "Main.x"}, through(observer)...)...); code != 0 || out != "Main.x = 6 (INT)\n" || stderr != "" {
		t.Errorf("read through the router: exit %d, %q, stderr %q", code, out, stderr)
	}
	if code, e := runJSON(t, append([]string{"write", "Main.x", "8", "--yes"}, through(observer)...)...); code != 9 || e.Kind != "permission" || e.Code != "access_denied" || e.Outcome != "refused" || e.ADSError != 0x723 {
		t.Errorf("write of one who may only observe: exit %d, %+v", code, e)
	}
	atDevice("6")
	if code, out, stderr := run(t, append([]string{"write", "Main.x", "7", "--yes"}, through(operator)...)...); code != 0 || out != "wrote Main.x = 7 (INT)\n" || strings.Contains(stderr, "error") {
		t.Errorf("write through the router: exit %d, %q, stderr %q", code, out, stderr)
	}
	atDevice("7")
	if code, e := runJSON(t, append([]string{"state"}, through("192.0.2.99.1.1")...)...); code != 4 || e.Kind != "transport" || e.Code != "connection_lost" {
		t.Errorf("a client without a route: exit %d, %+v", code, e)
	}

	if runtime.GOOS == "windows" {
		return // no SIGINT for another process
	}
	count := func(s *simulator) map[string]int {
		n := map[string]int{}
		_, all := s.stop()
		for _, e := range all {
			n[e.Event]++
		}
		return n
	}
	// The router first, so that the device still sees its connection end.
	if n := count(router); n["ForwardRefused"] != 1 || n["DeviceConnected"] == 0 || n["ConnectionAccepted"] != n["ConnectionClosed"] {
		t.Errorf("events of the router: %v", n)
	}
	// Two writes arrived, and two connections were refused: the wrong certificate and no TLS.
	if n := count(plc); n["ChangeDone"] != 2 || n["ChangeRefused"] != 0 || n["ConnectionRefused"] != 2 {
		t.Errorf("events of the device: %v", n)
	}
}
