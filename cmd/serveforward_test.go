// SPDX-License-Identifier: MIT

package cmd

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/ams"
	"github.com/otfabric/go-ads/server"
	"github.com/spf13/pflag"

	"github.com/otfabric/adsctl/internal/errs"
)

func configFile(t *testing.T, text string) string {
	t.Helper()
	name := filepath.Join(t.TempDir(), "device.json")
	if err := os.WriteFile(name, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return name
}

// forwarded is a router without a device of its own in front of a device, and returns the
// flags of a client of it.
func forwarded(t *testing.T, access string) (observer []string, stop func() string) {
	t.Helper()
	device, _ := serve(t, "--address", "192.0.2.1.1.1:851", "--route", "192.0.2.8.1.1=127.0.0.1", "--symbol", "Main.x:INT:rw=5", "--allow-control")
	groups := ""
	if access == "observe" {
		groups = `, "groups": ["0x4020"]`
	}
	router, stop := serve(t, "--route", "192.0.2.20.1.1=127.0.0.1", "--route", "192.0.2.21.1.1=127.0.0.1", "--config", configFile(t, `{"forward": [{
		"target": "192.0.2.1.1.1", "address": "`+device+`", "source": "192.0.2.8.1.1", "wait": "1s",
		"rules": [{"clients": ["192.0.2.20.1.1"], "ports": [851], "access": "`+access+`"`+groups+`}]}]}`))
	return []string{"-H", router, "-t", "192.0.2.1.1.1", "--source", "192.0.2.20.1.1"}, stop
}

func TestForward(t *testing.T) {
	observer, stop := forwarded(t, "observe")
	if code, out, stderr := run(t, append([]string{"read", "Main.x"}, observer...)...); code != 0 || !strings.Contains(out, "= 5") {
		t.Fatal(code, out, stderr)
	}
	if code, _, stderr := run(t, append([]string{"write", "Main.x", "6", "--yes"}, observer...)...); code == 0 || !strings.Contains(stderr, "refused") {
		t.Error(code, stderr)
	}
	stranger := append(observer[:len(observer)-1:len(observer)-1], "192.0.2.21.1.1")
	if code, _, _ := run(t, append([]string{"state"}, stranger...)...); code != 6 {
		t.Error("a client without a rule:", code)
	}
	out := stop()
	for _, want := range []string{`"event":"DeviceConnected"`, `"event":"ForwardRefused"`, `"target":"192.0.2.1.1.1:851"`} {
		if !strings.Contains(out, want) {
			t.Errorf("no %s in %s", want, out)
		}
	}
	full, _ := forwarded(t, "full")
	if code, _, stderr := run(t, append([]string{"write", "Main.x", "6", "--yes"}, full...)...); code != 0 {
		t.Error(code, stderr)
	}
}

func TestForwardConfig(t *testing.T) {
	const rules = `"rules": [{"clients": ["192.0.2.20.1.1"], "ports": [851], "access": "observe"}]`
	const way = `"target": "192.0.2.1.1.1", "source": "192.0.2.8.1.1", "address": "127.0.0.1:1"`
	for text, want := range map[string]string{
		`{"target": "x"}`: "target",
		`{"target": "192.0.2.1.1.1", "source": "x"}`:  "source",
		`{` + way + `, "wait": "x", ` + rules + `}`:   "wait",
		`{` + way + `, "wait": "-1s", ` + rules + `}`: "wait",
		`{` + way + `}`: "forward",
		`{` + way + `, "rules": [{"clients": ["192.0.2.20.1.1"], "ports": [851]}]}`:                                       "want observe or full",
		`{` + way + `, "rules": [{"clients": ["x"], "ports": [851], "access": "full"}]}`:                                  "clients",
		`{` + way + `, "rules": [{"clients": ["192.0.2.20.1.1"], "ports": [851], "access": "observe", "groups": ["x"]}]}`: "groups",
		`{` + way + `, "tls": {}, ` + rules + `}`:                                                                         "tls cert is needed",
		`{` + way + `, "tls": {"cert": "a"}, ` + rules + `}`:                                                              "tls cert needs either",
		`{` + way + `, "tls": {"cert": "a", "fingerprints": ["x"]}, ` + rules + `}`:                                       "tls fingerprint",
		`{` + way + `, "tls": {"cert": "a", "key": "/b", "ca": "c"}, ` + rules + `}`:                                      "tls cert",
		`{` + way + `, "tls": {"cert": "a", "ca": "c", "nope": 1}, ` + rules + `}`:                                        "nope",
	} {
		if code, _, stderr := run(t, "serve", "--listen", "127.0.0.1:0", "--insecure-allow-any-client", "--config", configFile(t, `{"forward": [`+text+`]}`)); code != 3 && code != 2 || !strings.Contains(stderr, want) {
			t.Errorf("%s: %d %s; want %s", text, code, stderr, want)
		}
	}
	twice := `{` + way + `, ` + rules + `}`
	if code, _, stderr := run(t, "serve", "--listen", "127.0.0.1:0", "--insecure-allow-any-client", "--config", configFile(t, `{"forward": [`+twice+`,`+twice+`]}`)); code != 3 {
		t.Error(code, stderr)
	}
}

func TestPointsTo(t *testing.T) {
	conn := func(text string) []string {
		address, _ := serve(t, "--route", route, "--config", configFile(t, text))
		return []string{"-H", address, "-t", "127.0.0.1.1.1"}
	}
	flags := conn(`{"symbols": [
		{"name": "Main.p", "type": "POINTER TO INT", "pointsTo": "Main.x"},
		{"name": "Main.r", "type": "REFERENCE TO INT", "pointsTo": "Main.x"},
		{"name": "Main.x", "type": "INT", "value": 5, "writable": true}]}`)
	for _, name := range []string{"Main.p^", "Main.r"} {
		if code, out, stderr := run(t, append([]string{"read", name}, flags...)...); code != 0 || !strings.Contains(out, "= 5") {
			t.Errorf("%s: %d %s%s", name, code, out, stderr)
		}
	}
	for text, want := range map[string]string{
		`{"name": "Main.p", "type": "POINTER TO INT", "pointsTo": "Main.nope"}`:             "Main.p",
		`{"name": "Main.p", "type": "POINTER TO INT", "pointsTo": "Main.x", "hex": "0000"}`: "pointsTo goes with",
	} {
		if code, _, stderr := run(t, "serve", "--listen", "127.0.0.1:0", "--route", route, "--config", configFile(t, `{"symbols": [`+text+`]}`)); code != 3 || !strings.Contains(stderr, want) {
			t.Errorf("%s: %d %s", text, code, stderr)
		}
	}
}

// A structure with VARIANTs in it is shown with their values.
func TestReadVariantInside(t *testing.T) {
	address, _ := serve(t, "--route", route, "--config", configFile(t, `{
		"types": [{"name": "ST_Data", "members": [{"name": "n", "type": "INT"}, {"name": "v", "type": "VARIANT"}, {"name": "w", "type": "VARIANT"}, {"name": "u", "type": "VARIANT"}]}],
		"symbols": [{"name": "Main.data", "type": "ST_Data"},
			{"name": "Main.data.v", "variantType": "INT", "value": 7},
			{"name": "Main.data.w", "variantType": "INT[]", "value": [1, 2]}]}`))
	flags := []string{"-H", address, "-t", "127.0.0.1.1.1"}
	code, out, stderr := run(t, append([]string{"read", "Main.data", "--format", "json"}, flags...)...)
	var doc struct {
		Result struct {
			Symbols []struct{ Value json.RawMessage }
		}
	}
	if err := json.Unmarshal([]byte(out), &doc); code != 0 || err != nil {
		t.Fatal(code, out, stderr, err)
	}
	var compact bytes.Buffer
	if err := json.Compact(&compact, doc.Result.Symbols[0].Value); err != nil {
		t.Fatal(err)
	}
	if v := compact.String(); v != `{"n":0,"v":{"variantType":"INT","value":7},"w":{"variantType":"INT[]","value":[1,2]},"u":null}` {
		t.Error(v)
	}
	if code, out, stderr = run(t, append([]string{"read", "Main.data"}, flags...)...); code != 0 || !strings.Contains(out, `"variantType": "INT[]", "value": [1, 2]`) {
		t.Error(code, out, stderr)
	}
}

// Each VARIANT has a value from the start, also in an array and behind another name.
func TestVariantsInside(t *testing.T) {
	address, _ := serve(t, "--route", route, "--config", configFile(t, `{
		"types": [{"name": "T_Any", "base": "VARIANT"}, {"name": "T_Alias", "base": "ST_One"}, {"name": "ST_One", "members": [{"name": "v", "type": "VARIANT"}]}, {"name": "ST_In", "members": [{"name": "a", "type": "ARRAY [1..2,0..1] OF T_Any"}, {"name": "k", "type": "INT"}]}],
		"symbols": [{"name": "Main.s", "type": "ARRAY [0..1] OF ST_In", "writable": true},
			{"name": "Main.t", "type": "T_Alias"}, {"name": "Main.t.v", "type": "VARIANT", "variantType": "INT", "value": 4},
			{"name": "Main.s[1].a[2,1]", "variantType": "INT", "value": 9}]}`))
	flags := []string{"-H", address, "-t", "127.0.0.1.1.1"}
	const none = `{"a": [[null, null], [null, null]], "k": 0}`
	want := `[` + none + `, {"a": [[null, null], [null, {"variantType": "INT", "value": 9}]], "k": 0}]`
	if code, out, stderr := run(t, append([]string{"read", "Main.s"}, flags...)...); code != 0 || !strings.Contains(out, want) || stderr != "" {
		t.Errorf("%d %s%s", code, out, stderr)
	}
	if code, out, stderr := run(t, append([]string{"read", "Main.t"}, flags...)...); code != 0 || !strings.Contains(out, `{"v": {"variantType": "INT", "value": 4}}`) {
		t.Errorf("one with a value of its own: %d %s%s", code, out, stderr)
	}
	for text, want := range map[string]string{
		`{"types": [{"name": "ST", "members": [{"name": "v", "type": "VARIANT"}]}], "symbols": [{"name": "Main.a", "type": "ARRAY [0..100000] OF ST"}]}`:                "more than 100000 VARIANTs",
		`{"types": [{"name": "ST", "members": [{"name": "v", "type": "ARRAY [0..20000] OF VARIANT"}]}], "symbols": [{"name": "Main.a", "type": "ARRAY [0..4] OF ST"}]}`: "more than 100000 VARIANTs",
		`{"symbols": [{"name": "Main.v", "variantType": "INT", "value": 1}]}`:                                                                                           "no VARIANT with that name",
		`{"symbols": [{"name": "Main.v", "variantType": "INT"}]}`:                                                                                                       "an entry without a type",
	} {
		if code, _, stderr := run(t, "serve", "--listen", "127.0.0.1:0", "--route", route, "--config", configFile(t, text)); code != 3 || !strings.Contains(stderr, want) {
			t.Errorf("%s: %d %s", text, code, stderr)
		}
	}
}

// The way to the device is encrypted, and the record has the router that proved itself.
func TestForwardSecure(t *testing.T) {
	ours, theirs := newIdentity(t, nil, nil), newIdentity(t, nil, nil)
	device, _ := serve(t, "--address", "192.0.2.1.1.1:851", "--route", "192.0.2.8.1.1=127.0.0.1", "--symbol", "Main.x:INT=5",
		"--tls-cert", theirs.both, "--tls-peer", "192.0.2.8.1.1="+ours.print)
	router, stop := serve(t, "--route", "192.0.2.20.1.1=127.0.0.1", "--config", configFile(t, `{"forward": [{"target": "192.0.2.1.1.1", "address": "`+device+`", "source": "192.0.2.8.1.1",
		"tls": {"cert": "`+ours.cert+`", "key": "`+ours.key+`", "fingerprints": ["`+theirs.print+`"]},
		"rules": [{"clients": ["192.0.2.20.1.1"], "ports": [851], "access": "observe"}]}]}`))
	if code, out, stderr := run(t, "read", "Main.x", "-H", router, "-t", "192.0.2.1.1.1", "--source", "192.0.2.20.1.1"); code != 0 || !strings.Contains(out, "= 5") {
		t.Error(code, out, stderr)
	}
	if out := stop(); !strings.Contains(out, `"source":"192.0.2.1.1.1"`) {
		t.Error(out)
	}
}

// A property has no bytes in the structure, and nothing to read.
func TestVariantOfProperty(t *testing.T) {
	s, err := server.New(ams.Addr{NetID: ams.NetID{192, 0, 2, 1, 1, 1}, Port: 851})
	if err != nil {
		t.Fatal(err)
	}
	entries := []adscodec.DataType{{Name: adscodec.VariantType, DataType: typeIDOther, Size: 24}, {Name: "FB", DataType: typeIDOther, Size: 32, Members: []adscodec.DataType{
		{Name: "value", Type: adscodec.VariantType, DataType: typeIDOther, Size: 24, Offset: adscodec.OffsetNone, Flags: adscodec.TypeFlagProperty},
		{Name: "own", Type: adscodec.VariantType, DataType: typeIDOther, Size: 24, Offset: 8}}}}
	types, err := adscodec.NewTypes(entries, adscodec.TypeLimits{})
	if err = errors.Join(err, s.AddTypes(entries...), s.AddSymbol(server.Symbol{Name: "Main.fb", Type: "FB"})); err != nil {
		t.Fatal(err)
	}
	if err := emptyVariants(t.Context(), s, []adscodec.Symbol{{Name: "Main.fb", Type: "FB"}}, types); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Variant("Main.fb.own"); err != nil {
		t.Error(err)
	}
	// A symbol that the device does not have.
	if err := emptyVariants(t.Context(), s, []adscodec.Symbol{{Name: "Main.other", Type: "FB"}}, types); err == nil || !strings.Contains(err.Error(), `symbol "Main.other": `) || errs.Classify(err).ExitCode() != errs.ExitInvalidInput {
		t.Error(err)
	}
	if _, err := s.Variant("Main.fb.value"); err == nil {
		t.Error("a property has a value")
	}
}

// What changes the program while the parts are read is an error, and not a value.
func TestVariantInsideStale(t *testing.T) {
	device := func(more ...string) string {
		s, address := program(t, 1, more...)
		err := errors.Join(s.AddTypes(adscodec.DataType{Name: adscodec.VariantType, DataType: typeIDOther, Size: 24}, adscodec.DataType{Name: "ST", DataType: typeIDOther, Size: 24, Members: []adscodec.DataType{
			{Name: "v", Type: adscodec.VariantType, DataType: typeIDOther, Size: 24}}}),
			s.AddSymbol(server.Symbol{Name: "Main.s", Type: "ST"}), s.SetVariant("Main.s.v", adscodec.Variant{}))
		if err != nil {
			t.Fatal(err)
		}
		return address
	}
	read := []string{"read", "Main.s", "-t", "127.0.0.1.1.1", "-H"}
	if code, out, stderr := run(t, append(read, device())...); code != 0 || !strings.Contains(out, `{"v": null}`) {
		t.Fatal(code, out, stderr)
	}
	address := onlineChange(t, device(), device("Main.new"), adscodec.GroupValueByName, 1)
	code, out, stderr := run(t, append(read, address)...)
	if code != errs.ExitProtocol || out != "" || !strings.Contains(stderr, "stale type table") || strings.Contains(stderr, "warning") {
		t.Error(code, out, stderr)
	}
}

func TestServeWrongOptions(t *testing.T) {
	a := &app{out: io.Discard, errOut: io.Discard}
	if err := a.serve(t.Context(), served{protect: serverTLS{tlsFlags: tlsFlags{set: pflag.NewFlagSet("", pflag.ContinueOnError)}}, config: serveConfig{serveDevice: serveDevice{Address: "192.0.2.1.1.1:851"}}, shared: []server.Option{server.WithFrameTimeout(-1)}}); err == nil || !strings.Contains(err.Error(), "not positive") {
		t.Error(err)
	}
}

// A listener that fails ends the simulator with its error.
func TestServeOnClosedRouter(t *testing.T) {
	router, err := server.NewRouter(server.InsecureAllowAnyClient())
	if err != nil {
		t.Fatal(err)
	}
	_ = router.Close()
	a := &app{out: io.Discard, errOut: io.Discard}
	if err := a.serveOn(t.Context(), served{config: serveConfig{Listen: "127.0.0.1:0"}}, router, servedAs{}, nil, nil); !errors.Is(err, server.ErrClosed) {
		t.Error(err)
	}
}
