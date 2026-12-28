// SPDX-License-Identifier: MIT

// Package errs maps failures to a kind, a stable code and the exit code of the
// process (docs/exitcodes.md).
package errs

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"net"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/adsmqtt"
	"github.com/otfabric/go-ads/ams"
	"github.com/otfabric/go-ads/bootproject"
	"github.com/otfabric/go-ads/client"
	"github.com/otfabric/go-ads/connect"
	"github.com/otfabric/go-ads/discovery"
	"github.com/otfabric/go-ads/secure"
	"github.com/otfabric/go-ads/server"
	"github.com/otfabric/go-ads/snapshot"
)

// Process exit codes (docs/exitcodes.md).
const (
	ExitOK           = 0
	ExitFindings     = 1
	ExitUsage        = 2
	ExitInvalidInput = 3
	ExitTransport    = 4
	ExitTimeout      = 5
	ExitProtocol     = 6
	ExitPartial      = 7
	ExitUnsupported  = 8
	ExitPermission   = 9
	ExitInternal     = 10
	ExitInterrupted  = 130
)

// Kind is a category of failure. It selects the exit code.
type Kind string

// Kinds.
const (
	Findings     Kind = "findings"
	Usage        Kind = "usage"
	InvalidInput Kind = "invalid_input"
	Transport    Kind = "transport"
	Timeout      Kind = "timeout"
	Protocol     Kind = "protocol"
	Unsupported  Kind = "unsupported"
	Permission   Kind = "permission"
	Partial      Kind = "partial"
	Internal     Kind = "internal"
	Interrupted  Kind = "interrupted"
)

var exitCodes = map[Kind]int{
	Findings: ExitFindings,
	Usage:    ExitUsage, InvalidInput: ExitInvalidInput, Transport: ExitTransport, Timeout: ExitTimeout, Protocol: ExitProtocol,
	Partial: ExitPartial, Unsupported: ExitUnsupported, Permission: ExitPermission, Internal: ExitInternal, Interrupted: ExitInterrupted,
}

// ErrPartial ends a command that wrote a result in which some items failed.
var ErrPartial = errors.New("some items failed")

// ErrFindings ends a command that wrote its result, and the result reports a
// problem: another state than the one asked for, a difference, something that
// stops a restore. Its kind is [Findings].
var ErrFindings = errors.New("the result reports a problem")

// ErrStopped is ErrPartial when a signal ended the command before all items were sent.
var ErrStopped = fmt.Errorf("%w: interrupted", ErrPartial)

// Outcomes of a request that changes the device.
const (
	NotSent  = "not_sent" // it was not transmitted
	Unknown  = "unknown"  // the device may have carried it out
	Refused  = "refused"  // the device answered with an error
	Accepted = "accepted" // the device answered with success
)

// The Windows socket errors that TwinCAT passes on as ADS errors.
const (
	codeConnectionAborted adscodec.ReturnCode = 10053
	codeConnectionReset   adscodec.ReturnCode = 10054
	codeConnectionTimeout adscodec.ReturnCode = 10060
)

// Codes with which a router or a device says that an answer did not arrive in
// time or that a connection behind it broke. A router on the way can be the one
// that says so: the answer does not show that the target received the request,
// and not that it did not carry it out.
var noAnswer = map[adscodec.ReturnCode]bool{
	adscodec.CodeDeviceTimeout: true, adscodec.CodeClientTimeoutElapsed: true,
	codeConnectionAborted: true, codeConnectionReset: true, codeConnectionTimeout: true,
}

// Error is a failure as adsctl reports it.
type Error struct {
	Kind     Kind        `json:"kind"`
	Code     string      `json:"code"`
	Message  string      `json:"message"`
	Outcome  string      `json:"outcome,omitempty"`
	Access   string      `json:"access,omitempty"`   // how sum write reached the variables, once that was decided
	ADSError *uint32     `json:"adsError,omitempty"` // the return code of the device
	Hint     string      `json:"hint,omitempty"`     // what to look at first
	File     *FileReport `json:"file,omitempty"`     // of a command that writes a file
	cause    error
}

