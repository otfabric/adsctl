// SPDX-License-Identifier: MIT

package errs

import (
	"context"
	"errors"
	"fmt"
	"net"
	"os"
	"testing"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/client"
	"github.com/otfabric/go-ads/connect"
	"github.com/otfabric/go-ads/secure"
)

func TestClassify(t *testing.T) {
	both := func(a, b error) error { return fmt.Errorf("x: %w: %w", a, b) }
	for _, c := range []struct {
		err     error
		exit    int
		code    string
		outcome string // when it is the error of a change
	}{
		{errors.New("x"), 10, "internal", Unknown},
		{Invalid("bad: %w", client.ErrTimeout), 3, "invalid_value", Unknown},
		{both(client.ErrNotSent, context.Canceled), 130, "interrupted", NotSent},
		{both(client.ErrOutcomeUnknown, client.ErrTimeout), 5, "timeout", Unknown},
		{context.DeadlineExceeded, 5, "timeout", Unknown},
		{both(client.ErrOutcomeUnknown, client.ErrConnectionLost), 4, "connection_lost", Unknown},
		{both(client.ErrConnectionLost, os.ErrDeadlineExceeded), 4, "connection_lost", Unknown},
		{both(client.ErrOutcomeUnknown, client.ErrInvalidAnswer), 6, "invalid_answer", Unknown},
		{both(client.ErrNotSent, client.ErrLimit), 8, "limit", NotSent},
		{both(client.ErrConnectionLost, connect.ErrRouteMissing), 4, "route_missing", Unknown},
		{client.ErrOtherDevice, 6, "other_device", Unknown},
		{both(client.ErrNotSent, client.ErrNoRestartCounter), 8, "no_restart_counter", NotSent},
		{client.ErrPortRefused, 4, "port_refused", Unknown},
		{client.ErrOverflow, 7, "overflow", Unknown},
		{secure.ErrConfig, 3, "invalid_value", Unknown},
		{secure.ErrUntrusted, 4, "tls_untrusted", Unknown},
		{secure.ErrNoCommonTLS, 4, "tls_no_common_version", Unknown},
		{both(secure.ErrRefused, secure.RefusedCertificate), 9, "tls_refused", Unknown},
		{secure.ErrMalformed, 6, "invalid_answer", Unknown},
		{adscodec.ErrUnsupportedType, 8, "unsupported_type", Unknown},
		{adscodec.ErrValue, 3, "invalid_value", Unknown},
		{adscodec.CodeSymbolNotFound, 6, "symbol_not_found", Refused},
		{adscodec.CodeServiceNotSupported, 8, "unsupported", Refused},
		{adscodec.CodeAccessDenied, 9, "access_denied", Refused},
		{adscodec.CodeInvalidData, 6, "ads_error", Refused},
		{adscodec.CodeTransModeNotSupported, 8, "unsupported", Refused},
		// A router or a device that says that somebody behind it did not answer in time.
		{fmt.Errorf("x: %w", adscodec.CodeDeviceTimeout), 5, "device_timeout", Unknown},
		{adscodec.CodeClientTimeoutElapsed, 5, "device_timeout", Unknown},
		{adscodec.ReturnCode(10060), 5, "device_timeout", Unknown},
		// A router that has no connection to the device, or lost it.
		{adscodec.CodeHostUnreachable, 4, "device_unreachable", Refused},
		{adscodec.ReturnCode(10053), 4, "device_unreachable", Unknown},
		{adscodec.ReturnCode(10054), 4, "device_unreachable", Unknown},
		{&net.OpError{Op: "dial", Err: errors.New("refused")}, 4, "network", Unknown},
		{&net.OpError{Op: "dial", Err: os.ErrDeadlineExceeded}, 5, "timeout", Unknown},
	} {
		e := Classify(c.err)
		if e.ExitCode() != c.exit || e.Code != c.code || e.Outcome != "" || !errors.Is(e, errors.Unwrap(e)) && errors.Unwrap(e) != nil {
			t.Errorf("%v: exit %d, %+v", c.err, e.ExitCode(), e)
		}
		changed := Changed(c.err)
		if changed.Outcome != c.outcome || changed.ExitCode() != c.exit || e.Outcome != "" {
			t.Errorf("%v: as a change %+v", c.err, changed)
		}
		if code, ok := errors.AsType[adscodec.ReturnCode](c.err); ok != (e.ADSError != nil) || ok && *changed.ADSError != uint32(code) {
			t.Errorf("%v: adsError %v", c.err, e.ADSError)
		}
	}
}

