// SPDX-License-Identifier: MIT

package cmd

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/spf13/cobra"

	"github.com/otfabric/go-ads/ams"
	"github.com/otfabric/go-ads/server"

	"github.com/otfabric/adsctl/internal/errs"
)

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("disk full") }

var computing = make(chan struct{}, 2)

// computes is t.Parallel for a test that keeps a processor busy for seconds. Two of these run
// at once, so that the many tests that wait for an answer have the other processors.
func computes(t *testing.T) {
	t.Helper()
	t.Parallel()
	computing <- struct{}{}
	t.Cleanup(func() { <-computing })
}

// patience is how long a test waits for what has to happen. It only ends a test that hangs:
// nothing is concluded from it, so it is long enough for a machine that is very slow.
const patience = 3 * time.Minute

// newServer is server.New for a device whose own time limits end nothing in a test: by default
// it answers for a handler after 3 s, which is near what some tests give adsctl.
func newServer(addr ams.Addr, opts ...server.Option) (*server.Server, error) {
	return server.New(addr, append([]server.Option{server.WithHandlerTimeout(patience)}, opts...)...)
}

func run(t *testing.T, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	return runFor(t, patience, args...)
}

func runFor(t *testing.T, limit time.Duration, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), limit)
	defer cancel()
	var out, errOut bytes.Buffer
	code = Run(ctx, args, &out, &errOut)
	return code, out.String(), errOut.String()
}

// serve runs adsctl serve until the end of the test and returns its address
// and a function that ends it and returns its output.
func serve(t *testing.T, args ...string) (string, func() string) {
	t.Helper()
	return serveWith(t, append([]string{"--listen", "127.0.0.1:0"}, args...)...)
}

func serveWith(t *testing.T, args ...string) (string, func() string) {
	t.Helper()
	ctx, cancel := context.WithCancel(context.Background())
	r, w := io.Pipe()
	exit, lines := make(chan int, 1), make(chan string, 10000)
	go func() {
		code := Run(ctx, append([]string{"serve", "--format", "json"}, args...), w, io.Discard)
		_ = w.Close()
		exit <- code
	}()
	go func() {
		defer close(lines)
		for s := bufio.NewScanner(r); s.Scan(); {
			lines <- s.Text()
		}
	}()
	first := <-lines
	var doc struct {
		Type   string
		Record struct{ Address string }
	}
	if err := json.Unmarshal([]byte(first), &doc); err != nil || doc.Type != "listening" {
		cancel()
		t.Fatalf("serve: %q, exit %d", first, <-exit)
	}
	stop := sync.OnceValue(func() string {
		cancel()
		if code := <-exit; code != errs.ExitOK {
			t.Errorf("serve: exit %d", code)
		}
		var all []string
		for l := range lines {
			all = append(all, l)
		}
		return strings.Join(all, "\n")
	})
	t.Cleanup(func() { stop() })
	return doc.Record.Address, stop
}

const route = "127.0.0.1.1.1=127.0.0.1"

// eventually runs a command until its output is what the test waits for: for
// what another process or goroutine does in its own time. limits are the
// values of --timeout or --duration to try, each longer than the one before,
// so that a machine that is slow gets its time and one that is not loses none.
func eventually(t *testing.T, flag string, limits []string, good func(code int, stdout, stderr string) bool, args ...string) {
	t.Helper()
	var code int
	var out, errOut string
	for _, limit := range limits {
		if code, out, errOut = run(t, append(append([]string{}, args...), flag, limit)...); good(code, out, errOut) {
			return
		}
	}
	t.Errorf("%v with %s up to %s: exit %d, %q, stderr %q", args, flag, limits[len(limits)-1], code, out, errOut)
}

// growing are time limits for eventually.
var growing = []string{"200ms", "1s", "5s", "15s"}

// device serves symbols of several types and returns the flags to reach it.
func device(t *testing.T, args ...string) (conn []string, stop func() string) {
	t.Helper()
	address, stop := serve(t, append([]string{"--route", route, "--symbol", "Main.x:INT:rw=5", "--symbol", "Main.s:STRING(20):rw=a=b:c",
		"--symbol", "Main.r:REAL=0.1", "--symbol", "Main.on:BOOL:rw", "--symbol", "Main.f:LREAL:rw", "--symbol", "Main.big:ULINT:rw"}, args...)...)
	return []string{"-H", address, "-t", "127.0.0.1.1.1"}, stop
}

