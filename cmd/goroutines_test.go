// SPDX-License-Identifier: MIT

package cmd

import (
	"bytes"
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/otfabric/adsctl/internal/errs"
)

// The goroutines that end only with the process (ARCHITECTURE.md):
// the read of a password that a signal interrupted, and a write to an output
// that nobody reads.
var endWithProcess = []string{
	"cmd.(*app).password.func",
	"output.(*Bounded).Write.func",
}

// goroutines returns the stack of every goroutine of adsctl, of go-ads and of
// the MQTT client, by its number. Those of the tests themselves are left out.
// moduleRoot is the directory of this module, whatever its name is: the tests
// of a package run in the directory of the package.
var moduleRoot = func() string {
	dir, err := os.Getwd()
	if err != nil {
		panic(err)
	}
	return filepath.Dir(dir) + string(filepath.Separator)
}()

func goroutines() map[string]string {
	buf := make([]byte, 1<<20)
	for {
		n := runtime.Stack(buf, true)
		if n < len(buf) {
			buf = buf[:n]
			break
		}
		buf = make([]byte, 2*len(buf))
	}
	all := map[string]string{}
next:
	for stack := range strings.SplitSeq(string(buf), "\n\n") {
		id, _, _ := strings.Cut(strings.TrimPrefix(stack, "goroutine "), " ")
		code := false
		for line := range strings.SplitSeq(stack, "\n") {
			if file, isFile := strings.CutPrefix(line, "\t"); isFile {
				file, _, _ = strings.Cut(file, ".go:")
				if strings.HasSuffix(file, "_test") {
					continue
				}
				for _, module := range []string{moduleRoot, "github.com/otfabric/go-ads", "github.com/otfabric/go-serial", "github.com/eclipse/paho.mqtt.golang"} {
					code = code || strings.Contains(file, module)
				}
				continue
			}
			if strings.HasPrefix(line, "testing.") {
				continue next // a test that runs, or waits for its turn
			}
			for _, keep := range endWithProcess {
				if strings.Contains(line, keep) {
					continue next
				}
			}
		}
		if code {
			all[id] = stack
		}
	}
	return all
}

// left returns the goroutines that are there after a wait and were not before.
func left(before map[string]string, patience time.Duration) (stacks []string) {
	for begin := time.Now(); ; time.Sleep(10 * time.Millisecond) {
		stacks = stacks[:0]
		for id, stack := range goroutines() {
			if _, ok := before[id]; !ok {
				stacks = append(stacks, stack)
			}
		}
		if len(stacks) == 0 || time.Since(begin) > patience {
			return stacks
		}
	}
}

// checkGoroutines fails the test when a goroutine is there that was not before.
func checkGoroutines(t *testing.T, what string, before map[string]string) {
	t.Helper()
	if stacks := left(before, 10*time.Second); len(stacks) > 0 {
		t.Errorf("%s: %d goroutines left:\n%s", what, len(stacks), strings.Join(stacks, "\n\n"))
	}
}

// TestMain fails the tests when a goroutine of adsctl or go-ads is left after
// all of them: every command of every test has ended then.
func TestMain(m *testing.M) {
	// The tests wait for connections and timeouts most of the time, so more of them run at
	// once than there are processors.
	if err := flag.Set("test.parallel", "16"); err != nil {
		panic(err)
	}
	// What a test does not expect to time out has the time that a slow machine needs. The
	// manifest for the documents has the real default.
	if os.Getenv("DOCSYNC_MANIFEST") == "" {
		defaultTimeout = time.Minute
	}
	code := m.Run()
	if stacks := left(nil, 10*time.Second); len(stacks) > 0 && code == 0 {
		fmt.Fprintf(os.Stderr, "%d goroutines left after the tests:\n%s\n", len(stacks), strings.Join(stacks, "\n\n"))
		code = 1
	}
	os.Exit(code)
}

