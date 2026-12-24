//go:build interop

// SPDX-License-Identifier: MIT

package interop

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const subnet = "10.215.0."

// The images of ads-interop v0.1.0, from the manifest.json of its release.
var images = map[string]string{
	"beckhoff-dotnet": "ghcr.io/otfabric/ads-interop-beckhoff-dotnet@sha256:f0aa2e18f10f674e6ba5c52b2cb7c71f932ffa1531fcbad922d231f683d6e170",
	"adslib":          "ghcr.io/otfabric/ads-interop-adslib@sha256:c8faade2d3914163ca4caf7dd11f949a737497a54c15982d5c64877cc657455e",
	"ads-rs":          "ghcr.io/otfabric/ads-interop-ads-rs@sha256:f5ad9078d460bb2d8a4c67ef5b8204238adfb76cdb819e472ff9f729a2be9afc",
	"ads-client":      "ghcr.io/otfabric/ads-interop-ads-client@sha256:24e754fcfffef0655510fa3bfd9cabe6298490cb290efc2f66bc89d2d12824bc",
}

func docker(t *testing.T, args ...string) string {
	t.Helper()
	var stderr bytes.Buffer
	cmd := exec.Command("docker", args...)
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("docker %s: %v\n%s%s", strings.Join(args, " "), err, out, &stderr)
	}
	return strings.TrimSpace(string(out))
}

// require fails without the images when INTEROP_REQUIRED is set, and skips
// otherwise.
func require(t *testing.T) {
	t.Helper()
	for _, image := range images {
		if exec.Command("docker", "image", "inspect", image).Run() == nil {
			continue
		}
		var out []byte
		err := errors.New("not pulled")
		for try := 0; try < 4 && err != nil; try++ { // GHCR is slow or limits the rate at times
			time.Sleep(time.Duration(try) * 5 * time.Second)
			out, err = exec.Command("docker", "pull", "-q", image).CombinedOutput()
		}
		if err != nil {
			msg := fmt.Sprintf("image %s: %v: %s", image, err, out)
			if os.Getenv("INTEROP_REQUIRED") != "" {
				t.Fatal(msg)
			}
			t.Skip(msg)
		}
	}
}

func container(t *testing.T, args ...string) string {
	t.Helper()
	id := docker(t, append([]string{"run", "-d"}, args...)...)
	t.Cleanup(func() {
		if t.Failed() {
			log, _ := exec.Command("docker", "logs", id).CombinedOutput()
			t.Logf("container log:\n%s", log)
		}
		docker(t, "rm", "-f", id)
	})
	return id
}

func build(t *testing.T, name string, env ...string) string {
	t.Helper()
	bin := filepath.Join(t.TempDir(), name)
	cmd := exec.Command("go", "build", "-o", bin, "..")
	cmd.Env = append(append(os.Environ(), "CGO_ENABLED=0"), env...)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, out)
	}
	return bin
}

func TestInterop(t *testing.T) {
	require(t)
	net := fmt.Sprintf("adsctl-interop-%d", os.Getpid())
	docker(t, "network", "create", "--subnet", subnet+"0/24", net)
	t.Cleanup(func() { docker(t, "network", "rm", net) })
	t.Run("client", func(t *testing.T) { t.Parallel(); testClient(t, net) })
	t.Run("server", func(t *testing.T) { t.Parallel(); testServer(t, net) })
}

