// SPDX-License-Identifier: MIT

package cmd

import (
	"bytes"
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/client"
	"github.com/otfabric/go-ads/server"

	"github.com/otfabric/adsctl/internal/errs"
)

type textCase struct {
	code int
	want string
	args []string
}

func check(t *testing.T, address string, cases []textCase) {
	t.Helper()
	for _, c := range cases {
		code, out, stderr := run(t, append(c.args, to(address)...)...)
		if code != c.code || !strings.Contains(out+stderr, c.want) {
			t.Errorf("%v: exit %d, %s%s; want %d with %s", c.args, code, out, stderr, c.code, c.want)
		}
	}
}

// addText returns the index offset of Main.text, in the index group of symbols.
func addText(t *testing.T, s *server.Server, address string) string {
	t.Helper()
	if err := errors.Join(
		s.AddTypes(adscodec.DataType{Name: "S", DataType: 65, Size: 10, Members: []adscodec.DataType{{Name: "text", Type: "STRING(9)", DataType: 30, Size: 10}}}),
		s.AddSymbol(server.Symbol{Name: "Main.s", Type: "S", Writable: true}),
		s.AddSymbol(server.Symbol{Name: "Main.text", Type: "STRING(9)", Writable: true})); err != nil {
		t.Fatal(err)
	}
	_, out, _ := run(t, append([]string{"symbols", "Main.text"}, to(address)...)...)
	fields := strings.Fields(out)
	if len(fields) < 12 {
		t.Fatalf("no symbol: %s", out)
	}
	return fields[11]
}

// The setting of the PLC project counts for every STRING, in every command.
func TestTextOfUTF8Program(t *testing.T) {
	s, address := plc(t, server.WithUTF8Strings())
	at := addText(t, s, address)
	check(t, address, []textCase{
		{0, `Main.text = "5 €"`, []string{"write", "Main.text", "5 €", "--yes"}},
		{0, `Main.text = "5 €"`, []string{"read", "Main.text"}},
		{0, `Main.text = "5 €"`, []string{"sum", "read", "Main.text"}},
		{0, `Main.text = "5 €"`, []string{"watch", "Main.text", "--count", "1"}},
		{0, `Main.s = {"text": "é"}`, []string{"write", "Main.s", `{"text": "\u00e9"}`, "--yes"}},
		{0, `Main.s.text = "é"`, []string{"read", "Main.s.text"}},
		{0, `Main.text = "ü"`, []string{"sum", "write", "Main.text=ü", "--yes"}},
		{0, `= "€"`, []string{"write", "€", "-g", "0x4020", "-o", at, "--type", "STRING(9)", "--yes"}},
		{0, `= "€"`, []string{"read", "-g", "0x4020", "-o", at, "--type", "STRING(9)"}},
		{0, `= "ö"`, []string{"sum", "write", "0x4020:" + at + ":STRING(9)=ö", "--yes"}},
		{3, "outcome: not_sent", []string{"sum", "write", "0x4020:" + at + ":STRING(9)=€€€€", "--yes"}},
		{3, "outcome: not_sent", []string{"write", "€€€€", "-g", "0x4020", "-o", at, "--type", "STRING(9)", "--yes"}},
		{0, "UTF-8", []string{"info"}},
		{0, `"stringEncoding": "UTF-8"`, []string{"info", "--format", "json"}},
	})
	if b, err := s.Value("Main.text"); err != nil || !strings.HasPrefix(string(b), "ö\x00") {
		t.Errorf("%q, %v", b, err)
	}
}

// --utf8-strings is for a device that does not say it.
func TestUTF8StringsFlag(t *testing.T) {
	s, address := plc(t)
	addText(t, s, address)
	check(t, address, []textCase{
		{3, "outcome: not_sent", []string{"write", "Main.text", "€", "--yes"}},
		{0, `"€"`, []string{"write", "Main.text", "€", "--yes", "--utf8-strings"}},
		{0, `"€"`, []string{"read", "Main.text", "--utf8-strings"}},
		{0, `"â`, []string{"read", "Main.text"}},
		{0, "Latin-1", []string{"info"}},
	})
}

// What a device answers to the question how it stores a STRING.
func TestTextWithoutAnAnswer(t *testing.T) {
	s, address := refusing(t)
	at := addText(t, s, address)
	if err := s.SetValue("Main.text", []byte("\xe9\x00\x00\x00\x00\x00\x00\x00\x00\x00")); err != nil {
		t.Fatal(err)
	}
	write := []string{"write", "Main.text", "é", "--yes"}
	place := []string{"write", "é", "-g", "0x4020", "-o", at, "--type", "STRING(9)", "--yes"}
	places := []string{"sum", "write", "0x4020:" + at + ":STRING(9)=é", "--yes"}
	read := []string{"read", "Main.text"}
	for _, c := range []struct {
		name  string
		edit  func([]byte) []byte
		cases []textCase
	}{
		{"older device", swap(adscodec.GroupUploadInfo2, r702), []textCase{{0, `"é"`, read}, {0, `"é"`, write}, {0, "Name", []string{"info"}}}},
		{"no access", swap(adscodec.GroupUploadInfo2, r704), []textCase{{0, "0xe9", read}, {8, "outcome: not_sent", write}}},
		{"another error", swap(adscodec.GroupUploadInfo2, r711), []textCase{
			{0, "warning: text that is not ASCII is shown as bytes", read},
			{6, "how the device stores a STRING", write}, {6, "outcome: not_sent", place}, {6, "outcome: not_sent", places}}},
		{"malformed", swap(adscodec.GroupUploadInfo2, noVersion), []textCase{{0, "0xe9", read}, {6, "invalid_answer", append(write, "--format", "json")}}},
	} {
		t.Run(c.name, func(t *testing.T) {
			for _, one := range c.cases { // a tap takes one connection
				check(t, newTap(t, address, c.edit).address, []textCase{one})
			}
		})
	}
}

