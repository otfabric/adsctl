// SPDX-License-Identifier: MIT

package cmd

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/bootproject"
	"github.com/otfabric/go-ads/client"
	"github.com/otfabric/go-ads/server"

	"github.com/otfabric/adsctl/internal/errs"
)

// booted is a device in Config with a boot project, that tells about its starts.
func booted(t *testing.T, state *adscodec.SystemState) fileDevice {
	t.Helper()
	d := newFileDevice(t, allFiles, func(s *server.Server) error {
		s.SetState(state.DeviceState)
		return s.HandleRead(adscodec.GroupSystemState, func(context.Context, server.Request) ([]byte, error) { return state.Append(nil), nil })
	})
	d.boot("CurrentConfig.xml", "<x/>")
	d.boot("Plc/Port_851.app", "program")
	return d
}

func (d fileDevice) boot(path, content string) {
	d.t.Helper()
	path = filepath.Join(d.dir, "Boot", filepath.FromSlash(path))
	if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o700), os.WriteFile(path, []byte(content), 0o600)); err != nil {
		d.t.Fatal(err)
	}
}

func (d fileDevice) holds(path, want string) {
	d.t.Helper()
	if b, err := os.ReadFile(filepath.Join(d.dir, "Boot", filepath.FromSlash(path))); err != nil || string(b) != want {
		d.t.Errorf("%s: %q, %v; want %q", path, b, err, want)
	}
}

func inConfig() *adscodec.SystemState {
	return &adscodec.SystemState{DeviceState: adscodec.DeviceState{ADS: adscodec.StateConfig}, RestartIndex: 1}
}

