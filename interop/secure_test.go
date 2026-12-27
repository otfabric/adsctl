//go:build interop

// SPDX-License-Identifier: MIT

package interop

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"math/big"
	gonet "net"
	"os"
	"os/exec"
	"path/filepath"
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

// testSecureServer runs the clients that have Secure ADS against adsctl serve: Beckhoff's
// .NET router and AdsLib, with a CA and with fingerprints.
func testSecureServer(t *testing.T, net string) {
	dir, prints := identities(t)
	bin := build(t, "adsctl", "GOOS=linux", "GOARCH="+docker(t, "image", "inspect", "-f", "{{.Architecture}}", image("adslib")))
	if err := os.Chmod(filepath.Dir(bin), 0o755); err != nil {
		t.Fatal(err)
	}
	for _, mode := range []struct{ name, client, trust string }{
		{"CA", "client", "--tls-ca=/tls/ca.pem"}, {"fingerprint", prints["client"], "--tls-fingerprint=" + prints["server"]},
	} {
		t.Run(mode.name, func(t *testing.T) {
			args := []string{"--network", net, "--ip", subnet + "81", "-v", filepath.Dir(bin) + ":/srv:ro", "-v", dir + ":/tls:ro", "--entrypoint", "/srv/adsctl", "--no-healthcheck", image("adslib"),
				"serve", "--listen", ":8016", "--address", "192.0.2.10.1.1:851", "--symbol", "Main.x:DINT:rw=7", "--tls-cert", "/tls/server.pem"}
			if mode.name == "CA" {
				args = append(args, mode.trust)
			}
			clients := []string{"beckhoff-dotnet", "adslib"}
			for i := range clients {
				netID := fmt.Sprintf("192.0.2.%d.1.1", 82+i)
				args = append(args, "--route", fmt.Sprintf("%s=%s%d", netID, subnet, 82+i), "--tls-peer", netID+"="+mode.client)
			}
			id := container(t, args...)
			for deadline := time.Now().Add(10 * time.Second); !strings.Contains(docker(t, "logs", id), "listening on"); time.Sleep(50 * time.Millisecond) {
				if time.Now().After(deadline) {
					t.Fatal("adsctl serve does not listen")
				}
			}
			for i, adapter := range clients {
				run := func(cert, op string, flags ...string) (bool, string) {
					cmd := exec.Command("docker", append([]string{"run", "--rm", "--network", net, "--ip", fmt.Sprintf("%s%d", subnet, 82+i), "-v", dir + ":/tls:ro", image(adapter), "client", op,
						"--host", subnet + "81", "--target-netid", "192.0.2.10.1.1", "--target-port", "851", "--local-netid", fmt.Sprintf("192.0.2.%d.1.1", 82+i),
						"--tls-cert", "/tls/" + cert + ".pem", strings.Split(mode.trust, "=")[0], strings.Split(mode.trust, "=")[1]}, flags...)...)
					out, _ := cmd.Output()
					var a struct{ OK bool }
					_ = json.Unmarshal(out, &a)
					return a.OK, string(out)
				}
				data := fmt.Sprintf("%02x020304", i+1)
				if ok, out := run("client", "write", "--symbol", "Main.x", "--data", data); !ok {
					t.Errorf("%s writes: %s", adapter, out)
				}
				if ok, out := run("other", "write", "--symbol", "Main.x", "--data", "ffffffff"); ok {
					t.Errorf("%s writes with the certificate of another: %s", adapter, out)
				}
				if ok, out := run("client", "read", "--symbol", "Main.x", "--length", "4"); !ok || !strings.Contains(out, data) {
					t.Errorf("%s reads, want %s: %s", adapter, data, out)
				}
			}
		})
	}
}
