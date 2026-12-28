// SPDX-License-Identifier: MIT

package cmd

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"unicode/utf16"

	"github.com/spf13/cobra"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/ams"
	"github.com/otfabric/go-ads/client"

	"github.com/otfabric/adsctl/internal/errs"
	"github.com/otfabric/adsctl/internal/output"
)

// The first lines of the two forms of a file of the registry editor. In REGEDIT4 the bytes of
// a text are those of the code page, as they come over ADS. In the other they are UTF-16.
const (
	regANSI = "REGEDIT4"
	regWide = "Windows Registry Editor Version 5.00"

	maxRegFile = 16 << 20
)

var rootNames = [...]string{"HKEY_LOCAL_MACHINE", "HKEY_CURRENT_USER", "HKEY_CLASSES_ROOT"}

// plain reports whether s is printable ASCII. Anything else could end a line of the file, or
// change the terminal that shows it.
func plain(s string) bool {
	return !strings.ContainsFunc(s, func(r rune) bool { return r < 0x20 || r > 0x7E })
}

func regQuote(s string) string {
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`).Replace(s) + `"`
}

// regLine is a value as regedit writes it in a file with the first line regANSI: with long bytes
// on several lines. It is not ok for a text whose bytes are not known to mean the same there.
func regLine(v adscodec.RegistryValue) (line string, ok bool) {
	if _, text := v.Texts(); text && v.Check() != nil {
		return "", false
	}
	name := "@"
	if v.Name != "" {
		name = regQuote(v.Name)
	}
	data, kind := v.Data, fmt.Sprintf("hex(%x)", uint32(v.Type))
	switch v.Type {
	case adscodec.RegistryBinary:
		kind = "hex"
	case adscodec.RegistryDWord:
		if n, ok := v.Uint(); ok {
			return fmt.Sprintf("%s=dword:%08x", name, n), true
		}
	case adscodec.RegistryString:
		text := string(data[:len(data)-1])
		if plain(text) {
			return name + "=" + regQuote(text), true
		}
		// regedit takes the bytes of hex(1) as they are, so as UTF-16, and those of hex(2)
		// and hex(7) as characters of one byte.
		data = nil
		for _, c := range v.Data {
			data = append(data, c, 0)
		}
	}
	var b strings.Builder
	column, _ := b.WriteString(name + "=" + kind + ":")
	for i, c := range data {
		if i > 0 {
			b.WriteByte(',')
			if column++; column >= 77 {
				b.WriteString("\\\n  ")
				column = 2
			}
		}
		_, _ = fmt.Fprintf(&b, "%02x", c)
		column += 2
	}
	return b.String(), true
}

// maxOmissions is how many keys and values that an export leaves out get a warning of their
// own, and maxOmitted how much of the name of a key such a warning has.
const (
	maxOmissions = 10
	maxOmitted   = 200
)

// omissions warns about what an export leaves out: the first ones by name, the others as a
// number, because a device can have any number of them.
type omissions struct {
	a *app
	n int
}

func (o *omissions) add(format string, args ...any) {
	if o.n++; o.n <= maxOmissions {
		o.a.warn(format, args...)
	}
}

// rest tells how many had no warning of their own.
func (o *omissions) rest() {
	if o.n > maxOmissions {
		o.a.warn("left out %d more keys and values", o.n-maxOmissions)
	}
}

// keyEnd returns the end of a long key, which is where its own name is.
func keyEnd(key string) string {
	if len(key) <= maxOmitted {
		return key
	}
	return "..." + key[len(key)-maxOmitted:]
}

// exportValues writes a key with its values, and returns those that can be in a file.
func (o *omissions) exportValues(text *strings.Builder, key string, values []adscodec.RegistryValue) []registryValue {
	_, _ = fmt.Fprintf(text, "\n[%s]\n", key)
	written := []registryValue{}
	for _, v := range values {
		if line, ok := regLine(v); !plain(v.Name) {
			o.add("left out the value %q of %s: its name is not printable ASCII", v.Name, keyEnd(key))
		} else if !ok {
			o.add("left out the value %q of %s: its text is not ASCII, or has no end", v.Name, keyEnd(key))
		} else {
			text.WriteString(line + "\n")
			written = append(written, newRegistryValue(v))
		}
	}
	return written
}

