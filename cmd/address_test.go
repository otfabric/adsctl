// SPDX-License-Identifier: MIT

package cmd

import (
	"errors"
	"strings"
	"testing"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/server"
)

// A symbol that the device flags as an address is not written as a number, by
// any command: its type is only ULINT.
func TestFlaggedSymbolIsNotWritten(t *testing.T) {
	const flag = 1 << 10 // an interface pointer
	s, address := refusing(t)
	err := errors.Join(
		s.AddTypes(
			adscodec.DataType{Name: "S", DataType: 65, Size: 16, Members: []adscodec.DataType{
				{Name: "p", Type: "ULINT", DataType: 21, Size: 8, Flags: flag}, {Name: "n", Type: "ULINT", DataType: 21, Offset: 8, Size: 8}}},
			adscodec.DataType{Name: "Mode", Type: "INT", DataType: 2, Size: 2, Enum: []adscodec.EnumValue{{Name: "Off", Value: int64(0)}}}),
		s.AddSymbol(server.Symbol{Name: "Main.s", Type: "S", Writable: true}),
		s.AddSymbol(server.Symbol{Name: "Main.mode", Type: "Mode", Writable: true}))
	if err != nil {
		t.Fatal(err)
	}
	for name, c := range map[string]struct {
		args []string
		edit func([]byte) []byte
	}{
		"write":                     {args: []string{"write", "Main.s.p", "123"}},
		"sum write":                 {args: []string{"sum", "write", "Main.s.n=5", "Main.s.p=123"}},
		"sum write, with the table": {args: []string{"sum", "write", "Main.mode=Off", "Main.s.p=123"}},
		"sum write, addresses":      {[]string{"sum", "write", "Main.s.n=5", "Main.s.p=123", "--allow-unverified-addresses"}, swap(adscodec.GroupHandleByName, r702)},
	} {
		p := newTap(t, address, c.edit)
		code, out, stderr := run(t, append(c.args, "--yes", "-H", p.address, "-t", "127.0.0.1.1.1", "--format", "json")...)
		if code != 8 || !strings.Contains(out, "unsupported_type") || !strings.Contains(out, "not_sent") || !strings.Contains(out, "flagged as an address") {
			t.Errorf("%s: exit %d, %s%s", name, code, out, stderr)
		}
		if b, err := s.Value("Main.s"); err != nil || strings.Trim(string(b), "\x00") != "" {
			t.Errorf("%s: wrote %x, %v", name, b, err)
		}
	}
	// It can still be read, and the bytes can be written on purpose.
	conn := []string{"-H", address, "-t", "127.0.0.1.1.1"}
	for _, args := range [][]string{{"read", "Main.s.p"}, {"write", "Main.s.n", "5", "--yes"}, {"sum", "write", "Main.s.n=6", "--yes"}, {"write", "Main.s.p", "0100000000000000", "--hex", "--yes"}} {
		if code, _, stderr := run(t, append(args, conn...)...); code != 0 {
			t.Errorf("%v: exit %d, %s", args, code, stderr)
		}
	}
}
