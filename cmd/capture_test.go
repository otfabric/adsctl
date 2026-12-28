// SPDX-License-Identifier: MIT

package cmd

import (
	"bytes"
	"encoding/binary"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/ams"
	"github.com/otfabric/go-ads/capture"

	"github.com/otfabric/adsctl/internal/errs"
)

// pcap is a recording that a test makes: Ethernet, IPv4 and one TCP connection.
type pcap struct {
	bytes.Buffer
	next   [2]uint32 // sequence numbers of the client and the device
	invoke uint32
	at     time.Time
}

const pcapHeader = "\xd4\xc3\xb2\xa1\x02\x00\x04\x00\x00\x00\x00\x00\x00\x00\x00\x00\xff\xff\x00\x00\x01\x00\x00\x00"

func (p *pcap) packet(protocol byte, src, dst byte, segment []byte) {
	if p.Len() == 0 {
		p.WriteString(pcapHeader)
		p.at = time.Date(2026, 12, 28, 12, 0, 0, 0, time.UTC)
	}
	p.at = p.at.Add(time.Millisecond)
	ip := []byte{0x45, 0, 0, 0, 0, 0, 0, 0, 64, protocol, 0, 0, 192, 0, 2, src, 192, 0, 2, dst}
	binary.BigEndian.PutUint16(ip[2:], uint16(len(ip)+len(segment)))
	frame := append(append(append(make([]byte, 12), 8, 0), ip...), segment...)
	for _, n := range []uint32{uint32(p.at.Unix()), uint32(p.at.Nanosecond() / 1000), uint32(len(frame)), uint32(len(frame))} {
		_ = binary.Write(p, binary.LittleEndian, n)
	}
	p.Write(frame)
}

func (p *pcap) tcp(answer int, h ams.Header, data []byte) {
	h.Length = uint32(len(data))
	b := append(h.Append(binary.LittleEndian.AppendUint32([]byte{0, 0}, uint32(ams.HeaderLen+len(data)))), data...)
	ports, src, dst := [2]uint16{50000, 48898}, byte(30), byte(10)
	if answer == 1 {
		ports, src, dst = [2]uint16{48898, 50000}, 10, 30
	}
	s := binary.BigEndian.AppendUint16(binary.BigEndian.AppendUint16(nil, ports[0]), ports[1])
	s = binary.BigEndian.AppendUint32(binary.BigEndian.AppendUint32(s, 1+p.next[answer]), 1+p.next[1-answer])
	p.next[answer] += uint32(len(b))
	p.packet(6, src, dst, append(append(s, 0x50, 0x18, 0xff, 0xff, 0, 0, 0, 0), b...))
}

var (
	recordedPLC = ams.Addr{NetID: ams.NetID{192, 0, 2, 10, 1, 1}, Port: 851}
	recordedPC  = ams.Addr{NetID: ams.NetID{192, 0, 2, 30, 1, 1}, Port: 33000}
)

func (p *pcap) request(command uint16, data []byte) {
	p.invoke++
	p.tcp(0, ams.Header{Target: recordedPLC, Source: recordedPC, Command: command, StateFlags: adscodec.FlagCommand, InvokeID: p.invoke}, data)
}

func (p *pcap) answer(command uint16, code adscodec.ReturnCode, data ...byte) {
	p.tcp(1, ams.Header{Target: recordedPC, Source: recordedPLC, Command: command, StateFlags: adscodec.FlagCommand | adscodec.FlagResponse, InvokeID: p.invoke}, append(adscodec.AppendResult(nil, code), data...))
}

func (p *pcap) save(t *testing.T) string {
	t.Helper()
	name := filepath.Join(t.TempDir(), "x.pcap")
	if err := os.WriteFile(name, p.Bytes(), 0o600); err != nil {
		t.Fatal(err)
	}
	return name
}

