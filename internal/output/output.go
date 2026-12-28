// SPDX-License-Identifier: MIT

// Package output writes results as text or JSON (docs/json-output.md).
package output

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"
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

// ErrTooLong reports a result that was not written because of its length.
var ErrTooLong = errors.New("the output is too long")

// ResultWithin is [Result] for a result that a device can make long. It writes
// nothing when that takes more than limit bytes.
func ResultWithin(w io.Writer, asJSON bool, command, text string, result any, limit int) error {
	size := len(text) + 1
	if asJSON {
		var b bytes.Buffer
		if err := document(&b, "", result); err != nil {
			return err
		}
		size = indented(b.Bytes(), 1) + len(command) + 100 // what is around the result takes less
	}
	if size > limit {
		return ErrTooLong
	}
	return Result(w, asJSON, command, text, result)
}

// indented returns the length that a compact document has when it is
// indented by two spaces, from a depth on. Each value then has a line of its own.
func indented(b []byte, depth int) int {
	n, quoted := len(b), false
	for i := 0; i < len(b); i++ {
		switch c := b[i]; {
		case quoted && c == '\\':
			i++
		case c == '"':
			quoted = !quoted
		case quoted:
		case c == ':':
			n++
		case c == ',':
			n += 1 + 2*depth
		case (c == '{' || c == '[') && (b[i+1] == '}' || b[i+1] == ']'):
			i++ // it stays on the line
		case c == '{' || c == '[':
			depth++
			n += 1 + 2*depth
		case c == '}' || c == ']':
			depth--
			n += 1 + 2*depth
		}
	}
	return n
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

// MaxColumn is how far [Table] aligns a column, in characters. One long text of
// a device must not add spaces to every other row.
const MaxColumn = 60

// Table aligns rows in columns. A cell of more than [MaxColumn] characters is
// complete, and moves the rest of its row.
func Table(rows [][]string) string {
	var widths []int
	for _, r := range rows {
		for i, cell := range r {
			if i == len(widths) {
				widths = append(widths, 0)
			}
			widths[i] = max(widths[i], min(utf8.RuneCountInString(cell), MaxColumn))
		}
	}
	var b strings.Builder
	for _, r := range rows {
		for len(r) > 0 && r[len(r)-1] == "" {
			r = r[:len(r)-1]
		}
		for i, cell := range r {
			b.WriteString(cell)
			if i < len(r)-1 {
				b.WriteString(strings.Repeat(" ", max(widths[i]-utf8.RuneCountInString(cell), 0)+2))
			}
		}
		b.WriteByte('\n')
	}
	return b.String()
}

// Safe escapes what a device could use to control a terminal: control characters, those
// that change the direction of a text or have no width, and every byte that is no UTF-8,
// which a terminal with another character set could take for one of them.
func Safe(s string) string {
	if utf8.ValidString(s) && strings.IndexFunc(s, func(r rune) bool { return !unicode.IsPrint(r) }) < 0 {
		return s
	}
	q := strconv.Quote(s)
	return q[1 : len(q)-1]
}
