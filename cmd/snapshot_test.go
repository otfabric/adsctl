// SPDX-License-Identifier: MIT

package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/ams"
	"github.com/otfabric/go-ads/server"
	"github.com/otfabric/go-ads/snapshot"

	"github.com/otfabric/adsctl/internal/errs"
)

// kept is a PLC with persistent variables, in Stop. It tells about online changes.
func kept(t *testing.T, port uint16, more ...server.Symbol) (*server.Server, string) {
	t.Helper()
	s, err := server.New(ams.Addr{NetID: ams.NetID{127, 0, 0, 1, 1, 1}, Port: port}, server.InsecureAllowAnyClient())
	if err != nil {
		t.Fatal(err)
	}
	s.SetState(adscodec.DeviceState{ADS: adscodec.StateStop})
	err = s.AddTypes(adscodec.DataType{Name: "ST_Axis", DataType: 65, Size: 8, Members: []adscodec.DataType{
		{Name: "offset", Type: "REAL", DataType: 4, Size: 4}, {Name: "count", Type: "DINT", DataType: 3, Offset: 4, Size: 4}}})
	for _, x := range append([]server.Symbol{
		{Name: "Main.axis", Type: "ST_Axis", Writable: true, Persistent: true},
		{Name: "Main.count", Type: "DINT", Writable: true, Persistent: true, Data: []byte{7, 0, 0, 0}},
		{Name: "Main.other", Type: "INT", Writable: true},
		{Name: "TwinCAT_SystemInfoVarList._AppInfo.OnlineChangeCnt", Type: "UDINT"},
	}, more...) {
		err = errors.Join(err, s.AddSymbol(x))
	}
	if err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = s.Serve(ln) }()
	t.Cleanup(func() { _ = s.Close(); <-s.Done() })
	return s, ln.Addr().String()
}

