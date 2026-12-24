// SPDX-License-Identifier: MIT

package cmd

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
)

type failingWriter struct{}

func (failingWriter) Write([]byte) (int, error) { return 0, errors.New("disk full") }

func TestVersion(t *testing.T) {
	SetBuildMeta("1.2.3", "v1.2.3", "abc", "today")
	t.Cleanup(func() { SetBuildMeta("", "", "", "") })
	var out, errOut bytes.Buffer
	if code := Run([]string{"version"}, &out, &errOut); code != ExitOK || errOut.Len() != 0 {
		t.Fatalf("exit %d, stderr %q", code, &errOut)
	}
	if !strings.HasPrefix(out.String(), "adsctl 1.2.3 (tag v1.2.3, commit abc, ") {
		t.Errorf("version = %q", &out)
	}
	out.Reset()
	if code := Run([]string{"version", "--json"}, &out, &errOut); code != ExitOK {
		t.Fatalf("--json: exit %d", code)
	}
	var doc struct{ Name, Version string }
	if err := json.Unmarshal(out.Bytes(), &doc); err != nil || doc.Name != "adsctl" || doc.Version != "1.2.3" {
		t.Errorf("--json = %q (%v)", &out, err)
	}
}

func TestExitCodes(t *testing.T) {
	for _, args := range [][]string{{"nope"}, {"version", "extra"}, {"version", "--nope"}} {
		var out, errOut bytes.Buffer
		if code := Run(args, &out, &errOut); code != ExitUsage {
			t.Errorf("%v: exit %d, want %d", args, code, ExitUsage)
		}
		if out.Len() != 0 || !strings.HasPrefix(errOut.String(), "error: ") {
			t.Errorf("%v: stdout %q, stderr %q", args, &out, &errOut)
		}
	}
	var errOut bytes.Buffer
	if code := Run([]string{"version"}, failingWriter{}, &errOut); code != ExitInternal {
		t.Errorf("failing stdout: exit %d, want %d", code, ExitInternal)
	}
}

func TestExecute(t *testing.T) {
	args := os.Args
	t.Cleanup(func() { os.Args = args })
	os.Args = []string{"adsctl", "nope"}
	if code := Execute(); code != ExitUsage {
		t.Errorf("exit %d, want %d", code, ExitUsage)
	}
}
