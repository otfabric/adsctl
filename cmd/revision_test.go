// SPDX-License-Identifier: MIT

package cmd

import (
	"bytes"
	"errors"
	"fmt"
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
func counting(t *testing.T, opts ...server.Option) (*server.Server, string) {
	t.Helper()
	// Handlers with much data take seconds on a slow machine.
	s, address := refusing(t, append([]server.Option{server.WithHandlerTimeout(patience), server.WithFrameTimeout(patience)}, opts...)...)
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
	t.Parallel()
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
	const version = adscodec.GroupSymbolVersion
	for name, c := range map[string]struct {
		device func(*testing.T, ...server.Option) (*server.Server, string)
		edit   func([]byte) []byte
		reason string
	}{
		"no counter":               {refusing, nil, ""},
		"no symbol version, 0x701": {counting, swap(version, r701), "0x701"},
		"no symbol version, 0x702": {counting, swap(version, r702), "0x702"},
	} {
		for command, args := range map[string][]string{"write": {"write", "Main.x", "5"}, "sum write": {"sum", "write", "Main.x=5"}} {
			for _, required := range []bool{false, true} {
				s, address := c.device(t)
				p := newTap(t, address, c.edit)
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
	t.Parallel()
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
			code, out, errOut := run(t, append(args, "--yes", "--format=json", "--timeout", "3s", "-H", p.address, "-t", "127.0.0.1.1.1")...)
			if x, _ := s.Value("Main.x"); code == 0 || x[0] != 1 || !strings.Contains(out, "not_sent") {
				t.Errorf("%s, %v: exit %d, Main.x %v: %s%s", name, args, code, x, out, errOut)
			}
		}
	}
}

// Access that is not permitted does not mean that the device has no revision, so
// nothing is written, with or without the flag.
func TestRevisionNotPermitted(t *testing.T) {
	for name, args := range namedWrites {
		for what, edits := range map[string][2]func([]byte) []byte{
			"symbol version": {swap(adscodec.GroupSymbolVersion, r704), nil},
			"variables":      {nil, swap(adscodec.GroupHandleByName, r704)},
		} {
			for _, more := range [][]string{{"--yes"}, {"--yes", require}} {
				s, address := counting(t)
				p := newProgramTap(t, address, edits[0], edits[1])
				code, out, errOut := run(t, append(append(append([]string{}, args...), more...), "--format=json", "-H", p.address, "-t", "127.0.0.1.1.1")...)
				x, _ := s.Value("Main.x")
				state, _ := s.Value("Main.state")
				if code != errs.ExitProtocol || x[0] != 1 || state[0] != 1 || !strings.Contains(out, "not_sent") || !strings.Contains(out, `"adsError": 1796`) || errOut != "" {
					t.Errorf("%s, %s, %v: exit %d, %v %v: %s%s", name, what, more, code, x, state, out, errOut)
				}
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

// Once the device has answered that it has a symbol version, no answer to a
// later request of a look means that it has none: the look failed.
func TestLookFailsHalfway(t *testing.T) {
	t.Parallel()
	const version, value, release = adscodec.GroupSymbolVersion, adscodec.GroupValueByHandle, adscodec.GroupReleaseHandle
	for _, code := range []uint32{r701, r702, r704, r711} {
		for name, edit := range map[string]func() func([]byte) []byte{
			"symbol version, first": func() func([]byte) []byte { return from(2, once(swap(version, code), version), version) },
			"read":                  func() func([]byte) []byte { return once(swap(value, code), value) },
			"read of the counter":   func() func([]byte) []byte { return from(2, once(swap(value, code), value), value) },
			"release":               func() func([]byte) []byte { return once(swap(release, code), release) },
			"every release":         func() func([]byte) []byte { return swap(release, code) },
			"release of the counter": func() func([]byte) []byte {
				return from(2, once(swap(release, code), release), release)
			},
			"symbol version, last":                  func() func([]byte) []byte { return from(3, once(swap(version, code), version), version) },
			"symbol version, second look":           func() func([]byte) []byte { return from(4, swap(version, code), version) },
			"symbol version, end of the second one": func() func([]byte) []byte { return from(5, swap(version, code), version) },
		} {
			for command, args := range map[string][]string{"write": {"write", "Main.x", "5"}, "sum write": {"sum", "write", "Main.x=5"},
				"sum write, addresses": {"sum", "write", "Main.x=5", "--allow-unverified-addresses"}} {
				s, address := counting(t)
				p := newTap(t, address, edit())
				exit, out, errOut := run(t, append(args, "--yes", "--format=json", "-H", p.address, "-t", "127.0.0.1.1.1")...)
				if x, _ := s.Value("Main.x"); exit == 0 || x[0] != 1 || !strings.Contains(out, "not_sent") || strings.Contains(errOut, "warning") {
					t.Errorf("%s, %s, 0x%x: exit %d, Main.x %v: %s%s", command, name, 0x700+code-refuse, exit, x, out, errOut)
				}
			}
		}
	}
}

// What the counter was before the symbols were looked up stays what everything
// is compared with, also the type table.
func TestOnlineChangeBeforeTypes(t *testing.T) {
	for _, args := range [][]string{{"write", "Main.state", "Set"}, {"sum", "write", "Main.x=5", "Main.state=Set"}} {
		s, address := counting(t)
		looks := 0
		p := newProgramTap(t, address, nil, func(b []byte) []byte {
			if bytes.Contains(b, []byte(counter)) {
				if looks++; looks == 2 { // the first of the type table
					if err := s.SetValue(counter, []byte{1, 0, 0, 0}); err != nil {
						t.Error(err)
					}
				}
			}
			return b
		})
		code, out, errOut := run(t, append(args, "--yes", "--format=json", require, "-H", p.address, "-t", "127.0.0.1.1.1")...)
		x, _ := s.Value("Main.x")
		state, _ := s.Value("Main.state")
		if code != errs.ExitProtocol || x[0] != 1 || state[0] != 1 || !strings.Contains(out, "stale_types") || !strings.Contains(out, "not_sent") {
			t.Errorf("%v: exit %d, %v %v: %s%s", args, code, x, state, out, errOut)
		}
	}
}

// The type table comes from another program than the first look and the last one,
// which are the same. The values would be converted with its types.
func TestTypesOfAnotherProgram(t *testing.T) {
	const version, open = adscodec.GroupSymbolVersion, adscodec.GroupHandleByName
	for name, c := range map[string]struct {
		edit func([]byte) []byte // of all requests but those for the symbol version
		args []string
	}{
		"write":                {nil, []string{"write", "Main.state", "Set"}},
		"sum write":            {nil, []string{"sum", "write", "Main.x=5", "Main.state=Set"}},
		"sum write, addresses": {swap(open, r702), []string{"sum", "write", "Main.x=5", "Main.state=Set", "--allow-unverified-addresses"}},
	} {
		s, address := counting(t)
		asked := 0
		p := newProgramTap(t, address, func(b []byte) []byte {
			if bytes.Contains(b, le(version)) {
				// One alone and two of the first look, then four around the table.
				if asked++; asked > 3 && asked <= 7 {
					return swap(version, otherVersion)(b)
				}
				return b
			}
			if c.edit != nil {
				return c.edit(b)
			}
			return b
		}, c.edit)
		code, out, errOut := run(t, append(c.args, "--yes", "--format=json", "-H", p.address, "-t", "127.0.0.1.1.1")...)
		x, _ := s.Value("Main.x")
		state, _ := s.Value("Main.state")
		if code != errs.ExitProtocol || x[0] != 1 || state[0] != 1 || !strings.Contains(out, "stale_types") || !strings.Contains(out, "not_sent") {
			t.Errorf("%s: exit %d, %v %v: %s%s", name, code, x, state, out, errOut)
		}
	}
}

// No revision is not the same as one whose fields are all zero: a symbol version
// of 0, and no counter and no time.
func TestNoRevisionIsNotZero(t *testing.T) {
	const version, open = adscodec.GroupSymbolVersion, adscodec.GroupHandleByName
	for name, c := range map[string]struct {
		edit func([]byte) []byte
		args []string
	}{
		"write":                {nil, []string{"write", "Main.state", "Set"}},
		"sum write":            {nil, []string{"sum", "write", "Main.x=5", "Main.state=Set"}},
		"sum write, addresses": {swap(open, r702), []string{"sum", "write", "Main.x=5", "Main.state=Set", "--allow-unverified-addresses"}},
	} {
		for _, again := range []bool{false, true} { // the device has none at the end either
			s, address := refusing(t)
			asked := 0
			p := newTap(t, address, func(b []byte) []byte {
				if bytes.Contains(b, le(version)) {
					if asked++; asked == 1 || again && asked == 6 { // four are around the type table
						return swap(version, r701)(b)
					}
					return swap(version, zeroVersion)(b)
				}
				if c.edit != nil {
					return c.edit(b)
				}
				return b
			})
			code, out, errOut := run(t, append(append([]string{}, c.args...), "--yes", "--format=json", "-H", p.address, "-t", "127.0.0.1.1.1")...)
			x, _ := s.Value("Main.x")
			state, _ := s.Value("Main.state")
			if code != errs.ExitProtocol || x[0] != 1 || state[0] != 1 || !strings.Contains(out, "stale_types") || !strings.Contains(out, "not_sent") {
				t.Errorf("%s, %v: exit %d, %v %v: %s%s", name, again, code, x, state, out, errOut)
			}
		}
	}
}

// adsctl opens a symbol to see its type, reads the type table, releases that
// handle and opens the symbol again. When the device refuses the release, or does
// not answer it, nothing is written. After the write, it changes nothing.
func TestPreliminaryRelease(t *testing.T) {
	t.Parallel()
	const release, sumReadWrite = adscodec.GroupReleaseHandle, adscodec.GroupSumReadWrite
	commands := map[string]struct {
		args  []string
		last  int // which release is the one after the write
		setup func([]byte) []byte
	}{
		"write":                 {[]string{"write", "Main.state", "Set"}, 14, nil},
		"sum write":             {[]string{"sum", "write", "Main.x=5", "Main.state=Set"}, 10, nil},
		"sum write, one by one": {[]string{"sum", "write", "Main.x=5", "Main.state=Set"}, 11, swap(sumReadWrite, r702)},
	}
	for name, c := range commands {
		// Each look releases two variables: one look comes first, and two are around
		// the type table. Then comes the first handle, or all of a sum command.
		for _, at := range []int{7, c.last} {
			for _, code := range []uint32{r701, r702, r704, r711, 0} {
				for _, strict := range []bool{false, true} {
					if code == 0 && strict {
						continue // it takes a second
					}
					s, address := counting(t)
					refused, limit := swap(release, code), "1m"
					if code == 0 {
						refused, limit = drop(release), "3s" // all of it passes
					}
					refused = from(at, once(refused, release), release)
					p := newTap(t, address, func(b []byte) []byte {
						if c.setup != nil {
							b = c.setup(b)
						}
						return refused(b)
					})
					args := append([]string{}, c.args...)
					if strict {
						args = append(args, require)
					}
					exit, out, errOut := run(t, append(args, "--yes", "--format=json", "--timeout", limit, "-H", p.address, "-t", "127.0.0.1.1.1")...)
					x, _ := s.Value("Main.x")
					state, _ := s.Value("Main.state")
					what := fmt.Sprintf("%s, release %d, 0x%x, strict %v: exit %d, %v %v: %s%s", name, at, 0x700+code-refuse, strict, exit, x, state, out, errOut)
					if at == c.last {
						if exit != 0 || state[0] != 3 || !strings.Contains(out, `"accepted"`) {
							t.Error("accepted, and then " + what)
						}
						continue
					}
					ads := fmt.Sprintf(`"adsError": %d`, 0x700+code-refuse)
					if exit == 0 || x[0] != 1 || state[0] != 1 || !strings.Contains(out, "not_sent") || code != 0 && !strings.Contains(out, ads) || p.count(release) > at+2 {
						t.Error(what)
					}
				}
			}
		}
	}
}

// read and watch release the first handle too, after they read the type table.
// When that fails, no value is shown: not of this symbol, and not of one after
// it that would use the same table. An error of the last release changes nothing.
func TestPreliminaryReleaseOfRead(t *testing.T) {
	t.Parallel()
	const release = adscodec.GroupReleaseHandle
	for name, c := range map[string]struct {
		device func(*testing.T, ...server.Option) (*server.Server, string)
		first  int // which release is the one of the first handle
		args   []string
	}{
		"read":              {counting, 5, []string{"read", "Main.state"}},
		"read, two":         {counting, 5, []string{"read", "Main.state", "Main.x"}},
		"read, no counter":  {refusing, 1, []string{"read", "Main.state", "Main.x"}},
		"watch":             {counting, 5, []string{"watch", "Main.state", "--count", "1"}},
		"watch, reconnect":  {counting, 5, []string{"watch", "Main.state", "--count", "1", "--reconnect"}},
		"watch, no counter": {refusing, 1, []string{"watch", "Main.state", "--count", "1"}},
	} {
		for _, code := range []uint32{r701, r702, r704, r711, 0} {
			_, address := c.device(t)
			refused, limit := swap(release, code), "1m"
			if code == 0 {
				refused, limit = drop(release), "3s" // all of it passes
			}
			p := newTap(t, address, from(c.first, once(refused, release), release))
			exit, out, errOut := run(t, append(append([]string{}, c.args...), "--format=json", "--timeout", limit, "-H", p.address, "-t", "127.0.0.1.1.1")...)
			what := fmt.Sprintf("%s, 0x%x: exit %d: %s%s", name, 0x700+code-refuse, exit, out, errOut)
			ads := fmt.Sprintf(`"adsError":%d`, 0x700+code-refuse) // watch prints no spaces
			all := strings.ReplaceAll(out+errOut, `": `, `":`)
			if exit == 0 || strings.Contains(all, `"hex"`) || !strings.Contains(all, "release the first handle") || code != 0 && !strings.Contains(all, ads) {
				t.Error(what)
			}
		}
	}
	// With --reconnect, the second one is before the subscription.
	_, looked := refusing(t)
	second := newTap(t, looked, from(2, swap(release, r711), release))
	if exit, out, errOut := run(t, "watch", "Main.state", "--reconnect", "-H", second.address, "-t", "127.0.0.1.1.1"); exit != 6 || out != "" {
		t.Errorf("watch --reconnect: exit %d, %s%s", exit, out, errOut)
	}
	// The last release of watch comes after the value was shown.
	_, address := refusing(t)
	p := newTap(t, address, from(2, swap(release, r711), release))
	exit, out, errOut := run(t, "watch", "Main.state", "--count", "1", "-H", p.address, "-t", "127.0.0.1.1.1")
	if exit != 0 || !strings.Contains(out, "Main.state = Old (E_State)") || p.count(release) != 2 {
		t.Errorf("watch: exit %d, %d releases: %s%s", exit, p.count(release), out, errOut)
	}
}

// read shows nothing before its end. So after any answer that the program
// changed, it sends nothing for the next symbol and shows no value.
func TestReadStopsAfterProgramChange(t *testing.T) {
	const release, read, open = adscodec.GroupReleaseHandle, adscodec.GroupValueByHandle, adscodec.GroupHandleByName
	for name, c := range map[string]struct {
		device func(*testing.T, ...server.Option) (*server.Server, string)
		group  uint32
		at     int // which request of the group that the device accepts
		opened int // handles asked for when it ends
		args   []string
	}{
		// Main.state is opened twice. Its types need two looks at the revision, and
		// each asks for two handles.
		"release, no counter":            {refusing, release, 2, 6, []string{"read", "Main.state", "Main.state"}},
		"release, counter":               {counting, release, 6, 6, []string{"read", "Main.state", "Main.state"}},
		"release, one symbol":            {refusing, release, 2, 6, []string{"read", "Main.state"}},
		"release, one symbol, counter":   {counting, release, 6, 6, []string{"read", "Main.state"}},
		"release, elementary after enum": {refusing, release, 3, 7, []string{"read", "Main.state", "Main.x", "Main.x"}},
		"release, elementary":            {refusing, release, 1, 1, []string{"read", "Main.x", "Main.state"}},
		"value of the second":            {refusing, read, 2, 7, []string{"read", "Main.state", "Main.x", "Main.x"}},
		"handle of the second":           {refusing, open, 3, 7, []string{"read", "Main.state", "Main.x", "Main.x"}},
		"sum read, second lookup":        {refusing, adscodec.GroupInfoByNameEx, 4, 4, []string{"sum", "read", "Main.state", "Main.x"}},
	} {
		t.Run(name, func(t *testing.T) {
			_, address := c.device(t)
			p := newTap(t, address, from(c.at, once(swap(c.group, r711), c.group), c.group))
			exit, out, errOut := run(t, append(c.args, "-H", p.address, "-t", "127.0.0.1.1.1")...)
			if exit != errs.ExitProtocol || strings.Contains(out, "=") || !strings.Contains(errOut, "0x711") || p.count(open) != c.opened {
				t.Errorf("exit %d, %d handles: %s%s", exit, p.count(open), out, errOut)
			}
		})
	}
	// Any other error of the release does not say that.
	_, address := refusing(t)
	p := newTap(t, address, from(2, once(swap(release, r704), release), release))
	if exit, out, errOut := run(t, "read", "Main.state", "Main.x", "-H", p.address, "-t", "127.0.0.1.1.1"); exit != 0 || strings.Count(out, "=") != 2 {
		t.Errorf("0x704: exit %d: %s%s", exit, out, errOut)
	}
}
