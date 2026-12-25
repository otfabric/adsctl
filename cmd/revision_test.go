// SPDX-License-Identifier: MIT

package cmd

import (
	"errors"
	"strings"
	"testing"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/server"

	"github.com/otfabric/adsctl/internal/errs"
)

const (
	counter  = "TwinCAT_SystemInfoVarList._AppInfo.OnlineChangeCnt"
	compiled = "TwinCAT_SystemInfoVarList._AppInfo.AppTimestamp"
)

// counting is refusing with a program that counts its online changes.
func counting(t *testing.T) (*server.Server, string) {
	t.Helper()
	s, address := refusing(t)
	if err := errors.Join(s.AddSymbol(server.Symbol{Name: counter, Type: "UDINT", Writable: true}), s.AddSymbol(server.Symbol{Name: compiled, Type: "DT", Size: 4})); err != nil {
		t.Fatal(err)
	}
	return s, address
}

var namedWrites = map[string][]string{
	"write":                {"write", "Main.x", "5"},
	"write hex":            {"write", "Main.x", "0500", "--hex"},
	"write enum":           {"write", "Main.state", "Set"},
	"sum write":            {"sum", "write", "Main.x=5", "Main.x=6"},
	"sum write hex":        {"sum", "write", "Main.x=0500", "--hex"},
	"sum write enum":       {"sum", "write", "Main.x=5", "Main.state=Set"},
	"sum write, addresses": {"sum", "write", "Main.x=5", "--allow-unverified-addresses"},
}

const require = "--require-online-change-detection"

// The counter goes up right before each request in turn. Nothing may be written
// after a change that a later look at the counter could show.
func TestWriteAfterOnlineChange(t *testing.T) {
	for name, args := range namedWrites {
		t.Run(name, func(t *testing.T) {
			refused, written := 0, 0
			for n := range 60 {
				s, address := counting(t)
				request, changed := 0, false
				each := func(b []byte) []byte {
					if request == n {
						changed = true
						if err := s.SetValue(counter, []byte{1, 0, 0, 0}); err != nil {
							t.Error(err)
						}
					}
					request++
					return b
				}
				p := newProgramTap(t, address, each, each)
				code, out, errOut := run(t, append(append([]string{}, args...), "--yes", require, "--format=json", "-H", p.address, "-t", "127.0.0.1.1.1")...)
				if !changed {
					break
				}
				x, _ := s.Value("Main.x")
				state, _ := s.Value("Main.state")
				untouched := x[0] == 1 && state[0] == 1
				switch code {
				case errs.ExitProtocol:
					refused++
					if !untouched || !strings.Contains(out, "stale_types") || !strings.Contains(out, "not_sent") {
						t.Errorf("before request %d: wrote %v %v: %s%s", n, x, state, out, errOut)
					}
				case 0:
					written++
					if untouched || !strings.Contains(out, `"onlineChangeDetection": true`) || strings.Contains(errOut, "warning") {
						t.Errorf("before request %d: %s%s", n, out, errOut)
					}
				default:
					t.Errorf("before request %d: exit %d, %s%s", n, code, out, errOut)
				}
			}
			if refused < 5 || written < 3 {
				t.Errorf("%d refused, %d written", refused, written)
			}
		})
	}
}

