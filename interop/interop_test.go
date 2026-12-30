//go:build interop

// SPDX-License-Identifier: MIT

package interop

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	gonet "net"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

const subnet = "10.215.0."

// The adapters of ads-interop.
var adapters = []string{"beckhoff-dotnet", "adslib", "ads-rs", "ads-client", "ads-async", "plc4x", "pyads"}

// The images of ads-interop v0.14.0, from the manifest.json of its release.
var images = map[string]string{
	"beckhoff-dotnet": "ghcr.io/otfabric/ads-interop-beckhoff-dotnet@sha256:0fe9c04d2c111d17ce95526b95f826305242196fd5c4d5b760d8ef209de5a7b5",
	"adslib":          "ghcr.io/otfabric/ads-interop-adslib@sha256:7118e9ee0447a02a3271c3f0ab3cbae21ecb0481661f7245d0811e0e9346db9a",
	"ads-rs":          "ghcr.io/otfabric/ads-interop-ads-rs@sha256:7180a52633e22d9caa31c6b83d8ded61597c15ddd24dd2c1477dd3a8bc9018ba",
	"ads-client":      "ghcr.io/otfabric/ads-interop-ads-client@sha256:37425f6057b8cd74c4fb9acf055145e8108ad4d04fc8955430134e174ecf461e",
	"ads-async":       "ghcr.io/otfabric/ads-interop-ads-async@sha256:41cce50dd986235d98dc69768dd97813ca6a96b1ce63f9a7458bb5d19e9adc60",
	"plc4x":           "ghcr.io/otfabric/ads-interop-plc4x@sha256:80f32c8c524d250f19e33c2e58e1f14d5300ecd82477bf730c1388d512f648df",
	"pyads":           "ghcr.io/otfabric/ads-interop-pyads@sha256:f20fc4509f5448aa87b86f0861da11598c842856457ad355f356cd85446f35b4",
}