func TestVersion(t *testing.T) {
	SetBuildMeta("1.2.3", "v1.2.3", "abc", "today")
	t.Cleanup(func() { SetBuildMeta("", "", "", "") })
	if code, out, errOut := run(t, "version"); code != 0 || errOut != "" || !strings.HasPrefix(out, "adsctl 1.2.3 (tag v1.2.3, commit abc, ") {
		t.Errorf("exit %d, %q, %q", code, out, errOut)
	}
	for _, flag := range []string{"--json", "--format=json"} {
		_, out, _ := run(t, "version", flag)
		var doc struct{ Name, Version string }
		if err := json.Unmarshal([]byte(out), &doc); err != nil || doc.Name != "adsctl" || doc.Version != "1.2.3" {
			t.Errorf("%s = %q (%v)", flag, out, err)
		}
	}
}

func TestUsage(t *testing.T) {
	t.Setenv("ADSCTL_HOST", "")
	t.Setenv("ADSCTL_TARGET", "")
	conn := []string{"-H", "127.0.0.1:1", "-t", "127.0.0.1.1.1"} // nobody listens: usage comes first
	for _, c := range []struct {
		code int
		args []string
	}{
		{2, []string{"nope"}},
		{2, []string{"version", "extra"}},
		{2, []string{"version", "--nope"}},
		{2, []string{"version", "--format", "xml"}},
		{2, []string{"version", "--timeout", "0s"}},
		{2, []string{"state"}},
		{2, []string{"state", "-H", "127.0.0.1"}},
		{2, append([]string{"write", "Main.x", "1"}, conn...)},
		{2, append([]string{"write", "Main.x", "-1", "--yes"}, conn...)},
		{2, append([]string{"control", "stop"}, conn...)},
		{2, append([]string{"control", "fly", "--yes"}, conn...)},
		{2, append([]string{"write", "00", "--hex", "-g", "1", "-o", "1"}, conn...)},
		{2, append([]string{"write", "1", "-g", "1", "-o", "1", "--yes"}, conn...)},
		{2, append([]string{"write", "00", "--hex", "-g", "1", "--yes"}, conn...)},
		{2, append([]string{"write", "a", "1", "-g", "1", "-o", "1", "--type", "INT", "--yes"}, conn...)},
		{2, append([]string{"write", "1", "--yes"}, conn...)},
		{2, append([]string{"read"}, conn...)},
		{2, append([]string{"read", "a", "-g", "1"}, conn...)},
		{2, append([]string{"read", "-g", "1", "-l", "1"}, conn...)},
		{2, append([]string{"read", "-g", "1", "-o", "1"}, conn...)},
		{2, append([]string{"read", "-g", "1", "-o", "1", "-l", "1", "--type", "INT"}, conn...)},
		{3, append([]string{"read", "-g", "x", "-o", "1", "-l", "1"}, conn...)},
		{3, append([]string{"read", "-g", "1", "-o", "0x100000000", "-l", "1"}, conn...)},
		{3, append([]string{"read", "-g", "1", "-o", "1", "-l", "x"}, conn...)},
		{3, append([]string{"write", "x", "-g", "1", "-o", "1", "--type", "INT", "--yes"}, conn...)},
		{8, append([]string{"read", "-g", "1", "-o", "1", "--type", "ST_X"}, conn...)},
		{2, append([]string{"watch", "a", "--cycle", "0s"}, conn...)},
		{2, append([]string{"state", "--compat", "nope"}, conn...)},
		{2, []string{"serve"}},
		{2, []string{"serve", "--route", route, "--compat", "nope"}},
		{3, append([]string{"write", "--hex", "--yes", "a", "xyz"}, conn...)},
		{3, []string{"state", "-H", "x", "-t", "1.2.3"}},
		{3, []string{"state", "-H", "x", "-t", "1.2.3.4.5.6:x"}},
		{3, append([]string{"state", "--source", "1.2"}, conn...)},
		{3, []string{"serve", "--route", "nope"}},
		{3, []string{"serve", "--route", "1.2.3.4.5.6=x"}},
		{3, []string{"serve", "--route", route, "--address", "x"}},
		{3, []string{"serve", "--route", route, "--name", "a name that is too long"}},
		{3, []string{"serve", "--route", route, "--symbol", "a"}},
		{3, []string{"serve", "--route", route, "--symbol", "a:INT:ro"}},
		{3, []string{"serve", "--route", route, "--symbol", "a:INT=x"}},
		{3, []string{"serve", "--route", route, "--symbol", "a:INT", "--symbol", "A:INT"}},
		{3, []string{"serve", "--route", route, "--config", "/nope"}},
		{4, append([]string{"state"}, conn...)},
		{4, []string{"serve", "--route", route, "--listen", "192.0.2.1:1"}},
	} {
		code, out, errOut := run(t, c.args...)
		if code != c.code || out != "" || !strings.HasPrefix(errOut, "error: ") {
			t.Errorf("%v: exit %d, want %d; stdout %q, stderr %q", c.args, code, c.code, out, errOut)
		}
		if slices.Contains(c.args, "xml") {
			continue
		}
		code, out, errOut = run(t, append(append([]string{}, c.args...), "--format=json")...)
		var doc struct {
			Error struct{ Kind, Code, Message string }
		}
		if err := json.Unmarshal([]byte(out), &doc); err != nil || code != c.code || doc.Error.Message == "" || errOut != "" {
			t.Errorf("%v: JSON exit %d, stdout %q, stderr %q", c.args, code, out, errOut)
		}
	}
	if _, _, errOut := run(t, "write", "Main.x", "-1"); !strings.Contains(errOut, "put -- in front") {
		t.Errorf("no hint for a negative value: %q", errOut)
	}
	t.Setenv("ADSCTL_FORMAT", "json")
	if _, out, _ := run(t, "nope"); !strings.Contains(out, `"kind": "usage"`) {
		t.Errorf("ADSCTL_FORMAT: %q", out)
	}
	if _, _, errOut := run(t, "nope", "--format", "text"); !strings.HasPrefix(errOut, "error: ") {
		t.Errorf("--format over ADSCTL_FORMAT: %q", errOut)
	}
}

