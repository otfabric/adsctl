// SPDX-License-Identifier: MIT

package cmd

import (
	"bufio"
	"bytes"
	"context"
	"io"
	"net"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"

	"github.com/otfabric/adsctl/internal/errs"
)

// projectFile has what serve needs of a .tmc file: a structure, a persistent symbol, an
// array, and a symbol without a size.
const projectFile = `<?xml version="1.0" encoding="utf-8"?><TcModuleClass><DataTypes>
<DataType><Name>ST_Axis</Name><BitSize>64</BitSize>
<SubItem><Name>position</Name><Type>REAL</Type><BitSize>32</BitSize><BitOffs>0</BitOffs></SubItem>
<SubItem><Name>count</Name><Type>DINT</Type><BitSize>32</BitSize><BitOffs>32</BitOffs></SubItem></DataType>
</DataTypes><Modules><Module><Name>Plc</Name><DataAreas><DataArea><AreaNo CreateSymbols="true">1</AreaNo>
<Symbol><Name>Main.axis</Name><BitSize>64</BitSize><BaseType>ST_Axis</BaseType><BitOffs>0</BitOffs></Symbol>
<Symbol><Name>Main.list</Name><BitSize>48</BitSize><BaseType>INT</BaseType><ArrayInfo><LBound>1</LBound><Elements>3</Elements></ArrayInfo><BitOffs>64</BitOffs></Symbol>
<Symbol><Name>Main.empty</Name><BitSize>0</BitSize><BaseType>FB_Empty</BaseType><BitOffs>112</BitOffs></Symbol>
</DataArea></DataAreas></Module></Modules></TcModuleClass>`