func TestProject(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	at := func(name string) string { return filepath.Join(dir, name) }
	d := booted(t, inConfig())
	project := func(list ...textCase) {
		t.Helper()
		for _, c := range list {
			args := append([]string{"project"}, c.args...)
			if c.args[0] != "inspect" && c.args[0] != "diff" {
				args = append(args, d.conn...)
			}
			if code, out, errOut := run(t, args...); code != c.code || !strings.Contains(out+errOut, c.want) {
				t.Errorf("%v: exit %d, %s%s; want %d with %s", c.args, code, out, errOut, c.code, c.want)
			}
		}
	}
	project(
		textCase{0, "saved 2 files with 11 bytes of 127.0.0.1.1.1", []string{"backup", at("a.zip")}},
		textCase{errs.ExitInvalidInput, "local_file_exists", []string{"backup", at("a.zip"), "--format", "json"}},
		textCase{0, `"missing": []`, []string{"backup", at("a.zip"), "--overwrite", "--format", "json"}},
		textCase{errs.ExitInvalidInput, "is a directory", []string{"backup", dir}},
		textCase{errs.ExitInvalidInput, "no such file", []string{"backup", at("none/a.zip")}},
		textCase{errs.ExitInvalidInput, "no_match", []string{"backup", at("x.zip"), "--exclude", "nobody", "--format", "json"}},
		textCase{0, "not complete", []string{"backup", at("part.zip"), "--exclude", "Plc/Port_851.app"}},
		textCase{0, "Plc/Port_851.app", []string{"inspect", at("a.zip")}},
		textCase{errs.ExitInvalidInput, "is a directory", []string{"inspect", dir}},
		textCase{errs.ExitInvalidInput, "no such file", []string{"inspect", at("none.zip")}},
		textCase{0, `"sha256": "`, []string{"inspect", at("a.zip"), "--format", "json"}},
		textCase{0, "(missing: left out)", []string{"inspect", at("part.zip")}},
		textCase{errs.ExitInvalidInput, "no such file", []string{"inspect", at("none")}},
		textCase{0, "2 files, all the same", []string{"diff", at("a.zip"), at("a.zip")}},
		textCase{errs.ExitFindings, "unreadable: left out", []string{"diff", at("a.zip"), at("part.zip")}},
		textCase{errs.ExitInvalidInput, "no such file", []string{"diff", at("none"), at("a.zip")}},
		textCase{errs.ExitInvalidInput, "no such file", []string{"diff", at("a.zip"), at("none")}},
		textCase{errs.ExitInvalidInput, "no such file", []string{"validate", at("none")}},
		textCase{errs.ExitInvalidInput, "no such file", []string{"restore", at("none")}},
		textCase{0, "2 files, all the same", []string{"validate", at("a.zip")}},
		textCase{errs.ExitInvalidInput, "no_match", []string{"validate", at("a.zip"), "--exclude", "nobody", "--format", "json"}},
		textCase{errs.ExitFindings, "1 files stop a restore", []string{"validate", at("part.zip")}},
		textCase{0, "nothing to restore", []string{"restore", at("a.zip"), "--yes"}},
	)
	if info, err := os.Stat(at("a.zip")); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("%v, %v", info.Mode(), err)
	}
	b, err := os.ReadFile(at("a.zip"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(at("bad.zip"), b[:len(b)-1], 0o600); err != nil {
		t.Fatal(err)
	}
	project(textCase{errs.ExitInvalidInput, "project_file", []string{"inspect", at("bad.zip"), "--format", "json"}})

	// The program changes and comes back. The backup leads to the changed one again.
	d.boot("Plc/Port_851.app", "another")
	d.boot("Plc/later", "stays")
	project(
		textCase{0, "Plc/Port_851.app  differs", []string{"validate", at("a.zip")}},
		textCase{0, "1 files are only on the device", []string{"validate", at("a.zip")}},
		textCase{errs.ExitUsage, "Plc/Port_851.app  differs", []string{"restore", at("a.zip")}},
		textCase{errs.ExitUsage, `"outcome": "not_sent"`, []string{"restore", at("a.zip"), "--format", "json"}},
		textCase{errs.ExitInvalidInput, "no such file", []string{"restore", at("a.zip"), "--exclude", "nobody"}},
		textCase{errs.ExitInvalidInput, "give another --backup-file", []string{"restore", at("a.zip"), "--yes", "--backup-file", at("part.zip")}},
		textCase{errs.ExitInvalidInput, "is a directory", []string{"restore", at("a.zip"), "--yes", "--backup-file", dir}},
		textCase{errs.ExitInvalidInput, "no such file", []string{"restore", at("a.zip"), "--yes", "--backup-file", at("none/b.zip")}},
		textCase{errs.ExitInvalidInput, "Plc/Port_851.app: not in the archive left out", []string{"restore", at("part.zip"), "--yes"}},
	)
	d.holds("Plc/Port_851.app", "another")
	project(textCase{0, "1 of 1 files are written and verified", []string{"restore", at("a.zip"), "--yes", "--backup-file", at("b.zip")}})
	d.holds("Plc/Port_851.app", "program")
	d.holds("Plc/later", "stays")
	project(textCase{0, `"complete": true`, []string{"restore", at("b.zip"), "--yes", "--format", "json"}})
	d.holds("Plc/Port_851.app", "another")
	made, err := filepath.Glob(at("b.before-*.zip"))
	if err != nil || len(made) != 1 {
		t.Fatal(made, err)
	}
	project(
		textCase{0, "differs", []string{"validate", made[0]}},
		textCase{0, "1 files were excluded", []string{"restore", at("a.zip"), "--yes", "--exclude", "Plc/Port_851.app"}},
	)
}

// Each of these stops a restore until its flag is given.
func TestProjectConsent(t *testing.T) {
	t.Parallel()
	for name, tt := range map[string]struct {
		state      adscodec.SystemState
		netID      byte
		code, flag string
	}{
		"Run":       {adscodec.SystemState{DeviceState: adscodec.DeviceState{ADS: adscodec.StateRun}, RestartIndex: 1}, 127, "system_state", "--not-in-config"},
		"no starts": {adscodec.SystemState{DeviceState: adscodec.DeviceState{ADS: adscodec.StateConfig}}, 127, "system_state", "--allow-undetected-restart"},
		"another":   {*inConfig(), 10, "project_other_device", "--other-device"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			d := booted(t, &tt.state)
			file := filepath.Join(t.TempDir(), "a.zip")
			if code, _, errOut := run(t, append([]string{"project", "backup", file}, d.conn...)...); code != 0 {
				t.Fatal(errOut)
			}
			p, err := openProject(file)
			if err != nil {
				t.Fatal(err)
			}
			p.Device.NetID[0] = tt.netID
			if err := keep(p, file, true); err != nil {
				t.Fatal(err)
			}
			d.boot("CurrentConfig.xml", "<other/>")
			if code, out, _ := run(t, append([]string{"project", "validate", file}, d.conn...)...); code != 0 || tt.flag != "--allow-undetected-restart" && !strings.Contains(out, "a restore needs "+tt.flag) {
				t.Errorf("exit %d, %s", code, out)
			}
			restore := append([]string{"project", "restore", file, "--yes", "--format", "json"}, d.conn...)
			if code, out, _ := run(t, restore...); code != errs.ExitUsage || !strings.Contains(out, tt.code) || !strings.Contains(out, tt.flag) || !strings.Contains(out, `"not_sent"`) {
				t.Errorf("exit %d, %s", code, out)
			}
			d.holds("CurrentConfig.xml", "<other/>")
			if code, out, errOut := run(t, append(restore, tt.flag)...); code != 0 {
				t.Errorf("exit %d, %s%s", code, out, errOut)
			}
			d.holds("CurrentConfig.xml", "<x/>")
		})
	}
}

