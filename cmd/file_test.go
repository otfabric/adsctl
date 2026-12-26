// SPDX-License-Identifier: MIT

package cmd

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"io"
	"net"
	"net/netip"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/ams"
	"github.com/otfabric/go-ads/server"

	"github.com/otfabric/adsctl/internal/errs"
)

// fileDevice is a device made with go-ads that keeps files in a directory.
type fileDevice struct {
	t    *testing.T
	dir  string
	conn []string
}

func newFileDevice(t *testing.T, opts server.FileOptions, set ...func(*server.Server) error) fileDevice {
	t.Helper()
	d := fileDevice{t: t, dir: t.TempDir()}
	if err := os.Mkdir(filepath.Join(d.dir, "Boot"), 0o700); err != nil {
		t.Fatal(err)
	}
	store, err := server.OpenFiles(d.dir, opts)
	if err != nil {
		t.Fatal(err)
	}
	set = append(set, func(s *server.Server) error { return s.ServeFiles(store) })
	d.conn = systemDevice(t, set...)
	t.Cleanup(func() { _ = store.Close() })
	return d
}

// systemDevice serves the system service of a device, and returns the flags
// that lead to it.
func systemDevice(t *testing.T, set ...func(*server.Server) error) []string {
	t.Helper()
	addr := ams.Addr{NetID: ams.NetID{127, 0, 0, 1, 1, 1}, Port: adscodec.PortSystemService}
	s, err := server.New(addr, server.WithRoute(addr.NetID, netip.MustParseAddr("127.0.0.1")))
	if err != nil {
		t.Fatal(err)
	}
	for _, set := range set {
		if err := set(s); err != nil {
			t.Fatal(err)
		}
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = s.Serve(ln) }()
	t.Cleanup(func() { _ = s.Close(); <-s.Done() })
	return []string{"-H", ln.Addr().String(), "-t", "127.0.0.1.1.1:851"} // the port is not used
}

var allFiles = server.FileOptions{Write: true, Delete: true, Boot: "Boot"}

func (d fileDevice) put(name, content string) {
	d.t.Helper()
	if err := os.WriteFile(filepath.Join(d.dir, name), []byte(content), 0o600); err != nil {
		d.t.Fatal(err)
	}
}

func (d fileDevice) has(name, want string) {
	d.t.Helper()
	if got := content(name, d.dir); got != want {
		d.t.Errorf("%s has %q, want %q", name, got, want)
	}
}

func content(name, dir string) string {
	b, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		return "-"
	}
	return string(b)
}

// run runs adsctl with stdin.
func (d fileDevice) run(stdin string, args ...string) (int, string, string) {
	d.t.Helper()
	ctx, cancel := context.WithTimeout(d.t.Context(), 20*time.Second)
	defer cancel()
	var out, errOut bytes.Buffer
	code := runWith(ctx, append(args, d.conn...), strings.NewReader(stdin), nil, &out, &errOut)
	return code, out.String(), errOut.String()
}

type fileResult struct {
	Result struct {
		Path, To, LocalFile, Outcome string
		Bytes                        int64
		errs.FileReport
		Files []fileEntry
	}
	Error struct {
		Kind, Code, Message, Outcome, Hint string
		File                               *errs.FileReport
	}
}

func (d fileDevice) json(want int, stdin string, args ...string) fileResult {
	d.t.Helper()
	code, out, errOut := d.run(stdin, append(args, "--format", "json")...)
	if code != want {
		d.t.Errorf("%v: exit %d, want %d: %s%s", args, code, want, out, errOut)
	}
	var r fileResult
	decode(d.t, out, &r)
	return r
}