// The commands that start goroutines end them before Run returns: serve with
// its listeners, its discovery and its place at a broker, and watch with its
// subscriptions, also after a lost connection and a signal.
func TestGoroutinesEnd(t *testing.T) {
	b := startBroker(t)
	atBroker := goroutines() // those of the broker of the test

	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	r, w := io.Pipe()
	served := make(chan int, 1)
	go func() {
		served <- Run(ctx, b.flags("serve", "--format", "json", "--listen", "127.0.0.1:0", "--discovery", "127.0.0.1:0", "--route", route,
			"--address", mqttDevice+":851", "--mqtt-peer", mqttClient, "--symbol", "Main.x:INT:rw=7"), w, io.Discard)
		_ = w.Close()
	}()
	lines := make(chan string, 1000)
	go func() {
		defer close(lines)
		buf := make([]byte, 0, 1<<16)
		for {
			chunk := make([]byte, 4096)
			n, err := r.Read(chunk)
			buf = append(buf, chunk[:n]...)
			for {
				line, rest, ok := bytes.Cut(buf, []byte("\n"))
				if !ok {
					break
				}
				lines <- string(line)
				buf = rest
			}
			if err != nil {
				return
			}
		}
	}()
	first := <-lines
	_, address, _ := strings.Cut(first, `"address":"`)
	address, _, _ = strings.Cut(address, `"`)
	if address == "" {
		t.Fatalf("serve: %q, exit %d", first, <-served)
	}
	conn := []string{"-H", address, "-t", mqttDevice, "--source", "127.0.0.1.1.1"}
	// The simulator has started everything that it runs once a first command had its answer.
	for _, args := range [][]string{append([]string{"state"}, conn...), b.client("state")} {
		if code, _, errOut := run(t, args...); code != errs.ExitOK {
			t.Fatalf("%v: exit %d: %s", args, code, errOut)
		}
	}
	serving := goroutines()
	// The check sees the goroutines of a command: those of the simulator, in
	// this module and in go-ads, are among them while it runs.
	var own, library bool
	for id, stack := range serving {
		if _, before := atBroker[id]; !before {
			own = own || strings.Contains(stack, "adsctl/cmd.")
			library = library || strings.Contains(stack, "github.com/otfabric/go-ads/server.")
		}
	}
	if !own || !library {
		t.Fatalf("the goroutines of the simulator are not seen: of this module %v, of go-ads %v", own, library)
	}

	check := func(what string, code, want int, errOut string) {
		t.Helper()
		if code != want {
			t.Errorf("%s: exit %d, want %d: %s", what, code, want, errOut)
		}
		checkGoroutines(t, what, serving)
	}
	code, _, errOut := run(t, append([]string{"watch", "Main.x", "--count", "1"}, conn...)...)
	check("watch --count", code, errs.ExitOK, errOut)
	code, _, errOut = run(t, b.client("watch", "Main.x", "--count", "1", "--reconnect")...)
	check("watch --reconnect at a broker", code, errs.ExitOK, errOut)
	code, _, errOut = run(t, append([]string{"watch", "Main.x", "--duration", "1ms"}, conn...)...)
	check("watch --duration", code, errs.ExitOK, errOut)

	// A signal while samples come.
	watching, stop := context.WithCancel(t.Context())
	out := &script{steps: []step{{"Main.x", stop}}}
	var failed bytes.Buffer
	code = Run(watching, append([]string{"watch", "Main.x", "--cyclic", "--cycle", "5ms"}, conn...), out, &failed)
	stop()
	check("watch and a signal", code, errs.ExitOK, failed.String())

	// A connection that is lost, and one that comes back.
	relay := newRelay(t, address)
	relayed := goroutines()
	through := []string{"-H", relay.address, "-t", mqttDevice, "--source", "127.0.0.1.1.1"}
	out = &script{steps: []step{{"Main.x", func() { relay.cut(false) }}}}
	failed.Reset()
	code = Run(t.Context(), append([]string{"watch", "Main.x"}, through...), out, &failed)
	if code != errs.ExitTransport {
		t.Errorf("watch and a lost connection: exit %d: %s", code, &failed)
	}
	checkGoroutines(t, "watch and a lost connection", relayed)
	out = &script{steps: []step{{`"type":"sample"`, func() { relay.cut(false) }}, {`"type":"gap"`, func() {}}}}
	failed.Reset()
	code = Run(t.Context(), append(append([]string{"watch", "Main.x", "--count", "2"}, again...), through...), out, &failed)
	if types, end := out.lines(t); code != errs.ExitOK || types != "sample gap sample summary" || end.Gaps != 1 {
		t.Errorf("watch --reconnect and a lost connection: exit %d, %s: %s", code, types, &failed)
	}
	relay.cut(true)
	checkGoroutines(t, "watch --reconnect and a lost connection", relayed)

	cancel()
	if code := <-served; code != errs.ExitOK {
		t.Errorf("serve: exit %d", code)
	}
	for range lines {
	}
	checkGoroutines(t, "serve", atBroker)
}
