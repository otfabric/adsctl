// SPDX-License-Identifier: MIT

package e2e

import (
	"os"
	"os/exec"
	"strings"
	"testing"
)

// THIRD_PARTY_NOTICES.md lists every module that is in the binary, with the
// version that is in it, and no module that the build does not know.
func TestNotices(t *testing.T) {
	text, err := os.ReadFile("../THIRD_PARTY_NOTICES.md")
	if err != nil {
		t.Fatal(err)
	}
	listed := map[string]string{}
	for line := range strings.Lines(string(text)) {
		cells := strings.Split(line, "|")
		if len(cells) < 4 || !strings.HasPrefix(strings.TrimSpace(cells[1]), "`") {
			continue
		}
		listed[strings.Trim(strings.TrimSpace(cells[1]), "`")] = strings.TrimSpace(cells[2])
	}
	if len(listed) == 0 {
		t.Fatal("no module in the table")
	}
	modules := func(args ...string) map[string]string {
		t.Helper()
		out, err := exec.Command("go", args...).Output()
		if err != nil {
			t.Fatalf("go %v: %v", args, err)
		}
		found := map[string]string{}
		for line := range strings.Lines(string(out)) {
			// "dep module version sum" of a binary, or "module version" of a list.
			f := strings.Fields(line)
			if args[0] == "version" && len(f) >= 3 && f[0] == "dep" {
				found[f[1]] = f[2]
			} else if args[0] == "list" && len(f) == 2 {
				found[f[0]] = f[1]
			}
		}
		return found
	}
	inBinary := modules("version", "-m", bin)
	if len(inBinary) == 0 {
		t.Fatal("no module in the binary")
	}
	for module, version := range inBinary {
		if listed[module] != version {
			t.Errorf("%s %s is in the binary, and the notices have %q", module, version, listed[module])
		}
	}
	// A module of another platform, as the one for Windows, is not in this binary.
	known := modules("list", "-m", "all")
	for module, version := range listed {
		if known[module] != version {
			t.Errorf("the notices have %s %s, and the build has %q", module, version, known[module])
		}
	}
}
