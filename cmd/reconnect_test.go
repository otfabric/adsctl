// SPDX-License-Identifier: MIT

package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/ams"
	"github.com/otfabric/go-ads/client"
	"github.com/otfabric/go-ads/server"

	"github.com/otfabric/adsctl/internal/errs"
)

// relay is the network between adsctl and a device, with its failures.
type relay struct {
	address string
	mu      sync.Mutex
	refuse  bool // new connections end at once
	conns   []net.Conn
	made    int
}

func newRelay(t *testing.T, to string) *relay {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	r := &relay{address: ln.Addr().String()}
	t.Cleanup(func() { _ = ln.Close(); r.cut(true) })
	go func() {
		for {
			client, err := ln.Accept()
			if err != nil {
				return
			}
			device, err := net.Dial("tcp", to)
			r.mu.Lock()
			if r.refuse || err != nil {
				_ = client.Close()
				if err == nil {
					_ = device.Close()
				}
				r.mu.Unlock()
				continue
			}
			r.conns = append(r.conns, client, device)
			r.made++
			r.mu.Unlock()
			pass := func(to, from net.Conn) { _, _ = io.Copy(to, from); _ = to.Close(); _ = from.Close() }
			go pass(client, device)
			go pass(device, client)
		}
	}()
	return r
}

// cut ends the connections there are.
func (r *relay) cut(refuse bool) {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, c := range r.conns {
		_ = c.Close()
	}
	r.conns, r.refuse = nil, refuse
}

// script calls the step for a line that adsctl wrote: the first that has its text,
// one after the other.
type script struct {
	bytes.Buffer
	steps []step
}

type step struct {
	line string
	do   func()
}

func (s *script) Write(b []byte) (int, error) {
	if len(s.steps) > 0 && bytes.Contains(b, []byte(s.steps[0].line)) {
		do := s.steps[0].do
		s.steps = s.steps[1:]
		do()
	}
	return s.Buffer.Write(b)
}

// lines returns the documents, and the last summary.
func (s *script) lines(t *testing.T) (types string, end watched) {
	t.Helper()
	for line := range strings.Lines(s.String()) {
		var doc struct {
			Type   string
			Record json.RawMessage
			Error  *struct{ Code string }
		}
		if err := json.Unmarshal([]byte(line), &doc); err != nil {
			t.Fatal(err)
		}
		if doc.Error != nil {
			doc.Type = "error:" + doc.Error.Code
		}
		if doc.Type == "summary" {
			if err := json.Unmarshal(doc.Record, &end); err != nil {
				t.Fatal(err)
			}
		}
		if !strings.HasSuffix(types, " "+doc.Type) { // one of each run of samples
			types += " " + doc.Type
		}
	}
	return strings.TrimSpace(types), end
}

type watched struct {
	Samples, Lost, Connections, Gaps, Unverified, Unattributed uint64

	Subscriptions []struct {
		Name                            string
		Samples, Lost, Gaps, Unverified uint64
		Interrupted                     bool
		Error                           *errs.Error
	}
}

// watching runs adsctl watch with quick attempts to connect again.
func watching(t *testing.T, ctx context.Context, address string, out io.Writer, args ...string) (int, string) {
	t.Helper()
	ctx, cancel := context.WithTimeout(ctx, 60*time.Second)
	defer cancel()
	var errOut bytes.Buffer
	code := Run(ctx, append(append([]string{"watch"}, args...), to(address)...), out, &errOut)
	return code, errOut.String()
}

var again = []string{"--reconnect", "--reconnect-min-wait", "10ms", "--reconnect-max-wait", "50ms", "--format=json"}

