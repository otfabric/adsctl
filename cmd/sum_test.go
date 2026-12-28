// SPDX-License-Identifier: MIT

package cmd

import (
	"bytes"
	"context"
	"net"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/ams"
	"github.com/otfabric/go-ads/server"

	"github.com/otfabric/adsctl/internal/errs"
)

func TestSum(t *testing.T) {
	conn, stop := device(t)
	for _, c := range []struct {
		code int
		want string
		args []string
	}{
		{0, "Main.x = 5 (INT)\nMain.s = \"a=b:c\" (STRING(20))\n0x4020:0x0 = 5 (INT)\n0x4020:0x0 = 0x0500 (2 bytes)\n", []string{"read", "main.x", "Main.s", "0x4020:0:INT", "16416:0x0:2"}},
		{7, "Main.nope: symbol", []string{"read", "Main.x", "Main.nope", "1:0:2"}},
		{7, `"failed": 2`, []string{"read", "Main.x", "Main.nope", "1:0:2", "--format=json"}},
		{7, "Main.nope: symbol", []string{"read", "Main.nope"}},
		{2, "want group:offset:type", []string{"read", "1:2"}},
		{3, "length is 0", []string{"read", "1:2:0"}},
		{3, "want a number", []string{"read", "x:2:INT"}},
		{3, "want a number", []string{"read", "1:y:INT"}},
		{3, "want a number", []string{"read", "1:2:3x"}},
		{8, "give the length", []string{"read", "1:2:ST_X"}},
		{0, "Main.x = -7 (INT): accepted\nMain.s = \"c=d\" (STRING(20)): accepted\n2 accepted, 0 refused, 0 unknown\n", []string{"write", "Main.x=-7", "Main.s=c=d", "--yes"}},
		{0, "Main.x = -7 (INT)", []string{"read", "Main.x"}},
		{0, "0x4020:0x0 = 6 (INT): accepted", []string{"write", "0x4020:0:INT=6", "--yes"}},
		{0, "= 258 (INT): accepted\n1 accepted", []string{"write", "Main.x=0201", "--hex", "--yes"}},
		{0, "0x4020:0x0 = 0x0300 (2 bytes): accepted", []string{"write", "0x4020:0=0300", "--hex", "--yes"}},
		{2, "names or places, not both", []string{"write", "Main.x=1", "0x4020:0:INT=3", "--yes"}},
		{2, "names or places, not both", []string{"write", "Main.x=1", "0x4020:0:INT=3", "--yes", "--allow-unverified-addresses"}},
		{7, "Main.x = 9 (INT): accepted\nMain.r = 1 (REAL): refused: ads: ", []string{"write", "Main.x=9", "Main.r=1", "--yes"}},
		{7, `"outcome": "refused"`, []string{"write", "Main.x=9", "Main.r=1", "--yes", "--format=json"}},
		{7, "0 accepted, 1 refused, 0 unknown", []string{"write", "Main.r=1", "--yes"}},
		{2, "outcome: not_sent", []string{"write", "Main.x=1"}},
		{2, "want item=value", []string{"write", "Main.x", "--yes"}},
		{2, "want item=value", []string{"write", "=1", "--yes"}},
		{2, "with --hex", []string{"write", "1:2=1", "--yes"}},
		{2, "with --hex", []string{"write", "1:2:INT=01", "--hex", "--yes"}},
		{3, "want a number", []string{"write", "1:x:INT=1", "--yes"}},
		{3, "want bytes in hex", []string{"write", "Main.x=zz", "--hex", "--yes"}},
		{3, "1:2:INT: value", []string{"write", "1:2:INT=x", "--yes"}},
		// One wrong item, and nothing is written.
		{3, "Main.x: value", []string{"write", "Main.on=1", "Main.x=70000", "--yes"}},
		{3, "has 2 bytes, the value has 1", []string{"write", "Main.on=01", "Main.x=01", "--hex", "--yes"}},
		{6, "outcome: not_sent", []string{"write", "Main.on=1", "Main.nope=1", "--yes"}},
		{0, "Main.on = false (BOOL)\nMain.x = 9 (INT)\n", []string{"read", "Main.on", "Main.x"}},
	} {
		code, out, errOut := run(t, append(append([]string{"sum"}, c.args...), conn...)...)
		if code != c.code || !strings.Contains(out+errOut, c.want) {
			t.Errorf("%v: exit %d, want %d with %q: %q, %q", c.args, code, c.code, c.want, out, errOut)
		}
	}
	if n := strings.Count(stop(), `"event":"ConnectionAccepted"`); n == 0 {
		t.Error("no connections")
	}
}

