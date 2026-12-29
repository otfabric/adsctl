// SPDX-License-Identifier: MIT

package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"maps"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/ams"
	"github.com/otfabric/go-ads/discovery"
	"github.com/otfabric/go-ads/server"
)

// The answers whose exit code v0.22.0 changed, with the exit code, the kind and
// the code that they have now. All of them were exit code 6, protocol and
// ads_error before.
var remapped = map[uint32]string{
	0x719: "5 timeout/ads_timeout", 0x745: "5 timeout/ads_timeout", 10060: "5 timeout/ads_timeout",
	0x1B: "4 transport/device_unreachable", 10053: "4 transport/device_unreachable", 10054: "4 transport/device_unreachable",
	0x713: "8 unsupported/unsupported",
	0x704: "6 protocol/ads_error", // not changed: the control of the table
}

// Other answers than an ADS error of the table.
const (
	accepts    uint32 = 0          // the device answers with a success
	unanswered uint32 = 0xFFFFFFF0 // the device gets the request and does not answer
	away       uint32 = 0xFFFFFFF1 // nothing listens where adsctl connects
)

// keptOutcomes has what a command that changes a device says for each answer:
// "outcome" of the error, or of the item for a command with items, then what
// the text output says, and how often the device got the change. The outcome
// does not depend on the exit code: the values are those of v0.21.0, before
// the exit codes of these answers changed.
var keptOutcomes = map[string]map[uint32]string{
	"write": {
		0x719: "unknown unknown 1", 0x745: "unknown unknown 1", 10060: "unknown unknown 1",
		0x1B: "refused refused 1", 10053: "unknown unknown 1", 10054: "unknown unknown 1",
		0x713: "refused refused 1", 0x704: "refused refused 1",
		accepts: "accepted accepted 1", unanswered: "unknown unknown 1", away: "not_sent not_sent 0",
	},
	"write by name": {
		0x719: "unknown unknown 1", 0x745: "unknown unknown 1", 10060: "unknown unknown 1",
		0x1B: "refused refused 1", 10053: "unknown unknown 1", 10054: "unknown unknown 1",
		0x713: "refused refused 1", 0x704: "refused refused 1",
		accepts: "accepted accepted 1", unanswered: "unknown unknown 1", away: "not_sent not_sent 0",
	},
	"control": {
		0x719: "unknown unknown 1", 0x745: "unknown unknown 1", 10060: "unknown unknown 1",
		0x1B: "refused refused 1", 10053: "unknown unknown 1", 10054: "unknown unknown 1",
		0x713: "refused refused 1", 0x704: "refused refused 1",
		accepts: "accepted accepted 1", unanswered: "unknown unknown 1", away: "not_sent not_sent 0",
	},
	"route add-with-password": {
		0x719: "unknown unknown 1", 0x745: "unknown unknown 1", 10060: "unknown unknown 1",
		0x1B: "refused refused 1", 10053: "unknown unknown 1", 10054: "unknown unknown 1",
		0x713: "refused refused 1", 0x704: "refused refused 1",
		accepts: "accepted accepted 1", unanswered: "unknown unknown 1",
	},
	// Two items, each with its own outcome.
	"sum write": {
		0x719: "unknown unknown 2", 0x745: "unknown unknown 2", 10060: "unknown unknown 2",
		0x1B: "refused refused 2", 10053: "unknown unknown 2", 10054: "unknown unknown 2",
		0x713: "refused refused 2", 0x704: "refused refused 2",
		accepts: "accepted accepted 2", away: "not_sent not_sent 0",
	},
	// The restore stops at the first variable that is not written.
	"snapshot restore": {
		0x719: "unknown unknown 1", 0x745: "unknown unknown 1", 10060: "unknown unknown 1",
		0x1B: "refused refused 1", 10053: "unknown unknown 1", 10054: "unknown unknown 1",
		0x713: "refused refused 1", 0x704: "refused refused 1",
		away: "not_sent not_sent 0",
	},
	// With the report about the file: its target, and the bytes that were sent
	// and acknowledged.
	"file write": {
		accepts:    "accepted accepted 0 4 sent, 4 acknowledged",
		0x1B:       "refused refused 1 target unchanged, 4 bytes sent, 0 acknowledged",
		0x704:      "refused refused 1 target unchanged, 4 bytes sent, 0 acknowledged",
		0x713:      "refused refused 1 target unchanged, 4 bytes sent, 0 acknowledged",
		0x719:      "refused refused 1 target unchanged, 4 bytes sent, 0 acknowledged",
		0x745:      "refused refused 1 target unchanged, 4 bytes sent, 0 acknowledged",
		10053:      "refused refused 1 target unchanged, 4 bytes sent, 0 acknowledged",
		10054:      "refused refused 1 target unchanged, 4 bytes sent, 0 acknowledged",
		10060:      "refused refused 1 target unchanged, 4 bytes sent, 0 acknowledged",
		unanswered: "not_sent not_sent 1 target unchanged, 4 bytes sent, 0 acknowledged",
		away:       "not_sent not_sent 0",
	},
	"file append": {
		accepts:    "accepted accepted 0 4 sent, 4 acknowledged",
		0x1B:       "unknown unknown 1 target unknown, 4 bytes sent, 0 acknowledged",
		0x704:      "unknown unknown 1 target unknown, 4 bytes sent, 0 acknowledged",
		0x713:      "unknown unknown 1 target unknown, 4 bytes sent, 0 acknowledged",
		0x719:      "unknown unknown 1 target unknown, 4 bytes sent, 0 acknowledged",
		0x745:      "unknown unknown 1 target unknown, 4 bytes sent, 0 acknowledged",
		10053:      "unknown unknown 1 target unknown, 4 bytes sent, 0 acknowledged",
		10054:      "unknown unknown 1 target unknown, 4 bytes sent, 0 acknowledged",
		10060:      "unknown unknown 1 target unknown, 4 bytes sent, 0 acknowledged",
		unanswered: "unknown unknown 1 target unknown, 4 bytes sent, 0 acknowledged",
		away:       "not_sent not_sent 0",
	},
}

