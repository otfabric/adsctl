// SPDX-License-Identifier: MIT

package cmd

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"math/big"
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/otfabric/go-ads/secure"
)

// identity is a certificate with its key, in files.
type identity struct {
	cert, key, both string // files
	print           string
	leaf            *x509.Certificate
	signer          *ecdsa.PrivateKey
}

// newIdentity makes a certificate that ca signed, or itself when that is nil.
func newIdentity(t *testing.T, ca *identity, change func(*x509.Certificate)) identity {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	c := &x509.Certificate{SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: "adsctl"}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour)}
	if change != nil {
		change(c)
	}
	parent, by := c, key
	if ca != nil {
		parent, by = ca.leaf, ca.signer
	}
	der, err := x509.CreateCertificate(rand.Reader, c, parent, key.Public(), by)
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
	dir := t.TempDir()
	i := identity{filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem"), filepath.Join(dir, "both.pem"), secure.FingerprintOf(leaf).String(), leaf, key}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	keyPEM := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: private})
	for name, b := range map[string][]byte{i.cert: certPEM, i.key: keyPEM, i.both: append(certPEM[:len(certPEM):len(certPEM)], keyPEM...)} {
		if err := os.WriteFile(name, b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return i
}

const secureClient = "192.0.2.30.1.1"

// Every command goes through the same connection, so a few of them show that TLS is used.
func TestSecureADS(t *testing.T) {
	ca := newIdentity(t, nil, func(c *x509.Certificate) {
		c.IsCA, c.BasicConstraintsValid, c.KeyUsage = true, true, x509.KeyUsageCertSign
	})
	ours, theirs, other := newIdentity(t, nil, nil), newIdentity(t, nil, nil), newIdentity(t, nil, nil)
	named := func(common string, ips ...net.IP) identity {
		return newIdentity(t, &ca, func(c *x509.Certificate) { c.Subject.CommonName, c.IPAddresses = common, ips })
	}
	signedServer, signedClient, legacyClient := named("plc", net.IPv4(127, 0, 0, 1)), newIdentity(t, &ca, func(c *x509.Certificate) { c.DNSNames = []string{"hmi"} }), named("hmi")
	base := []string{"--route", secureClient + "=127.0.0.1", "--symbol", "Main.x:INT:rw=5"}
	pinned, end := serve(t, append(base, "--tls-cert", theirs.both, "--tls-peer", secureClient+"="+other.print, "--tls-peer", secureClient+"="+ours.print, "--tls13-only")...)
	signed, _ := serve(t, append(base, "--tls-cert", signedServer.cert, "--tls-key", signedServer.key, "--tls-ca", ca.cert, "--tls-peer", secureClient+"=hmi")...)
	legacy, _ := serve(t, append(base, "--tls-cert", signedServer.both, "--tls-ca", ca.cert, "--tls-peer", secureClient+"=hmi", "--tls-allow-legacy-common-name")...)
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	closed := ln.Addr().String()
	_ = ln.Close()
	pins := []string{"--tls-cert", ours.cert, "--tls-key", ours.key, "--tls-fingerprint", theirs.print}
	roots := []string{"--tls-cert", signedClient.both, "--tls-ca", ca.cert}
	for name, c := range map[string]struct {
		code    int
		want    string
		address string
		tls     []string
		args    []string
	}{
		"read":               {0, "Main.x = ", pinned, pins, []string{"read", "Main.x"}},
		"write":              {0, "wrote Main.x = 5", pinned, pins, []string{"write", "Main.x", "5", "--yes"}},
		"watch":              {0, "Main.x = ", pinned, pins, []string{"watch", "Main.x", "--count", "1"}},
		"watch, reconnect":   {0, "Main.x = ", pinned, pins, []string{"watch", "Main.x", "--count", "1", "--reconnect"}},
		"info":               {0, theirs.print, pinned, pins, []string{"info"}},
		"TLS version":        {0, "TLS 1.3", pinned, pins, []string{"info"}},
		"one of two pins":    {0, "Run", pinned, append(pins, "--tls-fingerprint", other.print), []string{"state"}},
		"CA":                 {0, "Run", signed, roots, []string{"state"}},
		"CA with the name":   {0, "Run", signed, append(roots, "--tls-name", "127.0.0.1", "--tls13-only"), []string{"state"}},
		"common name":        {0, "Run", legacy, []string{"--tls-cert", legacyClient.both, "--tls-ca", ca.cert}, []string{"state"}},
		"another router":     {4, "outcome: not_sent", pinned, []string{"--tls-cert", ours.both, "--tls-fingerprint", other.print}, []string{"write", "Main.x", "9", "--yes"}},
		"tells what to do":   {4, "hint: compare --tls-fingerprint", pinned, []string{"--tls-cert", ours.both, "--tls-fingerprint", other.print}, []string{"state"}},
		"another name":       {4, "not trusted", signed, append(roots, "--tls-name", "plc.example"), []string{"state"}},
		"unknown to them":    {9, "hint: the router has to trust", pinned, []string{"--tls-cert", signedClient.both, "--tls-fingerprint", theirs.print}, []string{"state"}},
		"common name is off": {9, "refused", signed, []string{"--tls-cert", legacyClient.both, "--tls-ca", ca.cert}, []string{"state"}},
		"nothing there":      {4, "hint: no Secure ADS connection", closed, pins, []string{"state"}},
		"no TLS":             {4, "error:", pinned, nil, []string{"state"}},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			conn := []string{"-H", c.address, "-t", "127.0.0.1.1.1", "--source", secureClient}
			code, out, stderr := run(t, append(append(append([]string{}, c.args...), conn...), c.tls...)...)
			if code != c.code || !strings.Contains(out+stderr, c.want) {
				t.Errorf("exit %d, %s%s; want %d with %q", code, out, stderr, c.code, c.want)
			}
		})
	}
	t.Run("JSON and environment", func(t *testing.T) {
		t.Setenv("ADSCTL_TLS_CERT", ours.cert)
		t.Setenv("ADSCTL_TLS_KEY", ours.key)
		t.Setenv("ADSCTL_TLS_FINGERPRINT", other.print+","+theirs.print)
		code, out, stderr := run(t, "info", "--format=json", "-H", pinned, "-t", "127.0.0.1.1.1", "--source", secureClient)
		var doc struct{ Result struct{ TLS *tlsInfo } }
		if err := json.Unmarshal([]byte(out), &doc); err != nil || code != 0 || doc.Result.TLS == nil {
			t.Fatalf("exit %d, %v, %s%s", code, err, out, stderr)
		}
		if got := doc.Result.TLS; got.Version != "TLS 1.3" || got.CipherSuite == "" || got.Fingerprint != theirs.print || got.RouterNetID != "127.0.0.1.1.1" {
			t.Errorf("%+v", got)
		}
	})
	t.Cleanup(func() {
		if out := end(); !strings.Contains(out, `"ConnectionRefused"`) || !strings.Contains(out, "the certificate is not trusted") {
			t.Error(out)
		}
	})
}

