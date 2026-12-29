// SPDX-License-Identifier: MIT

package cmd

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/server"

	"github.com/otfabric/adsctl/internal/errs"
)

func TestFileFind(t *testing.T) {
	t.Parallel()
	d := newFileDevice(t, server.FileOptions{})
	deep := filepath.Join(d.dir, "Boot", "deep")
	long := filepath.Join(append([]string{d.dir, "long"}, slices.Repeat([]string{strings.Repeat("d", 62)}, 4)...)...)
	if err := errors.Join(os.MkdirAll(filepath.Join(deep, "z"), 0o700), os.MkdirAll(long, 0o700)); err != nil {
		t.Fatal(err)
	}
	d.put("Boot/deep/z/last", "123")
	d.put("Boot/a", "1")
	ask := func(conn []string, code int, args ...string) (string, foundFiles) {
		t.Helper()
		got, out, errOut := run(t, slices.Concat([]string{"file", "find", "--format=json"}, args, conn)...)
		var doc struct{ Result foundFiles }
		if err := json.Unmarshal([]byte(out), &doc); err != nil || got != code || doc.Result.Complete != (code == 0) || doc.Result.Complete != (len(doc.Result.Incomplete) == 0) {
			t.Fatalf("%q: exit %d, %v, %s\n%s", args, got, err, errOut, out)
		}
		var all []string
		for _, f := range doc.Result.Files {
			all = append(all, f.Path)
		}
		slices.Sort(all)
		return strings.Join(all, " "), doc.Result
	}
	for _, c := range []struct {
		want string
		args []string
	}{
		{`Boot Boot\a Boot\deep Boot\deep\z Boot\deep\z\last`, []string{"Boot"}},
		{`Boot/deep/z Boot/deep/z/last`, []string{"Boot/deep/"}},
		{`Boot Boot\a Boot\deep`, []string{"Boot", "--max-depth", "1"}},
		{"Boot", []string{"Boot", "--max-depth", "0"}},
		{`Boot\a`, []string{`Boot\a`}},
		{`Boot Boot\a Boot\deep Boot\deep\z Boot\deep\z\last`, []string{"Boot", "--max-entries", "5"}},
	} {
		if got, _ := ask(d.conn, 0, c.args...); got != c.want {
			t.Errorf("%q: %s", c.args, got)
		}
	}
	if got, r := ask(d.conn, errs.ExitPartial, "long"); strings.Count(got, " ") != 4 || len(r.Incomplete) != 1 || r.Incomplete[0].Error.Code != "path" {
		t.Errorf("%s, %+v", got, r.Incomplete)
	}
	// The limit is reached in Boot, or below it: what was not listed is named.
	if got, r := ask(d.conn, errs.ExitPartial, "Boot", "--max-entries", "2"); strings.Count(got, " ") != 1 || r.Incomplete[0].Path != "Boot" || r.Incomplete[0].Error.Code != "limit" {
		t.Errorf("%s, %+v", got, r.Incomplete)
	}
	many := filepath.Join(d.dir, "many")
	for i := range 12 {
		if err := os.MkdirAll(filepath.Join(many, strconv.Itoa(i), "x"), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	args := []string{"many", "--max-entries", "13"}
	if got, r := ask(d.conn, errs.ExitPartial, args...); strings.Count(got, " ") != 12 || len(r.Incomplete) != 12 || r.Incomplete[0].Error.Code != "limit" || r.Incomplete[11].Error.Code != "stopped" {
		t.Errorf("%s, %+v", got, r.Incomplete)
	}
	if code, out, errOut := run(t, slices.Concat([]string{"file", "find"}, args, d.conn)...); code != errs.ExitPartial || strings.Count(out, "\n") != 14 || strings.Count(errOut, "warning: incomplete: ") != 11 || !strings.Contains(errOut, "2 more directories") {
		t.Errorf("exit %d, %s\n%s", code, out, errOut)
	}
	// Each entry takes a request, and so does the end of a list: Boot, a, deep, the end, and then what is in deep.
	quick := []string{"--timeout", "300ms"}
	if got, r := ask(append(quick, to(newTap(t, d.conn[1], dropNth(adscodec.GroupFileFind, 7)).address)...), errs.ExitPartial, "Boot"); got != `Boot Boot\a Boot\deep` || r.Incomplete[0].Path != `Boot\deep` || r.Incomplete[0].Error.Kind != errs.Timeout {
		t.Errorf("%s, %+v", got, r.Incomplete)
	}
	refuse := from(7, swap(adscodec.GroupFileFind, 0x7777), adscodec.GroupFileFind)
	if got, r := ask(to(newTap(t, d.conn[1], refuse).address), errs.ExitPartial, "Boot"); got != `Boot Boot\a Boot\deep` || r.Incomplete[0].Error.ADSError == nil {
		t.Errorf("%s, %+v", got, r.Incomplete)
	}
	// Two answers of entries and those for . and .. are over the bound: what is below is not asked.
	if got, r := ask(d.conn, errs.ExitPartial, "Boot", "--max-bytes", "1000"); got != `Boot Boot\a Boot\deep` || len(r.Incomplete) != 1 || r.Incomplete[0].Path != `Boot\deep` || !strings.Contains(r.Incomplete[0].Error.Message, "--max-bytes was reached") {
		t.Errorf("%s, %+v", got, r.Incomplete)
	}
	// A separator at the end asks for the content, and changes nothing about what exists.
	for _, c := range [][]string{{`Boot\deep\`, "--max-depth", "0"}, {`\`, "--max-depth", "0"}, {`Boot\deep\z\`, "--max-depth", "0"}} {
		if got, _ := ask(d.conn, 0, c...); got != "" {
			t.Errorf("%q: %s", c, got)
		}
	}
	if got, _ := ask(d.conn, 0, `Boot\.\`, "--max-depth", "1"); got != `Boot\.\a Boot\.\deep` {
		t.Error(got)
	}
	if err := os.MkdirAll(filepath.Join(d.dir, "empty"), 0o700); err != nil {
		t.Fatal(err)
	}
	for _, empty := range []string{`empty\`, `empty\.\`} {
		if got, _ := ask(d.conn, 0, empty); got != "" {
			t.Error(empty, got)
		}
	}
	for _, depth := range []string{"0", "1", "64"} {
		tried{6, "file", []string{"file", "find", `nothing\`, "--max-depth", depth}}.run(t, d.conn)
		tried{6, "file", []string{"file", "find", `Boot\nothing\\`, "--max-depth", depth}}.run(t, d.conn)
		tried{6, "no directory", []string{"file", "find", `nothing\.\`, "--max-depth", depth}}.run(t, d.conn)
		tried{3, "is a file", []string{"file", "find", `Boot\a\`, "--max-depth", depth}}.run(t, d.conn)
	}
	// What came before a list failed counts too: of the first directory in many, the device gives
	// one entry and refuses the next. Until then it sent two answers for many, 13 for what is in
	// it, and two for that directory.
	const answers = 2 + 13 + 2
	for size, spaces := range map[int]int{answers * adscodec.FileEntryLen: 12, answers*adscodec.FileEntryLen + 1: 13} {
		n := 0
		refused := newTap(t, d.conn[1], func(b []byte) []byte {
			if bytes.Contains(b, le(adscodec.GroupFileFind)) {
				if n++; n == answers {
					return bytes.ReplaceAll(b, le(adscodec.GroupFileFind), le(0x7777))
				}
			}
			return b
		})
		got, r := ask(to(refused.address), errs.ExitPartial, "many", "--max-bytes", strconv.Itoa(size))
		if strings.Count(got, " ") != spaces || len(r.Incomplete) != 12 || !slices.ContainsFunc(r.Incomplete, func(d notListed) bool { return d.Error.ADSError != nil }) {
			t.Errorf("%d bytes: %s, %+v", size, got, r.Incomplete)
		}
	}
	far := filepath.Join(append([]string{d.dir, "far"}, slices.Repeat([]string{"d"}, maxDepth+2)...)...)
	if err := os.MkdirAll(far, 0o700); err != nil {
		t.Fatal(err)
	}
	if got, r := ask(d.conn, errs.ExitPartial, "far"); strings.Count(got, " ") != maxDepth || len(r.Incomplete) != 1 || r.Incomplete[0].Error.Code != "depth" {
		t.Errorf("%s, %+v", got, r.Incomplete)
	}
	if got, _ := ask(d.conn, 0, "far", "--max-depth", "100"); strings.Count(got, " ") != maxDepth+2 {
		t.Error(got)
	}
	for _, s := range []tried{
		{2, "want 1 to 1073741824", []string{"file", "find", "Boot", "--max-bytes", "0"}},
		{0, "Boot\\a", []string{"file", "find", "Boot"}},
		{3, "* or ?", []string{"file", "find", "*"}},
		{2, "want 1 to 1000000", []string{"file", "find", "Boot", "--max-entries", "0"}},
		{6, "file", []string{"file", "find", "nothing"}},
	} {
		s.run(t, d.conn)
	}
	tried{5, "timeout", []string{"file", "find", `Boot\`}}.run(t, append(quick, to(newTap(t, d.conn[1], dropNth(adscodec.GroupFileFind, 1)).address)...))
	var errOut bytes.Buffer
	if code := Run(t.Context(), append([]string{"file", "find", "Boot"}, d.conn...), failingWriter{}, &errOut); code != errs.ExitInternal {
		t.Errorf("exit %d, %s", code, &errOut)
	}
}

func TestNoEntry(t *testing.T) {
	for path, want := range map[string]bool{
		"": true, "C:": true, `C:\\`: true, `\\server\share`: true, `\\server`: true, `C:\a\..`: true, ".": true, "/": true,
		`C:\a`: false, `\\server\share\a`: false, `%TC_BOOTPRJPATH%`: false, "/usr": false, `\a`: false, `\a\b`: false,
	} {
		if noEntry(path) != want {
			t.Errorf("%q: %v", path, !want)
		}
	}
}