func recorded(t *testing.T) string {
	p := &pcap{}
	name, _ := adscodec.ReadWriteRequest{Group: adscodec.GroupHandleByName, ReadLength: 4, Data: []byte("Main.a\x1b\x00")}.Append(nil)
	p.request(adscodec.CmdReadWrite, name)
	p.answer(adscodec.CmdReadWrite, 0, 4, 0, 0, 0, 7, 0, 0, 0)
	p.request(adscodec.CmdRead, adscodec.ReadRequest{Group: adscodec.GroupValueByHandle, Offset: 7, Length: 1}.Append(nil))
	p.at = p.at.Add(200 * time.Millisecond)
	p.answer(adscodec.CmdRead, 0, 1, 0, 0, 0, 0xAB)
	reads := adscodec.AppendSumReadRequest(nil, []adscodec.ReadRequest{{Group: adscodec.GroupValueByHandle, Offset: 7, Length: 1}, {Group: 0x4020, Offset: 3, Length: 1}})
	sum, _ := adscodec.ReadWriteRequest{Group: adscodec.GroupSumRead, Offset: 2, ReadLength: 10, Data: reads}.Append(nil)
	p.request(adscodec.CmdReadWrite, sum)
	p.answer(adscodec.CmdReadWrite, 0, 10, 0, 0, 0, 0, 0, 0, 0, 0x03, 0x07, 0, 0, 1, 2)
	add, _ := adscodec.AddNotificationRequest{Group: 0x4020, Offset: 8, Length: 1, Cycle: time.Second}.Append(nil)
	p.request(adscodec.CmdAddNotification, add)
	p.answer(adscodec.CmdAddNotification, 0, 5, 0, 0, 0)
	for _, handle := range []uint32{5, 6} {
		b, _ := adscodec.AppendNotification(nil, []adscodec.Sample{{Handle: handle, Time: p.at, Data: []byte{1}}})
		p.tcp(1, ams.Header{Target: recordedPC, Source: recordedPLC, Command: adscodec.CmdNotification, StateFlags: adscodec.FlagCommand}, b)
	}
	p.request(adscodec.CmdRead, adscodec.ReadRequest{Group: 1, Offset: 2, Length: 1}.Append(nil))
	p.answer(adscodec.CmdRead, adscodec.CodeInvalidIndexGroup)
	p.answer(adscodec.CmdReadState, 0, 5, 0, 0, 0) // without its request
	p.request(adscodec.CmdReadState, nil)          // without an answer
	login := append(append(binary.BigEndian.AppendUint16(binary.BigEndian.AppendUint16(nil, 48899), 48899), 0, 40, 0, 0), 0x03, 0x66, 0x14, 0x71, 0, 0, 0, 0, 6, 0, 0, 0)
	p.packet(17, 30, 10, append(login, "Administrator hunter2"[:20]...))
	return p.save(t)
}

func TestCapture(t *testing.T) {
	file := recorded(t)
	for _, s := range []tried{
		{0, "keep the file secret", []string{"capture", "summary", file}},
		{0, "ReadWrite, handle by name      1      0       1ms", []string{"capture", "summary", file}},
		{0, "0x4020:0x8             192.0.2.30.1.1:33000  192.0.2.10.1.1:851  1s", []string{"capture", "summary", file}},
		{0, "handle 6, from before", []string{"capture", "summary", file}},
		{0, "note: 1 requests have no answer", []string{"capture", "summary", file}},
		{0, "note: 1 answers have no request", []string{"capture", "summary", file}},
		{0, `"unknownSamples": 1`, []string{"capture", "summary", file, "--format=json"}},
		{0, `Main.a\x1b: 201ms`, []string{"capture", "list", file, "--slower", "100ms"}},
		{0, "  0x4020:0x3: ads: invalid index offset (0x703)", []string{"capture", "list", file, "--failed"}},
		{0, "group 0x1 offset 0x2: 1ms, ads: invalid index group", []string{"capture", "list", file, "--failed"}},
		{0, "ReadState: no answer", []string{"capture", "list", file, "--unanswered"}},
		{0, "ReadState: no request", []string{"capture", "list", file}},
		{0, "received 0000000001000000ab", []string{"capture", "list", file, "--values", "--name", "main.A"}},
		{0, `"answerHex":"0000000001000000ab"`, []string{"capture", "list", file, "--values", "--format=json"}},
		{2, "--slower", []string{"capture", "list", file, "--slower", "-1s"}},
		{3, "no such file", []string{"capture", "summary", file + "-none"}},
		{3, "capture", []string{"capture", "list", "capture_test.go"}},
	} {
		s.run(t, nil)
	}
	for _, args := range [][]string{{"summary"}, {"list"}, {"list", "--values"}} {
		if _, out, stderr := run(t, append(append([]string{"capture"}, args...), file)...); strings.Contains(out+stderr, "hunter2"[:6]) || strings.Contains(out+stderr, "Administrator") {
			t.Errorf("%q shows the login", args)
		}
	}
	if _, out, _ := run(t, "capture", "list", file, "-n", "2"); strings.Count(out, "\n") != 2 {
		t.Errorf("%q", out)
	}
	var stderr bytes.Buffer
	if code := Run(t.Context(), []string{"capture", "list", file}, failingWriter{}, &stderr); code != errs.ExitInternal {
		t.Error(code, &stderr)
	}
}

func TestCaptureTimes(t *testing.T) {
	x := newCaptureTimes(capture.Times{Count: 100, P95: time.Millisecond, P99: 2 * time.Millisecond})
	if b, _ := json.Marshal(x); !strings.Contains(string(b), `"p95Microseconds":1000,"p99Microseconds":2000`) {
		t.Errorf("%s", b)
	}
	if got := tookCells(capture.Times{Count: 20, P95: time.Second}); got[1] != "1s" {
		t.Error(got)
	}
	if got := tookCells(capture.Times{}); got[0] != "-" || newCaptureTimes(capture.Times{}) != nil {
		t.Error(got)
	}
	if got := placeName("a\x1b", 0, 0); got != `a\x1b` {
		t.Error(got)
	}
	if got := (captureQuality{Other: map[string]int{"a\x1b": 2}}).notes(); got != "note: 2 packets without ADS: a\\x1b\n" {
		t.Errorf("%q", got)
	}
}