func TestPatternsAndRanges(t *testing.T) {
	s, address := plc(t)
	if err := errors.Join(
		s.AddTypes(
			adscodec.DataType{Name: "M", DataType: 65, Size: 2, Members: []adscodec.DataType{{Name: "speed", Type: "INT", DataType: 2, Size: 2}}},
			adscodec.DataType{Name: "ARRAY [1..3] OF INT", Type: "INT", DataType: 2, Size: 6, Dimensions: []adscodec.Dimension{{Lower: 1, Length: 3}}}),
		s.AddSymbol(server.Symbol{Name: "Main.a", Type: "M"}), s.AddSymbol(server.Symbol{Name: "Main.b", Type: "M"}),
		s.AddSymbol(server.Symbol{Name: "Main.list", Type: "ARRAY [1..3] OF INT", Data: []byte{7, 0, 8, 0, 9, 0}})); err != nil {
		t.Fatal(err)
	}
	check(t, address, []textCase{
		{0, "Main.b.speed", []string{"symbols", "main.*.speed"}},
		{0, "Main.list[3]", []string{"symbols", "Main.list[*]"}},
		{0, "Main.list[2] = 8 (INT)\nMain.list[3] = 9 (INT)", []string{"read", "Main.list[2..3]"}},
		{0, "Main.list[2] = 8 (INT)\nMain.list[3] = 9 (INT)", []string{"sum", "read", "Main.list[2..3]"}},
		{0, "Main.list[1] = 7", []string{"watch", "Main.list[1..1]", "--count", "1"}},
		{2, "at most 1000", []string{"read", "Main.list[3..2]"}},
		{2, "at most 1000", []string{"sum", "read", "Main.list[1..1001]"}},
		{2, "at most 1000", []string{"watch", "Main.list[0..99999999999]"}},
	})
	check(t, newTap(t, address, swap(adscodec.GroupTypeUpload, r702)).address, []textCase{{6, "", []string{"symbols", "Main.*"}}})
}

func TestWatchState(t *testing.T) {
	s, address := plc(t)
	time.AfterFunc(300*time.Millisecond, func() { s.SetState(adscodec.DeviceState{ADS: adscodec.StateStop, Device: 3}) })
	check(t, address, []textCase{
		{0, " Stop (device state 3)", []string{"state", "--watch", "--count", "2"}},
		{0, `"type":"state"`, []string{"state", "--watch", "--duration", "200ms", "--format", "json"}},
		{5, "1 of 2 states", []string{"state", "--watch", "--count", "2", "--duration", "200ms"}},
		{2, "--watch", []string{"state", "--count", "2"}},
		{2, "negative", []string{"state", "--watch", "--duration", "-1s"}},
	})
	for _, c := range []struct {
		code int
		args []string
	}{{0, nil}, {130, []string{"--count", "9"}}} {
		ctx, cancel := context.WithCancel(t.Context())
		time.AfterFunc(200*time.Millisecond, cancel)
		var out, errOut bytes.Buffer
		if code := Run(ctx, append(append([]string{"state", "--watch"}, to(address)...), c.args...), &out, &errOut); code != c.code || !strings.Contains(out.String(), "Stop") {
			t.Errorf("%v: exit %d, %q, %q", c.args, code, &out, &errOut)
		}
	}
}

func TestWatchStateEnds(t *testing.T) {
	s, address := refusing(t)
	check(t, newTap(t, address, swap(adscodec.GroupDeviceState, r702)).address, []textCase{{6, "0x702", []string{"state", "--watch"}}})
	if _, err := newStateRecord(client.StateSample{Unknown: true}); errs.Classify(err).Code != "no_state" {
		t.Error(err)
	}
	var errOut bytes.Buffer
	if code := Run(t.Context(), append([]string{"state", "--watch"}, to(address)...), failingWriter{}, &errOut); code == 0 || !strings.Contains(errOut.String(), "disk full") {
		t.Errorf("exit %d, %q", code, &errOut)
	}
	time.AfterFunc(200*time.Millisecond, func() { _ = s.Close() })
	check(t, address, []textCase{{4, "Run", []string{"state", "--watch"}}})
	if got := (stateRecord{"now", newState(adscodec.DeviceState{ADS: adscodec.StateRun}), 2}).line(); got != "now Run (device state 0) [2 lost]" {
		t.Error(got)
	}
}
