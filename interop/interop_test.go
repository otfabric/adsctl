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
	"slices"
	"strings"
	"testing"
	"time"
)

const subnet = "10.215.0."

// The images of ads-interop v0.4.0, from the manifest.json of its release.
var images = map[string]string{
	"beckhoff-dotnet": "ghcr.io/otfabric/ads-interop-beckhoff-dotnet@sha256:6b8b25ffb129f680fdfb12606314846bedec813f66c90fe08f4a7723d48fd1d7",
	"adslib":          "ghcr.io/otfabric/ads-interop-adslib@sha256:1cfd76cfd9964dd9b14f667a8c8ca9ad7d6f96a743c1dc84e2b39299eed36c5b",
	"ads-rs":          "ghcr.io/otfabric/ads-interop-ads-rs@sha256:f72faec621a8a725ebd1643708a2f9d6cf9044edcdadead6cebb3df8279c4aaa",
	"ads-client":      "ghcr.io/otfabric/ads-interop-ads-client@sha256:e2ff107db36872682dcb40277c69b383260945542cf3b561228964f03d9ac16a",
	"ads-async":       "ghcr.io/otfabric/ads-interop-ads-async@sha256:4c62d66409c10be6a9baab89562c8a0773d1720daab66d15b7bb3aac820ec7d3",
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
	t.Run("ads-async", func(t *testing.T) { t.Parallel(); testAsync(t, net) })
	t.Run("ads-rs", func(t *testing.T) { t.Parallel(); testRust(t, net) })
	t.Run("methods", func(t *testing.T) { t.Parallel(); testMethods(t, net) })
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
		{0, `Main.struct1 = {"flag": true, "count": 77, "ratio": -0.25} (ST_Sample)` + "\nMain.array1 = [1, -2, 300, -400, 32767] (ARRAY [0..4] OF INT)\nMain.enum1 = Green (E_Color)\nMain.alias1 = 1234 (T_Level)\n",
			[]string{"read", "Main.struct1", "Main.array1", "Main.enum1", "Main.alias1"}},
		{0, "wrote", []string{"write", "Main.struct1", `{"flag": false, "count": -5, "ratio": 1e-3}`, "--yes"}},
		{0, "wrote", []string{"write", "Main.array1", "[5, 4, 3, 2, -1]", "--yes"}},
		{0, "wrote", []string{"write", "Main.enum1", "Yellow", "--yes"}},
		{0, `{"flag": false, "count": -5, "ratio": 0.001} (ST_Sample)` + "\nMain.array1 = [5, 4, 3, 2, -1] (ARRAY [0..4] OF INT)\nMain.enum1 = Yellow (E_Color)\n", []string{"read", "Main.struct1", "Main.array1", "Main.enum1"}},
		{0, `Main.struct1 = {"flag": false, "count": -5, "ratio": 0.001} (ST_Sample)`, []string{"watch", "Main.struct1", "--count", "1", "--duration", "10s", "--compat", "dotnet-notification-length"}},
		{8, "the device has no sum commands: use adsctl read", []string{"sum", "read", "Main.scratchDint", "Main.watched"}},
		// It has handles, so the flag must not lead to the addresses.
		{8, "the device has no sum commands: use adsctl write", []string{"sum", "write", "Main.scratchDint=1", "Main.watched=1", "--yes", "--allow-unverified-addresses"}},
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
	const config = `{
		"types": [
			{"name": "E_State", "values": {"Idle": 0, "Running": 1}},
			{"name": "ST_Motor", "members": [{"name": "on", "type": "BOOL"}, {"name": "speed", "type": "REAL"}, {"name": "state", "type": "E_State"}]}],
		"symbols": [{"name": "Main.motor", "type": "ST_Motor", "writable": true, "value": {"on": true, "speed": 1.5, "state": "Running"}}]}`
	if err := os.WriteFile(filepath.Join(dir, "device.json"), []byte(config), 0o644); err != nil {
		t.Fatal(err)
	}
	args := []string{"--network", net, "--ip", subnet + "20", "-v", dir + ":/srv:ro", "--entrypoint", "/srv/adsctl", "--no-healthcheck", images["adslib"],
		"serve", "--listen", ":48898", "--address", "192.0.2.10.1.1:851", "--discovery", ":48899", "--compat", "dotnet-add-notification", "--config", "/srv/device.json", "--symbol", "Main.x:DINT:rw=7", "--symbol", "Main.ro:INT=5"}
	clients := []string{"beckhoff-dotnet", "adslib", "ads-rs", "ads-client", "ads-async"}
	for i := range clients {
		args = append(args, "--route", fmt.Sprintf("192.0.2.%d.1.1=%s%d", 40+i, subnet, 40+i))
	}
	id := container(t, args...)
	for deadline := time.Now().Add(10 * time.Second); !strings.Contains(docker(t, "logs", id), "listening on"); time.Sleep(50 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatal("adsctl serve does not listen")
		}
	}
	// What the libraries do not offer, or offer in another form: ads-rs reads
	// with 0xF083, which go-ads does not have.
	without := map[string][]string{
		"beckhoff-dotnet": {"identify"},
		"adslib":          {"sum-read", "sum-write"},
		"ads-rs":          {"sum-read"},
		"ads-client":      {"identify"},
		"ads-async":       {"state", "read", "write", "notify", "sum-read", "sum-write"},
	}
	const x, ro = "16416:12", "16416:16" // the places of the symbols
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
			{true, `010000000000c03f01000000`, []string{"read", "--symbol", "Main.motor", "--length", "12"}},
			{true, `0000c03f`, []string{"read", "--symbol", "Main.motor.speed", "--length", "4"}},
			{true, `ff020304`, []string{"notify", "--symbol", "Main.x", "--data", "ff020304"}},
			{true, `"name":"adsctl"`, []string{"identify"}},
			{true, `[{"adsError":0,"data":"ff020304"},{"adsError":0,"data":"0500"},{"adsError":1794,"data":""}]`, []string{"sum-read", "--items", x + ":4," + ro + ":2,1:0:2"}},
			{true, `[{"adsError":0},{"adsError":1796}]`, []string{"sum-write", "--items", x + ":" + data + "," + ro + ":0100"}},
		} {
			if slices.Contains(without[adapter], c.args[0]) {
				continue
			}
			if c.args[0] == "identify" && adapter == "adslib" { // it reads only the NetID
				c.want = `"netId":"192.0.2.10.1.1"`
			}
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

// peer starts the server of an adapter, and returns the ID of its container
// and a function that runs adsctl on it. flags are more flags of the server.
func peer(t *testing.T, net, adapter string, n int, flags ...string) (string, func(stdin string, args ...string) (int, string)) {
	t.Helper()
	const source = "192.0.2.31.1.1"
	id := container(t, append([]string{"--network", net, "--ip", fmt.Sprintf("%s%d", subnet, n), "-p", "127.0.0.1::48898", "-p", "127.0.0.1::48899/udp", images[adapter], "server", "--route", source + "=" + subnet + "1"}, flags...)...)
	for deadline := time.Now().Add(30 * time.Second); docker(t, "inspect", "-f", "{{.State.Health.Status}}", id) != "healthy"; time.Sleep(200 * time.Millisecond) {
		if time.Now().After(deadline) {
			t.Fatalf("the server of %s is not healthy", adapter)
		}
	}
	bin := build(t, "adsctl")
	return id, func(stdin string, args ...string) (int, string) {
		cmd := exec.Command(bin, args...)
		cmd.Env = append(os.Environ(), "ADSCTL_HOST="+docker(t, "port", id, "48898/tcp"), "ADSCTL_TARGET=192.0.2.10.1.1:851", "ADSCTL_SOURCE="+source)
		cmd.Stdin = strings.NewReader(stdin)
		out, _ := cmd.CombinedOutput()
		return cmd.ProcessState.ExitCode(), string(out)
	}
}

type step struct {
	code  int
	want  string
	stdin string
	args  []string
}

func (s step) check(t *testing.T, run func(string, ...string) (int, string)) {
	t.Helper()
	if code, out := run(s.stdin, s.args...); code != s.code || !strings.Contains(out, s.want) {
		t.Errorf("%v: exit %d, want %d with %q:\n%s", s.args, code, s.code, s.want, out)
	}
}

// testAsync reads from the server of ads-async, which has sum read by name. It
// answers for all items with the error of one.
func testAsync(t *testing.T, net string) {
	_, run := peer(t, net, "ads-async", 11)
	for _, s := range []step{
		{0, "Main.int1 = ", "", []string{"sum", "read", "Main.int1", "Main.dint1"}},
		{7, "Main.nope: symbol", "", []string{"sum", "read", "Main.int1", "Main.nope"}},
		{6, "all 2 items: ", "", []string{"sum", "read", "Main.int1", "1:0:2"}},
	} {
		s.check(t, run)
	}
}

// testRust runs what only the server of the ads crate has: sum write, and the
// answers on UDP. It keeps no route.
func testRust(t *testing.T, net string) {
	id, run := peer(t, net, "ads-rs", 12)
	udp := docker(t, "port", id, "48899/udp")
	add := []string{"route", "add-with-password", udp, "--password-stdin", "--timeout", "3s", "--user", "Administrator"}
	agreed := append(append([]string{}, add...), "--yes", "--insecure-send-password-in-clear")
	for _, s := range []step{
		{0, "192.0.2.10.1.1  3.1.4024", "", []string{"discover", udp}},
		{0, "accepted the route me to 192.0.2.31.1.1", "1\n", append(append([]string{}, agreed...), "--name", "me")},
		{6, "outcome: refused", "wrong\n", agreed},
		{2, "outcome: not_sent", "1\n", append(append([]string{}, add...), "--yes")},
		{0, "2 accepted, 0 refused, 0 unknown", "", []string{"sum", "write", "0x4020:40:DINT=-5", "0x4020:50:INT=7", "--yes"}},
		{0, "0x4020:0x28 = -5 (DINT)", "", []string{"read", "-g", "0x4020", "-o", "40", "--type", "DINT"}},
		{7, "0x1:0x0 = 7 (INT): refused: ", "", []string{"sum", "write", "0x4020:40:DINT=6", "1:0:INT=7", "0x4020:50:INT=8", "--yes"}},
		{0, "= 6 (DINT)", "", []string{"read", "-g", "0x4020", "-o", "40", "--type", "DINT"}},
		{0, "= 8 (INT)", "", []string{"read", "-g", "0x4020", "-o", "50", "--type", "INT"}},
	} {
		s.check(t, run)
	}
}

// testMethods lists and calls the methods of the fixture "methods", in the server
// of Beckhoff's .NET packages. It has no counter of online changes.
func testMethods(t *testing.T, net string) {
	_, run := peer(t, net, "beckhoff-dotnet", 13, "--fixture", "methods")
	const target, allow = "--target=192.0.2.10.1.1:25000", "--allow-undetected-online-change"
	call := func(method string, inputs ...string) []string {
		return append([]string{"call", "Main.block#" + method, "--yes", allow, target}, inputs...)
	}
	for _, s := range []step{
		{0, "x: INT, y: UDINT", "", []string{"methods", "Main.block", target}},
		{0, `"returnType": "ST_Sample"`, "", []string{"methods", "Main.block", target, "--format=json"}},
		{0, "Main.block#Mixed returned 4660 (INT)\no1 = true (BOOL)\no2 = -2.5 (LREAL)\n", "", call("Mixed", "a=true", "b=1.5", "c=-2")},
		{0, "returned true (BOOL)\ntotal = 305419896 (DINT)\npart = -3 (SINT)\n", "", call("INTERLEAVED", "y=4000000000", "x=9")},
		{0, `returned "xyz" (STRING(5))`, "", call("Text", "s=Gr\u00fc\u00dfe", "n=5")},
		{0, `returned {"flag": false, "count": -77, "ratio": 0.5} (ST_Sample)` + "\nok = true (BOOL)\n", "", call("Structure", "n=7", `s={"flag": true, "count": 77, "ratio": -0.25}`)},
		{0, "Main.block#Nothing was acknowledged", "", call("Nothing")},
		// The server answers with an error after the method ran.
		{6, "outcome: unknown", "", call("Mixed", "a=false", "b=1.5", "c=-2")},
		{3, "outcome: not_sent", "", call("Mixed", "a=true", "b=1.5")},
		{8, "outcome: not_sent", "", []string{"call", "Main.block#Nothing", "--yes", target}},
		{2, "outcome: not_sent", "", []string{"call", "Main.block#Nothing", allow, target}},
	} {
		// The router has one connection for an address, and has to notice the
		// end of the last one. Only state is repeated.
		for deadline := time.Now().Add(30 * time.Second); ; time.Sleep(200 * time.Millisecond) {
			code, out := run("", "state", target, "--timeout=2s")
			if code == 0 {
				break
			}
			if time.Now().After(deadline) {
				t.Fatalf("the server does not answer: %s", out)
			}
		}
		time.Sleep(200 * time.Millisecond)
		s.check(t, run)
	}
}