func TestSnapshot(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	at := func(name string) string { return filepath.Join(dir, name) }
	s, address := kept(t, 851)
	check(t, address, []textCase{
		{0, "saved 2 variables of 127.0.0.1.1.1:851", []string{"snapshot", "save", at("a.json"), "--read-twice"}},
		{errs.ExitInvalidInput, "local_file_exists", []string{"snapshot", "save", at("a.json"), "--format", "json"}},
		{0, `"missing": [`, []string{"snapshot", "save", at("a.json"), "--overwrite", "--format", "json"}},
		{errs.ExitInvalidInput, "local_file", []string{"snapshot", "save", dir, "--format", "json"}},
		{errs.ExitInvalidInput, "no such file", []string{"snapshot", "save", at("none/a.json")}},
		{errs.ExitInvalidInput, "no_match", []string{"snapshot", "save", at("x.json"), "Nobody.*", "--format", "json"}},
		{0, "not complete", []string{"snapshot", "save", at("part.json"), "--exclude", "Main.count"}},
		{0, "nothing to restore", []string{"snapshot", "restore", at("a.json"), "--yes"}},
		{0, "2 variables, all the same", []string{"snapshot", "validate", at("a.json")}},
	})
	if info, err := os.Stat(at("a.json")); err != nil || info.Mode().Perm() != 0o600 {
		t.Errorf("%v, %v", info.Mode(), err)
	}

	for _, c := range []textCase{
		{0, "Main.axis", []string{"inspect", at("a.json")}},
		{0, "Main.count", []string{"inspect", at("a.json"), "main.C*"}},
		{0, "(missing: left out)", []string{"inspect", at("part.json")}},
		{0, `"value": 7`, []string{"inspect", at("a.json"), "--format", "json"}},
		{errs.ExitInvalidInput, "no such variable", []string{"inspect", at("a.json"), "Main.axis.offset"}},
		{errs.ExitInvalidInput, "open", []string{"inspect", at("none")}},
		{0, "all the same", []string{"diff", at("a.json"), at("a.json")}},
		{errs.ExitFindings, "missing: left out", []string{"diff", at("a.json"), at("part.json")}},
		{errs.ExitInvalidInput, "open", []string{"diff", at("none"), at("a.json")}},
		{errs.ExitInvalidInput, "open", []string{"diff", at("a.json"), at("none")}},
		{errs.ExitInvalidInput, "open", []string{"validate", at("none"), "-H", address, "-t", target851}},
		{errs.ExitInvalidInput, "open", []string{"restore", at("none"), "-H", address, "-t", target851}},
		{errs.ExitUsage, "want adsctl snapshot", nil},
	} {
		if code, out, errOut := run(t, append([]string{"snapshot"}, c.args...)...); code != c.code || !strings.Contains(out+errOut, c.want) {
			t.Errorf("%v: exit %d, %s%s; want %d with %s", c.args, code, out, errOut, c.code, c.want)
		}
	}
	bad := at("bad.json")
	b, err := os.ReadFile(at("a.json"))
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(bad, bytes.Replace(b, []byte("Main.count"), []byte("Main.paint"), 1), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, out, _ := run(t, "snapshot", "inspect", bad, "--format", "json"); code != errs.ExitInvalidInput || !strings.Contains(out, "snapshot_file") {
		t.Errorf("exit %d, %s", code, out)
	}

	// Two values change, and come back. The backup leads to the changed ones again.
	if err := errors.Join(s.SetValue("Main.count", []byte{9, 0, 0, 0}), s.SetValue("Main.axis", []byte{0, 0, 128, 63, 5, 0, 0, 0})); err != nil {
		t.Fatal(err)
	}
	check(t, address, []textCase{
		{0, "Main.count  differs", []string{"snapshot", "validate", at("a.json")}},
		{errs.ExitUsage, "Main.count  differs", []string{"snapshot", "restore", at("a.json")}},
		{errs.ExitUsage, `"outcome": "not_sent"`, []string{"snapshot", "restore", at("a.json"), "--format", "json"}},
		{errs.ExitInvalidInput, "no such variable", []string{"snapshot", "restore", at("a.json"), "--exclude", "Main.x"}},
		{errs.ExitInvalidInput, "no such variable", []string{"snapshot", "validate", at("a.json"), "--exclude", "Main.x"}},
		{errs.ExitInvalidInput, "give another --backup-file", []string{"snapshot", "restore", at("a.json"), "--yes", "--backup-file", at("part.json")}},
		{errs.ExitInvalidInput, "is a directory", []string{"snapshot", "restore", at("a.json"), "--yes", "--backup-file", dir}},
		{errs.ExitInvalidInput, "no such file", []string{"snapshot", "restore", at("a.json"), "--yes", "--backup-file", at("none/b.json")}},
	})
	value := func(want string) {
		t.Helper()
		check(t, address, []textCase{{0, want, []string{"read", "Main.count"}}})
	}
	value("= 9 ")
	check(t, address, []textCase{{0, "2 of 2 variables are written and verified", []string{"snapshot", "restore", at("a.json"), "--yes", "--backup-file", at("b.json")}}})
	value("= 7 ")
	check(t, address, []textCase{{0, `"complete": true`, []string{"snapshot", "restore", at("b.json"), "--yes", "--format", "json"}}})
	value("= 9 ")
	made, err := filepath.Glob(at("b.before-*.json"))
	if err != nil || len(made) != 1 {
		t.Fatal(made, err)
	}
	check(t, address, []textCase{{0, "differs", []string{"snapshot", "validate", made[0]}}})

	// In Run, a restore needs a consent.
	s.SetState(adscodec.DeviceState{ADS: adscodec.StateRun})
	check(t, address, []textCase{
		{0, "needs --while-running", []string{"snapshot", "validate", at("a.json")}},
		{errs.ExitUsage, "--while-running", []string{"snapshot", "restore", at("a.json"), "--yes"}},
		{0, "1 of 1 variables", []string{"snapshot", "restore", at("a.json"), "--yes", "--while-running", "--exclude", "Main.axis"}},
		{0, `"--while-running"`, []string{"snapshot", "validate", at("a.json"), "--format", "json"}},
	})
	// Main.axis still differs: what was left out is named, and the rest is complete.
	restore := []string{"snapshot", "restore", at("a.json"), "--yes", "--while-running", "--exclude", "Main.axis"}
	check(t, address, []textCase{
		{0, "the device has the values of the 1 selected variables\n1 variables were excluded, not compared and not written: Main.axis", restore},
		{0, "\"complete\": true,\n    \"selected\": 1,\n    \"excluded\": [\n      \"Main.axis\"\n    ]", append(restore, "--format", "json")},
	})
	// In no other state is a restore possible, whatever the flags.
	s.SetState(adscodec.DeviceState{ADS: adscodec.StateConfig})
	check(t, address, []textCase{
		{errs.ExitFindings, "NOT possible in this state", []string{"snapshot", "validate", at("a.json")}},
		{errs.ExitFindings, "\"compatible\": true,\n    \"stateSupported\": false,\n    \"needsFlags\": [],", []string{"snapshot", "validate", at("a.json"), "--format", "json"}},
		{errs.ExitUsage, "NOT possible in this state", []string{"snapshot", "restore", at("a.json")}},
		{errs.ExitUsage, "it is in Config", restore},
	})
}

const target851 = "127.0.0.1.1.1:851"

// What a device lacks, or has otherwise.
func TestSnapshotRefused(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	at := func(name string) string { return filepath.Join(dir, name) }
	_, address := kept(t, 851, server.Symbol{Name: "Main.gone", Type: "DINT", Persistent: true})
	check(t, address, []textCase{{0, "saved 3", []string{"snapshot", "save", at("a.json")}}})

	_, other := kept(t, 852)
	to := []string{"-H", other, "-t", "127.0.0.1.1.1:852"}
	for _, c := range []textCase{
		{errs.ExitFindings, "1 variables stop a restore", []string{"validate", at("a.json")}},
		{errs.ExitFindings, "needs --other-device", []string{"validate", at("a.json")}},
		{errs.ExitUsage, "snapshot_other_device", []string{"restore", at("a.json"), "--yes", "--format", "json"}},
		{errs.ExitInvalidInput, "Main.gone: missing", []string{"restore", at("a.json"), "--yes", "--other-device"}},
		{errs.ExitInvalidInput, "not_restorable", []string{"restore", at("a.json"), "--yes", "--other-device", "--format", "json"}},
		{0, "nothing to restore", []string{"restore", at("a.json"), "--yes", "--other-device", "--exclude", "Main.gone"}},
	} {
		if code, out, errOut := run(t, append(append([]string{"snapshot"}, c.args...), to...)...); code != c.code || !strings.Contains(out+errOut, c.want) {
			t.Errorf("%v: exit %d, %s%s; want %d with %s", c.args, code, out, errOut, c.code, c.want)
		}
	}

	// A device without a counter of online changes, and with many missing variables.
	_, plain := program(t, 1)
	check(t, plain, []textCase{{0, "saved 2", []string{"snapshot", "save", at("p.json"), "Main.*"}}})
	s, plain := program(t, 2)
	s.SetState(adscodec.DeviceState{ADS: adscodec.StateStop})
	check(t, plain, []textCase{
		{0, "needs --allow-undetected-online-change", []string{"snapshot", "validate", at("p.json")}},
		{errs.ExitUnsupported, "does it all the same", []string{"snapshot", "restore", at("p.json"), "--yes"}},
		{0, "2 of 2", []string{"snapshot", "restore", at("p.json"), "--yes", "--allow-undetected-online-change"}},
	})
	var names []string
	for i := range 12 {
		names = append(names, "Many.v"+string(rune('a'+i)))
	}
	_, many := program(t, 1, names...)
	check(t, many, []textCase{{0, "saved 12", []string{"snapshot", "save", at("m.json"), "Many.*"}}})
	check(t, plain, []textCase{{errs.ExitInvalidInput, "2 more: adsctl snapshot validate", []string{"snapshot", "restore", at("m.json"), "--yes"}}})

	silent := silent(t)
	check(t, silent, []textCase{
		{errs.ExitTimeout, "", []string{"snapshot", "validate", at("p.json"), "--timeout", "50ms"}},
		{errs.ExitTimeout, "", []string{"snapshot", "restore", at("p.json"), "--timeout", "50ms"}},
	})
}

// A device that gives no handles: adsctl writes to addresses only when it is told to.
func TestSnapshotNoHandle(t *testing.T) {
	t.Parallel()
	name := filepath.Join(t.TempDir(), "a.json")
	s, address := kept(t, 851)
	check(t, address, []textCase{{0, "saved 2", []string{"snapshot", "save", name}}})
	if err := s.SetValue("Main.count", []byte{9, 0, 0, 0}); err != nil {
		t.Fatal(err)
	}
	noHandle := func() string { return newTap(t, address, swap(adscodec.GroupHandleByName, 0x7777)).address }
	agreed := "--allow-unverified-addresses"
	restore := []string{"snapshot", "restore", name, "--yes"}
	check(t, noHandle(), []textCase{{errs.ExitInvalidInput, "Main.count: no handle", restore}})
	check(t, noHandle(), []textCase{{errs.ExitInvalidInput, "needs --allow-unverified-addresses", restore}})
	check(t, address, []textCase{{0, "= 9 ", []string{"read", "Main.count"}}})
	check(t, noHandle(), []textCase{{0, "1 of 1 variables are written and verified, by address", append(restore, agreed)}})
	check(t, address, []textCase{{0, "= 7 ", []string{"read", "Main.count"}}})

	// With a device that has handles, the flag changes nothing.
	for _, flags := range [][]string{nil, {agreed}} {
		if err := s.SetValue("Main.count", []byte{9, 0, 0, 0}); err != nil {
			t.Fatal(err)
		}
		check(t, address, []textCase{{0, `"access": "handle"`, append(append(restore, "--format", "json"), flags...)}})
	}
	// Only one of two has no handle: nothing is written.
	if err := errors.Join(s.SetValue("Main.count", []byte{9, 0, 0, 0}), s.SetValue("Main.axis", []byte{0, 0, 0, 0, 1, 0, 0, 0})); err != nil {
		t.Fatal(err)
	}
	first := newTap(t, address, func(b []byte) []byte {
		return bytes.Replace(b, le(adscodec.GroupHandleByName), le(0x7777), 1)
	})
	check(t, first.address, []textCase{{errs.ExitInvalidInput, "has some or refused them", append(restore, agreed)}})
	check(t, address, []textCase{{0, "= 9 ", []string{"read", "Main.count"}}})
}

// A variable that cannot be read is named, and the exit code says that the file lacks it.
func TestSnapshotIncomplete(t *testing.T) {
	t.Parallel()
	name := filepath.Join(t.TempDir(), "a.json")
	s, address := kept(t, 851)
	if err := errors.Join(s.AddTypes(adscodec.DataType{Name: "ST_Pointer", DataType: 65, Size: 8, Members: []adscodec.DataType{{Name: "p", Type: "POINTER TO INT", DataType: 65, Size: 8}}}),
		s.AddSymbol(server.Symbol{Name: "Main.link", Type: "ST_Pointer", Persistent: true})); err != nil {
		t.Fatal(err)
	}
	check(t, address, []textCase{
		{errs.ExitPartial, "Main.link.p is not in the snapshot: an address", []string{"snapshot", "save", name}},
		{0, `"reason": "left out"`, []string{"snapshot", "save", name, "--overwrite", "--exclude", "Main.link.p", "--format", "json"}},
	})
	if err := s.SetValue("Main.count", []byte{8, 0, 0, 0}); err != nil {
		t.Fatal(err)
	}
	// The value changes all the time, also between the first and the second read.
	stop, done := make(chan struct{}), make(chan struct{})
	go func() {
		defer close(done)
		for i := byte(0); ; i++ {
			select {
			case <-stop:
				return
			default:
				_ = s.SetValue("Main.axis", []byte{0, 0, 0, 0, i, 0, 0, 0})
			}
		}
	}()
	changed := func() bool {
		_, _, errOut := run(t, append([]string{"snapshot", "save", name + "2", "Main.axis", "--overwrite", "--read-twice"}, to(address)...)...)
		return strings.Contains(errOut, "Main.axis changed while it was saved")
	}
	for try := 0; !changed(); try++ {
		if try == 50 {
			t.Error("the change was never seen")
			break
		}
	}
	close(stop)
	<-done
	var errOut bytes.Buffer
	if code := Run(t.Context(), append([]string{"snapshot", "restore", name, "--yes", "--exclude", "Main.link.p"}, to(address)...), failingWriter{}, &errOut); code != errs.ExitInternal || !strings.Contains(errOut.String(), "outcome: unknown") {
		t.Errorf("exit %d, %s", code, &errOut)
	}
	for _, args := range [][]string{{"save", name, "--overwrite"}, {"validate", name, "--exclude", "Main.link.p"}, {"restore", name}, {"restore", name, "--yes", "--exclude", "Main.link.p"}} {
		args = append(append([]string{"snapshot"}, args...), to(address)...)
		if code := Run(t.Context(), args, failingWriter{}, &errOut); code != errs.ExitInternal {
			t.Errorf("%v: exit %d, %s", args, code, &errOut)
		}
	}
	if code := Run(t.Context(), []string{"snapshot", "inspect", name}, failingWriter{}, &errOut); code != errs.ExitInternal {
		t.Errorf("exit %d, %s", code, &errOut)
	}
	if err := keep(&snapshot.Snapshot{Taken: snapshot.Taken{Begin: time.Date(10000, 1, 1, 0, 0, 0, 0, time.UTC)}}, filepath.Join(t.TempDir(), "x"), false); !errors.Is(err, snapshot.ErrFile) {
		t.Error(err)
	}
	if e := errs.Classify(snapshotError(adscodec.CodeServiceNotSupported)); e.Code != "unsupported" || !strings.Contains(e.Hint, "--single-requests") {
		t.Errorf("%+v", e)
	}
	if err := readBack(name, nil); err == nil || !strings.Contains(err.Error(), "something else") {
		t.Error(err)
	}
}

// The name of a file lasts only when its directory is on the disk. Not every file system can
// do that, and one that fails is no such file system.
func TestSyncDir(t *testing.T) {
	t.Parallel()
	broken := &os.PathError{Op: "sync", Path: "d", Err: syscall.EIO}
	for _, c := range []struct{ err, want error }{{nil, nil}, {&os.PathError{Op: "sync", Path: "d", Err: syscall.EINVAL}, nil}, {syscall.ENOTSUP, nil}, {broken, broken}} {
		if err := syncDir(t.TempDir(), func(*os.File) error { return c.err }); !errors.Is(err, c.want) {
			t.Errorf("%v: %v, want %v", c.err, err, c.want)
		}
	}
	// A directory in which files can be made and that cannot be opened.
	dir := t.TempDir()
	s, address := kept(t, 851)
	name, backup := filepath.Join(t.TempDir(), "a.json"), filepath.Join(dir, "b.json")
	check(t, address, []textCase{{0, "saved 2", []string{"snapshot", "save", name}}})
	if err := errors.Join(s.SetValue("Main.count", []byte{9, 0, 0, 0}), os.Chmod(dir, 0o300)); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.Chmod(dir, 0o700) })
	check(t, address, []textCase{
		{errs.ExitInternal, "may not last a power failure", []string{"snapshot", "restore", name, "--yes", "--backup-file", backup}},
		{0, "= 9 ", []string{"read", "Main.count"}},
	})
}

