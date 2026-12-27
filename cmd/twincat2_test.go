// SPDX-License-Identifier: MIT

package cmd

import (
	"bytes"
	"context"
	"encoding/binary"
	"errors"
	"io"
	"net"
	"strings"
	"testing"
	"time"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/ams"
	"github.com/otfabric/go-ads/server"

	"github.com/otfabric/adsctl/internal/errs"
)

// integers passes connections on to a server, and gives the entry of Main.n in its
// answers the ID of INT: the server only has that for types that it knows.
func integers(t *testing.T, to string) string {
	t.Helper()
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ln.Close() })
	go func() {
		for {
			client, err := ln.Accept()
			if err != nil {
				return
			}
			device, err := net.Dial("tcp", to)
			if err != nil {
				_ = client.Close()
				return
			}
			go func() { _, _ = io.Copy(device, client); _ = device.Close() }()
			go func() {
				defer func() { _ = client.Close() }()
				for {
					b := make([]byte, 6) // two reserved bytes and the length
					if _, err := io.ReadFull(device, b); err != nil {
						return
					}
					b = append(b, make([]byte, binary.LittleEndian.Uint32(b[2:]))...)
					if _, err := io.ReadFull(device, b[6:]); err != nil {
						return
					}
					// The name is behind 30 bytes, and the ID is in the bytes 16 to 19.
					if i := bytes.Index(b, []byte("Main.n\x00INT16\x00")); i >= 30 {
						binary.LittleEndian.PutUint32(b[i-14:], 2)
					}
					if _, err := client.Write(b); err != nil {
						return
					}
				}
			}()
		}
	}()
	return ln.Addr().String()
}

// twinCAT2 serves an INT with the name that TwinCAT 2.11 has for it in its symbol
// table. Clients have to go through integers.
func twinCAT2(t *testing.T, types ...adscodec.DataType) *server.Server {
	t.Helper()
	s, err := server.New(ams.Addr{NetID: ams.NetID{127, 0, 0, 1, 1, 1}, Port: 851})
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(s.AddTypes(types...),
		s.AddSymbol(server.Symbol{Name: "Main.n", Type: "INT16", Size: 2, Data: []byte{0xfb, 0xff}, Writable: true}),
		s.AddSymbol(server.Symbol{Name: "Main.x", Type: "INT", Data: []byte{1, 0}, Writable: true})); err != nil {
		t.Fatal(err)
	}
	return s
}

// INT16 is INT only when the type table of the device has no such type. Without a
// table nobody knows: the bytes are shown, and nothing is written.
func TestIntOfTwinCAT2(t *testing.T) {
	t.Parallel()
	const reference = 1 << 2
	own := adscodec.DataType{Name: "INT16", Type: "INT", DataType: 2, Size: 2, Flags: adscodec.TypeFlagDataType | reference}
	enum := adscodec.DataType{Name: "INT16", Type: "INT", DataType: 2, Size: 2, Enum: []adscodec.EnumValue{{Name: "Low", Value: int64(-5)}, {Name: "High", Value: int64(7)}}}
	noTable := swap(adscodec.GroupUploadInfo2, 1)
	for name, c := range map[string]struct {
		types []adscodec.DataType
		edit  func([]byte) []byte
		read  string // the value
		wrote string // empty: refused
		code  int    // then
	}{
		"no such type":         {nil, nil, "-5 (INT)", "7 (INT)", 0},
		"no single types":      {nil, swap(adscodec.GroupTypeByName, 1), "-5 (INT)", "7 (INT)", 0},
		"no type table":        {nil, noTable, "0xfbff (INT16)", "", errs.ExitProtocol},
		"a type that is own":   {[]adscodec.DataType{enum}, nil, "Low (INT16)", "High (INT16)", 0},
		"own, and a reference": {[]adscodec.DataType{own}, nil, "-5 (INT16)", "", errs.ExitUnsupported},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			for _, args := range [][]string{
				{"read", "Main.n"},
				{"read", "Main.x", "Main.n"},
				{"watch", "Main.n", "--count", "1"},
				{"watch", "Main.n", "--count", "1", "--reconnect"},
				{"sum", "read", "Main.x", "Main.n"},
			} {
				address, _ := station(t, twinCAT2(t, c.types...))
				code, out, errOut := run(t, append(args, to(newTap(t, integers(t, address), c.edit).address)...)...)
				if code != 0 || !strings.Contains(out, "Main.n = "+c.read) {
					t.Errorf("%v: exit %d, %q, %q", args, code, out, errOut)
				}
			}
			for _, args := range [][]string{
				{"write", "Main.n", "7", "--yes"},
				{"sum", "write", "Main.x=2", "Main.n=7", "--yes"},
			} {
				s := twinCAT2(t, c.types...)
				address, _ := station(t, s)
				code, out, errOut := run(t, append(args, to(newTap(t, integers(t, address), c.edit).address)...)...)
				b, err := s.Value("Main.n")
				x, xErr := s.Value("Main.x")
				if err := errors.Join(err, xErr); err != nil {
					t.Fatal(err)
				}
				if c.wrote != "" && (code != 0 || !strings.Contains(out, "Main.n = "+c.wrote) || !bytes.Equal(b, []byte{7, 0})) {
					t.Errorf("%v: exit %d, %x, %q, %q", args, code, b, out, errOut)
				}
				if c.wrote == "" && (code != c.code || !bytes.Equal(b, []byte{0xfb, 0xff}) || !bytes.Equal(x, []byte{1, 0})) {
					t.Errorf("%v: exit %d, %x, %x, %q, %q", args, code, b, x, out, errOut)
				}
			}
		})
	}
}