// A change of v0.22.0 in the exit code of an answer changes nothing in what
// adsctl says about the change of the device: not_sent, unknown, refused or
// accepted, in JSON and in text, for the commands that change a device. The
// device counts the changes that reach it, and what it has afterwards is read
// from it.
func TestExitCodesKeepOutcomes(t *testing.T) {
	t.Parallel()
	var answer, calls atomic.Uint32
	var gone atomic.Pointer[chan struct{}] // closed when adsctl has ended
	answered := func(ctx context.Context) error {
		calls.Add(1)
		switch c := answer.Load(); c {
		case accepts:
			return nil
		case unanswered:
			select {
			case <-*gone.Load():
			case <-ctx.Done():
			}
			return adscodec.CodeDeviceError // after adsctl has gone
		default:
			return adscodec.ReturnCode(c)
		}
	}
	h := func(ctx context.Context, _ server.Request) ([]byte, error) { return nil, answered(ctx) }

	// A PLC: a place and a variable with a handler, and variables with memory.
	plc, address := kept(t, 851)
	plc.HandleControl(h)
	if err := errors.Join(plc.HandleChange(0x9000, h),
		plc.HandleSymbol("Main.h", "INT", func(context.Context, server.Request) ([]byte, error) { return []byte{1, 0}, nil }, h)); err != nil {
		t.Fatal(err)
	}
	// The system service with files. A request that writes to a file goes to the handler.
	files := newFileDevice(t, allFiles, func(s *server.Server) error { return s.HandleChange(0x9000, h) })
	files.put("a", "old")
	// The answers to a route request on UDP.
	routes := 0
	responder, err := discovery.NewResponder(discovery.Info{NetID: ams.NetID{127, 0, 0, 1, 1, 1}, Name: "BOX"}, func(ctx context.Context, _ discovery.RouteRequest) error {
		err := answered(ctx)
		if err == nil {
			routes++
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	udp, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = responder.Serve(udp) }()
	t.Cleanup(func() { _ = responder.Close() })

	snap := filepath.Join(t.TempDir(), "s.json")
	if code, _, errOut := run(t, "snapshot", "save", snap, "Main.count", "-H", address, "-t", "127.0.0.1.1.1"); code != 0 {
		t.Fatal(errOut)
	}
	if err := plc.SetValue("Main.count", []byte{9, 0, 0, 0}); err != nil {
		t.Fatal(err)
	}
	// A write by handle of the restore goes to the handler; a read does not.
	byHandle := func(b []byte) []byte {
		if len(b) > 24 && b[22] == 3 /* the command Write */ && b[23] == 0 {
			return bytes.ReplaceAll(b, le(adscodec.GroupValueByHandle), le(0x9000))
		}
		return b
	}
	fileWrites := swap(adscodec.GroupFileWrite, 0x9000)

	type command struct {
		args    []string
		through func([]byte) []byte // for a tap in front of the device
		device  string              // where the tap leads
		port    string
		items   bool
		inText  *regexp.Regexp // the outcome in the text output
	}
	whole := regexp.MustCompile(`(?m)^outcome: (\w+): `)
	commands := map[string]command{
		"write":                   {args: []string{"write", "-g", "0x9000", "-o", "0", "--type", "INT", "1", "--yes"}, device: address, port: "851", inText: whole},
		"write by name":           {args: []string{"write", "Main.h", "1", "--yes"}, device: address, port: "851", inText: whole},
		"control":                 {args: []string{"control", "stop", "--yes"}, device: address, port: "851", inText: whole},
		"route add-with-password": {args: []string{"route", "add-with-password", udp.LocalAddr().String(), "--user", "u", "--yes", "--" + optIn, "--password-stdin"}, inText: whole},
		"sum write":               {args: []string{"sum", "write", "0x9000:0:INT=7", "0x9000:2:INT=8", "--yes", "--allow-unverified-addresses"}, device: address, port: "851", items: true, inText: regexp.MustCompile(`(?m)^0x9000:0x0 = 7 \(INT\): (\w+)`)},
		"snapshot restore":        {args: []string{"snapshot", "restore", snap, "--yes", "--single-requests"}, through: byHandle, device: address, port: "851", items: true, inText: regexp.MustCompile(`(?m)^Main\.count +(\w+) `)},
		"file write":              {args: []string{"file", "write", "a", "-", "--yes", "--overwrite"}, through: fileWrites, device: files.conn[1], port: "10000", inText: whole},
		"file append":             {args: []string{"file", "append", "a", "-", "--yes"}, through: fileWrites, device: files.conn[1], port: "10000", inText: whole},
	}
	type result struct {
		exit    int
		kind    string // kind/code
		outcome string
		ads     uint32
		hint    string
		file    string
		text    string
	}
	try := func(c command, format string) (r result) {
		args := append([]string{}, c.args...)
		switch {
		case c.device == "":
		case answer.Load() == away:
			args = append(args, "-H", "127.0.0.1:1", "-t", "127.0.0.1.1.1:"+c.port)
		case c.through != nil && answer.Load() != accepts: // a success is that of the device itself
			args = append(args, "-H", newTap(t, c.device, c.through).address, "-t", "127.0.0.1.1.1:"+c.port)
		default:
			args = append(args, "-H", c.device, "-t", "127.0.0.1.1.1:"+c.port)
		}
		if answer.Load() == unanswered {
			args = append(args, "--timeout", "300ms")
		}
		var out, errOut bytes.Buffer
		ended := make(chan struct{})
		gone.Store(&ended)
		defer close(ended)
		r.exit = runWith(t.Context(), append(args, "--format", format), strings.NewReader("new\n"), nil, &out, &errOut)
		if format == "text" {
			all := out.String() + errOut.String()
			if m := c.inText.FindStringSubmatch(all); m != nil {
				r.text = m[1]
			} else if m := whole.FindStringSubmatch(all); m != nil { // of the command, before any item
				r.text = m[1]
			} else if r.exit == 0 {
				r.text = "accepted" // a result in text has no line for it
			}
			if _, report, ok := strings.Cut(errOut.String(), "\nfile: "); ok {
				r.file, _, _ = strings.Cut(report, " acknowledged")
				r.file += " acknowledged"
			}
			return r
		}
		type failed struct {
			Kind, Code, Outcome, Hint string
			ADSError                  uint32
			File                      *struct {
				Target             string
				Sent, Acknowledged int64
			}
		}
		var doc struct {
			Error  *failed
			Result struct {
				Outcome            string
				Sent, Acknowledged *int64
				Items              []struct {
					Outcome string
					Error   *failed
				}
				Writes []struct {
					Outcome string
					Error   *failed
				}
			}
		}
		if err := json.Unmarshal(out.Bytes(), &doc); err != nil {
			t.Fatalf("%v: %v: %s%s", args, err, &out, &errOut)
		}
		e := doc.Error
		switch {
		case e != nil:
			r.outcome = e.Outcome
		case len(doc.Result.Items) > 0:
			r.outcome, e = doc.Result.Items[0].Outcome, doc.Result.Items[0].Error
		case len(doc.Result.Writes) > 0:
			r.outcome, e = doc.Result.Writes[0].Outcome, doc.Result.Writes[0].Error
		default:
			r.outcome = doc.Result.Outcome
			if doc.Result.Acknowledged != nil {
				r.file = fmt.Sprintf("%d sent, %d acknowledged", *doc.Result.Sent, *doc.Result.Acknowledged)
			}
		}
		if e != nil {
			r.kind, r.ads, r.hint = e.Kind+"/"+e.Code, e.ADSError, e.Hint
			if e.File != nil {
				r.file = fmt.Sprintf("target %s, %d bytes sent, %d acknowledged", e.File.Target, e.File.Sent, e.File.Acknowledged)
			}
		}
		return r
	}
	for _, name := range slices.Sorted(maps.Keys(commands)) {
		c := commands[name]
		for _, code := range slices.Sorted(maps.Keys(keptOutcomes[name])) {
			want := keptOutcomes[name][code]
			t.Run(fmt.Sprintf("%s/%#x", name, code), func(t *testing.T) {
				answer.Store(code)
				calls.Store(0)
				inJSON := try(c, "json")
				got := fmt.Sprintf("%s %d", inJSON.outcome, calls.Load())
				files.put("a", "old")
				inText := try(c, "text")
				if calls.Load() != 2*uint32(got[len(got)-1]-'0') {
					t.Errorf("the device got %d changes for two commands that each said %s", calls.Load(), got)
				}
				fields := strings.Fields(want) // in JSON, in text, changes at the device, and then the file
				if len(fields) < 3 {
					t.Fatal("no outcome in the table")
				}
				if got != fields[0]+" "+fields[2] || inText.text != fields[1] || inText.exit != inJSON.exit {
					t.Errorf("json %q, text %q with exit %d and %d; want %q", got, inText.text, inJSON.exit, inText.exit, want)
				}
				if report := strings.Join(fields[3:], " "); report != "" && (inJSON.file != report || inText.file != report && inText.exit != 0) {
					t.Errorf("file in json %q, in text %q, want %q", inJSON.file, inText.file, report)
				}
				// The exit code, the kind and the code, which say why, and not what happened.
				class, isADS := remapped[code]
				switch {
				case code == accepts:
					class = "0 "
				case code == away:
					class = "4 transport/network"
				case code == 0x704 && name == "route add-with-password":
					class = "9 permission/login_refused"
				case code == unanswered:
					class = "5 timeout/timeout"
				}
				if c.items && code != accepts && code != away { // the items say why, and the command is partial
					_, why, _ := strings.Cut(class, " ")
					class = "7 " + why
				}
				if got := fmt.Sprintf("%d %s", inJSON.exit, inJSON.kind); got != class {
					t.Errorf("exit code and kind/code %q, want %q", got, class)
				}
				// An ADS error has its number, and only an ADS error has one: that
				// and the code tell an answer about a timeout from no answer.
				if isADS != (inJSON.ads != 0) || isADS && inJSON.ads != code {
					t.Errorf("adsError %#x for the answer %#x", inJSON.ads, code)
				}
				// No hint about the network for an answer that came over it.
				if isADS && strings.Contains(inJSON.hint, "firewall") {
					t.Errorf("hint %q for an answer", inJSON.hint)
				}
				// What the device has now. Only a success of the two real writes changes anything.
				if got := plc.State().ADS; got != adscodec.StateStop {
					t.Errorf("the PLC is in %v", got)
				}
				if b, err := plc.Value("Main.count"); err != nil || !bytes.Equal(b, []byte{9, 0, 0, 0}) {
					t.Errorf("Main.count is % x, %v", b, err)
				}
				wantFile := "old"
				if code == accepts && name == "file write" {
					wantFile = "new\n"
				} else if code == accepts && name == "file append" {
					wantFile = "oldnew\n"
				}
				if b, _ := os.ReadFile(filepath.Join(files.dir, "a")); string(b) != wantFile {
					t.Errorf("the file has %q", b)
				}
			})
		}
	}
	if routes != 2 { // the success, in JSON and in text
		t.Errorf("%d routes were added", routes)
	}
}

// Exit code 1 is no error: the command did what it does, the output is the
// usual one, and nothing has an outcome, because nothing was to change.
func TestFindingsAreNoError(t *testing.T) {
	var changes atomic.Uint32
	plc, address := kept(t, 851)
	plc.HandleControl(func(context.Context, server.Request) ([]byte, error) { changes.Add(1); return nil, nil })
	conn := to(address)
	dir := t.TempDir()
	before, after := filepath.Join(dir, "a.json"), filepath.Join(dir, "b.json")
	for i, file := range []string{before, after} {
		if err := plc.SetValue("Main.count", []byte{7 + byte(i), 0, 0, 0}); err != nil {
			t.Fatal(err)
		}
		if code, _, errOut := run(t, append([]string{"snapshot", "save", file, "Main.count"}, conn...)...); code != 0 {
			t.Fatal(errOut)
		}
	}
	for _, args := range [][]string{
		append([]string{"state", "--is", "run"}, conn...),
		{"snapshot", "diff", before, after},
	} {
		code, out, errOut := run(t, append(args, "--format", "json")...)
		var doc struct {
			Command string
			Result  json.RawMessage
			Error   json.RawMessage
		}
		if err := json.Unmarshal([]byte(out), &doc); err != nil || code != 1 || doc.Command == "" || len(doc.Result) == 0 || doc.Error != nil || errOut != "" {
			t.Errorf("%v: exit %d, %v: %s%s", args, code, err, out, errOut)
		}
		if code, out, errOut := run(t, args...); code != 1 || out == "" || strings.Contains(out+errOut, "outcome") || strings.Contains(errOut, "error") {
			t.Errorf("%v: exit %d, %q, %q", args, code, out, errOut)
		}
	}
	if got := plc.State().ADS; got != adscodec.StateStop || changes.Load() != 0 {
		t.Errorf("the PLC is in %v after %d changes", got, changes.Load())
	}
	if b, err := plc.Value("Main.count"); err != nil || b[0] != 8 {
		t.Errorf("Main.count is % x, %v", b, err)
	}
}
