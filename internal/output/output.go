// SPDX-License-Identifier: MIT

// Package output writes results as text or JSON (docs/json-output.md).
package output

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strconv"
	"strings"
	"text/tabwriter"
	"unicode"
)

// SchemaVersion is the version of the JSON documents.
const SchemaVersion = "1.0"

// Result writes one result: text, or an indented document with the command.
func Result(w io.Writer, asJSON bool, command, text string, result any) error {
	if !asJSON {
		_, err := io.WriteString(w, strings.TrimSuffix(text, "\n")+"\n")
		return err
	}
	return document(w, "  ", struct {
		SchemaVersion string `json:"schemaVersion"`
		Command       string `json:"command"`
		Result        any    `json:"result"`
	}{SchemaVersion, command, result})
}

// Record writes one record of a stream: a line of text, or a JSON document on
// one line.
func Record(w io.Writer, asJSON bool, typ, text string, record any) error {
	if !asJSON {
		_, err := io.WriteString(w, text+"\n")
		return err
	}
	return document(w, "", struct {
		SchemaVersion string `json:"schemaVersion"`
		Type          string `json:"type"`
		Record        any    `json:"record"`
	}{SchemaVersion, typ, record})
}

// Error writes the document of a failure. In a stream it takes one line.
func Error(w io.Writer, stream bool, e any) error {
	indent := "  "
	if stream {
		indent = ""
	}
	return document(w, indent, struct {
		SchemaVersion string `json:"schemaVersion"`
		Error         any    `json:"error"`
	}{SchemaVersion, e})
}

func document(w io.Writer, indent string, v any) error {
	var b bytes.Buffer
	enc := json.NewEncoder(&b)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", indent)
	if err := enc.Encode(v); err != nil {
		return err
	}
	_, err := w.Write(b.Bytes())
	return err
}

// Table aligns rows in columns.
func Table(rows [][]string) string {
	var b strings.Builder
	w := tabwriter.NewWriter(&b, 0, 0, 2, ' ', 0)
	for _, r := range rows {
		_, _ = fmt.Fprintln(w, strings.Join(r, "\t"))
	}
	_ = w.Flush()
	lines := strings.Split(b.String(), "\n")
	for i := range lines {
		lines[i] = strings.TrimRight(lines[i], " ")
	}
	return strings.Join(lines, "\n")
}

// Safe escapes what a device could use to control a terminal.
func Safe(s string) string {
	if strings.IndexFunc(s, func(r rune) bool { return !unicode.IsPrint(r) }) < 0 {
		return s
	}
	q := strconv.Quote(s)
	return q[1 : len(q)-1]
}