// What cannot be saved, or changes meanwhile, is told, and ends with the exit code 7.
func TestProjectBackupIncomplete(t *testing.T) {
	t.Parallel()
	d := booted(t, inConfig())
	d.boot("bad;name\u00e9", "1") // no request can have this name
	name := filepath.Join(t.TempDir(), "a.zip")
	added := false
	tap := newTap(t, d.conn[1], func(b []byte) []byte {
		if !added && bytes.Contains(b, le(adscodec.GroupFileOpen)) {
			added = true
			d.boot("later", "")
		}
		return b
	})
	code, out, errOut := run(t, append([]string{"project", "backup", name, "-H", tap.address}, d.conn[2:]...)...)
	if code != errs.ExitPartial || !strings.Contains(errOut, "is not in the archive") || !strings.Contains(errOut, "while it was saved: later: new") || !strings.Contains(out, "not complete") {
		t.Errorf("exit %d, %s%s", code, out, errOut)
	}
	if code, out, _ := run(t, "project", "inspect", name); code != 0 || !strings.Contains(out, "while it was saved: later: new") {
		t.Errorf("exit %d, %s", code, out)
	}
}

// TwinCAT starts after the first file: the rest is not sent, and the exit code is 7.
func TestProjectRestoreStops(t *testing.T) {
	t.Parallel()
	state := inConfig()
	d := booted(t, state)
	name := filepath.Join(t.TempDir(), "a.zip")
	if code, _, errOut := run(t, append([]string{"project", "backup", name}, d.conn...)...); code != 0 {
		t.Fatal(errOut)
	}
	change := func() { d.boot("CurrentConfig.xml", "<other/>"); d.boot("Plc/Port_851.app", "another") }
	change()
	renamed := false
	tap := newTap(t, d.conn[1], func(b []byte) []byte {
		if !renamed && bytes.Contains(b, le(adscodec.GroupFileRename)) {
			renamed = true
			state.RestartIndex++
		}
		return b
	})
	code, out, errOut := run(t, append([]string{"project", "restore", name, "--yes", "-H", tap.address}, d.conn[2:]...)...)
	if code != errs.ExitPartial || !strings.Contains(errOut, "the restore stopped: ") || !strings.Contains(out, "1 of 2 files") || !strings.Contains(out, "not_sent") || !strings.Contains(out, "Do not start TwinCAT") {
		t.Errorf("exit %d, %s%s", code, out, errOut)
	}
	d.holds("CurrentConfig.xml", "<x/>")
	d.holds("Plc/Port_851.app", "another")

	// The output fails: with a restore, that says nothing about the files.
	change()
	for want, args := range map[string][]string{"outcome: unknown": {"restore", name, "--yes"}, "outcome: not_sent": {"restore", name}, "adsctl": {"validate", name}, "disk": {"backup", name, "--overwrite"}} {
		var failed bytes.Buffer
		if code := Run(t.Context(), append(append([]string{"project"}, args...), d.conn...), failingWriter{}, &failed); code != errs.ExitInternal || strings.HasPrefix(want, "outcome") && !strings.Contains(failed.String(), want) {
			t.Errorf("%v: exit %d, %s", args, code, &failed)
		}
	}
	for _, args := range [][]string{{"validate", name}, {"restore", name}, {"restore", name, "--yes"}, {"backup", name, "--overwrite"}} {
		args = append(append([]string{"project"}, args...), to(silent(t))...)
		if code, _, errOut := run(t, append(args, "--timeout", "50ms")...); code != errs.ExitTimeout {
			t.Errorf("%v: exit %d, %s", args, code, errOut)
		}
	}
}

