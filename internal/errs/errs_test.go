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
		{client.ErrOverflow, 7, "overflow", Unknown},
		{adscodec.ErrUnsupportedType, 8, "unsupported_type", Unknown},
		{adscodec.ErrValue, 3, "invalid_value", Unknown},
		{adscodec.CodeSymbolNotFound, 6, "symbol_not_found", Refused},
		{adscodec.CodeServiceNotSupported, 8, "unsupported", Refused},
		{adscodec.CodeAccessDenied, 9, "access_denied", Refused},
		{adscodec.CodeInvalidData, 6, "ads_error", Refused},
		{fmt.Errorf("x: %w", adscodec.CodeDeviceTimeout), 6, "ads_error", Unknown},
		{adscodec.CodeClientTimeoutElapsed, 6, "ads_error", Unknown},
		{adscodec.ReturnCode(10060), 6, "ads_error", Unknown},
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