// The outcomes of the items and of the whole command.
func TestSumWriteOutcomes(t *testing.T) {
	s, err := server.New(ams.Addr{NetID: ams.NetID{127, 0, 0, 1, 1, 1}, Port: 851}, server.InsecureAllowAnyClient())
	if err != nil {
		t.Fatal(err)
	}
	var writes atomic.Int32
	if err := s.HandleChange(1, func(_ context.Context, r server.Request) ([]byte, error) {
		writes.Add(1)
		if r.Offset == 0 {
			return nil, nil
		}
		return nil, adscodec.ReturnCode(r.Offset)
	}); err != nil {
		t.Fatal(err)
	}
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	go func() { _ = s.Serve(ln) }()
	t.Cleanup(func() { _ = s.Close(); <-s.Done() })
	conn := []string{"-H", ln.Addr().String(), "-t", "127.0.0.1.1.1", "--yes"}

	code, out, _ := run(t, append([]string{"sum", "write", "1:0:INT=1", "1:0x704:INT=2", "1:0x719:INT=3", "--format=json"}, conn...)...)
	var doc struct{ Result sumWritten }
	decode(t, out, &doc)
	r := doc.Result
	if code != errs.ExitPartial || r.Accepted != 1 || r.Refused != 1 || r.Unknown != 1 || len(r.Items) != 3 || r.Items[0].Outcome != errs.Accepted || r.Items[1].Outcome != errs.Refused || r.Items[2].Outcome != errs.Unknown || *r.Items[2].Error.ADSError != 0x719 {
		t.Errorf("exit %d, %s", code, out)
	}
	if n := writes.Load(); n != 3 {
		t.Errorf("%d writes", n)
	}
	for want, args := range map[string][]string{
		errs.Accepted: {"1:0:INT=1", "1:0:INT=1"}, errs.Refused: {"1:0x704:INT=1"}, errs.Unknown: {"1:0:INT=1", "1:0x704:INT=1"},
	} {
		var errOut bytes.Buffer
		if code := Run(t.Context(), append(append([]string{"sum", "write"}, args...), conn...), failingWriter{}, &errOut); code != errs.ExitInternal || !strings.Contains(errOut.String(), "\noutcome: "+want+": ") {
			t.Errorf("the output fails, %s: exit %d, %q", want, code, &errOut)
		}
	}
	code, out, _ = run(t, "sum", "write", "1:0:INT=1", "1:2:INT=1", "--yes", "-H", silent(t), "-t", "127.0.0.1.1.1", "--timeout", "100ms", "--format=json")
	var f failure
	decode(t, out, &f)
	if code != errs.ExitTimeout || f.Error.Outcome != errs.Unknown || !strings.HasPrefix(f.Error.Message, "all 2 items: ") {
		t.Errorf("no answer: exit %d, %s", code, out)
	}
	if e := errs.Classify(sumError(adscodec.CodeServiceNotSupported, 2, "read")); !strings.Contains(e.Hint, "no sum commands: use adsctl read") {
		t.Errorf("%+v", e)
	}
	if e := errs.Classify(sumError(adscodec.CodeInvalidIndexGroup, 2, "read")); !strings.Contains(e.Hint, "with the error of one") {
		t.Errorf("%+v", e)
	}
	many := []string{"sum", "write"}
	for range 501 {
		many = append(many, "1:0:INT=1")
	}
	if code, _, errOut := run(t, append(many, conn...)...); code != errs.ExitUnsupported || !strings.Contains(errOut, "outcome: not_sent") {
		t.Errorf("501 items: exit %d, %q", code, errOut)
	}
}

func TestGroups(t *testing.T) {
	for _, args := range [][]string{{"route"}, {"route", "lst"}, {"sum"}, {"sum", "add"}} {
		if code, out, errOut := run(t, args...); code != errs.ExitUsage || out != "" || !strings.Contains(errOut, "want adsctl "+args[0]+" ") {
			t.Errorf("%v: exit %d, %q, %q", args, code, out, errOut)
		}
	}
}

// Behind -- every argument is a name, also one that looks like a flag: names of a device
// that a pipe gives to adsctl cannot change the command.
func TestSumReadNamesBehindDashes(t *testing.T) {
	conn, _ := device(t)
	code, out, errOut := run(t, append(append([]string{"sum", "read"}, conn...), "--", "Main.x", "--format=json", "-H")...)
	if code != errs.ExitPartial || !strings.HasPrefix(out, "Main.x = 5 (INT)\n--format=json: symbol") || !strings.Contains(out, "\n-H: symbol") {
		t.Errorf("exit %d, %s\n%s", code, out, errOut)
	}
}