// Without TLS there is none of it in the output, and nothing that is said about TLS is
// ignored: adsctl does not go on without it.
func TestSecureFlags(t *testing.T) {
	_, address := plc(t)
	conn := []string{"-H", address, "-t", "127.0.0.1.1.1"}
	if _, out, _ := run(t, append(conn, "info", "--format=json")...); strings.Contains(out, "tls") {
		t.Error(out)
	}
	own := newIdentity(t, nil, nil)
	dir := t.TempDir()
	empty, large, missing := filepath.Join(dir, "empty.pem"), filepath.Join(dir, "large.pem"), filepath.Join(dir, "none.pem")
	for name, size := range map[string]int{empty: 0, large: maxPEM + 1} {
		if err := os.WriteFile(name, make([]byte, size), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	cert := []string{"--tls-cert", own.both}
	for _, c := range []struct {
		code int
		want string
		args []string
	}{
		{2, "--tls-cert is needed", []string{"--tls-key", own.key}},
		{2, "--tls-cert is needed", []string{"--tls-ca", own.cert}},
		{2, "--tls-cert is needed", []string{"--tls-fingerprint", own.print}},
		{2, "--tls-cert is needed", []string{"--tls-name", "plc"}},
		{2, "--tls-cert is needed", []string{"--tls13-only"}},
		{2, "--tls-cert is needed", []string{"--tls-allow-legacy-common-name"}},
		{2, "either --tls-fingerprint or --tls-ca", cert},
		{2, "either --tls-fingerprint or --tls-ca", append(cert, "--tls-ca", own.cert, "--tls-fingerprint", own.print)},
		{2, "are for --tls-ca", append(cert, "--tls-fingerprint", own.print, "--tls-name", "plc")},
		{3, "64 hex digits", append(cert, "--tls-fingerprint", "12")},
		{3, "--tls-cert", []string{"--tls-cert", missing, "--tls-fingerprint", own.print}},
		{3, "--tls-cert", []string{"--tls-cert", dir, "--tls-fingerprint", own.print}},
		{3, "more than", []string{"--tls-cert", large, "--tls-fingerprint", own.print}},
		{3, "rather than a key", []string{"--tls-cert", own.cert, "--tls-fingerprint", own.print}},
		{3, "--tls-key", append(cert, "--tls-key", missing, "--tls-fingerprint", own.print)},
		{3, "--tls-ca", append(cert, "--tls-ca", missing)},
		{3, "no certificate in it", append(cert, "--tls-ca", empty)},
	} {
		code, out, stderr := run(t, append(append([]string{"write", "Main.state", "0", "--yes"}, conn...), c.args...)...)
		if code != c.code || !strings.Contains(stderr, c.want) || !strings.Contains(stderr, "not_sent") {
			t.Errorf("%v: exit %d, %s%s; want %d with %q", c.args, code, out, stderr, c.code, c.want)
		}
	}
	peer := []string{"--tls-peer", "192.0.2.30.1.1=" + own.print}
	noAddress, noSecond := filepath.Join(dir, "device.json"), filepath.Join(dir, "second.json")
	for name, text := range map[string]string{noAddress: `{"devices": [{"name": "a"}]}`, noSecond: `{"devices": [{"address": "192.0.2.1.1.1"}, {"name": "b"}]}`} {
		if err := os.WriteFile(name, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, c := range []struct {
		code int
		want string
		args []string
	}{
		{2, "--tls-cert is needed", peer},
		{2, "--tls-cert is needed", []string{"--tls13-only"}},
		{2, "--tls-peer", cert},
		{2, "is for --tls-ca", append(append(cert, peer...), "--tls-allow-legacy-common-name")},
		{3, "--tls-peer", append(cert, "--tls-peer", "x="+own.print)},
		{3, "64 hex digits", append(cert, "--tls-peer", "192.0.2.30.1.1=plc")},
		{3, "--tls-ca", append(append(cert, peer...), "--tls-ca", missing)},
		{3, "it needs a Net ID", append(cert, "--tls-ca", own.cert, "--tls-peer", "192.0.2.30.1.1")},
		{3, "invalid address", append(append(cert, peer...), "--address", "x")},
		{3, "device 1 of the file has no address", append(append(cert, peer...), "--config", noAddress)},
		{3, "device 2 of the file has no address", append(append(cert, peer...), "--config", noSecond)},
	} {
		code, out, stderr := run(t, append([]string{"serve", "--listen", "127.0.0.1:0", "--insecure-allow-any-client"}, c.args...)...)
		if code != c.code || !strings.Contains(stderr, c.want) {
			t.Errorf("serve %v: exit %d, %s%s; want %d with %q", c.args, code, out, stderr, c.code, c.want)
		}
	}
}

// The simulator tells its fingerprint, and has the port of Secure ADS by default.
func TestSecureServe(t *testing.T) {
	own := newIdentity(t, nil, nil)
	args := []string{"serve", "--insecure-allow-any-client", "--tls-cert", own.both, "--tls-peer", "192.0.2.30.1.1=" + own.print}
	for _, c := range []struct {
		want string
		args []string
	}{
		{"Secure ADS with the certificate " + own.print, []string{"--listen", "127.0.0.1:0"}},
		{`"fingerprint":"` + own.print + `"`, []string{"--listen", "127.0.0.1:0", "--format=json"}},
		{"127.0.0.1:8016", nil}, // also in the error when something else has it
	} {
		if _, out, stderr := runFor(t, 300*time.Millisecond, append(args, c.args...)...); !strings.Contains(out+stderr, c.want) {
			t.Errorf("%v: %s%s, want %s", c.args, out, stderr, c.want)
		}
	}
}