// Every symbol has one gap for each loss, before its next sample. Gaps are not
// samples: --count counts those of all connections.
func TestWatchReconnect(t *testing.T) {
	t.Parallel()
	_, address := program(t, 1)
	r := newRelay(t, address)
	out := &script{}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	// Each connection gives the present value of both, once.
	for _, do := range []func(){func() { r.cut(false) }, func() { r.cut(false) }, cancel} {
		out.steps = append(out.steps, step{`"type":"sample"`, func() {}}, step{`"type":"sample"`, do})
	}
	code, errOut := watching(t, ctx, r.address, out, append(again, "Main.x", "Main.state")...)
	types, end := out.lines(t)
	if code != errs.ExitOK || !strings.HasSuffix(types, "summary") || end.Connections != 3 || end.Lost != 0 || len(end.Subscriptions) != 2 {
		t.Fatalf("exit %d, %s\n%s%s", code, types, out, errOut)
	}
	for _, s := range end.Subscriptions {
		if s.Gaps != 2 || s.Samples != 3 || s.Interrupted || s.Error != nil {
			t.Errorf("%+v", s)
		}
	}
	if end.Gaps != 4 || !strings.Contains(out.String(), `"name":"Main.state","type":"E_State","value":1,"enumName":"Old"`) || !strings.Contains(out.String(), `"reason":{"kind":"transport","code":"connection_lost"`) {
		t.Errorf("%s", out)
	}
}

func TestWatchReconnectText(t *testing.T) {
	t.Parallel()
	_, address := program(t, 1)
	r := newRelay(t, address)
	out := &script{steps: []step{{"Main.x = 1", func() { r.cut(false) }}}}
	code, errOut := watching(t, t.Context(), r.address, out, "Main.x", "--reconnect", "--reconnect-min-wait", "10ms", "--count", "2")
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if code != errs.ExitOK || len(lines) != 3 || !strings.Contains(lines[1], " Main.x: gap, samples may be missing since 20") || !strings.Contains(errOut, "2 samples, 0 lost, 0 malformed frames, 0 accepted with --compat, 2 connections, 1 gaps\n") {
		t.Errorf("exit %d, %s%s", code, out, errOut)
	}
}

// What ends a watch, with a connection and without one.
func TestWatchReconnectEnds(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		args []string
		code int
		want string // the documents after the first sample
	}{
		"duration":           {[]string{"--duration", "1s"}, errs.ExitOK, "gap summary"},
		"count and duration": {[]string{"--duration", "1s", "--count", "5"}, errs.ExitTimeout, "gap summary error:timeout"},
		"signal":             {nil, errs.ExitOK, "gap summary"},
		"count and signal":   {[]string{"--count", "5"}, errs.ExitInterrupted, "gap summary error:interrupted"},
		"gap":                {[]string{"--fail-on-gap"}, errs.ExitPartial, "gap summary error:gap"},
		"gap, count reached": {[]string{"--fail-on-gap", "--count", "1"}, errs.ExitOK, "summary"},
		"gap and overflow":   {[]string{"--fail-on-gap", "--fail-on-overflow", "--duration", "9s"}, errs.ExitPartial, "gap summary error:gap"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			_, address := program(t, 1)
			r := newRelay(t, address)
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			out := &script{steps: []step{{`"type":"sample"`, func() { r.cut(true) }}, {`"type":"gap"`, func() {
				if strings.Contains(name, "signal") {
					time.AfterFunc(200*time.Millisecond, cancel)
				}
			}}}}
			code, errOut := watching(t, ctx, r.address, out, append(append([]string{"Main.x"}, again...), c.args...)...)
			types, end := out.lines(t)
			if code != c.code || types != "sample "+c.want || end.Connections == 0 {
				t.Fatalf("exit %d, %s, %+v, %s", code, types, end, errOut)
			}
			if s := end.Subscriptions[0]; s.Interrupted != strings.HasPrefix(c.want, "gap") || s.Samples != 1 {
				t.Errorf("%+v", s)
			}
		})
	}
	// Without --reconnect, --fail-on-gap has the gap, and the same end.
	_, address := program(t, 1)
	r := newRelay(t, address)
	out := &script{steps: []step{{`"type":"sample"`, func() { r.cut(false) }}}}
	if code, errOut := watching(t, t.Context(), r.address, out, "Main.x", "--fail-on-gap", "--format=json"); code != errs.ExitPartial || !strings.Contains(out.String(), `"type":"gap"`) {
		t.Errorf("exit %d, %s, %s", code, out, errOut)
	}
}