// The values of a result have a limit together. The variables stay, and what is left out is
// counted.
func TestShown(t *testing.T) {
	t.Parallel()
	types, err := adscodec.NewTypes(nil, adscodec.TypeLimits{})
	if err != nil {
		t.Fatal(err)
	}
	y := adscodec.Symbol{Name: "Main.a", Type: "INT", Size: 2, DataType: 2}
	for _, asJSON := range []bool{false, true} {
		size := len("258")
		if asJSON {
			size = len("0201") + len("258") + 2*len("Main.aINT")
		}
		l := &shown{limit: 2 * size, left: 2 * size, json: asJSON}
		for i := range 4 {
			if v := l.value(types, y, []byte{2, 1}); (v != nil) != (i < 2) || l.text(v, []byte{2, 1}) != map[bool]string{true: "258", false: "(not shown)"}[i < 2] {
				t.Errorf("JSON %t, value %d: %+v", asJSON, i, v)
			}
		}
		if l.dropped != 2 || l.value(types, y, nil) != nil || l.dropped != 2 || l.text(nil, nil) != "-" {
			t.Errorf("JSON %t: %+v", asJSON, l)
		}
	}
	// Five texts of 1 KiB, and a table that may have 4 KiB of them. The JSON has another limit.
	s := &snapshot.Snapshot{Types: types, Taken: snapshot.Taken{Begin: time.Now(), End: time.Now(), By: "test"}, Device: snapshot.Device{Addr: ams.Addr{Port: 851}}}
	for i := range 5 {
		long := adscodec.Symbol{Name: "Main.s" + string(rune('0'+i)), Type: "STRING(1023)", DataType: 30, Size: 1 << 10}
		s.Variables = append(s.Variables, snapshot.Variable{Symbol: long, Data: append(bytes.Repeat([]byte{'x'}, 1<<10-1), 0)})
	}
	name := filepath.Join(t.TempDir(), "a.json")
	if err := keep(s, name, false); err != nil {
		t.Fatal(err)
	}
	for asJSON, want := range map[bool]error{false: errs.ErrPartial, true: nil} {
		var out, errOut bytes.Buffer
		cmd := newSnapshotInspectCmd(&app{out: &out, errOut: &errOut, json: asJSON, listed: 4 << 10})
		cmd.SetArgs([]string{name})
		cmd.SilenceUsage, cmd.SilenceErrors = true, true
		err := cmd.Execute()
		if !errors.Is(err, want) || !strings.Contains(out.String(), "Main.s4") || strings.Contains(out.String(), "(not shown)") == asJSON ||
			strings.Contains(errOut.String(), "2 values are not shown: all together they take more than 4 KiB") == asJSON {
			t.Errorf("JSON %t: %v, %d bytes, %s", asJSON, err, out.Len(), &errOut)
		}
	}
	for i := range 11 { // of more than 10 names, the rest is a number
		s.Variables = append(s.Variables, snapshot.Variable{Symbol: adscodec.Symbol{Name: fmt.Sprint("M.v", i)}})
	}
	p := &snapshot.Plan{}
	for _, v := range s.Variables[5:] {
		p.Variables = append(p.Variables, snapshot.Difference{Name: v.Symbol.Name, Status: snapshot.LeftOut})
	}
	if out, text := (&app{errOut: io.Discard}).newSnapshotRestore(s, &snapshot.Result{Plan: p}, "", nil); len(out.Excluded) != 11 || out.Selected != 0 || !strings.Contains(text, "M.v9 and 1 more") {
		t.Errorf("%+v, %s", out, text)
	}
}

