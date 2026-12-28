//go:build interop

// SPDX-License-Identifier: MIT

package interop

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// What only the tests of ADS over MQTT and of forward need.
func init() {
	images["beckhoff-dotnet-mqtt"] = "ghcr.io/otfabric/ads-interop-beckhoff-dotnet-mqtt@sha256:d4e5380f9186bf24034c6f3ebfd92cf765754d4a1470e7171ff5f5ca97def00e"
	images["aioads"] = "ghcr.io/otfabric/ads-interop-aioads@sha256:8764f079a37e889c1605ba9f035d52b4fe4ac69993e5da4a1c7c376f537433ed"
	images["mosquitto"] = "eclipse-mosquitto:2.1.4-alpine@sha256:fa12172a051310efe5bcb7a6a11b77bd5faacb82cbacd7742aa758bf024fd8e4"
}

func until(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for deadline := time.Now().Add(40 * time.Second); !ok(); time.Sleep(100 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("timeout: ", what)
		}
	}
}

func logs(t *testing.T, id string) string {
	t.Helper()
	out, err := exec.Command("docker", "logs", id).CombinedOutput()
	if err != nil {
		t.Fatal(err)
	}
	return string(out)
}

// shared returns a directory for a container with adsctl for Linux in it.
func shared(t *testing.T) string {
	t.Helper()
	dir := filepath.Dir(build(t, "adsctl", "GOOS=linux", "GOARCH="+docker(t, "image", "inspect", "-f", "{{.Architecture}}", image("adslib"))))
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	return dir
}

func write(t *testing.T, dir, name, text string) {
	t.Helper()
	if err := os.WriteFile(filepath.Join(dir, name), []byte(text), 0o644); err != nil {
		t.Fatal(err)
	}
}

// testMQTT has a broker, with the server of Beckhoff's .NET packages, adsctl serve, and
// clients of all of them.
func testMQTT(t *testing.T, net string) {
	dir := shared(t)
	write(t, dir, "mosquitto.conf", "listener 1883\nallow_anonymous true\npersistence false\n")
	broker := container(t, "--network", net, "--network-alias", "broker", "--user", "1883:1883", "-p", "127.0.0.1::1883", "-v", dir+":/srv:ro", "--entrypoint", "mosquitto", image("mosquitto"), "-c", "/srv/mosquitto.conf")
	until(t, "the broker runs", func() bool { return strings.Contains(logs(t, broker), " running") })
	reference := container(t, "--network", net, image("beckhoff-dotnet-mqtt"), "server", "--fixture", "baseline", "--mqtt", "broker:1883", "--mqtt-network", "Line1")
	until(t, "the server is healthy", func() bool { return docker(t, "inspect", "-f", "{{.State.Health.Status}}", reference) == "healthy" })
	own := container(t, "--network", net, "-v", dir+":/srv:ro", "--entrypoint", "/srv/adsctl", "--no-healthcheck", image("adslib"),
		"serve", "--mqtt", "broker:1883", "--mqtt-network", "Line1", "--mqtt-insecure-plain", "--address", "192.0.2.50.1.1:851", "--compat", "dotnet-add-notification",
		"--mqtt-peer", "192.0.2.51.1.1", "--mqtt-peer", "192.0.2.52.1.1", "--mqtt-peer", "192.0.2.53.1.1", "--symbol", "Main.x:DINT:rw=7", "--symbol", "Main.ro:INT=5")
	until(t, "adsctl serve is there", func() bool { return strings.Contains(logs(t, own), "listening at the MQTT broker") })

	bin := build(t, "adsctl")
	run := func(stdin string, args ...string) (int, string) {
		flags := []string{args[0], "--mqtt", docker(t, "port", broker, "1883/tcp"), "--mqtt-network", "Line1", "--mqtt-insecure-plain"}
		cmd := exec.Command(bin, append(flags, args[1:]...)...)
		if args[0] != "discover" {
			cmd.Env = append(os.Environ(), "ADSCTL_SOURCE=192.0.2.53.1.1", "ADSCTL_TARGET=192.0.2.10.1.1:25000")
		}
		cmd.Stdin = strings.NewReader(stdin)
		out, _ := cmd.CombinedOutput()
		return cmd.ProcessState.ExitCode(), string(out)
	}
	for _, s := range []step{
		// The .NET server leaves no document at the broker, so it is not in the list.
		{0, "192.0.2.50.1.1  yes", "", []string{"discover", "--timeout", "1s"}},
		{0, "Run", "", []string{"state"}},
		{0, "wrote Main.scratchDint = -5", "", []string{"write", "--yes", "--", "Main.scratchDint", "-5"}},
		{0, "Main.scratchDint = -5", "", []string{"read", "Main.scratchDint"}},
		{0, "Main.watched = ", "", []string{"watch", "Main.watched", "--count", "1", "--compat", "dotnet-notification-length"}},
		{6, "symbol not found", "", []string{"read", "Main.nope"}},
		{0, "Main.x = 7", "", []string{"read", "Main.x", "-t", "192.0.2.50.1.1"}},
	} {
		s.check(t, run)
	}
	for i, adapter := range []string{"beckhoff-dotnet-mqtt", "aioads"} {
		client := reader(t, net, adapter, fmt.Sprintf("192.0.2.%d.1.1", 51+i), "192.0.2.50.1.1", "851", "--mqtt", "broker:1883", "--mqtt-network", "Line1")
		data := fmt.Sprintf("%02x020304", i+1)
		client(true, "5", "state")
		client(true, "0500", "read", "--symbol", "Main.ro", "--length", "2")
		client(true, "", "write", "--symbol", "Main.x", "--data", data)
		client(true, data, "read", "--symbol", "Main.x", "--length", "4")
		client(false, "1796", "write", "--symbol", "Main.ro", "--data", "0100")
	}
	stranger := reader(t, net, "beckhoff-dotnet-mqtt", "192.0.2.54.1.1", "192.0.2.50.1.1", "851", "--mqtt", "broker:1883", "--mqtt-network", "Line1")
	stranger(false, "", "state", "--timeout-ms", "1500")
	docker(t, "stop", own)
	step{0, "192.0.2.50.1.1  no", "", []string{"discover", "--timeout", "1s"}}.check(t, run)
}

