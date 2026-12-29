// SPDX-License-Identifier: MIT

package cmd

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/ams"
	"github.com/otfabric/go-ads/client"
	"github.com/otfabric/go-ads/server"

	"github.com/otfabric/adsctl/internal/errs"
)

// computer is a device with the services of a system, and what clients changed.
type computer struct {
	conn, master, bare []string // arguments to reach it, its EtherCAT master, and a device without services
	address            string
	logger             *server.Server
	moving             atomic.Bool // another first slave with every request
	mu                 sync.Mutex
	changed            []string
}

func (c *computer) did(format string, args ...any) error {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.changed = append(c.changed, fmt.Sprintf(format, args...))
	return nil
}

func (c *computer) changes() []string {
	c.mu.Lock()
	defer c.mu.Unlock()
	return slices.Clone(c.changed)
}

func gives[T any](v T) func(context.Context) (T, error) {
	return func(context.Context) (T, error) { return v, nil }
}

func newComputer(t *testing.T) *computer {
	t.Helper()
	out := &computer{}
	r, err := server.NewRouter(server.InsecureAllowAnyClient())
	if err != nil {
		t.Fatal(err)
	}
	id, master, bare := ams.NetID{127, 0, 0, 1, 1, 1}, ams.NetID{127, 0, 0, 1, 2, 1}, ams.NetID{127, 0, 0, 1, 3, 1}
	at := func(id ams.NetID, port uint16) *server.Server {
		s, err := server.New(ams.Addr{NetID: id, Port: port})
		if err := errors.Join(err, r.Add(s)); err != nil {
			t.Fatal(err)
		}
		return s
	}
	system := at(id, adscodec.PortSystemService)
	registry, err := server.NewRegistry(server.RegistryOptions{Write: true, Delete: true})
	if err != nil {
		t.Fatal(err)
	}
	for _, v := range []adscodec.RegistryValue{
		{Type: adscodec.RegistryString, Data: []byte("default\x00")},
		{Name: "number", Type: adscodec.RegistryDWord, Data: []byte{4, 0, 0, 0}},
		{Name: "list", Type: adscodec.RegistryMultiString, Data: []byte("a\x00b\x00\x00")},
		{Name: "bytes", Type: adscodec.RegistryBinary, Data: []byte{1, 0xFF}},
	} {
		err = errors.Join(err, registry.SetValue(adscodec.RegistryLocalMachine, `SOFTWARE\Test`, v))
	}
	err = errors.Join(err, registry.SetValue(adscodec.RegistryLocalMachine, `SOFTWARE\Test\below`, adscodec.RegistryValue{Name: "x", Type: adscodec.RegistryQWord, Data: make([]byte, 8)}))
	clocks := adscodec.ClockStatistics{Count: 7, Positive: 4, Negative: 3, MaxDifference: 9}
	clocks.PositiveClasses[0], clocks.NegativeClasses[1] = 11, 22
	state := adscodec.SlaveState{State: adscodec.EtherCATOp}
	broken := adscodec.SlaveState{State: adscodec.EtherCATInit, Fault: adscodec.SlaveFaultError, Link: adscodec.LinkNotPresent | adscodec.LinkPortA}
	slaves := []server.EtherCATSlave{
		{Address: 1001, Identity: adscodec.SlaveIdentity{Vendor: 2, Product: 0x44c2c52, Revision: 0x100000, Serial: 5}, SlaveState: state, Errors: [4]uint32{1, 2, 3, 4}},
		{Address: 1002, SlaveState: broken},
	}
	counters := adscodec.TaskCounters{Cycles: 100, CPU: 20000, Total: 30000}
	var mu sync.Mutex
	out.logger = at(id, adscodec.PortLog)
	err = errors.Join(err,
		system.ServeRegistry(registry),
		system.ServeComputer(server.ComputerService{
			HostName: gives("CX-1"), Platform: gives("x64"), Project: gives("Line\x1b4"), ProductVersion: gives(adscodec.ProductVersion{Major: 3, Minor: 1, Build: 4024, Revision: 11}),
			Time: gives(time.Date(2026, 12, 28, 14, 30, 0, 500_000_000, time.UTC)), LocalTime: gives(time.Date(2026, 12, 28, 15, 30, 0, 0, time.UTC)),
			StartProgram: func(_ context.Context, p server.ProgramStart) error {
				return out.did("start %q in %q with %q, hidden %t", p.Path, p.Directory, p.Arguments, p.Hidden)
			},
			SetTime: func(_ context.Context, r server.SetTimeRequest) error {
				return out.did("time %s local %t", r.Time.Format(time.RFC3339), r.Local)
			},
			SetSharedCores: func(_ context.Context, r server.SharedCoresRequest) error {
				return out.did("cores %d reset %t", r.Count, r.Reset)
			},
			ShutDown: func(_ context.Context, r server.ShutDownRequest) error {
				return out.did("shutdown restart %t after %v", r.Restart, r.After)
			},
		}),
		system.ServeMailbox(server.MailboxService{ReadObject: func(_ context.Context, o server.Object) ([]byte, error) {
			switch o {
			case server.Object{Index: 0xF020}:
				return []byte{2, 0}, nil
			case server.Object{Index: 0xF020, Subindex: 1}:
				return []byte{1, 0, 2, 0}, nil
			case server.Object{Index: 0xF020, Subindex: 2}:
				return []byte{0, 1, 0xB, 0}, nil
			}
			return nil, adscodec.CodeInvalidIndexOffset
		}, WriteObject: func(_ context.Context, o server.Object, b []byte) error {
			return out.did("mdp %#x:%d %x", o.Index, o.Subindex, b)
		}}),
		at(id, adscodec.PortRealtime).ServeRealtime(server.RealtimeService{
			Load: gives(uint32(12)), LoadLimit: gives(uint32(80)), Settings: gives(adscodec.ProcessorSettings{Shared: 3, Isolated: 1, Affinity: 0b1010, Realtime: 2, Clock: 2400}),
			Latency: func(_ context.Context, n uint32) (adscodec.Latency, error) {
				return adscodec.Latency{Current: n, Maximum: 10 + n, Limit: 50}, nil
			},
			ResetLatency: func(_ context.Context, n uint32) (adscodec.Latency, error) {
				return adscodec.Latency{Current: n}, out.did("latency %d", n)
			},
		}),
		at(id, 350).ServeTask(server.TaskService{
			Counters: func(context.Context) (adscodec.TaskCounters, error) {
				mu.Lock()
				defer mu.Unlock()
				c := counters
				counters.Cycles, counters.CPU, counters.Total = c.Cycles+10, c.CPU+50000, c.Total+60000 // 10 cycles of 500 µs
				return c, nil
			},
			Exceeded: gives(uint32(3)), ResetExceeded: func(context.Context) error { return out.did("exceeded") },
		}),
		at(id, 351).ServeTask(server.TaskService{Counters: gives(adscodec.TaskCounters{Cycles: 1})}),
		at(id, adscodec.PortRouter).ServeRouterInfo(server.RouterInfo{
			Status: gives(adscodec.RouterStatus{Memory: 33554432, Available: 33000000, Ports: 5, MailboxSize: 100, MailboxUsed: 7}),
			Ports:  gives([]adscodec.RouterPort{{Fixed: true, Port: 851, Attributes: adscodec.PortADS | adscodec.PortSymbols, Name: []byte("PLC")}, {Port: 32768, Name: []byte{0xE9}}}),
			SearchPCI: func(_ context.Context, k adscodec.PCIID) ([]adscodec.PCIDevice, error) {
				if k.SubVendor != 0 {
					return make([]adscodec.PCIDevice, adscodec.MaxPCIDevices+1), nil
				}
				return []adscodec.PCIDevice{{Addresses: [6]uint32{0xF0000000}, Bus: 3, Slot: 1}}, nil
			},
		}),
		at(id, adscodec.PortLicense).ServeLicenses(server.LicenseService{
			SystemID: gives(adscodec.GUID{0x33, 0x22, 0x11}), Platform: gives(uint16(50)), Volume: gives(uint32(7)),
			List: gives([]adscodec.License{{ID: adscodec.GUID{1}, Expires: time.Date(2027, 1, 1, 0, 0, 0, 0, time.UTC)}, {ID: adscodec.GUID{2}, Status: adscodec.LicenseTrial}, {ID: adscodec.GUID{3}, Status: adscodec.LicensePending}, {ID: adscodec.GUID{4}, Status: adscodec.LicenseOEM}, {ID: adscodec.GUID{5}, Status: 0x725}}),
			Product: func(_ context.Context, id adscodec.GUID) (server.Product, error) {
				if id[0] == 5 {
					return server.Product{}, adscodec.CodeNotFound
				}
				return server.Product{Name: fmt.Sprint("Licence ", id[0]), OrderNumber: fmt.Sprintf("TC%d000", id[0])}, nil
			},
		}),
		out.logger.ServeLog(server.LogService{Subscribe: true, Receive: func(_ context.Context, l server.LogLine) { _ = out.did("log %#x %s: %s", l.Kind, l.Sender, l.Argument) }}),
		at(id, adscodec.PortIO).ServeIO(server.IODevice{ID: 1, Type: 94, Name: "Device 1 (EtherCAT)", NetID: master}, server.IODevice{ID: 2, Type: 5, Name: "Caf\xe9"}),
		at(master, adscodec.PortEtherCATMaster).ServeEtherCAT(server.EtherCATService{
			State: gives(adscodec.EtherCATOp), Slaves: func(context.Context) ([]server.EtherCATSlave, error) {
				if out.moving.Load() {
					slaves[0].Identity.Serial++
				}
				return slices.Clone(slaves), nil
			}, Clocks: gives(clocks), Frames: gives(adscodec.FrameCounters{Time: 1, Cyclic: 1000, LostCyclic: 2, Acyclic: 30, LostAcyclic: 4}),
			Command: func(_ context.Context, c adscodec.EtherCATCommand) (adscodec.EtherCATCommand, error) {
				c.Position, c.Counter, c.Data = 2, 2, [4]byte{8}
				return c, nil
			},
			ChangeCommand: func(_ context.Context, c adscodec.EtherCATCommand) (adscodec.EtherCATCommand, error) {
				c.Counter = 1
				return c, out.did("datagram %d %d %#x %x", c.Type, c.Position, c.Offset, c.Data)
			},
			SetState:      func(_ context.Context, s adscodec.EtherCATState) error { return out.did("master %s", s) },
			SetSlaveState: func(_ context.Context, a uint16, s adscodec.EtherCATState) error { return out.did("slave %d %s", a, s) },
			ResetFrames:   func(context.Context) error { return out.did("frames") },
			StartClocks:   func(context.Context) error { return out.did("start") },
			StopClocks:    func(context.Context) error { return out.did("stop") },
			ClearClocks:   func(context.Context) error { return out.did("clear") },
		}),
		at(master, 1001).ServeMailbox(server.MailboxService{
			Objects: gives([]uint16{0x1000, 0x1018}),
			ReadObject: func(_ context.Context, o server.Object) ([]byte, error) {
				switch o {
				case server.Object{Index: 0x1018, Subindex: 1}:
					return []byte{2, 0, 0, 0}, nil
				case server.Object{Index: 0x1018, Subindex: 1, Complete: true}:
					return []byte{2, 0, 0, 0, 5}, nil
				}
				return nil, adscodec.CodeInvalidIndexOffset
			},
			WriteObject: func(_ context.Context, o server.Object, b []byte) error {
				return out.did("coe %#x:%d %t %x", o.Index, o.Subindex, o.Complete, b)
			},
			ReadParameter: func(_ context.Context, p server.Parameter) ([]byte, error) {
				return []byte{uint8(p.IDN), uint8(p.IDN >> 8), p.Drive, uint8(p.Element)}, nil
			},
			WriteParameter: func(_ context.Context, p server.Parameter, b []byte) error {
				return out.did("soe %d %#x %#x %x", p.Drive, p.IDN, p.Element, b)
			},
		}),
	)
	at(bare, adscodec.PortSystemService)
	ln, lnErr := net.Listen("tcp", "127.0.0.1:0")
	if err := errors.Join(err, lnErr); err != nil {
		t.Fatal(err)
	}
	go func() { _ = r.Serve(ln) }()
	t.Cleanup(func() { _ = r.Close(); <-r.Done() })
	out.address = ln.Addr().String()
	to := func(id ams.NetID) []string { return []string{"-H", out.address, "-t", id.String()} }
	out.conn, out.master, out.bare = to(id), to(master), to(bare)
	return out
}