// What the result says of a restore that did not go to its end.
func TestSnapshotRestoreResult(t *testing.T) {
	t.Parallel()
	y := adscodec.Symbol{Name: "Main.a", Type: "INT", Size: 2, DataType: 2}
	types, err := adscodec.NewTypes(nil, adscodec.TypeLimits{})
	if err != nil {
		t.Fatal(err)
	}
	s := &snapshot.Snapshot{Types: types, Variables: []snapshot.Variable{{Symbol: y, Data: []byte{1, 0}}}}
	r := &snapshot.Result{Covered: []string{"Main.a.x"}, Plan: &snapshot.Plan{Variables: []snapshot.Difference{{Name: "Main.a", Status: snapshot.Differs, Old: []byte{1, 0}, New: []byte{2, 0}}}},
		Writes: []snapshot.Write{{Name: "Main.a", Outcome: snapshot.Refused, Verification: snapshot.NotVerified, Err: adscodec.CodeAccessDenied}}}
	a := &app{errOut: io.Discard}
	out, text := a.newSnapshotRestore(s, r, "b.json", nil)
	doc, err := json.Marshal(out)
	if err != nil || out.Complete || !strings.Contains(text, "NOT complete") || !strings.Contains(text, "refused") ||
		!strings.Contains(string(doc), `"verification":"not_verified","error":{"kind":"permission"`) || !strings.Contains(string(doc), `"covered":["Main.a.x"]`) {
		t.Errorf("%s\n%s, %v", text, doc, err)
	}
	r.Writes[0].Outcome, r.Writes[0].Verification = snapshot.Written, snapshot.Verified
	if out, _ := a.newSnapshotRestore(s, r, "b.json", context.Canceled); out.Complete || out.Error == nil {
		t.Errorf("%+v", out)
	}
	for _, c := range []struct {
		err  error
		want error
	}{{nil, nil}, {adscodec.CodeBusy, errs.ErrPartial}, {context.Canceled, errs.ErrStopped}} {
		out, _ := a.newSnapshotRestore(s, r, "b.json", c.err)
		if err := out.end(c.err); !errors.Is(err, c.want) {
			t.Errorf("%v: %v", c.err, err)
		}
	}
	for err, code := range map[error]string{snapshot.ErrLimit: "limit", snapshot.ErrOverlap: "snapshot_overlap", snapshot.ErrState: "plc_state"} {
		if got := errs.Classify(err).Code; got != code {
			t.Errorf("%v: %s", err, got)
		}
	}
}

