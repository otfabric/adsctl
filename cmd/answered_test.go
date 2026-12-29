// SPDX-License-Identifier: MIT

package cmd

import (
	"context"
	"strings"
	"testing"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/client"
	"github.com/otfabric/go-ads/server"

	"github.com/otfabric/adsctl/internal/errs"
)

// An ADS error about a timeout or a lost connection, which a router or the
// device sent, has the kind of a timeout or of the transport. It is still an
// answer: adsctl does not take it for silence, as it did not before these
// answers had these kinds.
func TestAnsweredIsNoSilence(t *testing.T) {
	answers := []error{adscodec.CodeDeviceTimeout, adscodec.CodeClientTimeoutElapsed, adscodec.ReturnCode(10060),
		adscodec.CodeHostUnreachable, adscodec.ReturnCode(10053), adscodec.ReturnCode(10054)}
	silence := []error{client.ErrTimeout, context.DeadlineExceeded, client.ErrConnectionLost}
	a := &app{}
	for _, err := range answers {
		e := errs.Classify(err)
		if !e.Answered() || e.Unanswered() {
			t.Errorf("%v: answered %v, unanswered %v", err, e.Answered(), e.Unanswered())
		}
		// No end of a watch by its limits, and no wait for a device that starts.
		if limited(e) || comesBack(err) {
			t.Errorf("%v: limited %v, comes back %v", err, limited(e), comesBack(err))
		}
		// No hint about a network, a broker or a firewall.
		for where, hinted := range map[string]error{"device": targetOf("h").notConnected(err), "broker": brokerHint(err), "doctor": a.diagnosis(err, machineID, "d", false)} {
			if e := errs.Classify(hinted); e.Hint != errs.Classify(err).Hint || e.ADSError == nil {
				t.Errorf("%v at %s: hint %q", err, where, e.Hint)
			}
		}
	}
	for _, err := range silence {
		e := errs.Classify(err)
		if e.Answered() || !e.Unanswered() {
			t.Errorf("%v: answered %v, unanswered %v", err, e.Answered(), e.Unanswered())
		}
		if !comesBack(err) {
			t.Errorf("%v does not count for a device that starts", err)
		}
		if hinted := errs.Classify(targetOf("h").notConnected(err)); !strings.Contains(hinted.Hint, "no TCP connection to the AMS router") {
			t.Errorf("%v: hint %q", err, hinted.Hint)
		}
	}
	if !limited(errs.New(errs.Timeout, "timeout", "1 of 2 samples")) || limited(errs.New(errs.Protocol, "ads_error", "x")) {
		t.Error("the limits of a watch")
	}
}

// A device that answers the request for its types with an ADS error about a
// timeout has no usable type table, as with any other ADS error: values are
// shown as bytes, and a write of a typed value says that only bytes can be
// written. Without any answer the command ends with the timeout.
func TestTypeTableAnsweredWithTimeout(t *testing.T) {
	t.Parallel()
	s, address := kept(t, 851)
	if err := s.HandleRead(0x9001, func(context.Context, server.Request) ([]byte, error) { return nil, adscodec.CodeClientTimeoutElapsed }); err != nil {
		t.Fatal(err)
	}
	answered := func() []string { return to(newTap(t, address, swap(adscodec.GroupUploadInfo2, 0x9001)).address) }
	code, out, errOut := run(t, append([]string{"read", "Main.axis"}, answered()...)...)
	if code != errs.ExitOK || !strings.Contains(errOut, "the device gives no usable type table") || !strings.Contains(out, "Main.axis = ") {
		t.Errorf("exit %d, %q, %q", code, out, errOut)
	}
	code, _, errOut = run(t, append([]string{"write", "Main.axis", `{"offset":1,"count":2}`, "--yes"}, answered()...)...)
	if code != errs.ExitTimeout || !strings.Contains(errOut, "outcome: not_sent") || !strings.Contains(errOut, "only the bytes can be written, with --hex") {
		t.Errorf("exit %d, %q", code, errOut)
	}
	if b, err := s.Value("Main.axis"); err != nil || string(b) != string(make([]byte, 8)) {
		t.Errorf("Main.axis is % x, %v", b, err)
	}
	silent := to(newTap(t, address, drop(adscodec.GroupUploadInfo2)).address)
	code, out, errOut = run(t, append([]string{"read", "Main.axis", "--timeout", "300ms"}, silent...)...)
	if code != errs.ExitTimeout || out != "" || strings.Contains(errOut, "usable type table") {
		t.Errorf("exit %d, %q, %q", code, out, errOut)
	}
}