func TestServeProject(t *testing.T) {
	dir := t.TempDir()
	file := func(name, text string) string {
		name = filepath.Join(dir, name)
		if err := os.WriteFile(name, []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		return name
	}
	tmc := file("Plc.tmc", projectFile)
	read := func(address string, args ...string) (int, string) {
		code, out, errOut := run(t, append(args, "-H", address, "-t", "127.0.0.1.1.1:851")...)
		return code, out + errOut
	}

	address, _ := serve(t, "--route", route, "--project", tmc, "--symbol", "Main.mine:ST_Axis", "--symbol", "Main.more:ARRAY [1..3] OF INT")
	if code, out := read(address, "read", "Main.axis.position", "Main.list", "Main.mine"); code != 0 || !strings.Contains(out, "Main.axis.position = 0 (REAL)") || !strings.Contains(out, "[0, 0, 0]") {
		t.Errorf("exit %d, %s", code, out)
	}
	if code, out := read(address, "write", "Main.axis.count", "5", "--yes"); code == 0 {
		t.Errorf("without --project-writable: %s", out)
	}

	// A part of a symbol of the project has its bytes there.
	address, _ = serve(t, "--route", route, "--project", tmc, "--project-writable", "--symbol", "Main.axis.count:DINT:rw=3")
	if code, out := read(address, "read", "Main.axis"); code != 0 || !strings.Contains(out, `"count": 3`) {
		t.Errorf("exit %d, %s", code, out)
	}

	// The file has a path next to the configuration, and values for the project.
	config := func(symbols string) string {
		return file("device.json", `{"address":"127.0.0.1.1.1:851","routes":[{"netId":"127.0.0.1.1.1","ip":"127.0.0.1"}],"project":{"file":"Plc.tmc"},"types":[{"name":"T_Mine","base":"INT"}],"symbols":[`+symbols+`]}`)
	}
	address, _ = serve(t, "--project-writable", "--config", config(`{"name":"main.AXIS","value":{"position":1.5,"count":7}},{"name":"Main.list","hex":"010002000300"},{"name":"Main.x","type":"T_Mine"}`))
	if code, out := read(address, "read", "Main.axis.position", "Main.axis.count", "Main.list"); code != 0 || !strings.Contains(out, "= 1.5 ") || !strings.Contains(out, "= 7 ") || !strings.Contains(out, "[1, 2, 3]") {
		t.Errorf("exit %d, %s", code, out)
	}
	if code, out := read(address, "write", "Main.axis.count", "5", "--yes"); code != 0 {
		t.Errorf("exit %d, %s", code, out)
	}
	if code, out := read(address, "symbols"); code != 0 || strings.Contains(out, "Main.empty") || !strings.Contains(out, "Main.x") {
		t.Errorf("exit %d, %s", code, out)
	}

	withPointer := strings.Replace(projectFile, "</DataArea>", `<Symbol><Name>Main.p</Name><BitSize>64</BitSize><BaseType PointerTo="1">DINT</BaseType><BitOffs>128</BitOffs></Symbol></DataArea>`, 1)
	pointer := func(entry string) string {
		return file("pointer.json", `{"routes":[{"netId":"127.0.0.1.1.1","ip":"127.0.0.1"}],"project":{"file":"`+file("Pointer.tmc", withPointer)+`"},"symbols":[`+entry+`]}`)
	}
	address, _ = serve(t, "--config", pointer(`{"name":"Main.p","pointsTo":"Main.axis.count"}`))
	if code, out := read(address, "read", "Main.p^"); code != 0 || !strings.Contains(out, "Main.p^ = 0 (DINT)") {
		t.Errorf("exit %d, %s", code, out)
	}
	if code, _, stderr := run(t, "serve", "--listen", "127.0.0.1:0", "--config", pointer(`{"name":"Main.p","pointsTo":"Main.axis.count","writable":true}`)); code != 3 || !strings.Contains(stderr, "pointsTo goes with nothing else") {
		t.Error(code, stderr)
	}

	for name, c := range map[string]struct {
		code int
		want string
		args []string
	}{
		"no project":        {errs.ExitUsage, "needs a project", []string{"--project-writable"}},
		"no file":           {errs.ExitInvalidInput, "project: open", []string{"--project", filepath.Join(dir, "none")}},
		"a directory":       {errs.ExitInvalidInput, "project: ", []string{"--project", dir}},
		"not a project":     {errs.ExitInvalidInput, "bad.tmc", []string{"--project", file("bad.tmc", "no")}},
		"another type":      {errs.ExitInvalidInput, "Main.axis", []string{"--project", tmc, "--symbol", "Main.axis.count:INT"}},
		"symbol twice":      {errs.ExitInvalidInput, "exists", []string{"--project", tmc, "--symbol", "Main.axis:INT"}},
		"twice in the file": {errs.ExitInvalidInput, "project: ", []string{"--project", file("two.tmc", strings.Replace(projectFile, "Main.list", "Main.axis", 1))}},
		"several devices": {errs.ExitUsage, "--project is for one device", []string{"--project", tmc, "--config",
			file("devices.json", `{"devices":[{"address":"127.0.0.1.1.1:851"}]}`)}},
	} {
		if code, _, errOut := run(t, append([]string{"serve", "--route", route}, c.args...)...); code != c.code || !strings.Contains(errOut, c.want) {
			t.Errorf("%s: exit %d, %s", name, code, errOut)
		}
	}
	for symbol, want := range map[string]string{
		`{"name":"Main.none","value":1}`:                  "no symbol with this name",
		`{"name":"Main.list"}`:                            "no value",
		`{"name":"Main.list","value":1}`:                  "Main.list",
		`{"name":"Main.list","hex":"01"}`:                 "Main.list",
		`{"name":"Main.list","value":"","writable":true}`: "without a type",
	} {
		if code, _, errOut := run(t, "serve", "--config", config(symbol)); code != errs.ExitInvalidInput || !strings.Contains(errOut, want) {
			t.Errorf("%s: exit %d, %s", symbol, code, errOut)
		}
	}
}

// A symbol without a size cannot be served, and serve says so.
func TestServeProjectLeftOut(t *testing.T) {
	var errOut bytes.Buffer
	a := &app{errOut: &errOut}
	p := filepath.Join(t.TempDir(), "Plc.tmc")
	if err := os.WriteFile(p, []byte(projectFile), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, n, err := a.device(serveDevice{Address: "127.0.0.1.1.1:851", Project: &serveProject{File: p}}, nil, false); err != nil || n != 2 || !strings.Contains(errOut.String(), "1 symbols without a size") {
		t.Errorf("%d symbols, %v, %s", n, err, errOut.String())
	}
}

// The simulator says the fingerprint that a client has to trust.
func TestServeFingerprint(t *testing.T) {
	probe, err := net.ListenPacket("udp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	udp := probe.LocalAddr().String()
	_ = probe.Close()
	id := newIdentity(t, nil, nil)
	serve(t, "--route", route, "--discovery", udp, "--tls-cert", id.both, "--tls-peer", clientOf(route)+"="+id.print)
	if code, out, errOut := run(t, "fingerprint", udp); code != 0 || out != id.print+"\n" {
		t.Errorf("exit %d, %q, %s", code, out, errOut)
	}
}

func clientOf(route string) string {
	id, _, _ := strings.Cut(route, "=")
	return id
}

// arrayProject is a .tmc file with a structure that has an array of another one, with the
// members and the dimensions of a test.
func arrayProject(t *testing.T, bits int, members, dimensions string) string {
	t.Helper()
	p := filepath.Join(t.TempDir(), "Plc.tmc")
	text := `<?xml version="1.0" encoding="utf-8"?><TcModuleClass><DataTypes>
<DataType><Name>ST_In</Name><BitSize>` + strconv.Itoa(bits) + `</BitSize>` + members + `</DataType>
<DataType><Name>ST_Out</Name><BitSize>8</BitSize>
<SubItem><Name>list</Name><Type>ST_In</Type>` + dimensions + `<BitSize>0</BitSize><BitOffs>0</BitOffs></SubItem>
<SubItem><Name>b</Name><Type>BYTE</Type><BitSize>8</BitSize><BitOffs>0</BitOffs></SubItem></DataType>
</DataTypes><Modules><Module><Name>Plc</Name><DataAreas><DataArea><AreaNo CreateSymbols="true">1</AreaNo>
<Symbol><Name>Main.out</Name><BitSize>8</BitSize><BaseType>ST_Out</BaseType><BitOffs>0</BitOffs></Symbol>
</DataArea></DataAreas></Module></Modules></TcModuleClass>`
	if err := os.WriteFile(p, []byte(text), 0o600); err != nil {
		t.Fatal(err)
	}
	return p
}

// What serve does for the VARIANTs of a project does not grow with the elements of an array
// that has none with bytes of its own, and an array with too many is refused before it is
// gone through.
func TestServeProjectArrayOfVariants(t *testing.T) {
	const (
		static  = `<SubItem><Name Static="true">v</Name><Type>VARIANTTYPE</Type><BitSize>192</BitSize></SubItem>`
		inside  = `<SubItem><Name>v</Name><Type>VARIANTTYPE</Type><BitSize>192</BitSize><BitOffs>0</BitOffs></SubItem>`
		largest = `<ArrayInfo><LBound>0</LBound><Elements>4294967295</Elements></ArrayInfo>`
	)
	for name, c := range map[string]struct {
		bits                      int
		members, dimensions, want string
	}{
		"static, many elements":         {0, static, `<ArrayInfo><LBound>0</LBound><Elements>1600000</Elements></ArrayInfo>`, ""},
		"with bytes, too many":          {192, inside, largest + largest, "more than 100000 VARIANTs"},
		"with bytes, one too many":      {192, inside, `<ArrayInfo><LBound>0</LBound><Elements>100001</Elements></ArrayInfo>`, "more than 100000 VARIANTs"},
		"with bytes, no element at all": {192, inside, largest + `<ArrayInfo><LBound>0</LBound><Elements>0</Elements></ArrayInfo>`, ""},
	} {
		d := serveDevice{Address: "127.0.0.1.1.1:851", Project: &serveProject{File: arrayProject(t, c.bits, c.members, c.dimensions)}}
		var err error
		made := testing.AllocsPerRun(1, func() { _, _, err = d.described(nil) })
		if c.want == "" && err != nil || c.want != "" && (err == nil || !strings.Contains(err.Error(), c.want) || errs.Classify(err).Kind != errs.Invalid("").Kind) {
			t.Errorf("%s: %v", name, err)
		}
		if made > 20_000 {
			t.Errorf("%s: %.0f allocations", name, made)
		}
	}
	file := arrayProject(t, 192, inside, largest+largest)
	if code, _, errOut := run(t, "serve", "--listen", "127.0.0.1:0", "--insecure-allow-any-client", "--project", file); code != errs.ExitInvalidInput || !strings.Contains(errOut, `symbol "Main.out": more than 100000 VARIANTs`) {
		t.Errorf("exit %d, %s", code, errOut)
	}
}

// serve warns when machines other than this one can reach it, and not on the loopback address.
func TestServeWarnsBeyondLoopback(t *testing.T) {
	for listen, want := range map[string]string{":0": "is not a loopback address: other machines can reach this simulator\n", "127.0.0.1:0": ""} {
		ctx, cancel := context.WithCancel(t.Context())
		r, w := io.Pipe()
		var errOut bytes.Buffer
		exit := make(chan int, 1)
		go func() {
			exit <- Run(ctx, []string{"serve", "--listen", listen, "--route", route}, w, &errOut)
			_ = w.Close()
		}()
		first, _ := bufio.NewReader(r).ReadString('\n')
		cancel()
		_, _ = io.Copy(io.Discard, r)
		if code := <-exit; code != 0 || !strings.HasPrefix(first, "listening on ") || !strings.HasSuffix(errOut.String(), want) || (want == "") != (errOut.Len() == 0) {
			t.Errorf("%s: exit %d, %q, %q", listen, code, first, errOut.String())
		}
	}
}
