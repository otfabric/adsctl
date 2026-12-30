// SPDX-License-Identifier: MIT

package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/otfabric/go-ads/ams"
	"github.com/otfabric/go-ads/twin"

	"github.com/otfabric/adsctl/internal/errs"
)

const (
	tank  = "../docs/example/Tank.tmc"
	story = "../docs/example/scenario.json"
)

func write(t *testing.T, name, text string) string {
	t.Helper()
	name = filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(name, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return name
}

// The project has its start values, also without a scenario.
func TestServeStartValues(t *testing.T) {
	address, _ := serve(t, "--route", route, "--project", tank)
	if code, out, errOut := run(t, "read", "Main.nBatches", "Main.stSettings.sName", "Main.stSettings.tTimeout", "-H", address, "-t", "127.0.0.1.1.1"); code != 0 || !strings.Contains(out, "Main.nBatches = 100 ") || !strings.Contains(out, "Tank 1") || !strings.Contains(out, "30s") {
		t.Errorf("exit %d, %s%s", code, out, errOut)
	}
}

func TestServeScenario(t *testing.T) {
	scenario := write(t, "scenario.json", `{"version":1,"cycle":"5ms","values":{"Main.stSettings.sName":"Mine"},"persistent":["Main.nBatches"],
		"signals":[{"symbol":"Main.fbTank.fLevel","form":"ramp","from":10,"to":20,"over":"1ms"}],
		"methods":[{"symbol":"Main.fbTank","method":"Drain","return":true}],
		"faults":[{"name":"denied","kind":"refuse","code":"0x704","symbols":["Main.bEnabled"]}]}`)
	address, stop := serve(t, "--route", route, "--project", tank, "--project-writable", "--scenario", scenario, "--allow-control")
	to := []string{"-H", address, "-t", "127.0.0.1.1.1"}
	eventually(t, "--timeout", growing, func(code int, out, _ string) bool { return code == 0 && strings.Contains(out, "= 20 ") }, append([]string{"read", "Main.fbTank.fLevel"}, to...)...)
	for _, c := range []struct {
		code int
		want string
		args []string
	}{
		{0, "Mine", []string{"read", "Main.stSettings.sName"}},
		{0, "", []string{"write", "Main.nBatches", "7", "--yes"}},
		{0, "true", []string{"call", "Main.fbTank#Drain", "fDownTo=10", "--yes"}},
		{errs.ExitProtocol, "0x704", []string{"read", "Main.bEnabled"}},
		{0, "", []string{"control", "stop", "--yes"}},
		{0, "Stop", []string{"state"}},
		{0, "", []string{"control", "run", "--yes"}},
		{0, "Run", []string{"state"}},
		{0, "", []string{"control", "config", "--yes"}},
		{0, "Config", []string{"state"}},
	} {
		if code, out, errOut := run(t, append(c.args, to...)...); code != c.code || !strings.Contains(out+errOut, c.want) {
			t.Errorf("%v: exit %d, %s%s", c.args, code, out, errOut)
		}
	}
	events := stop()
	for _, want := range []string{`"event":"FaultHappened","target":"127.0.0.1.1.1:851"`, `"fault":"denied","source":"127.0.0.1.1.1:`, `"event":"DeviceStopped"`, `"event":"DeviceStarted"`} {
		if !strings.Contains(events, want) {
			t.Errorf("no %s in\n%s", want, events)
		}
	}
}

// The files of the documentation work, and a configuration names both relative to itself.
func TestServeExample(t *testing.T) {
	dir := t.TempDir()
	for _, name := range []string{tank, story} {
		b, err := os.ReadFile(name)
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, filepath.Base(name)), b, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	config := filepath.Join(dir, "plant.json")
	if err := os.WriteFile(config, []byte(`{"routes":[{"netId":"127.0.0.1.1.1","ip":"127.0.0.1"}],"devices":[
		{"address":"192.0.2.10.1.1:851","project":{"file":"Tank.tmc"},"scenario":"scenario.json","areas":[{"area":"data","size":4}]},
		{"address":"192.0.2.11.1.1:851","project":{"file":"Tank.tmc"}}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	address, _ := serve(t, "--config", config)
	for target, want := range map[string]string{"192.0.2.10.1.1": "Demo tank", "192.0.2.11.1.1": "Tank 1"} {
		if code, out, errOut := run(t, "read", "Main.stSettings.sName", "-H", address, "-t", target); code != 0 || !strings.Contains(out, want) {
			t.Errorf("exit %d, %s%s", code, out, errOut)
		}
	}
	if code, out, errOut := run(t, "serve", "--check", "--listen", address); code != 0 || !strings.Contains(out, address+" accepts connections") {
		t.Errorf("exit %d, %s%s", code, out, errOut)
	}
}

func TestServeScenarioErrors(t *testing.T) {
	empty := write(t, "empty.json", `{"version":1}`)
	config := func(device string) string {
		return write(t, "device.json", `{"address":"127.0.0.1.1.1:851","scenario":"`+empty+`",`+device+`}`)
	}
	project := `"project":{"file":"` + tank + `"}`
	if p, err := filepath.Abs(tank); err != nil {
		t.Fatal(err)
	} else {
		project = `"project":{"file":"` + filepath.ToSlash(p) + `"}`
	}
	for name, c := range map[string]struct {
		code int
		want string
		args []string
	}{
		"no project":             {errs.ExitUsage, "--scenario needs a project", []string{"--scenario", empty}},
		"none in the file":       {errs.ExitInvalidInput, "a scenario needs a project", []string{"--config", config(`"name":"x"`)}},
		"no file":                {errs.ExitInvalidInput, "scenario: open", []string{"--project", tank, "--scenario", empty + "x"}},
		"a directory":            {errs.ExitInvalidInput, "scenario: ", []string{"--project", tank, "--scenario", filepath.Dir(empty)}},
		"not a scenario":         {errs.ExitInvalidInput, "no.json", []string{"--project", tank, "--scenario", write(t, "no.json", "{}")}},
		"another project":        {errs.ExitInvalidInput, "Main.none", []string{"--project", tank, "--scenario", write(t, "other.json", `{"version":1,"values":{"Main.none":1}}`)}},
		"no such project":        {errs.ExitInvalidInput, "project: open", []string{"--project", tank + "x", "--scenario", empty}},
		"other symbols":          {errs.ExitInvalidInput, `under "values"`, []string{"--project", tank, "--scenario", empty, "--symbol", "Main.x:INT"}},
		"a wrong area":           {errs.ExitInvalidInput, "area", []string{"--config", config(project + `,"areas":[{"area":"X","size":4}]`)}},
		"a wrong second address": {errs.ExitInvalidInput, "address", []string{"--config", write(t, "second.json", `{"devices":[{"address":"192.0.2.1.1.1:851"},{"address":"x",`+project+`,"scenario":"s.json"}]}`)}},
		"a wrong address":        {errs.ExitInvalidInput, "address", []string{"--project", tank, "--scenario", empty, "--address", "x"}},
		"several devices":        {errs.ExitUsage, "--project is for one device", []string{"--project", tank, "--scenario", empty, "--config", write(t, "two.json", `{"devices":[{"address":"127.0.0.1.1.1:851"}]}`)}},
		"check, no port":         {errs.ExitUsage, "needs the port", []string{"--check", "--listen", "127.0.0.1:0"}},
		"check, no address":      {errs.ExitInvalidInput, "--listen", []string{"--check", "--listen", "x"}},
		"check, nobody is up":    {errs.ExitTransport, "nothing accepts connections at 127.0.0.1:1 within 100ms", []string{"--check", "--listen", "0.0.0.0:1", "--timeout", "100ms"}},
		"check, nobody, IPv6":    {errs.ExitTransport, "[::1]:1", []string{"--check", "--listen", "[::]:1", "--timeout", "1ms"}},
		"check, without a host":  {errs.ExitTransport, "127.0.0.1:1", []string{"--check", "--listen", ":1", "--timeout", "1ms"}},
	} {
		if code, _, errOut := run(t, append([]string{"serve", "--route", route}, c.args...)...); code != c.code || !strings.Contains(errOut, c.want) {
			t.Errorf("%s: exit %d, %s", name, code, errOut)
		}
	}
}

func TestTwinEvent(t *testing.T) {
	r, text := newTwinEvent(time.Date(2026, 12, 30, 1, 0, 0, 0, time.UTC), ams.Addr{Port: 851}, twin.Event{Time: 2 * time.Second, Kind: twin.TaskFailed, Task: "scenario", Err: errors.New("why\x1b")})
	if text != `2026-12-30T01:00:00Z TaskFailed: 0.0.0.0.0.0:851 at 2s: why\x1b` || r.Reason != "why\x1b" {
		t.Errorf("%q %+v", text, r)
	}
}

func TestTwinEnded(t *testing.T) {
	var errOut bytes.Buffer
	a := &app{errOut: &errOut}
	a.twinEnded(nil, 0)
	if a.twinEnded(errors.New("late"), 3); errOut.String() != "warning: a device did not end: late\nwarning: 3 events of a scenario were not printed\n" {
		t.Error(errOut.String())
	}
}

// A few bytes can ask for start values that take very much memory.
func TestServeLargeStart(t *testing.T) {
	large := strings.Replace(projectFile, "</DataArea>", `<Symbol><Name>Main.large</Name><BitSize>4000000000</BitSize><BaseType>BYTE</BaseType><ArrayInfo><LBound>1</LBound><Elements>500000000</Elements></ArrayInfo><Default><SubItem><Name>[1]</Name><Value>1</Value></SubItem></Default></Symbol></DataArea>`, 1)
	if code, _, errOut := run(t, "serve", "--route", route, "--project", write(t, "Plc.tmc", large)); code != errs.ExitInvalidInput || !strings.Contains(errOut, "limit") {
		t.Errorf("exit %d, %s", code, errOut)
	}
}

func TestGenerateGo(t *testing.T) {
	code, out, errOut := run(t, "generate", "go", "--project", tank, "--symbol", "Main.fbTank", "--rename", "FB_Tank=Tank", "--package", "plant")
	if code != 0 || errOut != "" || !strings.HasPrefix(out, generatedBy) || !strings.Contains(out, "package plant") || !strings.Contains(out, "NewReadOnlySymbol[Tank]") || strings.Contains(out, "bEnabled") {
		t.Errorf("exit %d, %s%s", code, out, errOut)
	}

	file := filepath.Join(t.TempDir(), "plc.go")
	generate := func(args ...string) (int, string, string) {
		return run(t, append([]string{"generate", "go", "--project", tank, "--out", file}, args...)...)
	}
	if code, out, errOut := generate("--format", "json"); code != 0 {
		t.Errorf("exit %d, %s%s", code, out, errOut)
	} else {
		var doc struct{ Result generated }
		if err := json.Unmarshal([]byte(out), &doc); err != nil || doc.Result.Symbols != 6 || doc.Result.File != file || doc.Result.Omitted == nil {
			t.Errorf("%v %s", err, out)
		}
	}
	first, err := os.Stat(file)
	if err != nil {
		t.Fatal(err)
	}
	if code, _, errOut := generate(); code != 0 {
		t.Error(code, errOut)
	}
	if again, err := os.Stat(file); err != nil || !os.SameFile(first, again) {
		t.Error("the same code was written again", err)
	}
	if code, out, errOut := generate("--package", "other"); code != 0 || !strings.Contains(out, "with 6 symbols") {
		t.Error(code, out, errOut)
	}
	if err := os.WriteFile(file, []byte("package mine\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, errOut := generate(); code != errs.ExitInvalidInput || !strings.Contains(errOut, "--overwrite") {
		t.Error(code, errOut)
	}
	if os.Geteuid() > 0 { // root reads every file, and Windows has no such rights
		if err := os.Chmod(file, 0); err != nil {
			t.Fatal(err)
		}
		if code, _, errOut := generate(); code != errs.ExitInvalidInput || !strings.Contains(errOut, "permission") {
			t.Error(code, errOut)
		}
	}
	if code, _, errOut := generate("--overwrite"); code != 0 {
		t.Error(code, errOut)
	}

	for name, c := range map[string]struct {
		code int
		want string
		args []string
	}{
		"JSON to stdout": {errs.ExitUsage, "needs --out", []string{"--project", tank, "--format", "json"}},
		"no project":     {errs.ExitUsage, "project", nil},
		"no such file":   {errs.ExitInvalidInput, "project: open", []string{"--project", "none"}},
		"rename":         {errs.ExitUsage, "--rename", []string{"--project", tank, "--rename", "x"}},
		"rename twice":   {errs.ExitUsage, "--rename", []string{"--project", tank, "--rename", "x=y", "--rename", "x=z"}},
		"no such name":   {errs.ExitInvalidInput, "Main.none", []string{"--project", tank, "--symbol", "Main.none"}},
		"a directory":    {errs.ExitInvalidInput, "is a directory", []string{"--project", tank, "--out", t.TempDir()}},
		"no directory":   {errs.ExitInvalidInput, "none", []string{"--project", tank, "--out", "none/plc.go"}},
	} {
		if code, out, errOut := run(t, append([]string{"generate", "go"}, c.args...)...); code != c.code || !strings.Contains(out+errOut, c.want) {
			t.Errorf("%s: exit %d, %s%s", name, code, out, errOut)
		}
	}

	left := strings.Replace(projectFile, "</DataArea>", `<Symbol><Name>Main.g</Name><BitSize>128</BitSize><BaseType>GUID</BaseType></Symbol></DataArea>`, 1)
	if code, _, errOut := run(t, "generate", "go", "--project", write(t, "Plc.tmc", left)); code != 0 || !strings.Contains(errOut, "warning: no code for Main.") {
		t.Error(code, errOut)
	}
}

// Ctrl+C ends the wait, and is no answer about the simulator.
func TestCheckInterrupted(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := (&app{timeout: time.Hour}).checkServe(ctx, "127.0.0.1:1"); !errors.Is(err, context.Canceled) {
		t.Error(err)
	}
}
