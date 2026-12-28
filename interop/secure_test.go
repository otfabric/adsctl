//go:build interop

// SPDX-License-Identifier: MIT

package interop

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"math/big"
	gonet "net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// identities writes a CA, and a server and a client that it signed, to PEM files. It
// returns the directory and the fingerprints.
func identities(t *testing.T) (dir string, prints map[string]string) {
	t.Helper()
	dir, prints = t.TempDir(), map[string]string{}
	var ca *x509.Certificate
	var signer *rsa.PrivateKey
	for i, name := range []string{"ca", "server", "client", "other"} {
		key, err := rsa.GenerateKey(rand.Reader, 2048)
		if err != nil {
			t.Fatal(err)
		}
		c := &x509.Certificate{SerialNumber: big.NewInt(int64(i + 1)), Subject: pkix.Name{CommonName: name}, NotBefore: time.Now().Add(-time.Hour), NotAfter: time.Now().Add(time.Hour), KeyUsage: x509.KeyUsageDigitalSignature}
		switch name {
		case "ca":
			c.IsCA, c.BasicConstraintsValid, c.KeyUsage = true, true, x509.KeyUsageCertSign
			ca, signer = c, key
		case "server":
			c.IPAddresses = []gonet.IP{gonet.ParseIP("127.0.0.1"), gonet.ParseIP(subnet + "81")}
		default:
			c.DNSNames = []string{name}
		}
		der, err := x509.CreateCertificate(rand.Reader, c, ca, key.Public(), signer)
		if err != nil {
			t.Fatal(err)
		}
		private, err := x509.MarshalPKCS8PrivateKey(key)
		if err != nil {
			t.Fatal(err)
		}
		b := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
		if name != "ca" {
			b = append(b, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: private})...)
		}
		// The user of the images is another one, and these keys protect nothing.
		if err := os.WriteFile(filepath.Join(dir, name+".pem"), b, 0o644); err != nil {
			t.Fatal(err)
		}
		sum := sha256.Sum256(der)
		prints[name] = hex.EncodeToString(sum[:])
	}
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	return dir, prints
}

// testSecureClient runs adsctl against the .NET router of Beckhoff, which takes a CA
// and no fingerprints. adsctl can use either for the router.
func testSecureClient(t *testing.T, net string) {
	dir, prints := identities(t)
	const source, target = "192.0.2.31.1.1", "--target=192.0.2.10.1.1:25000"
	id := container(t, "--network", net, "--ip", subnet+"80", "-p", "127.0.0.1::8016", "-v", dir+":/tls:ro", image("beckhoff-dotnet"), "server", "--fixture", "types",
		"--route", source+"="+subnet+"1", "--tls-cert", "/tls/server.pem", "--tls-ca", "/tls/ca.pem")
	for deadline := time.Now().Add(30 * time.Second); docker(t, "inspect", "-f", "{{.State.Health.Status}}", id) != "healthy"; time.Sleep(200 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("the server is not healthy")
		}
	}
	bin, address := build(t, "adsctl"), docker(t, "port", id, "8016/tcp")
	with := func(tls ...string) func(string, ...string) (int, string) {
		return func(_ string, args ...string) (int, string) {
			cmd := exec.Command(bin, append(append([]string{}, args...), tls...)...)
			cmd.Env = append(os.Environ(), "ADSCTL_HOST="+address, "ADSCTL_SOURCE="+source)
			out, _ := cmd.CombinedOutput()
			return cmd.ProcessState.ExitCode(), string(out)
		}
	}
	cert := "--tls-cert=" + filepath.Join(dir, "client.pem")
	ca := with(cert, "--tls-ca="+filepath.Join(dir, "ca.pem"))
	pin := with(cert, "--tls-fingerprint="+prints["server"])
	for _, c := range []struct {
		run func(string, ...string) (int, string)
		step
	}{
		{ca, step{0, prints["server"], "", []string{"info", target}}},
		{pin, step{0, "Run", "", []string{"state", target}}},
		{ca, step{0, "wrote Types.int = 77", "", []string{"write", target, "--yes", "Types.int", "77"}}},
		{ca, step{0, "Types.int = 77 (INT)", "", []string{"read", target, "Types.int"}}},
		{pin, step{0, "Types.int = 77 (INT)", "", []string{"watch", target, "Types.int", "--count", "1", "--duration", "10s", "--compat", "dotnet-notification-length"}}},
		{with(cert, "--tls-fingerprint="+prints["other"]), step{4, "outcome: not_sent", "", []string{"write", target, "--yes", "Types.int", "1"}}},
		{with(cert, "--tls-ca="+filepath.Join(dir, "ca.pem"), "--tls-name=plc.example"), step{4, "not trusted", "", []string{"state", target}}},
		{ca, step{0, "Types.int = 77 (INT)", "", []string{"read", target, "Types.int"}}},
	} {
		answers(t, ca, target)
		c.check(t, c.run)
	}
}

// reply is the document of a reference client.
type reply struct {
	Operation string
	OK        bool
	Result    struct{ Data string }
	Error     *struct{ Code, Message string }
}

