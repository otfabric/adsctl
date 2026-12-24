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
		outcome string
	}{
		{errors.New("x"), 10, "internal", ""},
		{Invalid("bad: %w", client.ErrTimeout), 3, "invalid_value", ""},
		{both(client.ErrNotSent, context.Canceled), 130, "interrupted", NotSent},
		{both(client.ErrOutcomeUnknown, client.ErrTimeout), 5, "timeout", Unknown},
		{context.DeadlineExceeded, 5, "timeout", ""},
		{both(client.ErrOutcomeUnknown, client.ErrConnectionLost), 4, "connection_lost", Unknown},
		{both(client.ErrConnectionLost, os.ErrDeadlineExceeded), 4, "connection_lost", ""},
		{both(client.ErrOutcomeUnknown, client.ErrInvalidAnswer), 6, "invalid_answer", Unknown},
		{both(client.ErrNotSent, client.ErrLimit), 8, "limit", NotSent},
		{adscodec.ErrUnsupportedType, 8, "unsupported_type", ""},
		{adscodec.ErrValue, 3, "invalid_value", ""},
		{adscodec.CodeSymbolNotFound, 6, "symbol_not_found", Refused},
		{adscodec.CodeServiceNotSupported, 8, "unsupported", Refused},
		{adscodec.CodeAccessDenied, 9, "access_denied", Refused},
		{fmt.Errorf("x: %w", adscodec.CodeDeviceTimeout), 6, "ads_error", Refused},
		{&net.OpError{Op: "dial", Err: errors.New("refused")}, 4, "network", ""},
		{&net.OpError{Op: "dial", Err: os.ErrDeadlineExceeded}, 5, "timeout", ""},
	} {
		e := Classify(c.err)
		if e.ExitCode() != c.exit || e.Code != c.code || e.Outcome != c.outcome || !errors.Is(e, errors.Unwrap(e)) && errors.Unwrap(e) != nil {
			t.Errorf("%v: exit %d, %+v", c.err, e.ExitCode(), e)
		}
		if (e.ADSError != nil) != (c.outcome == Refused) {
			t.Errorf("%v: adsError %v", c.err, e.ADSError)
		}
	}
}