// reader runs a client of ads-interop and checks what it says.
func reader(t *testing.T, net, adapter, source, target, port string, connection ...string) func(ok bool, want, op string, flags ...string) {
	return func(ok bool, want, op string, flags ...string) {
		t.Helper()
		args := []string{"run", "--rm", "--network", net}
		if connection[0] == "--ip" {
			args = append(args, connection[:2]...)
		}
		args = append(args, image(adapter), "client", op, "--target-netid", target, "--target-port", port, "--local-netid", source)
		if connection[0] == "--ip" {
			args = append(args, connection[2:]...)
		} else {
			args = append(args, connection...)
		}
		out, _ := exec.Command("docker", append(args, flags...)...).Output()
		var a struct{ OK *bool }
		if err := json.Unmarshal(out, &a); err != nil || a.OK == nil || *a.OK != ok || !strings.Contains(string(out), want) {
			t.Errorf("%s %s %v: want %t with %q: %s", adapter, op, flags, ok, want, out)
		}
	}
}

// testForward has adsctl serve in front of the server of Beckhoff's .NET packages, for a
// client that may only look and one that may do everything.
func testForward(t *testing.T, net string) {
	const device, gate, looks, all, stranger = 200, 201, 202, 203, 204
	netID := func(n int) string { return fmt.Sprintf("192.0.2.%d.1.1", n) }
	ip := func(n int) string { return fmt.Sprintf("%s%d", subnet, n) }
	peer(t, net, "beckhoff-dotnet", device, "--route", netID(gate)+"="+ip(gate))
	dir := shared(t)
	write(t, dir, "gate.json", fmt.Sprintf(`{"listen": ":48898", "forward": [{"target": "192.0.2.10.1.1", "address": %q, "source": %q, "wait": "3s", "rules": [
		{"clients": [%q], "ports": [25000], "access": "observe"}, {"clients": [%q], "ports": [25000], "access": "full"}]}]}`, ip(device), netID(gate), netID(looks), netID(all)))
	args := []string{"--network", net, "--ip", ip(gate), "-v", dir + ":/srv:ro", "--entrypoint", "/srv/adsctl", "--no-healthcheck", image("adslib"), "serve", "--config", "/srv/gate.json"}
	for _, n := range []int{looks, all, stranger} {
		args = append(args, "--route", netID(n)+"="+ip(n))
	}
	id := container(t, args...)
	until(t, "adsctl serve listens", func() bool { return strings.Contains(logs(t, id), "listening on") })
	for i, adapter := range []string{"beckhoff-dotnet", "adslib", "ads-client", "pyads"} {
		client := func(n int) func(ok bool, want, op string, flags ...string) {
			return reader(t, net, adapter, netID(n), "192.0.2.10.1.1", "25000", "--ip", ip(n), "--host", ip(gate))
		}
		data := fmt.Sprintf("%02x020304", i+1)
		client(all)(true, "", "write", "--symbol", "Main.scratchDint", "--data", data)
		client(looks)(true, data, "read", "--symbol", "Main.scratchDint", "--length", "4")
		client(looks)(false, "", "write", "--symbol", "Main.scratchDint", "--data", "00000000")
		client(all)(true, data, "read", "--symbol", "Main.scratchDint", "--length", "4")
	}
	reader(t, net, "adslib", netID(stranger), "192.0.2.10.1.1", "25000", "--ip", ip(stranger), "--host", ip(gate))(false, "", "state")
	// A client can have its answer before Docker has the line about it.
	until(t, "adsctl serve tells about the device and the refused client", func() bool {
		out := logs(t, id)
		return strings.Contains(out, "DeviceConnected") && strings.Contains(out, "ForwardRefused")
	})
}