func TestServicesRead(t *testing.T) {
	t.Parallel()
	c := newComputer(t)
	for _, s := range []tried{
		{0, "Name        CX-1\nPlatform    x64\nProject     Line\\x1b4\nTwinCAT     3.1.4024.11\nTime        2026-12-28T14:30:00.5Z\nLocal time  2026-12-28T15:30:00\n", []string{"system", "info"}},
		{0, `"localTime": "2026-12-28T15:30:00"`, []string{"system", "info", "--format=json"}},
		{0, `below     key`, []string{"registry", "list", `hklm\SOFTWARE\Test`}},
		{0, `""        REG_SZ        "default"`, []string{"registry", "list", `HKEY_LOCAL_MACHINE\SOFTWARE\Test`}},
		{0, `REG_MULTI_SZ  "a", "b"`, []string{"registry", "list", `HKLM\SOFTWARE\Test`}},
		{0, "REG_DWORD     4 (0x4)", []string{"registry", "list", `HKLM\SOFTWARE\Test`}},
		{0, "REG_BINARY    0x01ff", []string{"registry", "list", `HKLM\SOFTWARE\Test`}},
		{0, `"value": [`, []string{"registry", "list", `HKLM\SOFTWARE\Test`, "--format=json"}},
		{0, `"keys": []`, []string{"registry", "list", `HKCU\none`, "--format=json"}},
		{0, `"bytes" = 0x01ff (2 bytes)`, []string{"registry", "read", `HKLM\SOFTWARE\Test`, "bytes"}},
		{0, "0x0002  0x0001  0x8010\n0x000b  0x0100  -", []string{"diagnosis", "list"}},
		{0, "0xf020:01 = 131073 (UDINT)", []string{"diagnosis", "read", "0xF020:1", "--type", "UDINT"}},
		{0, "real-time on 1 3\nLatency of core 1  now 1, maximum 11, limit 50\nLatency of core 3", []string{"realtime", "status"}},
		{0, `"loadPercent": 12`, []string{"realtime", "status", "--format=json"}},
		{0, "Cycles that took too long  3", []string{"realtime", "task", "350"}},
		{0, "Load                       50.0 %, 500.0 µs of each cycle, over 10 cycles", []string{"realtime", "task", "350", "--cycle", "1ms", "--interval", "1ms"}},
		{0, "Cycles             1", []string{"realtime", "task", "351"}},
		{0, "Mailbox           7 of 100", []string{"router", "status"}},
		{0, "851    PLC   ads, symbols", []string{"router", "ports"}},
		{0, `"nameHex": "e9"`, []string{"router", "ports", "--format=json"}},
		{0, "3    1     0xf0000000", []string{"router", "pci", "0x15EC:0x5000"}},
		{0, "warning: the device found ", []string{"router", "pci", "0x15EC:0x5000:1:1"}},
		{0, "TC1000        Licence 1  valid ", []string{"license", "list"}},
		{0, "2027-01-01T00:00:00Z", []string{"license", "list"}},
		{0, "valid (trial)", []string{"license", "list"}},
		{0, "pending", []string{"license", "list"}},
		{0, "valid (OEM)", []string{"license", "list"}},
		{0, "ads: ", []string{"license", "list"}},
		{0, "Platform level  50", []string{"license", "system"}},
		{0, "1   94    127.0.0.1.2.1  Device 1 (EtherCAT)\n2   5     -              Caf", []string{"ethercat", "masters"}},
	} {
		s.run(t, c.conn)
	}
	for _, s := range []tried{
		{0, "1001     OP                ok                   0x2     0x44c2c52  0x100000  5", []string{"ethercat", "slaves"}},
		{0, "1002     INIT, fault 0x10  not present, port A  ", []string{"ethercat", "slaves"}},
		{0, "OP\n", []string{"ethercat", "state"}},
		{0, "INIT, fault 0x10, link not present, port A", []string{"ethercat", "state", "1002"}},
		{0, "Port A  1\nPort B  2\nPort C  3\nPort D  4", []string{"ethercat", "errors", "1001"}},
		{0, "cyclic   1000  2\nacyclic  30    4", []string{"ethercat", "frames"}},
		{0, "7 differences, 9 at most\n", []string{"ethercat", "clocks"}},
		{0, "class 1      11        0\nclass 2      0         22", []string{"ethercat", "clocks"}},
		{0, "0x1000\n0x1018\n", []string{"ethercat", "coe", "list", "1001"}},
		{0, "0x1018:01 = 2 (UDINT)", []string{"ethercat", "coe", "read", "1001", "0x1018:1", "--type", "UDINT"}},
		{0, "0x1018:01 = 0x0200000005 (5 bytes)", []string{"ethercat", "coe", "read", "1001", "0x1018:1", "--complete"}},
		{6, "error: object 0x9999:00", []string{"ethercat", "coe", "read", "1001", "0x9999"}},
		{6, "error: parameter 36 of drive 0", []string{"ethercat", "soe", "read", "1002", "36"}},
		{6, "0x1018:01 has 4 bytes, and INT has 2", []string{"ethercat", "coe", "read", "1001", "0x1018:1", "--type", "INT"}},
		{0, "S-0-0036 = 0x24000040", []string{"ethercat", "soe", "read", "1001", "S-0-0036"}},
		{0, "P-1-0002 = 0x02900302", []string{"ethercat", "soe", "read", "1001", "P-1-0002", "--drive", "3", "--element", "name"}},
	} {
		s.run(t, c.master)
	}
	tried{0, "1001     OP                ok                   -       -        -         -", []string{"ethercat", "slaves"}}.run(t,
		append([]string{"-t", "127.0.0.1.2.1"}, to(newTap(t, c.address, swap(adscodec.GroupEtherCATIdentity, 0x7777)).address)[:2]...))
	c.moving.Store(true)
	tried{6, "slaves_changed", []string{"ethercat", "slaves", "--format=json"}}.run(t, c.master)
	if code := Run(t.Context(), append([]string{"router", "status"}, c.conn...), failingWriter{}, io.Discard); code != errs.ExitInternal {
		t.Errorf("exit %d", code)
	}
	if got := c.changes(); got != nil {
		t.Errorf("reading changed %q", got)
	}
}