func TestFileWrite(t *testing.T) {
	d := newFileDevice(t, allFiles)
	local := filepath.Join(t.TempDir(), "local")
	big := strings.Repeat("0123456789abcdef\x00\xff\r\n", 10_000)
	if err := os.WriteFile(local, []byte(big), 0o600); err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256([]byte(big))
	r := d.json(0, "", "file", "write", "a.bin", local, "--yes")
	n := int64(len(big))
	if want := (errs.FileReport{Sent: n, Acknowledged: n, Verified: n, Verification: "sha256", SHA256: hex.EncodeToString(sum[:]), Target: "changed"}); r.Result.FileReport != want || r.Result.Path != "a.bin" || r.Result.Outcome != "accepted" {
		t.Errorf("%+v", r.Result)
	}
	d.has("a.bin", big)

	// Nothing is replaced without --overwrite.
	r = d.json(errs.ExitProtocol, "new", "file", "write", "a.bin", "-", "--yes")
	if e := r.Error; e.Code != "file_exists" || e.Outcome != "not_sent" || e.File == nil || e.File.Target != "unchanged" || !strings.Contains(e.Hint, "--overwrite") {
		t.Errorf("%+v", e)
	}
	d.has("a.bin", big)
	code, out, errOut := d.run("new", "file", "write", "a.bin", "-", "--yes", "--overwrite", "--verify-size-only")
	if code != 0 || !strings.Contains(out, "wrote 3 bytes to a.bin, the size compared") || errOut != "" {
		t.Error(code, out, errOut)
	}
	d.has("a.bin", "new")

	code, out, _ = d.run("er", "file", "append", "a.bin", "-", "--yes")
	if code != 0 || !strings.Contains(out, "added 2 bytes to a.bin, read back and compared") {
		t.Error(code, out)
	}
	d.has("a.bin", "newer")
	if code, _, errOut := d.run("x", "file", "write", "b.bin", "-", "--yes", "--boot"); code != 0 {
		t.Error(errOut)
	}
	d.has("Boot/b.bin", "x")
	entries, _ := os.ReadDir(d.dir)
	if len(entries) != 2 { // a.bin and Boot
		t.Error("something is left:", entries)
	}
}

func TestFileRenameDelete(t *testing.T) {
	d := newFileDevice(t, allFiles)
	d.put("a", "1")
	d.put("b", "2")
	if e := d.json(errs.ExitProtocol, "", "file", "rename", "a", "b", "--yes").Error; e.Code != "file_exists" || e.Outcome != "unknown" || e.File.Target != "unknown" {
		t.Errorf("%+v", e) // go-ads does not take an ADS error for a proof
	}
	d.has("a", "1")
	d.has("b", "2")
	if r := d.json(0, "", "file", "rename", "a", "c", "--yes").Result; r.Path != "a" || r.To != "c" || r.Outcome != "accepted" {
		t.Errorf("%+v", r)
	}
	if code, out, _ := d.run("", "file", "rename", "c", "b", "--yes", "--overwrite"); code != 0 || out != "the device accepted to rename c to b\n" {
		t.Error(code, out)
	}
	d.has("b", "1")
	if e := d.json(errs.ExitProtocol, "", "file", "delete", "Boot", "--yes").Error; e.Code != "is_directory" || e.Outcome != "not_sent" {
		t.Errorf("%+v", e)
	}
	if code, out, _ := d.run("", "file", "delete", "b", "--yes"); code != 0 || out != "the device accepted to delete b\n" {
		t.Error(code, out)
	}
	d.has("b", "-")
	if e := d.json(errs.ExitProtocol, "", "file", "delete", "b", "--yes").Error; e.Code != "file_not_found" || e.File.Target != "unchanged" {
		t.Errorf("%+v", e)
	}
}

// Nothing is sent without --yes, or with something that cannot be read or sent.
func TestFileNotSent(t *testing.T) {
	d := newFileDevice(t, allFiles)
	d.put("a", "1")
	dir := t.TempDir()
	for _, c := range []struct {
		code int
		name string
		args []string
	}{
		{errs.ExitUsage, "confirmation_required", []string{"write", "n", "-"}},
		{errs.ExitUsage, "confirmation_required", []string{"append", "a", "-"}},
		{errs.ExitUsage, "confirmation_required", []string{"rename", "a", "n"}},
		{errs.ExitUsage, "confirmation_required", []string{"delete", "a"}},
		{errs.ExitInvalidInput, "local_file", []string{"write", "n", filepath.Join(dir, "missing"), "--yes"}},
		{errs.ExitInvalidInput, "local_file", []string{"append", "a", dir, "--yes"}},
		{errs.ExitInvalidInput, "invalid_value", []string{"write", "caf\u00e9", "-", "--yes"}},
		{errs.ExitInvalidInput, "invalid_value", []string{"delete", "*", "--yes"}},
	} {
		if e := d.json(c.code, "2", append([]string{"file"}, c.args...)...).Error; e.Code != c.name || e.Outcome != "not_sent" {
			t.Errorf("%v: %+v", c.args, e)
		}
	}
	d.has("a", "1")
	d.has("n", "-")
	code, _, errOut := run(t, "file", "bogus")
	if code != errs.ExitUsage || !strings.Contains(errOut, "want adsctl file") {
		t.Error(code, errOut)
	}
}