func TestWatchReconnectRefuses(t *testing.T) {
	t.Parallel()
	_, address := program(t, 1)
	for want, args := range map[int][]string{
		errs.ExitTransport: append(to("127.0.0.1:1"), "Main.x"), // the first connection has to work
		errs.ExitProtocol:  append(to(address), "Main.nope"),
		errs.ExitUsage:     append(to(address), "Main.x", "--reconnect-min-wait", "2s", "--reconnect-max-wait", "1s"),
	} {
		if code, _, errOut := run(t, append([]string{"watch", "--reconnect"}, args...)...); code != want {
			t.Errorf("exit %d, want %d: %s", code, want, errOut)
		}
	}
	if code, _, _ := run(t, append([]string{"watch", "Main.x", "--reconnect-max-wait", "1s"}, to(address)...)...); code != errs.ExitUsage {
		t.Errorf("a wait without --reconnect: exit %d", code)
	}
	if code, _, _ := run(t, "watch", "Main.x", "--reconnect"); code != errs.ExitUsage {
		t.Errorf("no device: exit %d", code)
	}
	if code, _, errOut := run(t, "watch", "Main.x", "--reconnect", "-H", silent(t), "-t", "127.0.0.1.1.1", "--timeout", "100ms"); code != errs.ExitTimeout && code != errs.ExitTransport || !strings.Contains(errOut, "have a route to") {
		t.Errorf("no answer: exit %d, %s", code, errOut)
	}
}

// station is a device behind a router, which can get another program.
func station(t *testing.T, s *server.Server) (string, func(*server.Server)) {
	t.Helper()
	r, err := server.NewRouter(server.InsecureAllowAnyClient())
	if err != nil {
		t.Fatal(err)
	}
	if err := r.Add(s); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = r.Serve(ln) }()
	t.Cleanup(func() { _ = r.Close(); <-r.Done() })
	return ln.Addr().String(), func(next *server.Server) {
		if err := errors.Join(r.Remove(s.Addr()), r.Add(next)); err != nil {
			t.Error(err)
		}
		s = next
	}
}

// states is a program with an enumeration that has a name for 1, and a text in a
// structure.
func states(t *testing.T, one, encoding string) *server.Server {
	t.Helper()
	s, err := server.New(ams.Addr{NetID: ams.NetID{127, 0, 0, 1, 1, 1}, Port: 851})
	if err != nil {
		t.Fatal(err)
	}
	text := adscodec.DataType{Name: "text", Type: "STRING(9)", Size: 10, DataType: 30, Attributes: []adscodec.Attribute{{Name: "TcEncoding", Value: encoding}}}
	if err := errors.Join(
		s.AddTypes(adscodec.DataType{Name: "E_State", Type: "INT", Size: 2, DataType: 2, Enum: []adscodec.EnumValue{{Name: one, Value: int64(1)}}},
			adscodec.DataType{Name: "S", Size: 10, DataType: 65, Members: []adscodec.DataType{text}}),
		s.AddSymbol(server.Symbol{Name: "Main.state", Type: "E_State", Data: []byte{1, 0}}),
		s.AddSymbol(server.Symbol{Name: "Main.s", Type: "S", Data: []byte("caf\xc3\xa9\x00\x00\x00\x00\x00")})); err != nil {
		t.Fatal(err)
	}
	return s
}