func TestOutputFails(t *testing.T) {
	conn, _ := device(t, "--allow-control", "--symbol", counter+":UDINT") // so that write does not warn
	for _, c := range []struct {
		outcome string
		args    []string
	}{
		{"", []string{"version"}},
		{"", append([]string{"state"}, conn...)},
		{"", append([]string{"watch", "Main.x"}, conn...)},
		{"", append([]string{"read", "Main.x", "Main.nope"}, conn...)},
		{"", []string{"serve", "--route", route, "--listen", "127.0.0.1:0"}},
		{"accepted", append([]string{"write", "Main.x", "77", "--yes"}, conn...)},
		{"accepted", append([]string{"write", "78", "-g", "0x4020", "-o", "0", "--type", "INT", "--yes"}, conn...)},
		{"accepted", append([]string{"control", "stop", "--yes"}, conn...)},
	} {
		var errOut bytes.Buffer
		if code := Run(t.Context(), c.args, failingWriter{}, &errOut); code != errs.ExitInternal || !strings.HasPrefix(errOut.String(), "error: ") || strings.Contains(errOut.String(), "outcome: accepted") != (c.outcome != "") {
			t.Errorf("%v: exit %d, %q", c.args, code, &errOut)
		}
		errOut.Reset() // JSON goes to stderr, on one line, when stdout fails
		code := Run(t.Context(), append(c.args, "--format=json"), failingWriter{}, &errOut)
		var doc struct {
			Error struct{ Code, Outcome string }
		}
		if err := json.Unmarshal(errOut.Bytes(), &doc); err != nil || code != errs.ExitInternal || doc.Error.Code != "output" || doc.Error.Outcome != c.outcome {
			t.Errorf("%v: JSON exit %d, %q", c.args, code, &errOut)
		}
	}
	// The writes were made.
	if _, out, _ := run(t, append([]string{"read", "Main.x"}, conn...)...); out != "Main.x = 78 (INT)\n" {
		t.Error(out)
	}
	if code := Run(t.Context(), []string{"state"}, failingWriter{}, failingWriter{}); code != errs.ExitUsage {
		t.Errorf("no output at all: exit %d", code)
	}
}