func (e *Error) Error() string { return e.Message }

// Unwrap returns the cause.
func (e *Error) Unwrap() error { return e.cause }

// ExitCode returns the exit code of the process for e.
func (e *Error) ExitCode() int { return exitCodes[e.Kind] }

// Answered reports whether the error is an ADS error that a router or the
// device sent, whatever the kind of the error is. It does not tell which of
// them sent it, nor that the target received the request. A timeout or a lost connection of adsctl itself is not answered.
func (e *Error) Answered() bool { return e.ADSError != nil }

// Unanswered reports whether adsctl got no answer at all: a timeout or a
// failure of the transport that is not an ADS error of a router or the device.
func (e *Error) Unanswered() bool {
	return !e.Answered() && (e.Kind == Timeout || e.Kind == Transport)
}

// New returns an error of a kind.
func New(kind Kind, code, format string, args ...any) *Error {
	err := fmt.Errorf(format, args...)
	return &Error{Kind: kind, Code: code, Message: err.Error(), cause: errors.Unwrap(err)}
}

// Invalid is an error in a value the user gave.
func Invalid(format string, args ...any) *Error {
	return New(InvalidInput, "invalid_value", format, args...)
}

// hints say what an answer of a device usually means in the field.
var hints = map[adscodec.ReturnCode]string{
	adscodec.CodeTargetPortNotFound:    "the router answers, but nothing runs on this ADS port: is the PLC runtime started, and is it port 851 (TwinCAT 3) or 801 (TwinCAT 2)?",
	adscodec.CodeTargetMachineNotFound: "the router answers, but does not know this AMS NetID: compare --target with the NetID of the device",
	adscodec.CodeServiceNotSupported:   "this ADS port does not have the service: a PLC runtime has symbols, other ports often do not",
	adscodec.CodeInvalidIndexGroup:     "this ADS port does not have the index group",
	adscodec.CodeInvalidIndexOffset:    "the index group ends before this offset",
	adscodec.CodeInvalidAccess:         "the variable is read-only, or cannot be read: adsctl symbols shows its flags",
	adscodec.CodeInvalidSize:           "the size does not fit the variable: adsctl symbols shows it",
	adscodec.CodeNotReady:              "adsctl state shows whether the PLC runs",
	adscodec.CodeSymbolNotFound:        "adsctl symbols with a part of the name finds it; a program that is not loaded has no symbols",
	adscodec.CodeSymbolVersionInvalid:  "the handle became invalid, as after a change of the PLC program: run the command again",
	adscodec.CodeInvalidState:          "adsctl state shows the state of the device",
	adscodec.CodeDeviceTimeout:         "a router or the device answered that it got no answer in time: often the device behind a router does not answer",
}

// WithOutcome returns err, classified, with the outcome of the change.
func WithOutcome(err error, outcome string) *Error {
	e := *Classify(err)
	e.Outcome = outcome
	return &e
}

// WithAccess returns err, classified, with how the variables were to be reached.
// It leaves ErrPartial and nil alone: the result says it then.
func WithAccess(err error, access string) error {
	if err == nil || access == "" || errors.Is(err, ErrPartial) {
		return err
	}
	e := *Classify(err)
	e.Access = access
	return &e
}

// Changed is the error of a request that changes the device, as go-ads
// returned it, with the outcome.
func Changed(err error) *Error {
	code, refused := errors.AsType[adscodec.ReturnCode](err)
	switch {
	case errors.Is(err, client.ErrNotSent), errors.Is(err, client.ErrSkipped), errors.Is(err, discovery.ErrNotSent):
		return WithOutcome(err, NotSent)
	case refused && !noAnswer[code]:
		return WithOutcome(err, Refused)
	}
	return WithOutcome(err, Unknown)
}

// ResultUnavailable is the code of a method call that the device answered with a
// success, without a result that can be given.
const ResultUnavailable = "result_unavailable"

const lookFirst = "look at the state of the machine before you call the method again"