// A download while the connection stays: the types are read again, and a value is
// never shown with those of another program.
func TestWatchReconnectProgram(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		symbol, one, encoding string
		code                  int
		want, value           string
	}{
		"same enumeration":  {"Main.state", "Running", "UTF-8", errs.ExitOK, "sample gap sample summary", `"enumName":"Running"`},
		"other enumeration": {"Main.state", "Fault", "UTF-8", errs.ExitProtocol, "sample gap summary error:stale_types", ""},
		"same text":         {"Main.s.text", "Running", "UTF-8", errs.ExitOK, "sample gap sample summary", `"value":"café"`},
		"other text":        {"Main.s.text", "Running", "", errs.ExitProtocol, "sample gap summary error:stale_types", ""},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			address, download := station(t, states(t, "Running", "UTF-8"))
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			out := &script{steps: []step{{`"type":"sample"`, func() { download(states(t, c.one, c.encoding)) }}, {`"type":"gap"`, func() {}}, {`"type":"sample"`, cancel}}}
			code, errOut := watching(t, ctx, address, out, append([]string{c.symbol}, again...)...)
			types, end := out.lines(t)
			if code != c.code || types != c.want || end.Connections != 1 || strings.Contains(out.String(), "Fault") || c.value != "" && strings.Count(out.String(), c.value) != 2 {
				t.Errorf("exit %d, %s%s", code, out, errOut)
			}
			if !strings.Contains(out.String(), `"code":"invalidated"`) {
				t.Error("the reason of the gap is not there")
			}
		})
	}
}

// An online change of which the device does not tell the subscription: the samples
// after it are not shown, and without a gap the command ends.
func TestWatchReconnectOnlineChange(t *testing.T) {
	t.Parallel()
	s, address := plc(t)
	out := &script{steps: []step{{`"type":"sample"`, func() { online(t, s, "Main.new") }}}}
	code, errOut := watching(t, t.Context(), address, out, append([]string{"Main.state", "--cyclic", "--cycle", "50ms", "--timeout", "2s"}, again...)...)
	types, end := out.lines(t)
	if code != errs.ExitProtocol || types != "sample summary error:stale_types" || end.Unverified == 0 || end.Subscriptions[0].Unverified != end.Unverified || end.Lost != 0 {
		t.Errorf("exit %d, %s, %+v, %s", code, types, end, errOut)
	}
	out = &script{steps: []step{{"Main.state = ", func() { online(t, s, "Main.newer") }}}}
	code, errOut = watching(t, t.Context(), address, out, "Main.state", "--cyclic", "--cycle", "50ms", "--timeout", "2s", "--reconnect")
	if code != errs.ExitProtocol || !strings.Contains(errOut, "samples not shown, because the connection or the program they came from had ended") {
		t.Errorf("exit %d, %s", code, errOut)
	}
}

// One change after the program changed, and then none any more: the command does not
// wait for another sample to notice that the time is over.
func TestWatchReconnectNoMoreSamples(t *testing.T) {
	t.Parallel()
	s, address := plc(t)
	var changed time.Time
	out := &script{steps: []step{{`"type":"sample"`, func() {
		online(t, s, "Main.new")
		time.Sleep(typesAge + 100*time.Millisecond) // the types are looked at again after that
		if err := s.SetValue("Main.state", []byte{1, 0}); err != nil {
			t.Error(err)
		}
		changed = time.Now()
	}}}}
	code, errOut := watching(t, t.Context(), address, out, append([]string{"Main.state", "--timeout", "2s"}, again...)...)
	types, end := out.lines(t)
	if code != errs.ExitProtocol || types != "sample summary error:stale_types" || end.Samples != 1 || end.Unverified != 1 {
		t.Errorf("exit %d, %s, %+v, %s", code, types, end, errOut)
	}
	if took := time.Since(changed); took < 2*time.Second || took > 30*time.Second {
		t.Errorf("ended after %v", took)
	}
}

