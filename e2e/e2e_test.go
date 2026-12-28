// SPDX-License-Identifier: MIT

package e2e

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"
)

// bin is the binary that every test runs. It has the race detector in it, so a
// data race in a process ends that process with a report and exit code 66.
var bin string

// patience is the limit of every wait for something that a process has to do.
const patience = 30 * time.Second

func TestMain(m *testing.M) {
	dir, err := os.MkdirTemp("", "adsctl-e2e")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	bin = filepath.Join(dir, "adsctl")
	if runtime.GOOS == "windows" {
		bin += ".exe"
	}
	out, err := exec.Command("go", "build", "-race", "-o", bin, "..").CombinedOutput()
	if err != nil {
		fmt.Fprintf(os.Stderr, "go build -race: %v\n%s", err, out)
		_ = os.RemoveAll(dir)
		os.Exit(1)
	}
	code := m.Run()
	_ = os.RemoveAll(dir)
	os.Exit(code)
}

// process is an adsctl that runs.
type process struct {
	t      *testing.T
	cmd    *exec.Cmd
	lines  chan string // of stdout; closed at its end
	stdout *os.File    // the reading end
	errOut bytes.Buffer
	ended  chan struct{}
}

// start runs adsctl with a pipe as stdout, of which every line is kept.
func start(t *testing.T, args ...string) *process {
	t.Helper()
	p := startUnread(t, args...)
	go func() {
		defer close(p.lines)
		for s := bufio.NewScanner(p.stdout); s.Scan(); {
			p.lines <- s.Text()
		}
	}()
	return p
}

// startUnread is start for a test that reads stdout itself, or not at all.
func startUnread(t *testing.T, args ...string) *process {
	t.Helper()
	r, w, err := os.Pipe()
	if err != nil {
		t.Fatal(err)
	}
	p := &process{t: t, cmd: exec.Command(bin, args...), lines: make(chan string, 10000), stdout: r, ended: make(chan struct{})}
	p.cmd.Stdout, p.cmd.Stderr = w, &p.errOut
	if err := p.cmd.Start(); err != nil {
		t.Fatal(err)
	}
	_ = w.Close()
	go func() { _ = p.cmd.Wait(); close(p.ended) }()
	t.Cleanup(func() {
		_ = p.cmd.Process.Kill()
		<-p.ended
		_ = r.Close()
	})
	return p
}

// line returns the next line of stdout.
func (p *process) line() string {
	p.t.Helper()
	select {
	case l, ok := <-p.lines:
		if !ok {
			<-p.ended
			p.t.Fatalf("%v ended with exit code %d and no further line: %s", p.cmd.Args[1:], p.cmd.ProcessState.ExitCode(), &p.errOut)
		}
		return l
	case <-time.After(patience):
		p.t.Fatalf("%v: no line within %v", p.cmd.Args[1:], patience)
	}
	return ""
}

// wait waits for the end of the process and returns its exit code and stderr.
func (p *process) wait() (code int, stderr string) {
	p.t.Helper()
	select {
	case <-p.ended:
	case <-time.After(patience):
		p.t.Fatalf("%v: runs on after %v", p.cmd.Args[1:], patience)
	}
	stderr = p.errOut.String()
	if strings.Contains(stderr, "DATA RACE") {
		p.t.Errorf("%v: %s", p.cmd.Args[1:], stderr)
	}
	return p.cmd.ProcessState.ExitCode(), stderr
}

// exit is wait, with the lines of stdout that nobody took.
func (p *process) exit() (code int, rest []string, stderr string) {
	p.t.Helper()
	code, stderr = p.wait()
	for l := range p.lines {
		rest = append(rest, l)
	}
	return code, rest, stderr
}

// interrupt sends SIGINT, as Ctrl-C does.
func (p *process) interrupt() {
	p.t.Helper()
	if err := p.cmd.Process.Signal(os.Interrupt); err != nil {
		p.t.Fatal(err)
	}
}

// run runs adsctl to its end.
func run(t *testing.T, args ...string) (code int, stdout, stderr string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(context.Background(), patience)
	defer cancel()
	var out, errOut bytes.Buffer
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Stdout, cmd.Stderr = &out, &errOut
	_ = cmd.Run()
	if ctx.Err() != nil {
		t.Fatalf("%v: runs on after %v", args, patience)
	}
	if strings.Contains(errOut.String(), "DATA RACE") {
		t.Errorf("%v: %s", args, &errOut)
	}
	return cmd.ProcessState.ExitCode(), out.String(), errOut.String()
}