// The connection is lost at the first write. The device may have carried it out.
func TestSnapshotRestoreCut(t *testing.T) {
	t.Parallel()
	name := filepath.Join(t.TempDir(), "a.json")
	s, address := kept(t, 851)
	check(t, address, []textCase{{0, "saved 2", []string{"snapshot", "save", name}}})
	if err := s.SetValue("Main.count", []byte{9, 0, 0, 0}); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		c, err := ln.Accept()
		if err != nil {
			return
		}
		defer func() { _ = c.Close() }()
		d, err := net.Dial("tcp", address)
		if err != nil {
			return
		}
		defer func() { _ = d.Close() }()
		go func() { _, _ = io.Copy(c, d) }()
		b := make([]byte, 4096) // more than any request here
		for {
			n, err := c.Read(b)
			if err != nil || bytes.Contains(b[:n], le(adscodec.GroupSumWrite)) && bytes.Contains(b[:n], le(adscodec.GroupValueByHandle)) {
				return
			}
			if _, err := d.Write(b[:n]); err != nil {
				return
			}
		}
	}()
	code, out, errOut := run(t, append([]string{"snapshot", "restore", name, "--yes", "--format", "json"}, to(ln.Addr().String())...)...)
	var doc struct{ Result snapshotRestore }
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		t.Fatal(out, err)
	}
	r := doc.Result
	if code != errs.ExitPartial || r.Complete || r.Error == nil || len(r.Writes) != 1 || r.Writes[0].Outcome != errs.Unknown || r.Writes[0].Verification != "not_verified" || !strings.Contains(errOut, "the restore stopped") {
		t.Errorf("exit %d, %s%s", code, out, errOut)
	}
	if saved, err := openSnapshot(r.Backup, false); err != nil || !bytes.Equal(saved.Variables[0].Data, []byte{9, 0, 0, 0}) {
		t.Errorf("the backup: %v", err)
	}
}