// A local file that fails in the middle leaves the one on the device alone.
func TestFileSourceFails(t *testing.T) {
	d := newFileDevice(t, allFiles)
	d.put("a", "old")
	broken := io.MultiReader(strings.NewReader("new"), readerFunc(func([]byte) (int, error) { return 0, errors.New("unplugged") }))
	var out bytes.Buffer
	code := runWith(t.Context(), append([]string{"file", "write", "a", "-", "--yes", "--overwrite", "--format", "json"}, d.conn...), broken, nil, &out, io.Discard)
	var r fileResult
	decode(t, out.String(), &r)
	if e := r.Error; code != errs.ExitInvalidInput || e.Code != "local_file" || e.Outcome != "not_sent" || e.File.Target != "unchanged" || !strings.Contains(e.Message, "unplugged") {
		t.Errorf("%d %+v", code, e)
	}
	d.has("a", "old")
}

type readerFunc func([]byte) (int, error)

func (f readerFunc) Read(b []byte) (int, error) { return f(b) }

func TestFileRead(t *testing.T) {
	d := newFileDevice(t, server.FileOptions{})
	content1 := strings.Repeat("\x00\x1b[31m\r\n", 30_000)
	d.put("a", content1)
	if code, out, errOut := d.run("", "file", "read", "a"); code != 0 || out != content1 || errOut != "" {
		t.Error(code, len(out), errOut)
	}
	if code, out, _ := d.run("", "file", "read", "a", "-", "--allow-growing"); code != 0 || out != content1 {
		t.Error(code, len(out))
	}
	if e := d.json(errs.ExitUsage, "", "file", "read", "a").Error; e.Code != "usage" {
		t.Errorf("%+v", e)
	}
	dir := t.TempDir()
	local := filepath.Join(dir, "a")
	if r := d.json(0, "", "file", "read", "a", local).Result; r.Bytes != int64(len(content1)) || r.LocalFile != local || r.Path != "a" {
		t.Errorf("%+v", r)
	}
	if got := content("a", dir); got != content1 {
		t.Error(len(got))
	}
	// The local file is replaced only on request, and not by an incomplete one.
	d.put("a", "2")
	if e := d.json(errs.ExitInvalidInput, "", "file", "read", "a", local).Error; e.Code != "local_file_exists" {
		t.Errorf("%+v", e)
	}
	if e := d.json(errs.ExitProtocol, "", "file", "read", "missing", local, "--overwrite").Error; e.Code != "file_not_found" || e.Outcome != "" || e.File != nil {
		t.Errorf("%+v", e)
	}
	if got := content("a", dir); got != content1 {
		t.Error(len(got))
	}
	if code, out, _ := d.run("", "file", "read", "a", local, "--overwrite"); code != 0 || !strings.HasPrefix(out, "read 1 bytes from a to ") {
		t.Error(code, out)
	}
	if got := content("a", dir); got != "2" {
		t.Error(got)
	}
	for _, name := range []string{dir, filepath.Join(dir, "no", "a")} {
		if e := d.json(errs.ExitInvalidInput, "", "file", "read", "a", name, "--overwrite").Error; e.Code != "local_file" {
			t.Errorf("%+v", e)
		}
	}
	// The file cannot have the name.
	if e := d.json(errs.ExitInvalidInput, "", "file", "read", "a", filepath.Join(dir, strings.Repeat("x", 300))).Error; e.Code != "local_file" {
		t.Errorf("%+v", e)
	}
	if entries, _ := os.ReadDir(dir); len(entries) != 1 {
		t.Error("something is left:", entries)
	}
	// Nothing reads the output.
	if code := Run(t.Context(), append([]string{"file", "read", "a"}, d.conn...), failingWriter{}, io.Discard); code != errs.ExitInternal {
		t.Error(code)
	}
}