// failure is the error of a command in JSON.
type failure struct {
	Kind, Code, Message, Outcome string
	ADSError                     uint32
}

// runJSON runs a command that fails, with --format json, and returns its error.
func runJSON(t *testing.T, args ...string) (int, failure) {
	t.Helper()
	code, out, stderr := run(t, append(args, "--format", "json")...)
	var doc struct{ Error *failure }
	if err := json.Unmarshal([]byte(out), &doc); err != nil || doc.Error == nil || strings.Contains(stderr, "error:") {
		t.Fatalf("%v: no error in JSON: %v, %q, stderr %q", args, err, out, stderr)
	}
	return code, *doc.Error
}

// event is what serve prints about a connection or a change.
type event struct {
	Event      string
	Connection uint64
	IndexGroup uint32
	ADSError   uint32
}

// simulator is an adsctl serve.
type simulator struct {
	*process
	address string
}

// serve starts adsctl serve on a free port and waits until it listens.
func serve(t *testing.T, args ...string) *simulator {
	t.Helper()
	p := start(t, append([]string{"serve", "--format", "json", "--listen", "127.0.0.1:0"}, args...)...)
	var doc struct {
		Type   string
		Record struct{ Address string }
	}
	if first := p.line(); json.Unmarshal([]byte(first), &doc) != nil || doc.Type != "listening" || doc.Record.Address == "" {
		_ = p.cmd.Process.Kill()
		_, rest, stderr := p.exit()
		t.Fatalf("serve: %s\n%s%s", first, strings.Join(rest, "\n"), stderr)
	}
	return &simulator{p, doc.Record.Address}
}

// stop ends the simulator with SIGINT, which is its normal end, and returns
// the events that it printed. Each is "name#connection".
func (s *simulator) stop() (short []string, all []event) {
	s.t.Helper()
	s.interrupt()
	code, lines, stderr := s.exit()
	if code != 0 || stderr != "" {
		s.t.Errorf("serve: exit %d, stderr %q", code, stderr)
	}
	for _, l := range lines {
		var doc struct {
			Type   string
			Record event
		}
		if err := json.Unmarshal([]byte(l), &doc); err != nil || doc.Type != "event" {
			s.t.Fatalf("serve printed %q", l)
		}
		all = append(all, doc.Record)
		short = append(short, fmt.Sprintf("%s#%d", doc.Record.Event, doc.Record.Connection))
	}
	return short, all
}

const (
	route   = "127.0.0.1.1.1=127.0.0.1"
	notSent = "outcome: not_sent: the device did not get the change\n"
)