func TestServicesChange(t *testing.T) {
	c := newComputer(t)
	for _, s := range []struct {
		conn []string
		did  string
		tried
	}{
		{c.conn, "time 2026-12-28T13:30:00Z local false", tried{0, "to 2026-12-28T13:30:00Z", []string{"system", "set-time", "2026-12-28T14:30:00+01:00"}}},
		{c.conn, "time 2026-12-28T14:30:00Z local true", tried{0, `"time": "2026-12-28T14:30:00"`, []string{"system", "set-time", "2026-12-28T14:30:00+01:00", "--local", "--format=json"}}},
		{c.conn, "shutdown restart true after 10s", tried{0, "127.0.0.1.1.1 will restart after 10s", []string{"system", "shutdown", "--restart", "--after", "10s"}}},
		{c.conn, "shutdown restart false after 0s", tried{0, "will shut down after 0s", []string{"system", "shutdown"}}},
		{c.conn, `start "C:\\a.exe" in "C:\\" with "/q", hidden true`, tried{0, `started C:\a.exe on`, []string{"system", "start-program", `C:\a.exe`, "--arguments", "/q", "--directory", `C:\`, "--hidden"}}},
		{c.conn, "cores 3 reset false", tried{0, "from the next start", []string{"system", "shared-cores", "3"}}},
		{c.conn, "cores 0 reset true", tried{0, `"reset": true`, []string{"system", "shared-cores", "reset", "--format=json"}}},
		{c.conn, "mdp 0x8011:2 0100", tried{0, "wrote 0x8011:02 = 0x0100 (2 bytes)", []string{"diagnosis", "write", "0x8011:2", "1", "--type", "UINT"}}},
		{c.conn, "latency 1", tried{0, "reset the latency of core 1: now 1, maximum 0", []string{"realtime", "reset-latency", "1"}}},
		{c.conn, "exceeded", tried{0, "reset the count of task 350", []string{"realtime", "reset-exceeded", "350"}}},
		{c.master, "master SAFEOP", tried{0, "asked the master for SAFEOP", []string{"ethercat", "set-state", "safeop"}}},
		{c.master, "slave 1001 PREOP", tried{0, "asked slave 1001 for PREOP", []string{"ethercat", "set-state", "PREOP", "1001"}}},
		{c.master, "frames", tried{0, "reset the counters", []string{"ethercat", "frames", "reset"}}},
		{c.master, "start", tried{0, ": start", []string{"ethercat", "clocks", "start"}}},
		{c.master, "stop", tried{0, ": stop", []string{"ethercat", "clocks", "stop"}}},
		{c.master, "clear", tried{0, ": clear", []string{"ethercat", "clocks", "clear"}}},
		{c.master, "datagram 5 1001 0x120 01000000", tried{0, "FPWR 1001 0x0120: 0x01000000, working counter 1", []string{"ethercat", "datagram", "FPWR", "1001", "0x120", "01000000"}}},
		{c.master, "", tried{0, `"workingCounter": 2`, []string{"ethercat", "datagram", "brd", "0", "0x130", "--format=json"}}},
		{c.master, "coe 0x8010:1 false a00f", tried{0, "wrote 0x8010:01 = 0xa00f", []string{"ethercat", "coe", "write", "1001", "0x8010:1", "4000", "--type", "UINT"}}},
		{c.master, "coe 0x8010:0 true 0102", tried{0, `"hex": "0102"`, []string{"ethercat", "coe", "write", "1001", "0x8010", "01 02", "--hex", "--complete", "--format=json"}}},
		{c.master, "soe 2 0x24 0x40 6400", tried{0, "wrote S-0-0036 = 0x6400", []string{"ethercat", "soe", "write", "1001", "S-0-0036", "100", "--type", "INT", "--drive", "2"}}},
	} {
		before := len(c.changes())
		tried{2, "not_sent", s.args}.run(t, s.conn) // without --yes; in JSON it is a key
		if len(c.changes()) != before {
			t.Errorf("%q changed something without --yes", s.args)
		}
		s.args = append(slices.Clone(s.args), "--yes")
		s.run(t, s.conn)
		got := c.changes()[before:]
		if s.did == "" && len(got) != 0 || s.did != "" && !slices.Equal(got, []string{s.did}) {
			t.Errorf("%q did %q, want %q", s.args, got, s.did)
		}
	}
	before := time.Now().Add(-time.Second)
	tried{0, "set the clock", []string{"system", "set-time", "now", "--yes"}}.run(t, c.conn)
	var at time.Time
	if last := c.changes(); true {
		stamp, _, _ := strings.Cut(strings.TrimPrefix(last[len(last)-1], "time "), " ")
		at, _ = time.Parse(time.RFC3339, stamp)
	}
	if at.Before(before.Truncate(time.Second)) || at.After(time.Now().Add(time.Second)) {
		t.Errorf("now is %v", at)
	}
}

func TestRegistryChange(t *testing.T) {
	c := newComputer(t)
	const key = `HKLM\SOFTWARE\New`
	for _, s := range []tried{
		{2, "not_sent", []string{"registry", "write", key, "n", "REG_DWORD", "5"}},
		{0, `wrote "n" = 5 (0x5) (REG_DWORD)`, []string{"registry", "write", key, "n", "reg_dword", "5", "--yes"}},
		{0, `"outcome": "accepted"`, []string{"registry", "write", key, "q", "REG_QWORD", "0x1122334455667788", "--yes", "--format=json"}},
		{0, `"hex": "8877665544332211"`, []string{"registry", "read", key, "q", "--format=json"}},
		{0, `wrote "" = "text" (REG_SZ)`, []string{"registry", "write", key, "", "REG_SZ", "text", "--yes"}},
		{0, `wrote "x" = "%PATH%" (REG_EXPAND_SZ)`, []string{"registry", "write", key, "x", "REG_EXPAND_SZ", "%PATH%", "--yes"}},
		{0, `wrote "m" = "a", "b" (REG_MULTI_SZ)`, []string{"registry", "write", key, "m", "REG_MULTI_SZ", "a", "b", "--yes"}},
		{0, `wrote "b" = 0x0102 (REG_BINARY)`, []string{"registry", "write", key, "b", "REG_BINARY", "0102", "--yes"}},
		{0, `REG_QWORD      1234605616436508552`, []string{"registry", "list", key}},
		{2, "not_sent", []string{"registry", "delete", key}},
		{0, "deleted " + key, []string{"registry", "delete", key, "--yes"}},
		{0, "NAME  TYPE  VALUE\n", []string{"registry", "list", key}},
		{3, "want one below a root", []string{"registry", "list", `SOFTWARE\New`}},
		{3, "ASCII", []string{"registry", "list", `HKLM\é`}},
		{3, "a value needs a name", []string{"registry", "read", key, ""}},
		{3, "ASCII", []string{"registry", "read", key, "é"}},
		{3, "ASCII", []string{"registry", "write", key, "é", "REG_SZ", "a", "--yes"}},
		{3, "below the root", []string{"registry", "write", "HKLM", "a", "REG_SZ", "a", "--yes"}},
		{3, "want REG_SZ, REG_EXPAND_SZ", []string{"registry", "write", key, "a", "REG_X", "a", "--yes"}},
		{2, "REG_SZ takes one value", []string{"registry", "write", key, "a", "REG_SZ", "a", "b", "--yes"}},
		{3, "at most 32 bits", []string{"registry", "write", key, "a", "REG_DWORD", "0x100000000", "--yes"}},
		{3, "want bytes in hex", []string{"registry", "write", key, "a", "REG_BINARY", "x", "--yes"}},
		{3, "value: ", []string{"registry", "write", key, "a", "REG_SZ", "é", "--yes"}},
		{3, "two parts", []string{"registry", "delete", `HKLM\SOFTWARE`, "--yes"}},
	} {
		s.run(t, c.conn)
	}
	for v, want := range map[string]adscodec.RegistryValue{
		"99, 0x01":          {Type: 99, Data: []byte{1}},
		"REG_SZ, 0xe900":    {Type: adscodec.RegistryString, Data: []byte{0xE9, 0}},
		`REG_SZ, "a\"\\"`:   {Type: adscodec.RegistryString, Data: []byte("a\"\\\x00")},
		"REG_DWORD, 0x0102": {Type: adscodec.RegistryDWord, Data: []byte{1, 2}},
		`REG_SZ, ""`:        {Type: adscodec.RegistryString},
		"REG_MULTI_SZ, ":    {Type: adscodec.RegistryMultiString, Data: []byte{0}},
	} {
		if got := newRegistryValue(want); got.Type+", "+got.text != v {
			t.Errorf("%+v is %s, %s, want %s", want, got.Type, got.text, v)
		}
	}
}

func TestServicesArguments(t *testing.T) {
	conn := to("127.0.0.1:1") // nothing may connect
	for _, s := range []tried{
		{3, "want one such as 2026-12-28T14:30:00Z", []string{"system", "set-time", "noon", "--yes"}},
		{2, "whole seconds", []string{"system", "shutdown", "--after", "1500ms", "--yes"}},
		{3, "program ", []string{"system", "start-program", "é", "--yes"}},
		{3, "needs one", []string{"system", "shared-cores", "0", "--yes"}},
		{3, "at most 16 bits", []string{"system", "shared-cores", "x", "--yes"}},
		{3, "index", []string{"diagnosis", "read", "x"}},
		{3, "subindex", []string{"diagnosis", "read", "1:256"}},
		{8, "want an elementary type", []string{"diagnosis", "read", "1", "--type", "ST_X"}},
		{3, "index", []string{"diagnosis", "write", "x", "1", "--type", "INT", "--yes"}},
		{2, "want --type for a value, or --hex", []string{"diagnosis", "write", "1", "1", "--yes"}},
		{2, "want --type for a value, or --hex", []string{"diagnosis", "write", "1", "1", "--type", "INT", "--hex", "--yes"}},
		{8, "want an elementary type", []string{"diagnosis", "write", "1", "1", "--type", "ST_X", "--yes"}},
		{3, "core", []string{"realtime", "reset-latency", "x", "--yes"}},
		{3, "port 0", []string{"realtime", "task", "0"}},
		{2, "--interval", []string{"realtime", "task", "350", "--interval", "0s"}},
		{3, "port", []string{"realtime", "reset-exceeded", "x", "--yes"}},
		{3, "want vendor:device", []string{"router", "pci", "1"}},
		{3, "PCI number", []string{"router", "pci", "1:x"}},
		{2, "want hint, warning or error", []string{"log", "write", "a", "--kind", "x", "--yes"}},
		{3, "message: ", []string{"log", "write", "é", "--yes"}},
		{2, "--duration must not be negative", []string{"log", "watch", "--duration", "-1s"}},
		{3, "address 0", []string{"ethercat", "state", "0"}},
		{3, "address", []string{"ethercat", "errors", "x"}},
		{3, "address", []string{"ethercat", "coe", "list", "x"}},
		{3, "address", []string{"ethercat", "coe", "read", "x", "1"}},
		{3, "address", []string{"ethercat", "coe", "write", "x", "1", "1", "--type", "INT", "--yes"}},
		{2, "want init, preop, boot, safeop or op", []string{"ethercat", "set-state", "run", "--yes"}},
		{3, "address", []string{"ethercat", "set-state", "op", "x", "--yes"}},
		{2, "want one of EtherCAT", []string{"ethercat", "datagram", "x", "0", "0", "--yes"}},
		{2, "a type that writes takes 4 bytes", []string{"ethercat", "datagram", "BWR", "0", "0", "--yes"}},
		{2, "a type that writes takes 4 bytes", []string{"ethercat", "datagram", "BRD", "0", "0", "00000000", "--yes"}},
		{3, "position", []string{"ethercat", "datagram", "BRD", "x", "0", "--yes"}},
		{3, "register", []string{"ethercat", "datagram", "BRD", "0", "x", "--yes"}},
		{3, "want 4", []string{"ethercat", "datagram", "BWR", "0", "0", "00", "--yes"}},
		{3, "want bytes in hex", []string{"ethercat", "datagram", "BWR", "0", "0", "x", "--yes"}},
		{3, "address", []string{"ethercat", "soe", "read", "x", "1"}},
		{3, "from S-0-0000 to P-7-4095", []string{"ethercat", "soe", "read", "1", "S-8-1"}},
		{3, "from S-0-0000 to P-7-4095", []string{"ethercat", "soe", "read", "1", "P-0-4096"}},
		{3, "parameter", []string{"ethercat", "soe", "read", "1", "x"}},
		{2, "--drive 8", []string{"ethercat", "soe", "read", "1", "1", "--drive", "8"}},
		{2, "--element", []string{"ethercat", "soe", "read", "1", "1", "--element", "x"}},
		{3, "parameter", []string{"ethercat", "soe", "write", "1", "x", "1", "--type", "INT", "--yes"}},
		{2, "--group and --offset go together", []string{"request", "--yes"}},
		{3, "--length", []string{"request", "-g", "1", "-o", "1", "-l", "x", "--yes"}},
		// A length is an int of the library, on 32-bit platforms too: 31 bits, as read --length.
		{3, `--length "2147483648": want a number of at most 31 bits`, []string{"request", "-g", "1", "-o", "1", "-l", "2147483648", "--yes"}},
		{3, `--length "0x80000000": want a number of at most 31 bits`, []string{"read", "-g", "1", "-o", "1", "-l", "0x80000000"}},
		{3, "--hex", []string{"request", "-g", "1", "-o", "1", "--hex", "x", "--yes"}},
		{2, "add --yes", []string{"request", "-g", "1", "-o", "1"}},
		{4, "connection refused", []string{"router", "status"}},
	} {
		s.run(t, conn)
	}
}

// A device that has none of the services, or refuses, or does not answer.
func TestServicesMissing(t *testing.T) {
	t.Parallel()
	c := newComputer(t)
	reads := map[string][]string{
		"this request at AMS port 10000": {"system", "info"},
		"a real-time system":             {"realtime", "status"},
		"a task at this AMS port":        {"realtime", "task", "350"},
		"at AMS port 1, the router":      {"router", "ports"},
		"a licence server":               {"license", "system"},
		"a logger at AMS port 100":       {"log", "watch"},
		"an I/O server":                  {"ethercat", "masters"},
		"an EtherCAT master at this":     {"ethercat", "slaves"},
		"the registry of Windows":        {"registry", "list", `HKLM\x`},
		"a hardware diagnosis (MDP)":     {"diagnosis", "list"},
	}
	for want, args := range reads {
		code, _, errOut := run(t, append(slices.Clone(args), c.bare...)...)
		if code != errs.ExitProtocol && code != errs.ExitUnsupported || !strings.Contains(errOut, "hint: the device may not have ") || !strings.Contains(errOut, want) {
			t.Errorf("%q: exit %d, %s", args, code, errOut)
		}
	}
	silent := func(group uint32) []string {
		return append([]string{"--timeout", "300ms"}, to(newTap(t, c.address, drop(group)).address)...)
	}
	for _, s := range []struct {
		conn []string
		tried
	}{
		{c.bare, tried{8, "outcome: refused", []string{"system", "shutdown", "--yes"}}},
		{silent(adscodec.GroupTime), tried{5, "", []string{"system", "info"}}},
		{silent(adscodec.GroupTask), tried{5, "", []string{"realtime", "task", "350"}}},
		{silent(adscodec.GroupLicenses), tried{5, "", []string{"license", "list"}}},
		{silent(adscodec.GroupLicenseName), tried{5, "", []string{"license", "list"}}},
		{silent(adscodec.RegistryLocalMachine.Group()), tried{5, "", []string{"registry", "list", `HKLM\x`}}},
		{silent(adscodec.GroupTime), tried{5, "outcome: unknown", []string{"system", "set-time", "now", "--yes"}}},
		{to(newTap(t, c.address, swap(adscodec.GroupTime, 0x7777)).address), tried{7, "Local time  error: ", []string{"system", "info"}}},
		{to(newTap(t, c.address, swap(adscodec.GroupLicenseName, 0x7777)).address), tried{0, "", []string{"license", "list"}}},
	} {
		s.run(t, s.conn)
	}
}

// The second reading of the counters, and that of the cycles that took too long, can fail.
func TestTaskFails(t *testing.T) {
	t.Parallel()
	c := newComputer(t)
	load := []string{"realtime", "task", "350", "--cycle", "1ms", "--interval", "1ms"}
	for n := 2; n <= 3; n++ {
		conn := append([]string{"--timeout", "300ms"}, to(newTap(t, c.address, dropNth(adscodec.GroupTask, n)).address)...)
		tried{5, "timeout", load}.run(t, conn)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 300*time.Millisecond)
	defer cancel()
	if code := Run(ctx, append([]string{"realtime", "task", "350", "--cycle", "1ms", "--interval", "1m"}, c.conn...), io.Discard, io.Discard); code != errs.ExitTimeout {
		t.Errorf("exit %d", code)
	}
}

type stopped struct {
	done chan struct{}
	err  error
}

func (e stopped) Done() <-chan struct{} { return e.done }
func (e stopped) Err() error            { return e.err }

// A device that does not answer the end of a subscription.
func TestLogEnds(t *testing.T) {
	t.Parallel()
	c := newComputer(t)
	const deleteNotification = 7
	deaf := newTap(t, c.address, func(b []byte) []byte {
		if len(b) > 22 && b[22] == deleteNotification {
			return nil
		}
		return b
	})
	tried{0, "subscription not removed", []string{"log", "watch", "--duration", "10ms", "--timeout", "300ms", "-v"}}.run(t, to(deaf.address))
	if e := errs.Classify(serviceError(adscodec.CodeInvalidSize, "x")); e.Hint != "" || e.ADSError == nil {
		t.Errorf("%+v", e)
	}
	if e := errs.Classify(serviceError(adscodec.CodeTargetMachineNotFound, "x")); !strings.Contains(e.Hint, "NetID") {
		t.Errorf("%+v", e)
	}
}

func TestFollow(t *testing.T) {
	var out, errOut bytes.Buffer
	a := &app{out: &out, errOut: &errOut}
	messages, lost := make(chan client.LogMessage, 2), errors.New("lost")
	messages <- client.LogMessage{Err: errors.New("bad\x1b")}
	messages <- client.LogMessage{LogEntry: adscodec.LogEntry{Text: []byte("x")}, Lost: 2}
	open, over := stopped{}, stopped{make(chan struct{}), lost}
	close(over.done)
	if err := follow(t.Context(), a, messages, open, limits{count: 1}, a.logMessage, notRead); err != nil || !strings.HasSuffix(out.String(), ": x [2 lost]\n") || errOut.String() != "warning: bad\\x1b\n" {
		t.Errorf("%v, %q, %q", err, &out, &errOut)
	}
	if err := follow(t.Context(), a, messages, over, limits{count: 0}, a.logMessage, notRead); !errors.Is(err, lost) {
		t.Error(err)
	}
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	if err := follow(ctx, a, messages, open, limits{count: 0}, a.logMessage, notRead); err != nil {
		t.Error(err)
	}
	if err := follow(ctx, a, messages, open, limits{count: 1}, a.logMessage, notRead); !errors.Is(err, context.Canceled) {
		t.Error(err)
	}
	messages <- client.LogMessage{}
	a.out = failingWriter{}
	if err := follow(t.Context(), a, messages, open, limits{count: 0}, a.logMessage, notRead); err == nil {
		t.Error("no error for the output")
	}
}

func TestRequest(t *testing.T) {
	_, address := counting(t)
	conn := to(address)
	const name = "4d61696e2e7800" // Main.x
	tried{0, " (4 bytes)", []string{"request", "-g", "0xF003", "-o", "0", "-l", "4", "--hex", name, "--yes"}}.run(t, conn)
	tried{0, `"hex": "0100"`, []string{"request", "-g", "0xF004", "-o", "0", "-l", "2", "--hex", name, "--yes", "--format=json"}}.run(t, conn)
	tried{6, "outcome: refused", []string{"request", "-g", "1", "-o", "0", "--yes"}}.run(t, conn)
}

func TestLog(t *testing.T) {
	t.Parallel()
	c := newComputer(t)
	stop := make(chan struct{})
	var sending sync.WaitGroup
	sending.Go(func() {
		at := time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
		for {
			for _, e := range []adscodec.LogEntry{
				{Time: at, Kind: adscodec.LogError, Port: 851, Sender: []byte("PLC"), Text: []byte("a\x1bb")},
				{Time: at, Kind: adscodec.LogHint | adscodec.LogUTF8, Port: 851, Sender: []byte("PLC"), Text: []byte("é")},
				{Time: at, Kind: adscodec.LogWarning, Port: 851, Sender: []byte("PLC"), Text: []byte{0xE9}},
			} {
				_ = c.logger.Log(e)
			}
			select {
			case <-stop:
				return
			case <-time.After(20 * time.Millisecond):
			}
		}
	})
	tried{0, "2026-12-28T12:00:00Z error PLC (851): a\\x1bb\n", []string{"log", "watch", "-n", "6"}}.run(t, c.conn)
	tried{0, `"textHex":"e9"`, []string{"log", "watch", "-n", "6", "--format=json"}}.run(t, c.conn)
	eventually(t, "--duration", growing, func(code int, out, _ string) bool { return code == 0 && strings.Contains(out, "hint PLC (851): é") },
		append([]string{"log", "watch"}, c.conn...)...)
	tried{0, "PLC (851)", []string{"log", "watch", "-n", "1"}}.run(t, c.conn) // others wait to be printed then
	close(stop)
	sending.Wait()
	tried{5, "0 of 1 messages in 1ms", []string{"log", "watch", "-n", "1", "--duration", "1ms"}}.run(t, c.conn)
	tried{2, "not_sent", []string{"log", "write", "hello"}}.run(t, c.conn)
	tried{0, `"outcome": "unknown"`, []string{"log", "write", "hello", "--kind", "warning", "--message-box", "--sender", "me", "--yes", "--format=json"}}.run(t, c.conn)
	for begin := time.Now(); len(c.changes()) == 0 && time.Since(begin) < 20*time.Second; {
		time.Sleep(5 * time.Millisecond)
	}
	if got := c.changes(); !slices.Equal(got, []string{"log 0xb2 me: hello"}) {
		t.Errorf("%q", got)
	}
}

// When the result cannot be printed, the error still says what is known about the change.
func TestServicesOutput(t *testing.T) {
	c := newComputer(t)
	for want, args := range map[string][]string{"outcome: accepted": {"system", "shutdown"}, "outcome: unknown": {"log", "write", "a"}} {
		var errOut bytes.Buffer
		if code := Run(t.Context(), slices.Concat(args, c.conn, []string{"--yes"}), failingWriter{}, &errOut); code != errs.ExitInternal || !strings.Contains(errOut.String(), want) {
			t.Errorf("%q: exit %d, %s", args, code, &errOut)
		}
	}
}

// Every JSON document of a change has its outcome, and every key is there once.
func TestServicesJSON(t *testing.T) {
	c := newComputer(t)
	for _, args := range [][]string{{"system", "shutdown", "--yes"}, {"ethercat", "clocks", "stop", "--yes"}, {"realtime", "reset-latency", "1", "--yes"}} {
		conn := c.conn
		if args[0] == "ethercat" {
			conn = c.master
		}
		_, out, _ := run(t, slices.Concat(args, conn, []string{"--format=json"})...)
		var doc struct {
			Command string
			Result  struct{ Outcome string }
		}
		if err := json.Unmarshal([]byte(out), &doc); err != nil || doc.Result.Outcome != "accepted" || !strings.HasPrefix(strings.Join(args, " "), doc.Command+" ") {
			t.Errorf("%q: %s, %v", args, out, err)
		}
	}
}

// TestResetLatencies resets every core, and tells what happened to each.
func TestResetLatencies(t *testing.T) {
	t.Parallel()
	c := newComputer(t)
	all := []string{"realtime", "reset-latency", "all"}
	tried{2, "add --yes", all}.run(t, c.conn)
	tried{0, "Core 1  now 1, maximum 0, limit 0\nCore 3  now 3, maximum 0, limit 0\n", append(slices.Clone(all), "--yes")}.run(t, c.conn)
	if got := c.changes(); !slices.Equal(got, []string{"latency 1", "latency 3"}) {
		t.Errorf("%q", got)
	}
	tried{6, "outcome: not_sent", append(slices.Clone(all), "--yes")}.run(t, c.bare)

	for name, s := range map[string]struct {
		settings adscodec.ProcessorSettings
		first    error
		silent   bool
		code     int
		want     string
	}{
		"no core":   {code: 8, want: `"outcome": "not_sent"`},
		"refused":   {settings: adscodec.ProcessorSettings{Affinity: 0b11}, first: adscodec.CodeBusy, code: 7, want: "refused accepted"},
		"no answer": {settings: adscodec.ProcessorSettings{Affinity: 0b11}, silent: true, code: 7, want: "unknown not_sent"},
		"stopped":   {settings: adscodec.ProcessorSettings{Affinity: 0b11}, silent: true, code: 130, want: "unknown not_sent"},
	} {
		srv, err := server.New(ams.Addr{NetID: ams.NetID{127, 0, 0, 1, 1, 1}, Port: adscodec.PortRealtime}, server.InsecureAllowAnyClient())
		if err != nil {
			t.Fatal(err)
		}
		ctx, stop := context.WithCancel(t.Context())
		release := make(chan struct{})
		if err := srv.ServeRealtime(server.RealtimeService{Settings: gives(s.settings), ResetLatency: func(_ context.Context, n uint32) (adscodec.Latency, error) {
			if n == 0 && s.silent {
				if s.code == 130 {
					stop()
				}
				<-release
			}
			if n == 0 {
				return adscodec.Latency{}, s.first
			}
			return adscodec.Latency{Current: n}, nil
		}}); err != nil {
			t.Fatal(err)
		}
		ln, err := net.Listen("tcp", "127.0.0.1:0")
		if err != nil {
			t.Fatal(err)
		}
		go func() { _ = srv.Serve(ln) }()
		var out, errOut bytes.Buffer
		code := Run(ctx, slices.Concat(all, to(ln.Addr().String()), []string{"--yes", "--format=json", "--timeout=300ms"}), &out, &errOut)
		var doc struct {
			Result struct{ Cores []struct{ Outcome string } }
		}
		decode(t, out.String(), &doc)
		got := ""
		for _, c := range doc.Result.Cores {
			got += " " + c.Outcome
		}
		if code != s.code || strings.TrimSpace(got) != s.want && !strings.Contains(out.String(), s.want) {
			t.Errorf("%s: exit %d,%s, %s%s", name, code, got, &out, &errOut)
		}
		close(release)
		stop()
		_ = srv.Close()
	}
}