// What can go wrong when a download gets its name.
func TestDownloadFinish(t *testing.T) {
	name := filepath.Join(t.TempDir(), "a")
	d, err := newDownload(name, false)
	if err != nil {
		t.Fatal(err)
	}
	defer d.discard()
	// Another program makes the file in the meantime.
	if err := os.WriteFile(name, []byte("other"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := d.finish(); errs.Classify(err).Code != "local_file_exists" {
		t.Error(err)
	}
	if got := content("", name); got != "other" {
		t.Error(got)
	}
	if err := d.finish(); errs.Classify(err).Code != "output" { // it is closed
		t.Error(err)
	}
	// The directory is gone.
	dir := filepath.Join(t.TempDir(), "sub")
	if err := os.Mkdir(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	if runtime.GOOS == "windows" {
		return // an open file keeps the directory
	}
	if d, err = newDownload(filepath.Join(dir, "a"), false); err != nil {
		t.Fatal(err)
	}
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if err := d.finish(); errs.Classify(err).Code != "output" {
		t.Error(err)
	}
}

func TestFileList(t *testing.T) {
	d := newFileDevice(t, server.FileOptions{})
	d.put("a.txt", "12345")
	d.put("caf\u00e9", "")
	when := time.Date(2026, 12, 24, 17, 20, 52, 0, time.UTC)
	for _, n := range []string{"a.txt", "caf\u00e9", "Boot"} {
		if err := os.Chtimes(filepath.Join(d.dir, n), when, when); err != nil {
			t.Fatal(err)
		}
	}
	byName := map[string]fileEntry{}
	for _, e := range d.json(0, "", "file", "list", "*").Result.Files {
		byName[e.Name] = e
	}
	if e := byName["a.txt"]; e.Size != 5 || e.Directory || e.Modified != "2026-12-24T17:20:52Z" || e.NameHex != "" {
		t.Errorf("%+v", e)
	}
	if e := byName["caf\u00e9"]; e.NameHex == "" {
		t.Errorf("%+v", byName)
	}
	if e := byName["Boot"]; !e.Directory || len(byName) != 3 {
		t.Errorf("%+v", byName)
	}
	code, out, _ := d.run("", "file", "list", "?o*")
	if code != 0 || strings.Join(strings.Fields(out), " ") != "NAME SIZE MODIFIED Boot <dir> 2026-12-24T17:20:52Z" {
		t.Error(code, out)
	}
	if r := d.json(0, "", "file", "list", "x*"); r.Result.Files == nil || len(r.Result.Files) != 0 {
		t.Errorf("%+v", r)
	}
	if got := newFileEntry(adscodec.FileEntry{Name: []byte("a")}); got.Modified != "" {
		t.Errorf("%+v", got)
	}
}

// Devices that refuse, or do not have files.
func TestFileRefused(t *testing.T) {
	d := newFileDevice(t, server.FileOptions{})
	d.put("a", "1")
	if e := d.json(errs.ExitPermission, "2", "file", "write", "n", "-", "--yes").Error; e.Code != "access_denied" || e.File == nil {
		t.Errorf("%+v", e)
	}
	d.has("n", "-")
	if e := d.json(errs.ExitPermission, "2", "file", "append", "a", "-", "--yes").Error; e.Code != "access_denied" {
		t.Errorf("%+v", e)
	}
	d.has("a", "1")
	d.conn = systemDevice(t)
	if e := d.json(errs.ExitProtocol, "", "file", "read", "a", filepath.Join(t.TempDir(), "x")).Error; e.Hint != "the device has no files at AMS port 10000, the system service of TwinCAT" {
		t.Errorf("%+v", e)
	}
	if e := d.json(errs.ExitProtocol, "", "file", "list", "*").Error; e.Code != "ads_error" || e.Hint == "" {
		t.Errorf("%+v", e)
	}
	d.conn[1] = "127.0.0.1:1"
	if e := d.json(errs.ExitTransport, "", "file", "delete", "a", "--yes").Error; e.Outcome != "not_sent" {
		t.Errorf("%+v", e)
	}
}

func TestSystem(t *testing.T) {
	conn := systemDevice(t, func(s *server.Server) error {
		return errors.Join(
			s.HandleRead(adscodec.GroupSystemState, func(context.Context, server.Request) ([]byte, error) {
				return adscodec.SystemState{DeviceState: adscodec.DeviceState{ADS: adscodec.StateRun}, RestartIndex: 7, Version: 3, Revision: 1, Build: 4026, Flags: 2}.Append(nil), nil
			}),
			s.HandleRead(adscodec.GroupTargetDescription, func(context.Context, server.Request) ([]byte, error) {
				return []byte("<a>\r\n\x1b[31m</a>\x00"), nil
			}))
	})
	code, out, _ := run(t, append([]string{"system", "state"}, conn...)...)
	if code != 0 || !strings.Contains(out, "3.1.4026") || !strings.Contains(out, "Run") {
		t.Error(code, out)
	}
	_, out, _ = run(t, append([]string{"system", "state", "--format", "json"}, conn...)...)
	var state struct {
		Result struct {
			ADSStateName, Version string
			RestartIndex, Flags   int
		}
	}
	decode(t, out, &state)
	if s := state.Result; s.ADSStateName != "Run" || s.Version != "3.1.4026" || s.RestartIndex != 7 || s.Flags != 2 {
		t.Errorf("%+v", s)
	}
	code, out, _ = run(t, append([]string{"system", "description"}, conn...)...)
	if code != 0 || strings.Contains(out, "\x1b") || !strings.HasPrefix(out, "<a>\n") {
		t.Errorf("%d %q", code, out)
	}
	_, out, _ = run(t, append([]string{"system", "description", "--format", "json"}, conn...)...)
	var text struct{ Result struct{ Description string } }
	decode(t, out, &text)
	if text.Result.Description != "<a>\r\n\x1b[31m</a>" {
		t.Errorf("%q", text.Result.Description)
	}
	for _, name := range []string{"state", "description"} {
		if code, _, errOut := run(t, append([]string{"system", name}, systemDevice(t)...)...); code != errs.ExitProtocol || !strings.Contains(errOut, "port 10000") {
			t.Error(name, code, errOut)
		}
	}
}

// Another program puts something else in the place of the local file while the
// content arrives.
func TestFileReadDestinationChanges(t *testing.T) {
	dir := t.TempDir()
	local, victim := filepath.Join(dir, "local"), filepath.Join(dir, "victim")
	for name, swap := range map[string]func() error{
		"a link":      func() error { return os.Symlink(victim, local) },
		"a directory": func() error { return os.Mkdir(local, 0o700) },
	} {
		t.Run(name, func(t *testing.T) {
			if err := errors.Join(os.RemoveAll(local), os.WriteFile(local, []byte("old"), 0o600), os.WriteFile(victim, []byte("victim"), 0o600)); err != nil {
				t.Fatal(err)
			}
			reads := 0
			d := fileDevice{t: t, conn: systemDevice(t, func(s *server.Server) error {
				return errors.Join(
					s.HandleChange(adscodec.GroupFileOpen, func(context.Context, server.Request) ([]byte, error) { return adscodec.AppendHandle(nil, 1), nil }),
					s.HandleChange(adscodec.GroupFileClose, func(context.Context, server.Request) ([]byte, error) { return nil, nil }),
					s.HandleChange(adscodec.GroupFileRead, func(context.Context, server.Request) ([]byte, error) {
						if reads++; reads > 1 {
							return nil, nil
						}
						return []byte("new"), errors.Join(os.Remove(local), swap())
					}))
			})}
			e := d.json(errs.ExitInvalidInput, "", "file", "read", "a", local, "--overwrite", "--allow-growing").Error
			if e.Code != "local_file" {
				t.Errorf("%+v", e)
			}
			if info, err := os.Lstat(local); err != nil || info.Mode().IsRegular() {
				t.Error("it was replaced:", info, err)
			}
			if got := content("victim", dir); got != "victim" {
				t.Error(got)
			}
			if entries, _ := os.ReadDir(dir); len(entries) != 2 {
				t.Error("something is left:", entries)
			}
		})
	}
}

// The upload worked, and nobody could read that. The error has the whole
// report: an append must not be repeated.
func TestFileReportWithoutOutput(t *testing.T) {
	d := newFileDevice(t, allFiles)
	d.put("log", "1")
	sum := sha256.Sum256([]byte("23"))
	want := errs.FileReport{Sent: 2, Acknowledged: 2, Verified: 2, Verification: "sha256", SHA256: hex.EncodeToString(sum[:]), Target: "changed"}
	for _, c := range []struct{ op, name, content string }{{"write", "new", "23"}, {"append", "log", "123"}} {
		for _, format := range []string{"json", "text"} {
			d.put("log", "1")
			_ = os.Remove(filepath.Join(d.dir, "new"))
			var errOut bytes.Buffer
			args := append([]string{"file", c.op, c.name, "-", "--yes", "--format", format}, d.conn...)
			if code := runWith(t.Context(), args, strings.NewReader("23"), nil, failingWriter{}, &errOut); code != errs.ExitInternal {
				t.Errorf("%s: exit %d", c.op, code)
			}
			d.has(c.name, c.content)
			if format == "text" {
				for _, part := range []string{"outcome: accepted", "file: target changed, 2 bytes sent, 2 acknowledged, 2 verified (sha256), SHA-256 " + want.SHA256} {
					if !strings.Contains(errOut.String(), part) {
						t.Errorf("%s: %q is missing in %q", c.op, part, errOut.String())
					}
				}
				continue
			}
			var r fileResult
			decode(t, errOut.String(), &r)
			if e := r.Error; e.Outcome != "accepted" || e.Code != "output" || e.File == nil || *e.File != want {
				t.Errorf("%s: %+v %+v", c.op, e, e.File)
			}
		}
	}
}