// One device, one watch and commands one after the other: what each prints,
// how it ends, what the device has afterwards, and what the simulator saw.
func TestBinary(t *testing.T) {
	sim := serve(t, "--route", route, "--symbol", "Main.x:INT:rw=1", "--symbol", "Main.r:INT=4")
	conn := []string{"-H", sim.address, "-t", "127.0.0.1.1.1"}
	with := func(args ...string) []string { return append(args, conn...) }
	read := func(want string) {
		t.Helper()
		if code, out, stderr := run(t, with("read", "Main.x", "Main.r")...); code != 0 || out != want || stderr != "" {
			t.Errorf("read: exit %d, %q, stderr %q; want %q", code, out, stderr, want)
		}
	}

	watch := start(t, with("watch", "Main.x")...) // connection 1
	if l := watch.line(); !strings.HasSuffix(l, " Main.x = 1 (INT)") {
		t.Errorf("first sample %q", l)
	}
	if code, out, stderr := run(t, with("write", "Main.x", "2", "--yes")...); code != 0 || out != "wrote Main.x = 2 (INT)\n" || strings.Contains(stderr, "error") { // connection 2
		t.Errorf("write: exit %d, %q, stderr %q", code, out, stderr)
	}
	if l := watch.line(); !strings.HasSuffix(l, " Main.x = 2 (INT)") {
		t.Errorf("second sample %q", l)
	}

	// Refusals: the exit code, the text, the JSON, and then the value.
	if code, out, stderr := run(t, with("write", "Main.x", "3")...); code != 2 || out != "" || stderr != "error: write changes the device: add --yes to do it\n"+notSent {
		t.Errorf("write without --yes: exit %d, %q, stderr %q", code, out, stderr)
	}
	if code, e := runJSON(t, with("write", "Main.x", "3")...); code != 2 || e.Kind != "usage" || e.Code != "confirmation_required" || e.Outcome != "not_sent" {
		t.Errorf("write without --yes: exit %d, %+v", code, e)
	}
	if code, out, stderr := run(t, with("write", "Main.x", "40000", "--yes")...); code != 3 || out != "" || !strings.Contains(stderr, "does not fit") || !strings.HasSuffix(stderr, notSent) { // connection 3
		t.Errorf("write of 40000: exit %d, %q, stderr %q", code, out, stderr)
	}
	if code, out, stderr := run(t, with("write", "Main.r", "9", "--yes")...); code != 6 || out != "" || !strings.Contains(stderr, "outcome: refused: the device answered with an error\n") || !strings.Contains(stderr, "hint: the variable is read-only") { // connection 4
		t.Errorf("write to a read-only symbol: exit %d, %q, stderr %q", code, out, stderr)
	}
	if code, e := runJSON(t, with("write", "Main.r", "9", "--yes")...); code != 6 || e.Kind != "protocol" || e.Code != "ads_error" || e.Outcome != "refused" || e.ADSError == 0 { // connection 5
		t.Errorf("write to a read-only symbol: exit %d, %+v", code, e)
	}
	if code, out, stderr := run(t, with("read", "Main.nope")...); code != 6 || out != "" || !strings.HasPrefix(stderr, `error: symbol "Main.nope": `) || !strings.Contains(stderr, "symbol not found (0x710)") { // connection 6
		t.Errorf("read of an unknown symbol: exit %d, %q, stderr %q", code, out, stderr)
	}
	if code, e := runJSON(t, with("read", "Main.nope")...); code != 6 || e.Kind != "protocol" || e.Code != "symbol_not_found" || e.ADSError != 0x710 || e.Outcome != "" { // connection 7
		t.Errorf("read of an unknown symbol: exit %d, %+v", code, e)
	}
	read("Main.x = 2 (INT)\nMain.r = 4 (INT)\n") // connection 8: nothing that was refused changed a value

	if runtime.GOOS == "windows" {
		return // no SIGINT for another process
	}
	watch.interrupt()
	if code, rest, stderr := watch.exit(); code != 0 || len(rest) != 0 || stderr != "2 samples, 0 lost, 0 malformed frames, 0 accepted with --compat\n" {
		t.Errorf("watch: exit %d, more samples %q, stderr %q", code, rest, stderr)
	}
	read("Main.x = 2 (INT)\nMain.r = 4 (INT)\n") // connection 9
	got, all := sim.stop()
	want := []string{
		"ConnectionAccepted#1",
		"ConnectionAccepted#2", "ChangeDone#2", "ConnectionClosed#2",
		"ConnectionAccepted#3", "ConnectionClosed#3",
		"ConnectionAccepted#4", "ChangeRefused#4", "ConnectionClosed#4",
		"ConnectionAccepted#5", "ChangeRefused#5", "ConnectionClosed#5",
		"ConnectionAccepted#6", "ConnectionClosed#6",
		"ConnectionAccepted#7", "ConnectionClosed#7",
		"ConnectionAccepted#8", "ConnectionClosed#8",
		"ConnectionClosed#1",
		"ConnectionAccepted#9", "ConnectionClosed#9",
	}
	if !slices.Equal(got, want) {
		t.Errorf("events of serve:\n got %v\nwant %v", got, want)
	}
	for _, e := range all {
		if e.Event == "ChangeRefused" && e.ADSError == 0 {
			t.Errorf("a refusal without its ADS error: %+v", e)
		}
	}
}