type registryKeyValues struct {
	Key    string          `json:"key"`
	Values []registryValue `json:"values"`
}

func newRegistryExportCmd(a *app) *cobra.Command {
	return a.asks(&cobra.Command{
		Use:   "export <key>",
		Short: "Print a key with everything below it, as a .reg file (experimental)",
		Long: `Print a key with all its values and keys, in the form of the registry editor of Windows
with the first line REGEDIT4. adsctl registry import reads it, and so does Windows.

Each key and value takes a request, so this is no snapshot. A key or value whose name is not
printable ASCII is left out, and so is a text that is not ASCII, because how the device encodes
it is not known: a warning names each of the first ten, and the exit code is 7.`,
		Example: `  adsctl registry export 'HKLM\SOFTWARE\Beckhoff\TwinCAT3' -H 192.0.2.10 -t 192.0.2.10.1.1 > twincat3.reg`,
		Args:    cobra.ExactArgs(1),
	}, atRegistry, func(args []string) (asked, error) {
		root, key, err := registryKey(args[0])
		return func(ctx context.Context, c *client.Client, id ams.NetID) (string, any, error) {
			r := c.SystemService(id).Registry()
			var text strings.Builder
			text.WriteString(regANSI + "\n")
			all := []registryKeyValues{}
			left := omissions{a: a}
			defer left.rest()
			// The keys that are still to be read wait with their whole path. A device can
			// name many below a long one, so they count for the limit as the text does.
			waiting, queued := []string{}, 0
			queue := func(at string, names []string) error {
				for _, name := range slices.Backward(names) { // so that the first one is next
					if next := strings.TrimPrefix(at+`\`+name, `\`); !plain(name) {
						left.add("left out the key %q: its name is not printable ASCII", keyEnd(rootNames[root]+`\`+next))
					} else if queued += len(next) + 16; queued > maxRegFile {
						return errs.New(errs.Unsupported, "limit", "more than %d MiB of names of keys: export the keys below it one by one", maxRegFile>>20)
					} else {
						waiting = append(waiting, next)
					}
				}
				return nil
			}
			_ = queue("", []string{key}) // one name is within the limit
			for len(waiting) > 0 {
				at := waiting[len(waiting)-1]
				waiting, queued = waiting[:len(waiting)-1], queued-len(at)-16
				full := strings.TrimSuffix(rootNames[root]+`\`+at, `\`)
				values, err := r.Values(ctx, root, at)
				if err != nil {
					return "", nil, err
				}
				keys, err := r.Keys(ctx, root, at)
				if err != nil {
					return "", nil, err
				}
				all = append(all, registryKeyValues{full, left.exportValues(&text, full, values)})
				if text.Len() > maxRegFile {
					return "", nil, errs.New(errs.Unsupported, "limit", "more than %d MiB: export the keys below it one by one", maxRegFile>>20)
				}
				if err := queue(at, keys); err != nil {
					return "", nil, err
				}
			}
			var partial error
			if left.n > 0 {
				partial = errs.ErrPartial
			}
			return strings.TrimSuffix(text.String(), "\n"), struct {
				Keys     []registryKeyValues `json:"keys"`
				Complete bool                `json:"complete"`
			}{all, partial == nil}, partial
		}, err
	})
}

// regChange is a line of a file: a value to write, or a key to delete.
type regChange struct {
	line   int
	key    string // as the file has it
	root   adscodec.RegistryRoot
	path   string
	value  adscodec.RegistryValue
	remove bool
}

// regText returns the text of a file, which regedit writes in UTF-16.
func regText(b []byte) (string, error) {
	if !bytes.HasPrefix(b, []byte{0xFF, 0xFE}) {
		return string(bytes.TrimPrefix(b, []byte("\uFEFF"))), nil
	}
	if len(b)%2 != 0 {
		return "", errs.Invalid("the file is cut off: UTF-16 with %d bytes", len(b))
	}
	return wideText(b[2:]), nil
}

func wideText(b []byte) string {
	units := make([]uint16, len(b)/2)
	for i := range units {
		units[i] = binary.LittleEndian.Uint16(b[2*i:])
	}
	return string(utf16.Decode(units))
}

// regScanner goes through the text of a file.
type regScanner struct {
	rest string
	line int
	crlf bool // as regedit ends lines
}

// skip drops n bytes, and returns them.
func (s *regScanner) skip(n int) string {
	got := s.rest[:n]
	s.rest, s.line = s.rest[n:], s.line+strings.Count(got, "\n")
	return got
}

// blank drops spaces, and with lines also the ends of lines and comments.
func (s *regScanner) blank(lines bool) {
	for {
		space := " \t\r"
		if lines {
			space += "\n"
		}
		s.skip(len(s.rest) - len(strings.TrimLeft(s.rest, space)))
		if !lines || !strings.HasPrefix(s.rest, ";") {
			return
		}
		s.toEnd()
	}
}

// toEnd returns what is left of the line.
func (s *regScanner) toEnd() string {
	line, _, _ := strings.Cut(s.rest, "\n")
	return strings.TrimSpace(s.skip(len(line)))
}

// quoted returns a text in quotes. It can have ends of lines: regedit writes them, each with
// one more carriage return, and leaves such a value out when it reads the file.
func (s *regScanner) quoted() (string, error) {
	if !strings.HasPrefix(s.rest, `"`) {
		return "", fmt.Errorf("%.50q: want a text in quotes", s.toEnd())
	}
	var b strings.Builder
	for i := 1; i < len(s.rest); i++ {
		switch {
		case s.rest[i] == '"':
			s.skip(i + 1)
			if s.crlf {
				return strings.ReplaceAll(b.String(), "\r\n", "\n"), nil
			}
			return b.String(), nil
		case s.rest[i] == '\\' && i+1 < len(s.rest):
			i++
		}
		b.WriteByte(s.rest[i])
	}
	return "", fmt.Errorf("the text %.50q has no end", s.rest)
}

// parseReg returns the changes of a file in their order, and its keys without values.
func parseReg(b []byte) (all []regChange, empty []string, err error) {
	text, err := regText(b)
	if err != nil {
		return nil, nil, err
	}
	s := &regScanner{rest: text, line: 1}
	first := s.toEnd()
	s.crlf = strings.HasPrefix(text, first+"\r\n")
	if first != regANSI && first != regWide {
		return nil, nil, errs.Invalid("the first line is %.50q: want %q or %q", first, regWide, regANSI)
	}
	var at *regChange   // the last key
	var valued []string // keys with a value, in small letters
	counted := false    // the last key is one of them
	for {
		if s.blank(true); s.rest == "" {
			break
		}
		next := regChange{line: s.line}
		if s.rest[0] == '[' {
			if err = next.parseKey(s.toEnd()); err == nil {
				if at, counted = &next, false; next.remove {
					all = append(all, next)
				} else {
					empty = append(empty, next.key)
				}
			}
		} else if err = next.parseValue(s, at, first == regWide); err == nil {
			if all = append(all, next); !counted {
				valued, counted = append(valued, strings.ToLower(at.key)), true
			}
		}
		if err != nil {
			return nil, nil, errs.Invalid("line %d: %w", next.line, err)
		}
	}
	// A key is made with the first value in it or below it. Each key is looked up in the
	// sorted ones with a value, so that the work does not grow with the square of the file.
	slices.Sort(valued)
	made := func(k string) bool {
		k = strings.ToLower(k)
		if _, found := slices.BinarySearch(valued, k); found {
			return true
		}
		i, _ := slices.BinarySearch(valued, k+`\`)
		return i < len(valued) && strings.HasPrefix(valued[i], k+`\`)
	}
	return all, slices.DeleteFunc(empty, made), nil
}

func (c *regChange) parseKey(line string) (err error) {
	key, ok := strings.CutSuffix(line[1:], "]")
	if !ok {
		return fmt.Errorf("%.50q has no end", line)
	}
	c.key, c.remove = strings.CutPrefix(key, "-")
	if c.root, c.path, err = registryKey(c.key); err != nil {
		return err
	}
	if first, below, _ := strings.Cut(c.path, `\`); c.remove && (strings.TrimSpace(first) == "" || strings.TrimSpace(below) == "") {
		return fmt.Errorf("%s is too near the root to be deleted", c.key)
	}
	return nil
}

func (c *regChange) parseValue(s *regScanner, at *regChange, wide bool) (err error) {
	switch {
	case at == nil || at.remove:
		return errors.New("a value without a key")
	case at.path == "":
		return errors.New("a value needs a key below the root")
	}
	c.key, c.root, c.path = at.key, at.root, at.path
	if strings.HasPrefix(s.rest, "@") {
		s.skip(1)
	} else if c.value.Name, err = s.quoted(); err != nil {
		return err
	}
	if s.blank(false); !strings.HasPrefix(s.rest, "=") {
		return fmt.Errorf("%.50q behind the name: want = and a value", s.toEnd())
	}
	s.skip(1)
	s.blank(false)
	if strings.HasPrefix(s.rest, `"`) {
		text, err := s.quoted()
		if err != nil {
			return err
		}
		if more := s.toEnd(); more != "" {
			return fmt.Errorf("%.50q behind the text", more)
		}
		c.value.Type, c.value.Data = adscodec.RegistryString, append([]byte(text), 0)
	} else {
		line := s.toEnd()
		if strings.HasSuffix(line, `\`) { // hex goes on in the next line
			var whole strings.Builder
			for ; strings.HasSuffix(line, `\`) && s.rest != ""; line = s.toEnd() {
				whole.WriteString(line[:len(line)-1])
				s.skip(1)
			}
			whole.WriteString(line)
			line = whole.String()
		}
		if err := parseRegData(&c.value, line, wide); err != nil {
			return err
		}
	}
	if err := c.value.Check(); err != nil {
		if _, text := c.value.Texts(); text {
			return errors.New("the value is no ASCII text with an end: how a device encodes others is not known")
		}
		return err
	}
	_, err = adscodec.AppendRegistryName(nil, c.value.Name)
	return err
}

// parseRegData reads a value that is no text in quotes.
func parseRegData(v *adscodec.RegistryValue, line string, wide bool) (err error) {
	kind, data, _ := strings.Cut(line, ":")
	switch {
	case line == "-":
		return errors.New("one value cannot be deleted over ADS, only its key")
	case kind == "dword":
		var n uint64
		n, err = strconv.ParseUint(data, 16, 32)
		v.Type, v.Data = adscodec.RegistryDWord, binary.LittleEndian.AppendUint32(nil, uint32(n))
		return err
	case kind == "hex":
		v.Type = adscodec.RegistryBinary
	case strings.HasPrefix(kind, "hex(") && strings.HasSuffix(kind, ")"):
		n, err := strconv.ParseUint(kind[4:len(kind)-1], 16, 32)
		if err != nil {
			return err
		}
		v.Type = adscodec.RegistryType(n)
	default:
		return fmt.Errorf("%.50q: a value of this form is not known", line)
	}
	if v.Data, err = hex.DecodeString(strings.NewReplacer(",", "", " ", "", "\t", "").Replace(data)); err == nil && (wide || v.Type == adscodec.RegistryString) {
		v.Data = narrow(v.Type, v.Data)
	}
	return err
}

// narrow returns the bytes of a text in UTF-16 as they are sent over ADS. Files of adstool say
// that they have UTF-16 and do not: their texts end with half as many zero bytes.
func narrow(t adscodec.RegistryType, b []byte) []byte {
	end := []byte{0, 0}
	switch t {
	case adscodec.RegistryString, adscodec.RegistryExpandString:
	case adscodec.RegistryMultiString:
		if len(b) > 2 {
			end = []byte{0, 0, 0, 0}
		}
	default:
		return b
	}
	if len(b)%2 != 0 || !bytes.HasSuffix(b, end) {
		return b
	}
	return []byte(wideText(b))
}

// importedValue is a change of registry import.
type importedValue struct {
	Line    int         `json:"line"`
	Key     string      `json:"key"`
	Name    *string     `json:"name,omitempty"` // not for a key that is deleted
	Outcome string      `json:"outcome"`
	Error   *errs.Error `json:"error,omitempty"`
}

func newRegistryImportCmd(a *app) *cobra.Command {
	var remove bool
	cmd := a.changes(&cobra.Command{
		Use:   "import <file>",
		Short: "Write the values of a .reg file (experimental)",
		Long: `Write the values of a file of the registry editor of Windows, or of stdin with -. The whole
file is checked before anything is sent. Then each value is one request, in the order of the
file. adsctl stops at the first one that is not accepted: the others are not_sent, and
nothing is undone. A file can also delete keys with everything below them, which needs
--delete-keys.

ADS has no request to make a key without values, or to delete one value. For the first there
is a warning, and a file with the second is refused. So is one with a text that is not ASCII,
because how the device encodes it is not known.

A file of adstool has the bytes of each dword the other way round: do not import it.`,
		Example: `  adsctl registry import line4.reg --yes -H 192.0.2.10 -t 192.0.2.10.1.1`,
		Args:    cobra.ExactArgs(1),
	}, atRegistry, func(args []string) (asked, error) {
		b, err := a.readLocal(args[0], maxRegFile)
		if err != nil {
			return nil, err
		}
		all, empty, err := parseReg(b)
		if err != nil {
			return nil, err
		}
		if len(all) == 0 {
			return nil, errs.Invalid("the file has no values")
		}
		for _, c := range all {
			if c.remove && !remove {
				return nil, errs.New(errs.Usage, "usage", "line %d deletes %s with everything below it: add --delete-keys to agree", c.line, output.Safe(c.key))
			}
		}
		for _, key := range empty {
			a.warn("%s has no values, and is not made", output.Safe(key))
		}
		return func(ctx context.Context, c *client.Client, id ams.NetID) (string, any, error) {
			return a.importRegistry(ctx, c.SystemService(id).Registry(), all, empty)
		}, nil
	})
	cmd.Flags().BoolVar(&remove, "delete-keys", false, "Agree to the keys that the file deletes")
	return cmd
}

func (a *app) importRegistry(ctx context.Context, r *client.Registry, all []regChange, empty []string) (string, any, error) {
	done, failed := 0, error(nil)
	items := make([]importedValue, len(all))
	for i, c := range all {
		items[i] = importedValue{Line: c.line, Key: c.key, Outcome: errs.NotSent}
		if !c.remove {
			items[i].Name = &c.value.Name
		}
		if failed != nil {
			continue
		}
		if c.remove {
			failed = r.DeleteKey(ctx, client.DeleteKey{Root: c.root, Key: c.path, Confirm: true})
		} else {
			failed = r.SetValue(ctx, c.root, c.path, c.value)
		}
		if failed == nil {
			items[i].Outcome = errs.Accepted
			done++
			continue
		}
		e := errs.Changed(serviceError(failed, atRegistry))
		items[i].Outcome, items[i].Error = e.Outcome, e
		if done > 0 {
			a.warn("line %d, %s: %s: %s", c.line, output.Safe(c.key), e.Outcome, output.Safe(e.Message))
		}
	}
	if done == 0 {
		return "", nil, failed
	}
	if failed != nil {
		failed = errs.ErrPartial
	}
	return fmt.Sprintf("%d of %d changes accepted", done, len(all)), struct {
		Changes  []importedValue `json:"changes"`
		Accepted int             `json:"accepted"`
		Empty    []string        `json:"notMade"`
	}{items, done, append([]string{}, empty...)}, failed
}

// readLocal reads a whole local file, or stdin for -.
func (a *app) readLocal(name string, limit int) ([]byte, error) {
	f, err := a.source(name)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	b, err := io.ReadAll(io.LimitReader(f, int64(limit)+1))
	if err == nil && len(b) > limit {
		err = errs.Invalid("%s has more than %d bytes", name, limit)
	}
	return b, err
}