// Called is the error of a method call, as go-ads returned it, with the outcome.
// No answer of a device tells that a method did not run, so none is Refused.
func Called(err error) *Error {
	if errors.Is(err, client.ErrNotSent) {
		return WithOutcome(err, NotSent)
	}
	if errors.Is(err, client.ErrMethodResultUnavailable) {
		e := New(Partial, ResultUnavailable, "%w", err)
		e.Outcome, e.Hint = Accepted, "the device acknowledged the call: "+lookFirst
		return e
	}
	e := WithOutcome(err, Unknown)
	e.Hint = "the method may have run: " + lookFirst
	if e.ADSError != nil { // whichever it is, it can come from the method
		e.Kind, e.Code = Protocol, "ads_error"
	}
	return e
}

// FileReport is what is known about a change of a file.
type FileReport struct {
	Sent         int64  `json:"sent"`         // bytes
	Acknowledged int64  `json:"acknowledged"` // bytes, for which the device sent no error
	Verified     int64  `json:"verified"`     // bytes, read back or by the size
	Verification string `json:"verification"` // none, size or sha256
	SHA256       string `json:"sha256,omitempty"`
	Target       string `json:"target"` // unchanged, changed or unknown
	Temporary    string `json:"temporary,omitempty"`
}

// NewFileReport returns the report of go-ads as adsctl shows it.
func NewFileReport(r client.FileReport) *FileReport {
	f := &FileReport{Sent: r.Sent, Acknowledged: r.Acknowledged, Verified: r.Verified, Verification: r.Verification.String(), Target: r.Target.String(), Temporary: r.Temporary}
	if r.Verification != client.VerificationNone {
		f.SHA256 = hex.EncodeToString(r.SHA256[:])
	}
	return f
}

// WithFile returns err, classified, with the report.
func WithFile(err error, f *FileReport) *Error {
	e := *Classify(err)
	e.File = f
	return &e
}

// String returns the report on one line. The path in it is not escaped.
func (f *FileReport) String() string {
	s := fmt.Sprintf("target %s, %d bytes sent, %d acknowledged, %d verified (%s)", f.Target, f.Sent, f.Acknowledged, f.Verified, f.Verification)
	if f.SHA256 != "" {
		s += ", SHA-256 " + f.SHA256
	}
	if f.Temporary != "" {
		s += ", temporary file " + f.Temporary
	}
	return s
}

// fileCodes are the return codes that mean something else for files than for
// variables.
var fileCodes = map[adscodec.ReturnCode]struct {
	kind       Kind
	code, hint string
}{
	adscodec.CodeNotFound:            {Protocol, "file_not_found", "the device has no file with this path, or no such directory: adsctl file list shows what is there"},
	adscodec.CodeExists:              {Protocol, "file_exists", "a file has this name: --overwrite replaces it"},
	adscodec.CodeInvalidAccess:       {Protocol, "ads_error", "the device does not permit this for the path"},
	adscodec.CodeBusy:                {Protocol, "ads_error", "something else uses the file"},
	adscodec.CodeInvalidIndexOffset:  {Protocol, "ads_error", ""},
	adscodec.CodeInvalidSize:         {Protocol, "ads_error", ""},
	adscodec.CodeServiceNotSupported: {Unsupported, "unsupported", noFiles},
	adscodec.CodeInvalidIndexGroup:   {Protocol, "ads_error", noFiles},
	adscodec.CodeTargetPortNotFound:  {Protocol, "ads_error", noFiles},
}

const noFiles = "the device has no files at AMS port 10000, the system service of TwinCAT"

// File is the error of a request about a file, as go-ads returned it. For a
// change it has the outcome and the report.
func File(err error) error {
	if err == nil {
		return nil
	}
	e := *Classify(err)
	code, answered := errors.AsType[adscodec.ReturnCode](err)
	if c, ok := fileCodes[code]; ok && answered {
		e.Kind, e.Code, e.Hint = c.kind, c.code, c.hint
	}
	f, ok := errors.AsType[*client.FileError](err)
	if !ok {
		return &e
	}
	e.Message = err.Error() // also when the cause is an error of adsctl
	e.File = NewFileReport(f.Report)
	switch {
	case f.Report.Target != client.FileUnchanged:
		e.Outcome = Unknown
	case answered:
		e.Outcome = Refused
	default:
		e.Outcome = NotSent
	}
	return &e
}