// image returns the image of an adapter: the pinned one, unless
// ADS_INTEROP_<ADAPTER>_IMAGE names another.
func image(adapter string) string {
	if v := os.Getenv("ADS_INTEROP_" + strings.ToUpper(strings.ReplaceAll(adapter, "-", "_")) + "_IMAGE"); v != "" {
		return v
	}
	return images[adapter]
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
	for adapter := range images {
		image := image(adapter)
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
	// The tests give out the addresses below 224, and Docker those from there.
	docker(t, "network", "create", "--subnet", subnet+"0/24", "--gateway", subnet+"1", "--ip-range", subnet+"224/27", net)
	t.Cleanup(func() { docker(t, "network", "rm", net) })
	t.Run("client", func(t *testing.T) { t.Parallel(); testClient(t, net) })
	t.Run("server", func(t *testing.T) { t.Parallel(); testServer(t, net) })
	t.Run("ads-async", func(t *testing.T) { t.Parallel(); testAsync(t, net) })
	t.Run("ads-rs", func(t *testing.T) { t.Parallel(); testRust(t, net) })
	t.Run("methods", func(t *testing.T) { t.Parallel(); testMethods(t, net) })
	t.Run("types", func(t *testing.T) { t.Parallel(); testTypes(t, net) })
	t.Run("pyads", func(t *testing.T) { t.Parallel(); testPyads(t, net) })
	t.Run("files", func(t *testing.T) { t.Parallel(); testFiles(t, net) })
	t.Run("twin", func(t *testing.T) { t.Parallel(); testTwin(t, net) })
	t.Run("snapshot", func(t *testing.T) { t.Parallel(); testSnapshot(t, net) })
	t.Run("local router", func(t *testing.T) { t.Parallel(); testLocalRouter(t, net) })
	t.Run("secure client", func(t *testing.T) { t.Parallel(); testSecureClient(t, net) })
	t.Run("secure server", func(t *testing.T) { t.Parallel(); testSecureServer(t, net) })
	t.Run("MQTT", func(t *testing.T) { t.Parallel(); testMQTT(t, net) })
	t.Run("forward", func(t *testing.T) { t.Parallel(); testForward(t, net) })
}

// testFiles changes files of the .NET server, and AdsLib reads what is there.
// That server keeps files with code of ads-interop and not of Beckhoff, so this
// is no evidence about TwinCAT.
func testFiles(t *testing.T, net string) {
	const n, reader = 70, 71
	_, run := peer(t, net, "beckhoff-dotnet", n, "--fixture", "files", "--route", fmt.Sprintf("192.0.2.%d.1.1=%s%d", reader, subnet, reader))
	content := func(path string) string {
		t.Helper()
		cmd := exec.Command("docker", "run", "--rm", "--network", net, "--ip", fmt.Sprintf("%s%d", subnet, reader), image("adslib"), "client", "file-read", "--path", path,
			"--host", fmt.Sprintf("%s%d", subnet, n), "--target-netid", "192.0.2.10.1.1", "--target-port", "10000", "--local-netid", fmt.Sprintf("192.0.2.%d.1.1", reader))
		out, _ := cmd.Output()
		var a struct {
			OK     bool
			Result struct{ Data string }
		}
		if err := json.Unmarshal(out, &a); err != nil || !a.OK {
			return "error"
		}
		return a.Result.Data
	}
	for _, c := range []struct {
		step
		path, hex string // what AdsLib finds afterwards
	}{
		{step{0, `"adsStateName": "Run"`, "", []string{"system", "state", "--format=json"}}, "", ""},
		{step{0, "</TcTargetDesc>", "", []string{"system", "description"}}, "", ""},
		{step{0, "NAME", "", []string{"route", "list"}}, "", ""},
		{step{0, "read back and compared", "one\x00", []string{"file", "write", `\data\a.bin`, "-", "--yes"}}, `\data\a.bin`, "6f6e6500"},
		{step{6, "outcome: not_sent", "two", []string{"file", "write", `\data\a.bin`, "-", "--yes"}}, `\data\a.bin`, "6f6e6500"},
		{step{0, "read back and compared", "2", []string{"file", "write", `\data\a.bin`, "-", "--yes", "--overwrite"}}, `\data\a.bin`, "32"},
		{step{0, "added 1 bytes", "3", []string{"file", "append", `\data\a.bin`, "-", "--yes"}}, `\data\a.bin`, "3233"},
		{step{0, "wrote", "4", []string{"file", "write", "b.bin", "-", "--yes", "--boot"}}, `\boot\b.bin`, "34"},
		{step{0, "accepted to rename", "", []string{"file", "rename", `\data\a.bin`, `\data\c.bin`, "--yes"}}, `\data\c.bin`, "3233"},
		{step{0, "c.bin", "", []string{"file", "list", `\data\*`}}, `\data\a.bin`, "error"},
		{step{0, `\data\c.bin`, "", []string{"file", "find", `\data`}}, "", ""},
		{step{0, `\boot\b.bin`, "", []string{"file", "find", `\`}}, "", ""},
		{step{6, "", "", []string{"file", "find", `\nothing`}}, "", ""},
		{step{0, "23", "", []string{"file", "read", `\data\c.bin`}}, "", ""},
		{step{0, "accepted to delete", "", []string{"file", "delete", `\data\c.bin`, "--yes"}}, `\data\c.bin`, "error"},
		{step{6, "hint: the device has no file", "", []string{"file", "read", `\data\c.bin`}}, "", ""},
	} {
		answers(t, run, "--target=192.0.2.10.1.1:25000")
		c.check(t, run)
		if c.path != "" {
			if got := content(c.path); got != c.hex {
				t.Errorf("%v: AdsLib reads %q, want %q", c.args, got, c.hex)
			}
		}
	}
}

// testClient runs the commands of adsctl against the server of Beckhoff's
// .NET packages. The host reaches it from the gateway address of the network.
func testClient(t *testing.T, net string) {
	var f struct {
		NetID      string
		ADSPort    int
		DeviceName string
	}
	if err := json.Unmarshal([]byte(docker(t, "run", "--rm", image("beckhoff-dotnet"), "print-fixture")), &f); err != nil {
		t.Fatal(err)
	}
	const source = "192.0.2.30.1.1"
	id := container(t, "--network", net, "--ip", subnet+"10", "-p", "127.0.0.1::48898", image("beckhoff-dotnet"), "server", "--route", source+"="+subnet+"1")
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
		{0, " (4 bytes)", []string{"request", "-g", "0xF003", "-o", "0", "-l", "4", "--hex", "4d61696e2e7363726174636844696e7400", "--yes"}}, // a handle for Main.scratchDint
		{7, `= "café"`, []string{"read", "Main.scratchString", "Main.nope"}},
		{6, "symbol not found", []string{"read", "Main.nope"}},
		{0, `Main.struct1 = {"flag": true, "count": 77, "ratio": -0.25} (ST_Sample)` + "\nMain.array1 = [1, -2, 300, -400, 32767] (ARRAY [0..4] OF INT)\nMain.enum1 = Green (E_Color)\nMain.alias1 = 1234 (T_Level)\n",
			[]string{"read", "Main.struct1", "Main.array1", "Main.enum1", "Main.alias1"}},
		{0, "Main.struct1.ratio", []string{"symbols", "main.struct?.*"}},
		{0, "Main.array1[4]", []string{"symbols", "Main.array1[*]"}},
		{0, "Main.array1[1] = -2 (INT)\nMain.array1[2] = 300 (INT)\n", []string{"read", "Main.array1[1..2]"}},
		{8, "error: ", []string{"state", "--watch", "--count", "1", "--compat", "dotnet-notification-length"}},
		{0, "wrote", []string{"write", "Main.struct1", `{"flag": false, "count": -5, "ratio": 1e-3}`, "--yes"}},
		{0, "wrote", []string{"write", "Main.array1", "[5, 4, 3, 2, -1]", "--yes"}},
		{0, "wrote", []string{"write", "Main.enum1", "Yellow", "--yes"}},
		{0, `{"flag": false, "count": -5, "ratio": 0.001} (ST_Sample)` + "\nMain.array1 = [5, 4, 3, 2, -1] (ARRAY [0..4] OF INT)\nMain.enum1 = Yellow (E_Color)\n", []string{"read", "Main.struct1", "Main.array1", "Main.enum1"}},
		{0, `Main.struct1 = {"flag": false, "count": -5, "ratio": 0.001} (ST_Sample)`, []string{"watch", "Main.struct1", "--count", "1", "--duration", "10s", "--compat", "dotnet-notification-length"}},
		{8, "the device has no sum commands: use adsctl read", []string{"sum", "read", "Main.scratchDint", "Main.watched"}},
		// It has handles, so the flag must not lead to the addresses.
		{8, "the device has no sum commands: use adsctl write", []string{"sum", "write", "Main.scratchDint=1", "Main.watched=1", "--yes", "--allow-unverified-addresses"}},
		// With --single-requests, which members need too.
		{0, "Main.scratchDint = 21 (DINT): accepted\nMain.watched = 22 (", []string{"sum", "write", "Main.scratchDint=21", "Main.watched=22", "--yes", "--single-requests"}},
		{0, "Main.scratchDint = 21 (DINT)\nMain.watched = 22 (", []string{"sum", "read", "Main.scratchDint", "Main.watched", "--single-requests"}},
		{0, "Main.struct1.flag: accepted\nMain.struct1.ratio: accepted\n", []string{"write", "Main.struct1", `{"flag": true, "ratio": 0.25}`, "--members", "--yes", "--single-requests"}},
		{0, `{"flag": true, "count": -5, "ratio": 0.25} (ST_Sample)`, []string{"read", "Main.struct1"}},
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
	ready()
	testReconnect(t, bin, conn[1], conn[2:])
}

// testReconnect cuts the connection of adsctl watch to Beckhoff's .NET server.
func testReconnect(t *testing.T, bin, address string, conn []string) {
	ln, err := new(gonet.ListenConfig).Listen(t.Context(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = ln.Close() }()
	conns := make(chan gonet.Conn, 100)
	go func() {
		for {
			from, err := ln.Accept()
			if err != nil {
				return
			}
			to, err := gonet.Dial("tcp", address)
			if err != nil {
				_ = from.Close()
				continue
			}
			pass := func(to, from gonet.Conn) { _, _ = io.Copy(to, from); _ = to.Close(); _ = from.Close() }
			go pass(from, to)
			go pass(to, from)
			conns <- from
		}
	}()
	ctx, cancel := context.WithTimeout(t.Context(), 60*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, append(append([]string{}, conn...), "-H", ln.Addr().String(), "watch", "Main.array1", "Main.enum1", "--cyclic", "--cycle", "50ms",
		"--compat", "dotnet-notification-length", "--reconnect", "--reconnect-min-wait", "200ms", "--format=json")...)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatal(err)
	}
	var errOut bytes.Buffer
	cmd.Stderr = &errOut
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	// Both have a sample, the connection ends, and both have a gap and a sample again.
	seen, gaps, cuts, last := map[string]bool{}, 0, 0, ""
	for s := bufio.NewScanner(stdout); s.Scan(); {
		var doc struct {
			Type   string
			Record struct {
				Name  string
				Value json.RawMessage
			}
		}
		if err := json.Unmarshal(s.Bytes(), &doc); err != nil {
			t.Error(err)
		}
		last = s.Text()
		switch doc.Type {
		case "gap":
			gaps++
			delete(seen, doc.Record.Name)
		case "sample":
			if want := map[string]string{"Main.array1": "[5,4,3,2,-1]", "Main.enum1": "2"}[doc.Record.Name]; string(doc.Record.Value) != want {
				t.Errorf("%s, want %s", last, want)
			}
			seen[doc.Record.Name] = true
		}
		if len(seen) < 2 || gaps < 2*cuts {
			continue
		}
		clear(seen)
		if cuts++; cuts == 4 {
			_ = cmd.Process.Signal(os.Interrupt)
			continue
		}
		for len(conns) > 0 {
			_ = (<-conns).Close()
		}
	}
	if err := cmd.Wait(); err != nil || cuts < 4 || !strings.Contains(last, `"type":"summary"`) || !strings.Contains(last, `"malformed":0`) {
		t.Errorf("%v, %d cuts, %s, %s", err, cuts, last, &errOut)
	}
}

// testServer runs every reference client against adsctl serve.
func testServer(t *testing.T, net string) {
	bin := build(t, "adsctl", "GOOS=linux", "GOARCH="+docker(t, "image", "inspect", "-f", "{{.Architecture}}", image("adslib")))
	dir := filepath.Dir(bin)
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	// Two devices behind one address, with a symbol of the same name.
	const config = `{"devices": [{"address": "192.0.2.10.1.1:851",
		"types": [
			{"name": "E_State", "values": {"Idle": 0, "Running": 1}},
			{"name": "ST_Motor", "members": [{"name": "on", "type": "BOOL"}, {"name": "speed", "type": "REAL"}, {"name": "state", "type": "E_State"}]}],
		"symbols": [{"name": "Main.motor", "type": "ST_Motor", "writable": true, "value": {"on": true, "speed": 1.5, "state": "Running"}},
			{"name": "Main.x", "type": "DINT", "writable": true, "value": 7}, {"name": "Main.ro", "type": "INT", "value": 5}]},
		{"address": "192.0.2.10.1.1:852", "name": "Second", "symbols": [{"name": "Main.x", "type": "DINT", "writable": true, "value": 9}]}]}`
	if err := os.WriteFile(filepath.Join(dir, "device.json"), []byte(config), 0o644); err != nil {
		t.Fatal(err)
	}
	args := []string{"--network", net, "--ip", subnet + "20", "-v", dir + ":/srv:ro", "--entrypoint", "/srv/adsctl", "--no-healthcheck", image("adslib"),
		"serve", "--listen", ":48898", "--discovery", ":48899", "--compat", "dotnet-add-notification", "--config", "/srv/device.json"}
	clients := adapters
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
		"ads-async":       {"state", "sum-read", "sum-write"},  // its sum commands have one error for all items
		"plc4x":           {"notify", "sum-read", "sum-write"}, // the same; to subscribe it wants the counter of online changes and notifications of 0xF008
	}
	const x, ro = "16416:12", "16416:16" // the places of the symbols
	for i, adapter := range clients {
		to := func(port, op string, flags ...string) (bool, string) {
			cmd := exec.Command("docker", append([]string{"run", "--rm", "--network", net, "--ip", fmt.Sprintf("%s%d", subnet, 40+i), image(adapter), "client", op,
				"--host", subnet + "20", "--target-netid", "192.0.2.10.1.1", "--target-port", port, "--local-netid", fmt.Sprintf("192.0.2.%d.1.1", 40+i)}, flags...)...)
			out, _ := cmd.Output()
			var a struct{ OK bool }
			_ = json.Unmarshal(out, &a)
			return a.OK, string(out)
		}
		run := func(op string, flags ...string) (bool, string) { return to("851", op, flags...) }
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
				t.Logf("%s %s: not tested: its library does not offer that, or in another form", adapter, c.args[0])
				continue
			}
			if c.args[0] == "identify" && (adapter == "adslib" || adapter == "pyads") { // AdsLib reads only the NetID
				c.want = `"netId":"192.0.2.10.1.1"`
			}
			if ok, out := run(c.args[0], c.args[1:]...); ok != c.ok || !strings.Contains(out, c.want) {
				t.Errorf("%s %v: %s", adapter, c.args, out)
			}
		}
		// The other device keeps its value, and there is no third one.
		if ok, out := to("852", "read", "--symbol", "Main.x", "--length", "4"); !ok || !strings.Contains(out, "09000000") {
			t.Errorf("%s: the second device: %s", adapter, out)
		}
		if ok, out := to("853", "read", "--symbol", "Main.x", "--length", "4"); ok || strings.Contains(out, "09000000") {
			t.Errorf("%s: a device that is not there: %s", adapter, out)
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
	id := container(t, append([]string{"--network", net, "--ip", fmt.Sprintf("%s%d", subnet, n), "-p", "127.0.0.1::48898", "-p", "127.0.0.1::48899/udp", image(adapter), "server", "--route", source + "=" + subnet + "1"}, flags...)...)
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

// answers waits until the .NET server answers: its router has one connection for
// an address, and has to notice the end of the last one. Only state is repeated.
func answers(t *testing.T, run func(string, ...string) (int, string), target string) {
	t.Helper()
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

// testSnapshot saves, changes and restores variables of the .NET server, which has no sum
// commands and no counter of online changes, and is always in Run.
func testSnapshot(t *testing.T, net string) {
	_, run := peer(t, net, "beckhoff-dotnet", 74)
	dir := t.TempDir()
	file, backup := filepath.Join(dir, "a.json"), filepath.Join(dir, "b.json")
	const target = "--target=192.0.2.10.1.1:25000"
	restore := []string{"snapshot", "restore", file, "--yes", "--single-requests", "--while-running", "--backup-file", backup}
	for _, s := range []step{
		{8, "hint: when the device has no sum commands", "", []string{"snapshot", "save", file, "Main.*"}},
		{0, "saved ", "", []string{"snapshot", "save", file, "Main.*", "--single-requests"}},
		{0, "all the same", "", []string{"snapshot", "validate", file, "--single-requests"}},
		{0, "Main.dint1 = 5 ", "", []string{"write", "Main.dint1", "5", "--yes"}},
		{0, "", "", []string{"write", "Main.string1", "changed", "--yes"}},
		{0, "Main.dint1    differs", "", []string{"snapshot", "validate", file, "--single-requests"}},
		{8, "outcome: not_sent", "", restore},
		{0, "2 of 2 variables are written and verified", "", append(restore, "--allow-undetected-online-change")},
		{0, "all the same", "", []string{"snapshot", "validate", file, "--single-requests"}},
	} {
		answers(t, run, target)
		s.args = append(s.args, target)
		s.check(t, run)
	}
	if out, err := os.ReadFile(backup); err != nil || !strings.Contains(string(out), `"changed"`) {
		t.Errorf("the backup lacks the old value: %v", err)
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
		{9, "login_refused", "wrong\n", append(append([]string{}, agreed...), "--format=json")},
		{2, "outcome: not_sent", "1\n", append(append([]string{}, add...), "--yes")},
		{0, "2 accepted, 0 refused, 0 unknown", "", []string{"sum", "write", "0x4020:40:DINT=-5", "0x4020:50:INT=7", "--yes"}},
		{0, "0x4020:0x28 = -5 (DINT)", "", []string{"read", "-g", "0x4020", "-o", "40", "--type", "DINT"}},
		{7, "0x1:0x0 = 7 (INT): refused: ", "", []string{"sum", "write", "0x4020:40:DINT=6", "1:0:INT=7", "0x4020:50:INT=8", "--yes"}},
		{0, "= 6 (DINT)", "", []string{"read", "-g", "0x4020", "-o", "40", "--type", "DINT"}},
		{0, "= 8 (INT)", "", []string{"read", "-g", "0x4020", "-o", "50", "--type", "INT"}},
		{0, "wrote %MD40 = -9 (DINT)", "", []string{"write", "%MD40:DINT", "--yes", "--", "-9"}},
		{0, "%MD40 = -9 (DINT)\n%MW50 = 8 (WORD)\n", "", []string{"read", "%MD40:DINT", "%MW50"}},
		{0, "= -9 (DINT)", "", []string{"read", "-g", "0x4020", "-o", "40", "--type", "DINT"}},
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
		{0, "returned [-200, 32767] (ARRAY [0..1] OF INT)\ntotals = [32667, -70000] (ARRAY [0..1] OF DINT)\n", "", call("Lists", "n=3", "samples=[100, -200, 32767]")},
		{0, "returned true (BOOL)\ntotal = 69995 (DINT)\nold = 70000 (DINT)\n", "", call("Exchange", "add=-5", "total=70000")},
		{0, "Main.block#Nothing was acknowledged", "", call("Nothing")},
		// The server answers with an error after the method ran.
		{6, "outcome: unknown", "", call("Mixed", "a=false", "b=1.5", "c=-2")},
		{3, "outcome: not_sent", "", call("Mixed", "a=true", "b=1.5")},
		{8, "outcome: not_sent", "", []string{"call", "Main.block#Nothing", "--yes", target}},
		{2, "outcome: not_sent", "", []string{"call", "Main.block#Nothing", allow, target}},
	} {
		answers(t, run, target)
		s.check(t, run)
	}
}

// testTypes writes the limits of every type to the .NET server and reads them
// back with other commands, and changes the state of the device.
func testTypes(t *testing.T, net string) {
	_, run := peer(t, net, "beckhoff-dotnet", 14, "--fixture", "types")
	const target = "--target=192.0.2.10.1.1:25000"
	args, want := []string{"read", target}, ""
	for _, c := range [][3]string{
		{"bool", "true", "BOOL"},
		{"byte", "255", "BYTE"},
		{"word", "65535", "WORD"},
		{"dword", "4294967295", "DWORD"},
		{"lword", "18446744073709551615", "LWORD"},
		{"sint", "127", "SINT"},
		{"usint", "255", "USINT"},
		{"int", "32767", "INT"},
		{"uint", "65535", "UINT"},
		{"dint", "2147483647", "DINT"},
		{"udint", "4294967295", "UDINT"},
		{"lint", "9223372036854775807", "LINT"},
		{"ulint", "18446744073709551615", "ULINT"},
		{"real", "3.4028235e+38", "REAL"},
		{"lreal", "1.7976931348623157e+308", "LREAL"},
		{"string", "\"ABCDEFGHI\u00e9\"", "STRING(10)"},
		{"wstring", "\"ABCDEFGH\u20ac\u00e9\"", "WSTRING(10)"},
		{"time", "T#49d17h2m47s295ms", "TIME"},
		{"date", "D#2106-02-07", "DATE"},
		{"tod", "TOD#23:59:59.999", "TIME_OF_DAY"},
		{"dt", "DT#2106-02-07-06:28:15", "DATE_AND_TIME"},
		{"ltime", "18446744073709551615", "LTIME"},
		{"enum", "High", "E_Small"},
		{"negative", "[32767, -32768, 1]", "ARRAY [-1..1] OF INT"},
		{"grid", "[[6, 5, 4], [3, 2, -1]]", "ARRAY [0..1][0..2] OF INT"},
		{"outer", `{"flag": false, "inner": {"small": 255, "large": -9223372036854775808}, "list": [-1, 0, 32767, -32768]}`, "ST_Outer"},
	} {
		name := "Types." + c[0]
		answers(t, run, target)
		step{0, "wrote " + name, "", []string{"write", target, "--yes", name, strings.Trim(c[1], `"`)}}.check(t, run)
		args, want = append(args, name), want+fmt.Sprintf("%s = %s (%s)\n", name, c[1], c[2])
	}
	for _, s := range []step{
		{0, want, "", args},
		{3, "outcome: not_sent", "", []string{"write", target, "--yes", "Types.sint", "128"}},
		{3, "outcome: not_sent", "", []string{"write", target, "--yes", "Types.string", "ABCDEFGHIJK"}},
		{0, "Types.sint = 127 (SINT)", "", []string{"read", target, "Types.sint"}},
		{2, "", "", []string{"control", "stop", target}},
		{0, "Run", "", []string{"state", target}},
		{0, "accepted the request for Stop", "", []string{"control", "stop", "--yes", target}},
		{0, "Stop", "", []string{"state", target}},
	} {
		answers(t, run, target)
		s.check(t, run)
	}
}

// testPyads has sum commands answered by the server of pyads. Its symbols have a
// blank where the null of a string belongs, so they are used by address.
func testPyads(t *testing.T, net string) {
	_, run := peer(t, net, "pyads", 15)
	const target = "--target=192.0.2.10.1.1:25000"
	for _, s := range []step{
		{0, "2 accepted, 0 refused, 0 unknown", "", []string{"sum", "write", target, "0x4020:3:INT=7", "0x4020:7:DINT=-5", "--yes"}},
		{0, "0x4020:0x7 = -5 (DINT)\n0x4020:0x3 = 7 (INT)\n", "", []string{"sum", "read", target, "0x4020:7:DINT", "0x4020:3:INT"}},
		{0, "= -5 (DINT)", "", []string{"read", target, "-g", "0x4020", "-o", "7", "--type", "DINT"}},
		{6, "malformed", "", []string{"read", target, "Main.int1"}},
	} {
		s.check(t, run)
	}
}