// A snapshot above the default limits of the library is read with --large only, and the
// command that writes one says so.
func TestSnapshotLarge(t *testing.T) {
	t.Parallel()
	t.Run("variables", func(t *testing.T) {
		if withRace {
			t.Skip("with the race detector only the large file: this runs in the jobs without it")
		}
		t.Parallel()
		list := make([]server.Symbol, snapshot.DefaultVariables+1)
		for i := range list {
			list[i] = server.Symbol{Name: fmt.Sprint("Many.v", i), Type: "BYTE", Writable: true}
		}
		snapshotLarge(t, list)
	})
	t.Run("file", func(t *testing.T) {
		t.Parallel()
		const each = 1 << 20
		many := adscodec.DataType{Name: fmt.Sprintf("ARRAY [1..%d] OF BYTE", each), Type: "BYTE", DataType: 17, Size: each, Dimensions: []adscodec.Dimension{{Lower: 1, Length: each}}}
		list := make([]server.Symbol, 8)
		for i := range list {
			list[i] = server.Symbol{Name: fmt.Sprint("Many.v", i), Type: many.Name, Size: each, Writable: true}
		}
		snapshotLarge(t, list, many)
	})
}

// snapshotLarge saves the variables, and uses the file without and with --large.
func snapshotLarge(t *testing.T, list []server.Symbol, types ...adscodec.DataType) {
	t.Helper()
	s, address := kept(t, 851)
	if err := s.AddTypes(types...); err != nil {
		t.Fatal(err)
	}
	for _, v := range list {
		if err := s.AddSymbol(v); err != nil {
			t.Fatal(err)
		}
	}
	conn := []string{"-H", address, "-t", "127.0.0.1.1.1", "--timeout", "30s"}
	file := filepath.Join(t.TempDir(), "a.json")
	if code, _, stderr := run(t, append([]string{"snapshot", "save", file, "Many.*"}, conn...)...); code != errs.ExitOK || !strings.Contains(stderr, "need --large") {
		t.Fatalf("save: %d, %s", code, stderr)
	}
	for _, args := range [][]string{
		{"snapshot", "inspect", file, "Many.v7"},
		{"snapshot", "diff", file, file},
		append([]string{"snapshot", "validate", file}, conn...),
		append([]string{"snapshot", "restore", file, "--yes"}, conn...),
	} {
		if code, _, stderr := run(t, args...); code != errs.ExitUnsupported || !strings.Contains(stderr, "--large reads a larger snapshot") {
			t.Errorf("%v: %d, %s", args, code, stderr)
		}
		if code, _, stderr := run(t, append(args, "--large")...); code != errs.ExitOK {
			t.Errorf("%v --large: %d, %s", args, code, stderr)
		}
	}
	if err := os.WriteFile(file, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	if code, _, stderr := run(t, "snapshot", "inspect", file, "--large"); code != errs.ExitInvalidInput || strings.Contains(stderr, "--large") {
		t.Errorf("no snapshot: %d, %s", code, stderr)
	}
}