// client runs a reference client, and returns its exit code and its document. Without a
// valid one the client did not run as it should, which says nothing about adsctl.
func client(t *testing.T, op string, args ...string) (int, reply) {
	t.Helper()
	cmd := exec.Command("docker", append([]string{"run", "--rm"}, args...)...)
	var out, errOut bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errOut
	err := cmd.Run()
	if exit := (*exec.ExitError)(nil); err != nil && !errors.As(err, &exit) {
		t.Fatal(err)
	}
	var r reply
	code := cmd.ProcessState.ExitCode()
	if err := json.Unmarshal(out.Bytes(), &r); err != nil || r.Operation != op || r.OK != (code == 0) || r.OK != (r.Error == nil) {
		t.Fatalf("no valid answer of the client: exit %d, %v\n%s%s", code, err, &out, &errOut)
	}
	return code, r
}

type event struct{ Event, Remote, Reason string }

// events returns those of adsctl serve about one client.
func events(t *testing.T, id, address string) (list []event) {
	t.Helper()
	for line := range strings.Lines(docker(t, "logs", id)) {
		var doc struct {
			Type   string
			Record event
		}
		if err := json.Unmarshal([]byte(line), &doc); err != nil {
			t.Fatalf("%v: %s", err, line)
		}
		if doc.Type == "event" && strings.HasPrefix(doc.Record.Remote, address+":") {
			list = append(list, doc.Record)
		}
	}
	return list
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(15 * time.Second); !ok(); time.Sleep(100 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("timeout: ", what)
		}
	}
}

// testSecureServer runs the clients that have Secure ADS against adsctl serve: Beckhoff's
// .NET router and AdsLib, with a CA and with fingerprints.
func testSecureServer(t *testing.T, net string) {
	dir, prints := identities(t)
	bin := build(t, "adsctl", "GOOS=linux", "GOARCH="+docker(t, "image", "inspect", "-f", "{{.Architecture}}", image("adslib")))
	if err := os.Chmod(filepath.Dir(bin), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []struct{ name, client, trust, refusal string }{
		{"CA", "client", "--tls-ca=/tls/ca.pem", "the certificate does not match the host name"},
		{"fingerprint", prints["client"], "--tls-fingerprint=" + prints["server"], "the certificate is not trusted: it has the fingerprint " + prints["other"]},
	} {
		t.Run(mode.name, func(t *testing.T) {
			args := []string{"--network", net, "--ip", subnet + "81", "-v", filepath.Dir(bin) + ":/srv:ro", "-v", dir + ":/tls:ro", "--entrypoint", "/srv/adsctl", "--no-healthcheck", image("adslib"),
				"serve", "--format=json", "--listen", ":8016", "--address", "192.0.2.10.1.1:851", "--symbol", "Main.x:DINT:rw=7", "--tls-cert", "/tls/server.pem"}
			if mode.name == "CA" {
				args = append(args, mode.trust)
			}
			clients := []string{"beckhoff-dotnet", "adslib"}
			for i := range clients {
				netID := fmt.Sprintf("192.0.2.%d.1.1", 82+i)
				args = append(args, "--route", fmt.Sprintf("%s=%s%d", netID, subnet, 82+i), "--tls-peer", netID+"="+mode.client)
			}
			id := container(t, args...)
			eventually(t, "adsctl serve listens", func() bool { return strings.Contains(docker(t, "logs", id), `"type":"listening"`) })
			for i, adapter := range clients {
				address := fmt.Sprintf("%s%d", subnet, 82+i)
				run := func(cert, op string, flags ...string) (int, reply) {
					t.Helper()
					return client(t, op, append([]string{"--network", net, "--ip", address, "-v", dir + ":/tls:ro", image(adapter), "client", op,
						"--host", subnet + "81", "--target-netid", "192.0.2.10.1.1", "--target-port", "851", "--local-netid", fmt.Sprintf("192.0.2.%d.1.1", 82+i),
						"--tls-cert", "/tls/" + cert + ".pem", strings.Split(mode.trust, "=")[0], strings.Split(mode.trust, "=")[1]}, flags...)...)
				}
				data := fmt.Sprintf("%02x020304", i+1)
				if code, r := run("client", "write", "--symbol", "Main.x", "--data", data); code != 0 || !r.OK {
					t.Errorf("%s writes: exit %d, %+v", adapter, code, r)
				}
				before := 0
				eventually(t, "the connection of the first client is closed", func() bool {
					all := events(t, id, address)
					before = len(all)
					return before > 0 && all[before-1].Event == "ConnectionClosed"
				})
				code, r := run("other", "write", "--symbol", "Main.x", "--data", "ffffffff")
				// 1, 4 and 5 are an error of ADS, a lost connection and a timeout: the libraries
				// report a refusal in different ways. Why it was one, the server says.
				if r.OK || r.Error == nil || !slices.Contains([]int{1, 4, 5}, code) {
					t.Errorf("%s with the certificate of another: exit %d, %+v", adapter, code, r)
				}
				refused := false
				eventually(t, "the server refuses the certificate", func() bool {
					for _, e := range events(t, id, address)[before:] {
						if e.Event != "ConnectionRefused" && e.Event != "ConnectionClosed" {
							t.Fatalf("%s with the certificate of another: %+v", adapter, e)
						}
						refused = refused || e.Event == "ConnectionRefused" && strings.Contains(e.Reason, mode.refusal)
					}
					return refused
				})
				if code, r := run("client", "read", "--symbol", "Main.x", "--length", "4"); code != 0 || !r.OK || r.Result.Data != data {
					t.Errorf("%s reads, want %s: exit %d, %+v", adapter, data, code, r)
				}
			}
		})
	}
}