// testClient runs the commands of adsctl against the server of Beckhoff's
// .NET packages. The host reaches it from the gateway address of the network.
func testClient(t *testing.T, net string) {
	var f struct {
		NetID      string
		ADSPort    int
		DeviceName string
	}
	if err := json.Unmarshal([]byte(docker(t, "run", "--rm", images["beckhoff-dotnet"], "print-fixture")), &f); err != nil {
		t.Fatal(err)
	}
	const source = "192.0.2.30.1.1"
	id := container(t, "--network", net, "--ip", subnet+"10", "-p", "127.0.0.1::48898", images["beckhoff-dotnet"], "server", "--route", source+"="+subnet+"1")
	bin := build(t, "adsctl")
	conn := []string{"-H", docker(t, "port", id, "48898/tcp"), "-t", fmt.Sprintf("%s:%d", f.NetID, f.ADSPort), "--source", source, "--timeout", "2s"}
	run := func(args ...string) (int, string) {
		cmd := exec.Command(bin, append(append([]string{}, conn...), args...)...)
		var out, errOut bytes.Buffer
		cmd.Stdout, cmd.Stderr = &out, &errOut
		_ = cmd.Run()
		return cmd.ProcessState.ExitCode(), out.String() + errOut.String()
	}
	// The router of the server has one connection for an AMS address. Until it
	// has noticed the end of the last one, answers go there: every command
	// waits until the device answers again. Only state is repeated.
	ready := func() {
		t.Helper()
		for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(200 * time.Millisecond) {
			code, out := run("state")
			if code == 0 {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("the server does not answer: %s", out)
			}
		}
		time.Sleep(200 * time.Millisecond)
	}
	for _, c := range []struct {
		code int
		want string
		args []string
	}{
		{0, f.DeviceName, []string{"info"}},
		{0, "Main.scratchDint", []string{"symbols", "scratch"}},
		{0, "= -123456 (DINT)", []string{"write", "--yes", "--", "Main.scratchDint", "-123456"}},
		{0, "Main.scratchDint = -123456 (DINT)", []string{"read", "Main.scratchDint"}},
		{0, "wrote", []string{"write", "Main.scratchString", "caf\u00e9", "--yes"}},
		{0, "(DINT)", []string{"@read", "Main.scratchDint"}},
		{7, `= "café"`, []string{"read", "Main.scratchString", "Main.nope"}},
		{6, "symbol not found", []string{"read", "Main.nope"}},
		{0, "Main.watched = ", []string{"watch", "Main.watched", "--count", "1", "--duration", "10s", "--compat", "dotnet-notification-length"}},
		{0, `"lost":0,"malformed":0,"compatibility":`, []string{"watch", "Main.watched", "--count", "1", "--duration", "10s", "--compat", "dotnet-notification-length", "--format=json"}},
		{5, "--compat dotnet-notification-length", []string{"watch", "Main.watched", "--count", "1", "--duration", "2s"}},
	} {
		ready()
		if name, ok := strings.CutPrefix(c.args[0], "@"); ok { // by the address of the symbol
			_, out := run("symbols", c.args[1], "--format=json")
			var doc struct {
				Result struct {
					Symbols []struct{ IndexGroup, IndexOffset uint32 }
				}
			}
			if err := json.Unmarshal([]byte(out), &doc); err != nil || len(doc.Result.Symbols) != 1 {
				t.Fatalf("symbols: %v\n%s", err, out)
			}
			s := doc.Result.Symbols[0]
			c.args = []string{name, "--type", "DINT", "--group", fmt.Sprint(s.IndexGroup), "--offset", fmt.Sprintf("%#x", s.IndexOffset)}
			c.want = "= -123456 (DINT)"
			ready()
		}
		if code, out := run(c.args...); code != c.code || !strings.Contains(out, c.want) {
			t.Errorf("%v: exit %d, want %d with %q:\n%s", c.args, code, c.code, c.want, out)
		}
	}
}

// testServer runs every reference client against adsctl serve.
func testServer(t *testing.T, net string) {
	bin := build(t, "adsctl", "GOOS=linux", "GOARCH="+docker(t, "image", "inspect", "-f", "{{.Architecture}}", images["adslib"]))
	dir := filepath.Dir(bin)
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	args := []string{"--network", net, "--ip", subnet + "20", "-v", dir + ":/srv:ro", "--entrypoint", "/srv/adsctl", "--no-healthcheck", images["adslib"],
		"serve", "--listen", ":48898", "--address", "192.0.2.10.1.1:851", "--compat", "dotnet-add-notification", "--symbol", "Main.x:DINT:rw=7", "--symbol", "Main.ro:INT=5"}
	clients := []string{"beckhoff-dotnet", "adslib", "ads-rs", "ads-client"}
	for i := range clients {
		args = append(args, "--route", fmt.Sprintf("192.0.2.%d.1.1=%s%d", 40+i, subnet, 40+i))
	}
	id := container(t, args...)
	for deadline := time.Now().Add(10 * time.Second); !strings.Contains(docker(t, "logs", id), "listening on"); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("adsctl serve does not listen")
		}
	}
	for i, adapter := range clients {
		run := func(op string, flags ...string) (bool, string) {
			cmd := exec.Command("docker", append([]string{"run", "--rm", "--network", net, "--ip", fmt.Sprintf("%s%d", subnet, 40+i), images[adapter], "client", op,
				"--host", subnet + "20", "--target-netid", "192.0.2.10.1.1", "--target-port", "851", "--local-netid", fmt.Sprintf("192.0.2.%d.1.1", 40+i)}, flags...)...)
			out, _ := cmd.Output()
			var a struct{ OK bool }
			_ = json.Unmarshal(out, &a)
			return a.OK, string(out)
		}
		data := fmt.Sprintf("%02x020304", i+1)
		for _, c := range []struct {
			ok   bool
			want string
			args []string
		}{
			{true, `5`, []string{"state"}},
			{true, `0500`, []string{"read", "--symbol", "Main.ro", "--length", "2"}},
			{true, ``, []string{"write", "--symbol", "Main.x", "--data", data}},
			{true, data, []string{"read", "--symbol", "Main.x", "--length", "4"}},
			{false, `1796`, []string{"write", "--symbol", "Main.ro", "--data", "0100"}},
			{true, `ff020304`, []string{"notify", "--symbol", "Main.x", "--data", "ff020304"}},
		} {
			if ok, out := run(c.args[0], c.args[1:]...); ok != c.ok || !strings.Contains(out, c.want) {
				t.Errorf("%s %v: %s", adapter, c.args, out)
			}
		}
	}
	docker(t, "stop", id)
	if code := docker(t, "inspect", "-f", "{{.State.ExitCode}}", id); code != "0" {
		t.Errorf("adsctl serve: exit %s after SIGTERM", code)
	}
}