// Of many files that stop a restore, the rest is a number.
func TestProjectManyProblems(t *testing.T) {
	var errOut bytes.Buffer
	e := &bootproject.ProblemsError{Problems: make([]bootproject.Difference, maxWarnings+2)}
	if err := (&app{errOut: &errOut}).projectNotRestored(e); !errors.Is(err, bootproject.ErrNotRestorable) || !strings.Contains(errOut.String(), "2 more: adsctl project validate") {
		t.Errorf("%v, %s", err, &errOut)
	}
	for _, c := range []struct{ err, want error }{{adscodec.CodeBusy, errs.ErrPartial}, {context.Canceled, errs.ErrStopped}} {
		if err := (projectRestore{}).end(c.err); !errors.Is(err, c.want) {
			t.Error(err)
		}
	}
	if e := errs.Classify(bootproject.ErrLimit); e.Code != "limit" {
		t.Errorf("%+v", e)
	}
}

// A result that is not complete, as people and programs see it.
func TestProjectRestoreText(t *testing.T) {
	lost := fmt.Errorf("write: %w", client.ErrOutcomeUnknown)
	r := &bootproject.Result{Plan: &bootproject.Plan{Files: []bootproject.Difference{{Path: "x", Status: bootproject.LeftOut}, {Path: "y", Status: bootproject.OnlyThere}}}, Writes: []bootproject.Write{
		{Path: "a", Outcome: bootproject.Written}, {Path: "b", Outcome: bootproject.NotVerified, Err: lost}, {Path: "c", Outcome: bootproject.OutcomeUnknown, Temporary: "t.tmp", Err: lost}, {Path: "d", Outcome: bootproject.NotSent}, {Path: "e", Outcome: bootproject.NotWritten, Err: lost}}}
	out, text := newProjectRestore(r, "before.zip", lost)
	if out.Complete || out.Error == nil || len(out.Excluded) != 1 || len(out.OnlyThere) != 1 || !out.Writes[0].Verified || out.Writes[1].Verified {
		t.Errorf("%+v", out)
	}
	for i, want := range []string{errs.Accepted, errs.Accepted, errs.Unknown, errs.NotSent, errs.Refused} {
		if out.Writes[i].Outcome != want {
			t.Errorf("%+v, want %s", out.Writes[i], want)
		}
	}
	for _, want := range []string{"1 of 5 files", "t.tmp", "NOT complete", "Do not start TwinCAT", "before.zip"} {
		if !strings.Contains(text, want) {
			t.Errorf("no %q in %s", want, text)
		}
	}
}