// Losses count over all connections, also those that no later sample tells of.
func TestWatchReconnectLost(t *testing.T) {
	t.Parallel()
	for _, symbols := range [][]string{{"Main.x"}, {"Main.x", "Main.state"}} {
		t.Run(fmt.Sprint(len(symbols)), func(t *testing.T) {
			t.Parallel()
			s, address := program(t, 1)
			r := newRelay(t, address)
			// The writer stops until more samples came than the queues have room for.
			stop := func() {
				limit := s.Stats().Notifications + uint64(300*len(symbols))
				for start := time.Now(); s.Stats().Notifications < limit; time.Sleep(10 * time.Millisecond) {
					if time.Since(start) > 40*time.Second {
						t.Error("too few samples")
						return
					}
				}
			}
			ctx, cancel := context.WithCancel(t.Context())
			defer cancel()
			out := &script{steps: []step{
				{`"type":"sample"`, func() { stop(); r.cut(false) }}, {`"type":"gap"`, func() {}},
				{`"type":"sample"`, func() { stop(); cancel() }},
			}}
			code, errOut := watching(t, ctx, r.address, out, append(append(symbols, "--cyclic", "--cycle", "10ms"), again...)...)
			_, end := out.lines(t)
			known := end.Unattributed
			for _, s := range end.Subscriptions {
				known += s.Lost
			}
			if code != errs.ExitOK || end.Connections < 2 || end.Lost < uint64(60*len(symbols)) || known != end.Lost || len(symbols) == 1 && end.Unattributed != 0 {
				t.Errorf("exit %d, %+v, %s", code, end, errOut)
			}
		})
	}
	t.Run("fail-on-overflow", func(t *testing.T) {
		t.Parallel()
		conn, out := slow(t)
		var errOut bytes.Buffer
		if code := Run(t.Context(), append([]string{"watch", "Main.x", "--reconnect", "--cyclic", "--cycle", "10ms", "--fail-on-overflow", "--format=json"}, conn...), out, &errOut); code != errs.ExitPartial || !strings.Contains(out.String(), `"code":"overflow"`) {
			t.Errorf("exit %d, %s", code, &errOut)
		}
	})
}