// Eight writers and one watch at the same time, each a process of its own,
// against one simulator.
func TestProcessesTogether(t *testing.T) {
	const n = 8
	args := []string{"--route", route}
	var names []string
	for i := range n {
		names = append(names, fmt.Sprintf("Main.v%d", i))
		args = append(args, "--symbol", fmt.Sprintf("%s:INT:rw=%d", names[i], i))
	}
	sim := serve(t, args...)
	conn := []string{"-H", sim.address, "-t", "127.0.0.1.1.1"}

	// The watch ends by itself after the first value and the new value of each.
	watch := start(t, append(append([]string{"watch", "--format", "json", "--count", fmt.Sprint(2 * n)}, names...), conn...)...)
	type sample struct {
		Type   string
		Record struct {
			Name  string
			Value int
		}
	}
	values := map[string][]int{}
	take := func(line string) {
		t.Helper()
		var s sample
		if err := json.Unmarshal([]byte(line), &s); err != nil {
			t.Fatalf("%v: %q", err, line)
		}
		if s.Type == "sample" {
			values[s.Record.Name] = append(values[s.Record.Name], s.Record.Value)
		}
	}
	for range n { // every subscription is there before the first write
		take(watch.line())
	}
	var writers sync.WaitGroup
	for i, name := range names {
		writers.Go(func() {
			want := fmt.Sprintf("wrote %s = %d (INT)\n", name, 100+i)
			if code, out, stderr := run(t, append([]string{"write", name, fmt.Sprint(100 + i), "--yes"}, conn...)...); code != 0 || out != want || strings.Contains(stderr, "error") {
				t.Errorf("write %s: exit %d, %q, stderr %q", name, code, out, stderr)
			}
		})
	}
	writers.Wait()
	code, rest, stderr := watch.exit()
	for _, l := range rest {
		take(l)
	}
	if code != 0 || !strings.Contains(strings.Join(rest, "\n"), fmt.Sprintf(`"type":"summary","record":{"samples":%d,"lost":0,`, 2*n)) {
		t.Errorf("watch: exit %d, %q, stderr %q", code, rest, stderr)
	}
	want := ""
	for i, name := range names {
		if got := values[name]; !slices.Equal(got, []int{i, 100 + i}) {
			t.Errorf("samples of %s: %v, want %d and then %d", name, got, i, 100+i)
		}
		want += fmt.Sprintf("%s = %d (INT)\n", name, 100+i)
	}
	if code, out, stderr := run(t, append(append([]string{"read"}, names...), conn...)...); code != 0 || out != want || stderr != "" {
		t.Errorf("read: exit %d, %q, stderr %q", code, out, stderr)
	}
	if runtime.GOOS == "windows" {
		return // no SIGINT for another process
	}
	_, events := sim.stop()
	count := map[string]int{}
	changed := map[uint64]int{}
	for _, e := range events {
		count[e.Event]++
		if e.Event == "ChangeDone" {
			changed[e.Connection]++
		}
	}
	// The watch, eight writers and the read: ten connections, and one change by each writer.
	if count["ConnectionAccepted"] != n+2 || count["ConnectionClosed"] != n+2 || count["ChangeDone"] != n || len(changed) != n || len(events) != 2*(n+2)+n {
		t.Errorf("events of serve: %v, changes by connection %v", count, changed)
	}
}

// silentDevice takes one connection, reads the bytes of one request, tells
// that it has them, and never answers.
func silentDevice(t *testing.T, length int) (address string, got <-chan struct{}) {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	done, hold := make(chan struct{}), make(chan struct{})
	t.Cleanup(func() { close(hold); _ = ln.Close() })
	go func() {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		defer func() { _ = conn.Close() }()
		if _, err := io.ReadFull(conn, make([]byte, length)); err == nil {
			close(done)
		}
		<-hold
	}()
	return ln.Addr().String(), done
}

// Ctrl-C while a request has no answer yet: exit code 130, and for a change
// the outcome that says that the device may have made it.
func TestInterruptedRequest(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("no SIGINT for another process")
	}
	const headers = 6 + 32 // AMS/TCP and AMS
	for _, c := range []struct {
		name    string
		length  int // of the request
		args    []string
		outcome string
	}{
		{"read", headers + 12, []string{"read", "-g", "0x4020", "-o", "0", "-l", "2"}, ""},
		{"write", headers + 12 + 2, []string{"write", "0700", "--hex", "-g", "0x4020", "-o", "0", "--yes"}, "unknown"},
	} {
		t.Run(c.name, func(t *testing.T) {
			address, got := silentDevice(t, c.length)
			p := start(t, append(c.args, "-H", address, "-t", "127.0.0.1.1.1", "--timeout", "2m", "--format", "json")...)
			select {
			case <-got: // the whole request is at the device
			case <-time.After(patience):
				t.Fatal("no request")
			}
			begin := time.Now()
			p.interrupt()
			code, out, stderr := p.exit()
			var doc struct{ Error failure }
			if err := json.Unmarshal([]byte(strings.Join(out, "\n")), &doc); err != nil {
				t.Fatalf("%v: %q, stderr %q", err, out, stderr)
			}
			if e := doc.Error; code != 130 || e.Kind != "interrupted" || e.Code != "interrupted" || e.Outcome != c.outcome || stderr != "" {
				t.Errorf("exit %d, %+v, stderr %q", code, e, stderr)
			}
			if took := time.Since(begin); took > patience/2 {
				t.Errorf("ended %v after the signal", took)
			}
		})
	}
}