// A program that has a type INT16 of its own after the connection was lost is
// another one: its bytes are not shown as INT.
func TestWatchIntOfTwinCAT2(t *testing.T) {
	t.Parallel()
	one := twinCAT2(t)
	two := twinCAT2(t, adscodec.DataType{Name: "INT16", Type: "UINT", DataType: 18, Size: 2, Flags: adscodec.TypeFlagDataType})
	address, move := station(t, one)
	out := &script{steps: []step{{`"type":"sample"`, func() { move(two) }}}}
	ctx, cancel := context.WithTimeout(t.Context(), 20*time.Second)
	defer cancel()
	code, errOut := watching(t, ctx, integers(t, address), out, append(again, "Main.n", "--count", "2")...)
	if code != errs.ExitProtocol || strings.Count(out.String(), `"type":"sample"`) != 1 || !strings.Contains(out.String(), `"type":"INT","value":-5`) {
		t.Errorf("exit %d, %s%s", code, out, errOut)
	}
}

// That INT16 is INT is known from the type table, so it holds for one revision of
// the program, also when the layout stays the same.
func TestWatchIntOfTwinCAT2Revision(t *testing.T) {
	t.Parallel()
	for name, c := range map[string]struct {
		args  []string
		later bool // the program changes after the connection was made again
	}{
		"watch":           {[]string{"--format=json"}, false},
		"reconnect":       {again, false},
		"after reconnect": {again, true},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			s := twinCAT2(t)
			address, _ := station(t, s)
			r := newRelay(t, integers(t, address))
			change := func() {
				online(t, s, "Main.new")
				time.AfterFunc(typesAge+500*time.Millisecond, func() {
					if err := s.SetValue("Main.n", []byte{9, 0}); err != nil {
						t.Error(err)
					}
				})
			}
			out, samples := &script{steps: []step{{`"type":"sample"`, change}}}, 1
			if c.later {
				out.steps = []step{{`"type":"sample"`, func() { r.cut(false) }}, {`"type":"sample"`, change}}
				samples = 2
			}
			code, errOut := watching(t, t.Context(), r.address, out, append([]string{"Main.n", "--count", "3", "--timeout", "2s", "--duration", "15s"}, c.args...)...)
			if got := out.String(); code != errs.ExitProtocol || strings.Count(got, `"value":-5`) != samples || strings.Contains(got, `"value":9`) || !strings.Contains(got, `"code":"stale_types"`) {
				t.Errorf("exit %d, %s%s", code, got, errOut)
			}
		})
	}
}