// Without a counter adsctl warns, and with --require-online-change-detection it
// writes nothing.
func TestNoOnlineChangeDetection(t *testing.T) {
	const version, open = adscodec.GroupSymbolVersion, adscodec.GroupHandleByName
	for name, c := range map[string]struct {
		device  func(*testing.T) (*server.Server, string)
		edit    func([]byte) []byte
		program func([]byte) []byte
		reason  string
	}{
		"no counter":                   {refusing, nil, nil, ""},
		"no symbol version, 0x701":     {counting, swap(version, r701), nil, "0x701"},
		"no symbol version, 0x702":     {counting, swap(version, r702), nil, "0x702"},
		"version not permitted":        {counting, swap(version, r704), nil, "0x704"},
		"variables of the program 704": {counting, nil, swap(open, r704), "0x704"},
	} {
		for command, args := range map[string][]string{"write": {"write", "Main.x", "5"}, "sum write": {"sum", "write", "Main.x=5"}} {
			for _, required := range []bool{false, true} {
				s, address := c.device(t)
				p := newProgramTap(t, address, c.edit, c.program)
				args := append(append([]string{}, args...), "--yes", "--format=json", "-H", p.address, "-t", "127.0.0.1.1.1")
				if required {
					args = append(args, require)
				}
				code, out, errOut := run(t, args...)
				x, _ := s.Value("Main.x")
				ok := code == 0 && x[0] == 5 && strings.Contains(out, `"onlineChangeDetection": false`) && strings.Count(errOut, "warning: the device does not tell about online changes") == 1
				if required {
					ok = code == errs.ExitUnsupported && x[0] == 1 && strings.Contains(out, "no_online_change_detection") && strings.Contains(out, "not_sent") && !strings.Contains(errOut, "warning")
				}
				if !ok || !strings.Contains(out+errOut, c.reason) {
					t.Errorf("%s, %s, required %v: exit %d, Main.x %v: %s%s", name, command, required, code, x, out, errOut)
				}
			}
		}
	}
}

// What a device answers when it may know a revision is no reason to go on.
func TestRevisionUnknown(t *testing.T) {
	const version = adscodec.GroupSymbolVersion
	for name, edit := range map[string]func() func([]byte) []byte{
		"no answer":       func() func([]byte) []byte { return drop(version) },
		"invalid":         func() func([]byte) []byte { return swap(version, noVersion) },
		"changes":         func() func([]byte) []byte { return once(swap(version, otherVersion), version) },
		"none in the end": func() func([]byte) []byte { return from(3, swap(version, r702), version) },
	} {
		for _, args := range [][]string{{"write", "Main.x", "5"}, {"sum", "write", "Main.x=5"}} {
			s, address := counting(t)
			p := newTap(t, address, edit())
			code, out, errOut := run(t, append(args, "--yes", "--format=json", "--timeout", "300ms", "-H", p.address, "-t", "127.0.0.1.1.1")...)
			if x, _ := s.Value("Main.x"); code == 0 || x[0] != 1 || !strings.Contains(out, "not_sent") {
				t.Errorf("%s, %v: exit %d, Main.x %v: %s%s", name, args, code, x, out, errOut)
			}
		}
	}
}

// The device refuses to release the handle of the counter, because its program
// is another one now.
func TestCounterHandleInvalid(t *testing.T) {
	for _, args := range [][]string{{"write", "Main.x", "5"}, {"sum", "write", "Main.x=5"}} {
		s, address := counting(t)
		p := newTap(t, address, once(swap(adscodec.GroupReleaseHandle, r711), adscodec.GroupReleaseHandle))
		code, out, errOut := run(t, append(args, "--yes", "--format=json", "-H", p.address, "-t", "127.0.0.1.1.1")...)
		if x, _ := s.Value("Main.x"); code != errs.ExitProtocol || x[0] != 1 || !strings.Contains(out, "not_sent") || !strings.Contains(out, `"adsError": 1809`) {
			t.Errorf("%v: exit %d, Main.x %v: %s%s", args, code, x, out, errOut)
		}
	}
}

func TestRequireNeedsNames(t *testing.T) {
	for _, args := range [][]string{{"sum", "write", "1:0:INT=5"}, {"write", "5", "--group", "1", "--offset", "0", "--type", "INT"}} {
		code, out, errOut := run(t, append(args, "--yes", require, "-t", "127.0.0.1.1.1", "-H", "127.0.0.1:1")...)
		if code != errs.ExitUsage || !strings.Contains(errOut, "needs the names") {
			t.Errorf("%v: exit %d, %s%s", args, code, out, errOut)
		}
	}
}