func TestExecute(t *testing.T) {
	args := os.Args
	t.Cleanup(func() { os.Args = args })
	os.Args = []string{"adsctl", "nope"}
	if code := Execute(); code != errs.ExitUsage {
		t.Errorf("exit %d, want %d", code, errs.ExitUsage)
	}
}

// Every runnable command has help, an example when it talks ADS, and is in the
// README.
func TestCommandsAreDocumented(t *testing.T) {
	readme, err := os.ReadFile(filepath.Join("..", "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	var all []*cobra.Command
	for _, c := range newRootCmd().Commands() {
		all = append(append(all, c), c.Commands()...)
	}
	for _, c := range all {
		if c.Name() == "help" || c.HasSubCommands() {
			continue
		}
		if c.Short == "" || c.Example == "" && c.Name() != "version" {
			t.Errorf("%s has no short help or example", c.CommandPath())
		}
		if !strings.Contains(string(readme), "`"+c.CommandPath()) {
			t.Errorf("README.md does not have %s", c.CommandPath())
		}
	}
}

// The table of the README says of every command whether it can change a
// device, and that is so exactly for the commands that want --yes. SECURITY.md
// points to this table.
func TestReadmeMarksChanges(t *testing.T) {
	readme, err := os.ReadFile(filepath.Join("..", "README.md"))
	if err != nil {
		t.Fatal(err)
	}
	// What the rows say, by a command with its arguments as the table has them.
	rows := map[string]bool{}
	for line := range strings.Lines(string(readme)) {
		cells := strings.Split(strings.ReplaceAll(line, `\|`, "\x00"), "|")
		if len(cells) < 5 {
			continue
		}
		answer := cells[3]
		_, only, some := strings.Cut(answer, "**yes** for ") // of the commands of the row
		spans := strings.Split(cells[1], "`")
		for i := 1; i < len(spans); i += 2 {
			code, ok := strings.CutPrefix(spans[i], "adsctl ")
			if !ok {
				continue
			}
			paths := []string{"adsctl"}
			for _, word := range strings.Fields(code) {
				var longer []string
				for _, p := range paths {
					for alternative := range strings.SplitSeq(word, "\x00") {
						longer = append(longer, p+" "+alternative)
					}
				}
				paths = longer
			}
			for _, p := range paths {
				last := p[strings.LastIndexByte(p, ' ')+1:]
				rows[p] = strings.Contains(answer, "**yes**") && (!some || strings.Contains(only, "`"+last+"`"))
			}
		}
	}
	var all []*cobra.Command
	var add func(c *cobra.Command)
	add = func(c *cobra.Command) {
		all = append(all, c)
		for _, sub := range c.Commands() {
			add(sub)
		}
	}
	add(newRootCmd())
	changing := 0
	for _, c := range all {
		if c.Name() == "help" || !c.Runnable() || c.Parent() == nil {
			continue
		}
		yes := c.Flags().Lookup("yes") != nil
		if yes {
			changing++
		}
		// The row of a command has its path, and then arguments: not the name of
		// one of its own commands, which has a row for itself.
		found := false
		for row, says := range rows {
			rest, ok := strings.CutPrefix(row, c.CommandPath())
			if !ok || rest != "" && rest[0] != ' ' {
				continue
			}
			next, _, _ := strings.Cut(strings.TrimPrefix(rest, " "), " ")
			if sub, _, _ := c.Find([]string{next}); next != "" && sub != c {
				continue
			}
			found = true
			if says != yes {
				t.Errorf("%s: the table says %v in the row of %q, and --yes is there: %v", c.CommandPath(), says, row, yes)
			}
		}
		if !found && (yes || !c.HasSubCommands()) { // a group of commands needs none
			t.Errorf("no row of the table is for %s", c.CommandPath())
		}
	}
	if changing == 0 || changing == len(all) {
		t.Errorf("%d of %d commands with --yes", changing, len(all))
	}
	t.Logf("%d commands want --yes", changing)
}