// Classify turns any error into an [*Error].
func Classify(err error) *Error {
	if e, ok := errors.AsType[*Error](err); ok {
		return e
	}
	e := &Error{Kind: Internal, Code: "internal", Message: err.Error(), cause: err}
	set := func(k Kind, code string) { e.Kind, e.Code = k, code }
	if code, ok := errors.AsType[adscodec.ReturnCode](err); ok {
		n := uint32(code)
		e.ADSError, e.Hint = &n, hints[code]
		switch code {
		case adscodec.CodeSymbolNotFound:
			set(Protocol, "symbol_not_found")
		case adscodec.CodeServiceNotSupported, adscodec.CodeTransModeNotSupported:
			set(Unsupported, "unsupported")
		case adscodec.CodeAccessDenied:
			set(Permission, "access_denied")
		case adscodec.CodeDeviceTimeout, adscodec.CodeClientTimeoutElapsed, codeConnectionTimeout:
			// An ADS answer, of the device or of a router on the way, says that a
			// request of its own had no answer in time. The code is not "timeout":
			// that one is for a request of adsctl without any answer.
			set(Timeout, "ads_timeout")
		case adscodec.CodeHostUnreachable, codeConnectionAborted, codeConnectionReset:
			set(Transport, "device_unreachable") // the router has no connection to the device, or lost it
		default:
			set(Protocol, "ads_error")
		}
		return e
	}
	netErr, isNet := errors.AsType[net.Error](err)
	switch {
	case errors.Is(err, snapshot.ErrFile):
		set(InvalidInput, "snapshot_file")
	case errors.Is(err, snapshot.ErrLimit):
		set(Unsupported, "limit")
	case errors.Is(err, snapshot.ErrNotFound):
		set(InvalidInput, "no_match")
	case errors.Is(err, snapshot.ErrNotRestorable):
		set(InvalidInput, "not_restorable")
		e.Hint = "adsctl snapshot validate shows them all, and --exclude leaves one out"
	case errors.Is(err, snapshot.ErrOverlap):
		set(InvalidInput, "snapshot_overlap")
		e.Hint = "--exclude leaves out one of the two"
	case errors.Is(err, snapshot.ErrOtherDevice):
		set(Usage, "snapshot_other_device")
		e.Hint = "compare --target. --other-device restores it all the same"
	case errors.Is(err, snapshot.ErrState):
		set(Usage, "plc_state")
		e.Hint = "stop the PLC first, or use --while-running when it runs"
	case errors.Is(err, bootproject.ErrArchive):
		set(InvalidInput, "project_file")
	case errors.Is(err, bootproject.ErrLimit):
		set(Unsupported, "limit")
	case errors.Is(err, bootproject.ErrNotFound):
		set(InvalidInput, "no_match")
	case errors.Is(err, bootproject.ErrNotRestorable):
		set(InvalidInput, "not_restorable")
		e.Hint = "adsctl project validate shows them all, and --exclude leaves one out"
	case errors.Is(err, bootproject.ErrOtherDevice):
		set(Usage, "project_other_device")
		e.Hint = "compare --target. --other-device restores it all the same"
	case errors.Is(err, bootproject.ErrState):
		set(Usage, "system_state")
		e.Hint = "set TwinCAT to Config first, or use --not-in-config, or --allow-undetected-restart when the device does not tell about its starts"
	case errors.Is(err, client.ErrSkipped): // whatever happened to an item before it
		set(Partial, "skipped")
	case errors.Is(err, context.Canceled):
		set(Interrupted, "interrupted")
	case errors.Is(err, secure.ErrConfig), errors.Is(err, adsmqtt.ErrConfig):
		set(InvalidInput, "invalid_value")
	case errors.Is(err, secure.ErrUntrusted):
		set(Transport, "tls_untrusted")
		e.Hint = "compare --tls-fingerprint with the one that the device shows, or --tls-ca and --tls-name with its certificate. A certificate that was not expected can also mean that somebody is in between"
	case errors.Is(err, connect.ErrRouteMissing):
		set(Transport, "route_missing")
	case errors.Is(err, client.ErrOtherDevice):
		set(Protocol, "other_device")
		e.Hint = "the address belongs to another device than the AMS NetID: adsctl discover with the address says which"
	case errors.Is(err, client.ErrNoRestartCounter):
		set(Unsupported, "no_restart_counter")
		e.Hint = "restart it on the device itself"
	case errors.Is(err, client.ErrPortRefused):
		set(Transport, "port_refused")
		e.Hint = "the router of this machine gives adsctl no AMS port: too many programs may be connected to it"
	case errors.Is(err, secure.ErrNoCommonTLS):
		set(Transport, "tls_no_common_version")
		e.Hint = "a TwinCAT router needs TLS 1.3 in StaticRoutes.xml"
	case errors.Is(err, secure.ErrRefused):
		set(Permission, "tls_refused")
		e.Hint = "the router has to trust the certificate in --tls-cert, and have a Secure ADS route to the AMS NetID in --source"
	case errors.Is(err, client.ErrFileContent):
		set(Protocol, "file_content")
		e.Hint = "the device reported a success and has something else, as with a full disk"
	case errors.Is(err, client.ErrFileChanged):
		set(Partial, "file_changed")
		e.Hint = "something writes to the file: read it again, or use --allow-growing for a log"
	case errors.Is(err, client.ErrFileExists):
		set(Protocol, "file_exists")
		e.Hint = "--overwrite replaces it"
	case errors.Is(err, client.ErrDirectory):
		set(Protocol, "is_directory")
	case errors.Is(err, client.ErrTimeout), errors.Is(err, context.DeadlineExceeded):
		set(Timeout, "timeout")
	case errors.Is(err, client.ErrInvalidated):
		set(Protocol, "invalidated")
	case errors.Is(err, client.ErrConnectionLost), errors.Is(err, client.ErrClosed):
		set(Transport, "connection_lost")
	case errors.Is(err, client.ErrOverflow):
		set(Partial, "overflow")
	case errors.Is(err, client.ErrInvalidAnswer), errors.Is(err, discovery.ErrInvalidAnswer), errors.Is(err, adscodec.ErrMalformed), errors.Is(err, secure.ErrMalformed):
		set(Protocol, "invalid_answer")
	case errors.Is(err, client.ErrStaleTypes), errors.Is(err, client.ErrProgramChanged):
		set(Protocol, "stale_types")
		e.Hint = "the symbols of the device changed while adsctl used them: run the command again"
	case errors.Is(err, client.ErrNoOnlineChangeDetection):
		set(Unsupported, "no_online_change_detection")
		e.Hint = "with --allow-undetected-online-change adsctl does it all the same: only while nobody changes the PLC program"
	case errors.Is(err, adscodec.ErrNoMethod):
		set(Protocol, "method_not_found")
		e.Hint = "adsctl methods lists the methods of an instance. The PLC program has to allow calls of a method with the attribute TcRpcEnable"
	case errors.Is(err, adscodec.ErrUnsupportedType):
		set(Unsupported, "unsupported_type")
	case errors.Is(err, client.ErrLimit), errors.Is(err, adscodec.ErrTypeLimit), errors.Is(err, discovery.ErrLimit):
		set(Unsupported, "limit")
	case errors.Is(err, adscodec.ErrValue), errors.Is(err, adscodec.ErrMapping), errors.Is(err, ams.ErrInvalidAddress), errors.Is(err, server.ErrSymbol), errors.Is(err, server.ErrType):
		set(InvalidInput, "invalid_value")
	case isNet && netErr.Timeout():
		set(Timeout, "timeout")
	case isNet:
		set(Transport, "network")
	case errors.Is(err, discovery.ErrNotSent): // what is left is an address it cannot use
		set(InvalidInput, "invalid_value")
	}
	return e
}