// A method call that was sent is never refused: no answer tells that it did not
// run.
func TestCalled(t *testing.T) {
	both := func(a, b error) error { return fmt.Errorf("x: %w: %w", a, b) }
	for _, c := range []struct {
		err           error
		exit          int
		code, outcome string
		hint          bool
	}{
		{both(client.ErrNotSent, adscodec.ErrValue), 3, "invalid_value", NotSent, false},
		{both(client.ErrNotSent, adscodec.ErrNoMethod), 6, "method_not_found", NotSent, true},
		{both(client.ErrNotSent, client.ErrNoOnlineChangeDetection), 8, "no_online_change_detection", NotSent, true},
		{both(client.ErrMethodResultUnavailable, client.ErrTimeout), 7, ResultUnavailable, Accepted, true},
		{both(client.ErrMethodResultUnavailable, context.Canceled), 7, ResultUnavailable, Accepted, true},
		{both(client.ErrMethodResultUnavailable, adscodec.CodeSymbolNotFound), 7, ResultUnavailable, Accepted, true},
		{both(client.ErrOutcomeUnknown, client.ErrTimeout), 5, "timeout", Unknown, true},
		{both(client.ErrOutcomeUnknown, context.Canceled), 130, "interrupted", Unknown, true},
		{both(client.ErrOutcomeUnknown, adscodec.CodeServiceNotSupported), 6, "ads_error", Unknown, true},
		{both(client.ErrOutcomeUnknown, adscodec.CodeAccessDenied), 6, "ads_error", Unknown, true},
	} {
		if e := Called(c.err); e.ExitCode() != c.exit || e.Code != c.code || e.Outcome != c.outcome || (e.Hint != "") != c.hint {
			t.Errorf("%v: exit %d, %+v", c.err, e.ExitCode(), e)
		}
	}
}

func TestFileReportString(t *testing.T) {
	r := FileReport{Sent: 3, Acknowledged: 2, Verification: "none", Target: "unknown", Temporary: "t"}
	if got := r.String(); got != "target unknown, 3 bytes sent, 2 acknowledged, 0 verified (none), temporary file t" {
		t.Error(got)
	}
}

// What an error says about a file comes from the report and not from the code.
func TestFile(t *testing.T) {
	if File(nil) != nil {
		t.Error("an error for nil")
	}
	change := func(target client.FileState, cause error) error {
		return &client.FileError{Op: "write", Path: "a", Report: client.FileReport{Sent: 3, Target: target, Temporary: "t"}, Err: cause}
	}
	for _, c := range []struct {
		err           error
		kind          Kind
		code, outcome string
	}{
		{change(client.FileUnchanged, client.ErrFileExists), Protocol, "file_exists", NotSent},
		{change(client.FileUnchanged, adscodec.CodeServiceNotSupported), Unsupported, "unsupported", Refused},
		{change(client.FileUnknown, adscodec.CodeNotFound), Protocol, "file_not_found", Unknown},
		{change(client.FileUnknown, adscodec.CodeExists), Protocol, "file_exists", Unknown},
		{change(client.FileUnknown, client.ErrTimeout), Timeout, "timeout", Unknown},
		{change(client.FileChanged, client.ErrFileContent), Protocol, "file_content", Unknown},
		{change(client.FileUnchanged, New(InvalidInput, "local_file", "gone")), InvalidInput, "local_file", NotSent},
		{client.ErrFileChanged, Partial, "file_changed", ""},
		{client.ErrDirectory, Protocol, "is_directory", ""},
		{adscodec.CodeInvalidAccess, Protocol, "ads_error", ""},
	} {
		e := Classify(File(c.err))
		if e.Kind != c.kind || e.Code != c.code || e.Outcome != c.outcome || e.Message != c.err.Error() {
			t.Errorf("%v: %+v", c.err, e)
		}
		if f := e.File; (f == nil) != (c.outcome == "") || f != nil && (f.Sent != 3 || f.Temporary != "t" || f.SHA256 != "" || f.Verification != "none") {
			t.Errorf("%v: %+v", c.err, f)
		}
	}
}

func TestFindings(t *testing.T) {
	if e := (&Error{Kind: Findings}); e.ExitCode() != ExitFindings || ExitFindings != 1 {
		t.Errorf("exit %d", e.ExitCode())
	}
}