// Output that takes nothing holds up the end of a connection. The losses of the
// connections after it count too, and each once.
func TestTallyBlocked(t *testing.T) {
	_, address := program(t, 1)
	r := newRelay(t, address)
	target := ams.Addr{NetID: ams.NetID{127, 0, 0, 1, 1, 1}, Port: 851}
	s, err := client.DialSession(t.Context(), r.address, client.Reconnect{MinWait: 50 * time.Millisecond, MaxWait: 50 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	var total tally
	followed, taken := make(chan struct{}), make(chan struct{})
	go func() { defer close(followed); total.follow(t.Context(), s) }()
	var clients []*client.Client
	for range 3 {
		c, err := s.WaitClient(t.Context())
		if err != nil {
			t.Fatal(err)
		}
		clients = append(clients, c)
		h, err := c.Device(target).Open(t.Context(), "Main.x")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := h.Subscribe(t.Context(), client.SubscribeRequest{Cycle: 10 * time.Millisecond, Mode: adscodec.TransCyclic, QueueSamples: 2}, func(client.Sample) { <-taken }); err != nil {
			t.Fatal(err)
		}
		for start := time.Now(); c.Stats().SamplesLost < 5; time.Sleep(10 * time.Millisecond) {
			if time.Since(start) > 20*time.Second {
				t.Fatal("no samples were lost")
			}
		}
		r.cut(false)
		<-c.Disconnected()
	}
	if _, err := s.WaitClient(t.Context()); err != nil { // the last one is over
		t.Fatal(err)
	}
	close(taken)
	_ = s.Close()
	<-followed
	var want uint64
	for _, c := range clients {
		want += c.Stats().SamplesLost
	}
	if total.total.SamplesLost != want || want < 15 {
		t.Errorf("%d samples lost, want %d", total.total.SamplesLost, want)
	}
}

// The parts of a session that no device leads to on purpose.
func TestSessionShows(t *testing.T) {
	_, address := program(t, 1)
	var errOut bytes.Buffer
	a := &app{out: io.Discard, errOut: &errOut, timeout: 5 * time.Second, logger: slog.New(slog.DiscardHandler)}
	err := a.connectAgain(t.Context(), &target{host: address, target: "127.0.0.1.1.1"}, client.Reconnect{}, func(ctx context.Context, s *session) error {
		v, err := s.look(ctx, "Main.state")
		if err != nil {
			return err
		}
		s.views = []*view{v}
		got := sampled{Sample: client.Sample{Data: []byte{1, 0}}}
		if shown, ok, err := s.show(ctx, got); !ok || err != nil || shown.EnumName != "Old" {
			t.Errorf("%+v, %v, %v", shown, ok, err)
		}
		// What is around the symbol says something else now, which only adsctl looks at.
		v.table, v.symbol.Attributes = nil, []adscodec.Attribute{{Name: "TcEncoding", Value: "UTF-8"}}
		if _, ok, err := s.show(ctx, got); ok || errs.Classify(err).Code != "stale_types" {
			t.Errorf("%v, %v", ok, err)
		}
		ended, cancel := context.WithCancel(ctx)
		cancel()
		if _, ok, err := s.show(ended, got); ok || !errors.Is(err, context.Canceled) || v.unverified != 1 {
			t.Errorf("after a signal: %v, %v", ok, err)
		}
		// A sample that waited is shown when the types are known in time after all.
		v.table, v.symbol.Attributes, v.unverified, v.failing = s.table, nil, 0, time.Time{}
		if waiting, _ := s.pending(); waiting != nil {
			t.Error("nothing waits")
		}
		v.table, v.symbol.Name = nil, "Main.nope"
		if _, ok, err := s.show(ctx, got); ok || err != nil {
			t.Errorf("%v, %v", ok, err)
		}
		waiting, wait := s.pending()
		if waiting == nil || wait <= 0 || wait > a.timeout+time.Millisecond || v.unverified != 1 {
			t.Fatalf("%v, %v, %d", wait, waiting, v.unverified)
		}
		v.symbol.Name = "Main.state"
		if shown, ok, err := s.show(ctx, *waiting); !ok || err != nil || shown.EnumName != "Old" || v.unverified != 0 {
			t.Errorf("%+v, %v, %v, %d", shown, ok, err, v.unverified)
		}
		if waiting, _ := s.pending(); waiting != nil {
			t.Error("it was shown")
		}
		v.table, v.symbol.Name = nil, "Main.nope"
		if err := s.verify(ctx, v); !errors.Is(err, adscodec.CodeSymbolNotFound) {
			t.Error(err)
		}
		if s.lost() != nil || s.err() != nil {
			t.Error("a session does not end by itself")
		}
		_ = s.s.Close()
		if _, err := s.look(ctx, "Main.state"); !errors.Is(err, client.ErrClosed) {
			t.Error(err)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
}

type ended struct{ err error }

func (e ended) Unsubscribe(context.Context) error { return nil }
func (e ended) Done() <-chan struct{}             { return nil }
func (e ended) Err() error                        { return e.err }

// The summary says everything that makes the samples incomplete.
func TestWatchFinish(t *testing.T) {
	var errOut bytes.Buffer
	a := &app{out: failingWriter{}, errOut: &errOut}
	subs := func() []*subscription {
		return []*subscription{
			{Name: "a", Samples: 5, Gaps: 1, Interrupted: true, sub: ended{}, losses: func() uint64 { return 2 }, view: &view{unverified: 3}},
			{Name: "b", sub: ended{}, losses: func() uint64 { return 0 }, view: &view{}},
		}
	}
	stats := client.Stats{SamplesLost: 9, Malformed: 1}
	if err := a.finish(&target{}, summary{Connections: 2}, stats, subs(), false, nil); err != nil {
		t.Error(err)
	}
	for _, want := range []string{"a: 2 samples lost\n", "a: 3 samples not shown", "a: no sample came after the last gap", "7 samples lost right before a gap or the end",
		"5 samples, 9 lost, 1 malformed frames, 0 accepted with --compat, 2 connections, 1 gaps\n", "--compat dotnet-notification-length"} {
		if !strings.Contains(errOut.String(), want) {
			t.Errorf("no %q in %s", want, &errOut)
		}
	}
	// With --fail-on-overflow the losses decide, also those of no symbol.
	unknown := subs()[1:]
	for _, end := range []error{nil, context.Canceled, errs.New(errs.Timeout, "timeout", "1 of 2 samples")} {
		if err := a.finish(&target{}, summary{Connections: 2}, stats, append(subs()[1:], unknown...), true, end); !errors.Is(err, client.ErrOverflow) || !strings.Contains(err.Error(), "9 samples lost") {
			t.Error(err)
		}
	}
	if err := a.finish(&target{}, summary{Connections: 2}, stats, subs(), true, client.ErrConnectionLost); !errors.Is(err, client.ErrConnectionLost) {
		t.Error("another failure stays the reason:", err)
	}
	if err := a.finish(&target{}, summary{Connections: 2}, client.Stats{}, subs()[1:], true, nil); err != nil {
		t.Error("nothing was lost:", err)
	}
	a.json = true
	if err := a.finish(&target{}, summary{}, stats, subs(), false, nil); errs.Classify(err).Code != "output" {
		t.Error(err)
	}
}

// A device that takes no more subscriptions.
func TestWatchRefused(t *testing.T) {
	_, address := plc(t, server.WithLimits(server.Limits{Subscriptions: 1}))
	for _, flags := range [][]string{nil, {"--reconnect"}} {
		if code, _, errOut := run(t, append(append([]string{"watch", "Main.state", "Main.state"}, flags...), to(address)...)...); code != errs.ExitProtocol || !strings.Contains(errOut, `symbol "Main.state"`) {
			t.Errorf("%v: exit %d, %s", flags, code, errOut)
		}
	}
}

// A loss counts when --count, --duration or a signal ends the watch at the same time:
// the subscription is removed then, and does not always say itself why it ended.
func TestWatchOverflowAndEnd(t *testing.T) {
	t.Parallel()
	for _, reconnect := range []bool{false, true} {
		for _, c := range []struct {
			end  string
			args []string
		}{
			{"count", []string{"--count", "1"}},
			{"duration", []string{"--duration", "1s"}},
			{"count and duration", []string{"--count", "1000", "--duration", "1s"}},
			{"signal", nil},
			{"count and signal", []string{"--count", "1000"}},
		} {
			t.Run(fmt.Sprintf("%s, reconnect %v", c.end, reconnect), func(t *testing.T) {
				t.Parallel()
				s, address := program(t, 1)
				ctx, cancel := context.WithCancel(t.Context())
				defer cancel()
				// The first line is taken only when the queue is full and the time is over.
				out := &script{steps: []step{{`"type":"sample"`, func() {
					// One is on this line, one waits for it, 256 are in the queue. After the
					// overflow no more come, because it ends the subscription.
					for last := uint64(0); s.Stats().Notifications < 259 || s.Stats().Notifications > last; time.Sleep(time.Second) {
						last = s.Stats().Notifications
					}
					if strings.Contains(c.end, "signal") {
						cancel()
					}
				}}}}
				args := append([]string{"Main.x", "--cyclic", "--cycle", "10ms", "--fail-on-overflow", "--format=json"}, c.args...)
				if reconnect {
					args = append(args, "--reconnect")
				}
				code, errOut := watching(t, ctx, address, out, args...)
				types, end := out.lines(t)
				if code != errs.ExitPartial || types != "sample summary error:overflow" || end.Lost == 0 || end.Subscriptions[0].Error == nil || end.Subscriptions[0].Error.Code != "overflow" {
					t.Errorf("exit %d, %s, %+v, %s", code, types, end, errOut)
				}
			})
		}
	}
}

// full takes everything up to the first gap.
type full struct{ script }

func (f *full) Write(b []byte) (int, error) {
	if bytes.Contains(b, []byte(`"type":"gap"`)) {
		return 0, errors.New("disk full")
	}
	return f.script.Write(b)
}

// A gap that cannot be written ends the command, as a sample does.
func TestWatchGapOutput(t *testing.T) {
	t.Parallel()
	_, address := program(t, 1)
	r := newRelay(t, address)
	out := &full{script{steps: []step{{`"type":"sample"`, func() { r.cut(false) }}}}}
	if code, errOut := watching(t, t.Context(), r.address, out, append([]string{"Main.x"}, again...)...); code == errs.ExitOK || strings.Contains(out.String(), "summary") {
		t.Errorf("exit %d, %s%s", code, &out.script, errOut)
	}
}
