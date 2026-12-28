// SPDX-License-Identifier: MIT

package cmd

import (
	"os"
	"regexp"
	"strings"
	"testing"

	"github.com/spf13/cobra"
)

// TestCommandsShown compares the table "Where each command is shown" of
// docs/commands.md with the command tree: every command that does something has
// a row, every link of a row leads to a heading, and one of the linked sections
// has an example of the command, with --yes when the command takes it.
func TestCommandsShown(t *testing.T) {
	data, err := os.ReadFile("../docs/commands.md")
	if err != nil {
		t.Fatal(err)
	}
	const title = "Where each command is shown"
	var (
		heading  = regexp.MustCompile(`^#{2,3} (.+)$`)
		row      = regexp.MustCompile("^\\| `([^`]+)` \\|(.*)$")
		link     = regexp.MustCompile(`\]\(#([^)]+)\)`)
		noAnchor = regexp.MustCompile(`[^a-z0-9 _-]`)
	)
	sections := map[string]string{} // by anchor: the text below a heading
	rows := map[string][]string{}   // by command: the anchors of its row
	current, fenced := "", false
	for line := range strings.SplitSeq(string(data), "\n") {
		if strings.HasPrefix(line, "```") {
			fenced = !fenced
		}
		if m := heading.FindStringSubmatch(line); m != nil && !fenced {
			current = strings.ReplaceAll(noAnchor.ReplaceAllString(strings.ToLower(m[1]), ""), " ", "-")
			continue
		}
		sections[current] += line + "\n"
		if m := row.FindStringSubmatch(line); m != nil && current == strings.ReplaceAll(strings.ToLower(title), " ", "-") {
			for _, l := range link.FindAllStringSubmatch(m[2], -1) {
				rows[m[1]] = append(rows[m[1]], l[1])
			}
		}
	}
	if len(rows) == 0 {
		t.Fatalf("docs/commands.md has no table %q", title)
	}

	root := newRootCmd()
	root.InitDefaultCompletionCmd()
	seen := map[string]bool{}
	var walk func(c *cobra.Command)
	walk = func(c *cobra.Command) {
		path := strings.TrimPrefix(c.CommandPath(), root.Name()+" ")
		if c.Name() == "completion" { // one row for its shells
			seen[path] = true
			checkShown(t, path, false, rows[path], sections)
			return
		}
		// A group only names its commands, and has no flags of its own.
		if c != root && !c.Hidden && (!c.HasSubCommands() || c.LocalFlags().HasFlags()) {
			seen[path] = true
			checkShown(t, path, c.Flags().Lookup("yes") != nil, rows[path], sections)
		}
		for _, s := range c.Commands() {
			walk(s)
		}
	}
	walk(root)
	for name := range rows {
		if !seen[name] {
			t.Errorf("the table names %q, which is no command", name)
		}
	}
}

func checkShown(t *testing.T, path string, yes bool, anchors []string, sections map[string]string) {
	t.Helper()
	if len(anchors) == 0 {
		t.Errorf("%s: no row in the table of docs/commands.md", path)
		return
	}
	example := regexp.MustCompile("adsctl " + regexp.QuoteMeta(path) + "\\b[^`\n]*")
	shown := false
	for _, a := range anchors {
		text, ok := sections[a]
		if !ok {
			t.Errorf("%s: the table links to #%s, which is no heading", path, a)
			continue
		}
		for _, e := range example.FindAllString(text, -1) {
			if !yes || strings.Contains(e, "--yes") {
				shown = true
			}
		}
	}
	if !shown && yes {
		t.Errorf("%s: no linked section has an example with --yes", path)
	} else if !shown {
		t.Errorf("%s: no linked section has an example", path)
	}
}
