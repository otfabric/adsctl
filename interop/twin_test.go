//go:build interop

// SPDX-License-Identifier: MIT

package interop

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// testTwin has the clients use the simulated PLC of docs/example: its start values, a
// value that changes by itself, a method, and requests that go wrong. It shows that they
// understand what adsctl serve does, and nothing about a PLC.
func testTwin(t *testing.T, net string) {
	bin := build(t, "adsctl", "GOOS=linux", "GOARCH="+docker(t, "image", "inspect", "-f", "{{.Architecture}}", image("adslib")))
	dir := filepath.Dir(bin)
	if err := os.Chmod(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	project, err := os.ReadFile("../docs/example/Tank.tmc")
	if err != nil {
		t.Fatal(err)
	}
	write(t, dir, "Tank.tmc", string(project))
	const values = `{"version": 1, "cycle": "50ms", "values": {"Main.stSettings.sName": "Demo tank"}, "persistent": ["Main.nBatches"],`
	write(t, dir, "faults.json", values+`
		"signals": [{"symbol": "Main.fbTank.fLevel", "form": "sine", "min": 20, "max": 80, "period": "10s"}],
		"methods": [{"symbol": "Main.fbTank", "method": "Drain", "return": true}],
		"faults": [
			{"name": "busy", "kind": "refuse", "code": "0x708", "operations": ["read"], "symbols": ["Main.stSettings.fHigh"]},
			{"name": "lost", "kind": "lose answer", "operations": ["write"], "symbols": ["Main.nBatches"]},
			{"name": "cut", "kind": "disconnect", "operations": ["read"], "symbols": ["Main.aTemperatures"]}]}`)
	write(t, dir, "restarts.json", values+`"faults": [{"name": "power cut", "kind": "restart", "from": "20s"}]}`)

	// Each device has clients with addresses of their own.
	address := func(host, i int) int { return 10*(host-160) + 80 + i }
	start := func(host int, scenario string) string {
		args := []string{"--network", net, "--ip", fmt.Sprint(subnet, host), "-v", dir + ":/srv:ro", "--entrypoint", "/srv/adsctl", "--no-healthcheck", image("adslib"),
			"serve", "--listen", ":48898", "--address", "192.0.2.10.1.1:851", "--compat", "dotnet-add-notification", "--project", "/srv/Tank.tmc", "--project-writable", "--scenario", "/srv/" + scenario}
		for i := range adapters {
			args = append(args, "--route", fmt.Sprintf("192.0.2.%d.1.1=%s%d", address(host, i), subnet, address(host, i)))
		}
		id := container(t, args...)
		docker(t, "exec", id, "/srv/adsctl", "serve", "--check", "--timeout", "30s")
		return id
	}
	type reply struct {
		OK     bool
		Result struct {
			Data        string
			Value       any
			ReturnValue any
			Samples     []struct{ Data string }
		}
		Error struct {
			Code     string
			ADSError *int
			Message  string
		}
	}
	client := func(t *testing.T, i, host int, op string, flags ...string) (r reply) {
		t.Helper()
		out, _ := exec.Command("docker", append([]string{"run", "--rm", "--network", net, "--ip", fmt.Sprint(subnet, address(host, i)), image(adapters[i]), "client", op,
			"--host", fmt.Sprint(subnet, host), "--target-netid", "192.0.2.10.1.1", "--target-port", "851", "--local-netid", fmt.Sprintf("192.0.2.%d.1.1", address(host, i))}, flags...)...).Output()
		if err := json.Unmarshal(out, &r); err != nil {
			t.Fatalf("%s %v: %q, %v", op, flags, out, err)
		}
		return r
	}
	each := func(t *testing.T, test func(t *testing.T, i int)) {
		t.Run("clients", func(t *testing.T) {
			for i, adapter := range adapters {
				t.Run(adapter, func(t *testing.T) { t.Parallel(); test(t, i) })
			}
		})
	}

	t.Run("faults", func(t *testing.T) {
		t.Parallel()
		const host = 170
		id := start(host, "faults.json")
		each(t, func(t *testing.T, i int) {
			read := func(name, length, want string) {
				t.Helper()
				if r := client(t, i, host, "read", "--symbol", name, "--length", length); !r.OK || r.Result.Data != want {
					t.Errorf("%s: %+v, want %s", name, r, want)
				}
			}
			read("Main.bEnabled", "1", "01")                            // of the symbol
			read("Main.stSettings.tTimeout", "4", "30750000")           // of the symbol, over that of the type
			read("Main.stSettings.sName", "10", "44656d6f2074616e6b00") // of the scenario
			name, value := "Main.stSettings.tTimeout", any(30000.0)
			if adapters[i] == "adslib" { // it finds only what is in the list of symbols, and no member
				name, value = "Main.bEnabled", true
			}
			if r := client(t, i, host, "read-value", "--symbol", name); adapters[i] != "ads-rs" && (!r.OK || r.Result.Value != value) { // that one decodes no values
				t.Errorf("%s: %+v", name, r)
			}
			// It changes without a write.
			r := client(t, i, host, "subscribe", "--symbol", "Main.fbTank.fLevel", "--mode", "on-change", "--cycle-ms", "50", "--max-delay-ms", "0", "--count", "4")
			if s := r.Result.Samples; !r.OK || len(s) < 4 || s[0].Data == s[1].Data || s[1].Data == s[2].Data {
				t.Errorf("fLevel: %+v", r)
			}
			if slices.Contains([]string{"beckhoff-dotnet", "ads-client"}, adapters[i]) { // the others call no methods
				if r := client(t, i, host, "call", "--symbol", "Main.fbTank", "--method", "Drain", "--arguments", `{"fDownTo": 30}`); !r.OK || r.Result.ReturnValue != true {
					t.Errorf("Drain: %+v", r)
				}
			}
			if r := client(t, i, host, "read", "--symbol", "Main.stSettings.fHigh", "--length", "4"); r.OK || r.Error.ADSError == nil || *r.Error.ADSError != 0x708 {
				t.Errorf("refused: %+v", r)
			}
			// AdsLib has a code of its own for a connection that is gone, 0x1A.
			if r := client(t, i, host, "read", "--symbol", "Main.aTemperatures", "--length", "12", "--timeout-ms", "2000"); r.OK || r.Error.ADSError != nil && *r.Error.ADSError != 0x1A {
				t.Errorf("disconnected: %+v", r)
			}
			// No answer, and it was written all the same: the client cannot know.
			if r := client(t, i, host, "write", "--symbol", "Main.nBatches", "--data", fmt.Sprintf("%02x000000", i+1), "--timeout-ms", "1000"); r.OK || r.Error.Code != "timeout" {
				t.Errorf("no answer: %+v", r)
			}
		})
		log := docker(t, "logs", id)
		for _, fault := range []string{"busy", "lost", "cut"} {
			for i, adapter := range adapters {
				if !slices.ContainsFunc(strings.Split(log, "\n"), func(line string) bool {
					return strings.Contains(line, "FaultHappened") && strings.Contains(line, fault) && strings.Contains(line, fmt.Sprintf("192.0.2.%d.1.1:", address(host, i)))
				}) {
					t.Errorf("%s: no fault %q in the log", adapter, fault)
				}
			}
		}
		if r := client(t, 0, host, "read", "--symbol", "Main.nBatches", "--length", "4"); !r.OK || r.Result.Data == "64000000" {
			t.Errorf("nothing was written: %+v", r)
		}
		docker(t, "stop", id)
		if code := docker(t, "inspect", "-f", "{{.State.ExitCode}}", id); code != "0" {
			t.Errorf("exit %s after SIGTERM", code)
		}
	})

	t.Run("restarts", func(t *testing.T) {
		t.Parallel()
		const host = 171
		id := start(host, "restarts.json")
		for symbol, data := range map[string]string{"Main.nBatches": "07000000", "Main.bEnabled": "00"} {
			if r := client(t, 0, host, "write", "--symbol", symbol, "--data", data); !r.OK {
				t.Fatalf("%s: %+v", symbol, r)
			}
		}
		until(t, "a restart", func() bool { return strings.Contains(docker(t, "logs", id), "DeviceRestarted") })
		each(t, func(t *testing.T, i int) {
			for symbol, want := range map[string]string{"Main.nBatches": "07000000", "Main.bEnabled": "01"} { // persistent, and not
				if r := client(t, i, host, "read", "--symbol", symbol, "--length", fmt.Sprint(len(want)/2)); !r.OK || r.Result.Data != want {
					t.Errorf("%s: %+v, want %s", symbol, r, want)
				}
			}
		})
	})
}
