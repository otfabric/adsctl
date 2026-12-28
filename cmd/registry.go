// SPDX-License-Identifier: MIT

package cmd

import (
	"context"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/ams"
	"github.com/otfabric/go-ads/client"

	"github.com/otfabric/adsctl/internal/errs"
	"github.com/otfabric/adsctl/internal/output"
)

const atRegistry = "the registry of Windows at AMS port 10000, the system service of TwinCAT"

func newRegistryCmd(a *app) *cobra.Command {
	cmd := group("registry", "Read and change the registry of Windows on a device (experimental)", `The registry of Windows on a TwinCAT device, through its system service at AMS port 10000.

A key begins with its root: HKLM, HKCU or HKCR, or the long name of one. Put it in quotes,
because a shell changes backslashes. Only printable ASCII can be sent.`, `  adsctl registry list 'HKLM\SOFTWARE\Beckhoff\TwinCAT3'`)
	cmd.AddCommand(newRegistryListCmd(a), newRegistryReadCmd(a), newRegistryWriteCmd(a), newRegistryDeleteCmd(a), newRegistryExportCmd(a), newRegistryImportCmd(a))
	return cmd
}

var registryRoots = map[string]adscodec.RegistryRoot{
	"HKLM": adscodec.RegistryLocalMachine, "HKEY_LOCAL_MACHINE": adscodec.RegistryLocalMachine,
	"HKCU": adscodec.RegistryCurrentUser, "HKEY_CURRENT_USER": adscodec.RegistryCurrentUser,
	"HKCR": adscodec.RegistryClassesRoot, "HKEY_CLASSES_ROOT": adscodec.RegistryClassesRoot,
}

func registryKey(s string) (adscodec.RegistryRoot, string, error) {
	root, key, _ := strings.Cut(s, `\`)
	r, ok := registryRoots[strings.ToUpper(root)]
	if !ok {
		return 0, "", errs.Invalid(`key %q: want one below a root, such as HKLM\SOFTWARE\Beckhoff`, s)
	}
	if _, err := adscodec.AppendRegistryName(nil, key); err != nil {
		return 0, "", errs.Invalid("key %q: %w", s, err)
	}
	return r, key, nil
}

// registryTypes are the names that Windows gives them.
var registryTypes = map[adscodec.RegistryType]string{
	adscodec.RegistryNone: "REG_NONE", adscodec.RegistryString: "REG_SZ", adscodec.RegistryExpandString: "REG_EXPAND_SZ",
	adscodec.RegistryBinary: "REG_BINARY", adscodec.RegistryDWord: "REG_DWORD", adscodec.RegistryMultiString: "REG_MULTI_SZ",
	adscodec.RegistryQWord: "REG_QWORD",
}

type registryValue struct {
	Name  string `json:"name"`
	Type  string `json:"type"`
	Value any    `json:"value,omitempty"`
	Hex   string `json:"hex"`
	text  string
}

func newRegistryValue(v adscodec.RegistryValue) registryValue {
	r := registryValue{Name: v.Name, Type: registryTypes[v.Type], Hex: hex.EncodeToString(v.Data)}
	if r.Type == "" {
		r.Type = strconv.FormatUint(uint64(v.Type), 10)
	}
	r.text = "0x" + r.Hex
	if n, ok := v.Uint(); ok {
		r.Value, r.text = n, fmt.Sprintf("%d (%#x)", n, n)
	}
	if texts, ok := v.Texts(); ok {
		list, quoted := []string{}, []string{}
		for _, t := range texts {
			if adscodec.CheckFilePath(string(t), true) != nil && len(t) > 0 { // how the device encodes it is not known
				return r
			}
			list, quoted = append(list, string(t)), append(quoted, strconv.Quote(string(t)))
		}
		if r.Value, r.text = any(list), strings.Join(quoted, ", "); v.Type != adscodec.RegistryMultiString {
			r.Value = list[0]
		}
	}
	return r
}

func newRegistryListCmd(a *app) *cobra.Command {
	return a.asks(&cobra.Command{
		Use:   "list <key>",
		Short: "List the keys and values below a key (experimental)",
		Long: `List the keys below a key and its values. The name of the default value is empty. A key
that does not exist looks like an empty one: the device gives the same answer. Each entry
takes a request, so the registry can change in between.`,
		Example: `  adsctl registry list 'HKLM\SOFTWARE\Beckhoff\TwinCAT3' -H 192.0.2.10 -t 192.0.2.10.1.1`,
		Args:    cobra.ExactArgs(1),
	}, atRegistry, func(args []string) (asked, error) {
		root, key, err := registryKey(args[0])
		return func(ctx context.Context, c *client.Client, id ams.NetID) (string, any, error) {
			r := c.SystemService(id).Registry()
			keys, err := r.Keys(ctx, root, key)
			if err != nil {
				return "", nil, err
			}
			values, err := r.Values(ctx, root, key)
			shown, rows := []registryValue{}, [][]string{{"NAME", "TYPE", "VALUE"}}
			for _, k := range keys {
				rows = append(rows, []string{output.Safe(k), "key", ""})
			}
			for _, v := range values {
				s := newRegistryValue(v)
				shown = append(shown, s)
				rows = append(rows, []string{strconv.Quote(s.Name), s.Type, s.text})
			}
			return output.Table(rows), struct {
				Keys   []string        `json:"keys"`
				Values []registryValue `json:"values"`
			}{append([]string{}, keys...), shown}, err
		}, err
	})
}

func newRegistryReadCmd(a *app) *cobra.Command {
	return a.asks(&cobra.Command{
		Use:   "read <key> <name>",
		Short: "Read the bytes of one value (experimental)",
		Long: `Read a value by its name, with one request. The device gives its bytes and not its type, so
they are printed as hex: adsctl registry list has the type, and the default value of a key.`,
		Example: `  adsctl registry read 'HKLM\SOFTWARE\Beckhoff\TwinCAT3' InstallDir -H 192.0.2.10 -t 192.0.2.10.1.1`,
		Args:    cobra.ExactArgs(2),
	}, atRegistry, func(args []string) (asked, error) {
		root, key, err := registryKey(args[0])
		if err == nil {
			err = registryName(args[1])
		}
		return func(ctx context.Context, c *client.Client, id ams.NetID) (string, any, error) {
			b, err := c.SystemService(id).Registry().Data(ctx, root, key, args[1])
			return fmt.Sprintf("%q = 0x%x (%d bytes)", args[1], b, len(b)), struct {
				Name string `json:"name"`
				Hex  string `json:"hex"`
			}{args[1], hex.EncodeToString(b)}, err
		}, err
	})
}

func registryName(name string) error {
	if name == "" {
		return errs.Invalid("a value needs a name")
	}
	if _, err := adscodec.AppendRegistryName(nil, name); err != nil {
		return errs.Invalid("name %q: %w", name, err)
	}
	return nil
}

// registryData returns the bytes for the texts of a value.
func registryData(typ string, texts []string) (adscodec.RegistryValue, error) {
	var v adscodec.RegistryValue
	known := false
	for t, name := range registryTypes {
		if strings.EqualFold(typ, name) {
			v.Type, known = t, true
		}
	}
	if !known {
		return v, errs.Invalid("type %q: want REG_SZ, REG_EXPAND_SZ, REG_MULTI_SZ, REG_DWORD, REG_QWORD, REG_BINARY or REG_NONE", typ)
	}
	if v.Type != adscodec.RegistryMultiString && len(texts) != 1 {
		return v, errs.New(errs.Usage, "usage", "%s takes one value", registryTypes[v.Type])
	}
	switch v.Type {
	case adscodec.RegistryDWord, adscodec.RegistryQWord:
		bits := 32
		if v.Type == adscodec.RegistryQWord {
			bits = 64
		}
		n, err := parseUint("value", texts[0], bits)
		if err != nil {
			return v, err
		}
		v.Data = binary.LittleEndian.AppendUint64(nil, n)[:bits/8]
	case adscodec.RegistryNone, adscodec.RegistryBinary:
		b, err := parseHex("value", texts[0])
		if err != nil {
			return v, err
		}
		v.Data = b
	default:
		for _, t := range texts {
			v.Data = append(append(v.Data, t...), 0)
		}
		if v.Type == adscodec.RegistryMultiString {
			v.Data = append(v.Data, 0)
		}
	}
	if err := v.Check(); err != nil {
		return v, errs.Invalid("value: %w", err)
	}
	return v, nil
}

func newRegistryWriteCmd(a *app) *cobra.Command {
	return a.changes(&cobra.Command{
		Use:   "write <key> <name> <type> <value>...",
		Short: "Write a value, and make its key when there is none (experimental)",
		Long: `Write a value with a type of Windows: REG_SZ, REG_EXPAND_SZ, REG_MULTI_SZ with a text in
each argument, REG_DWORD and REG_QWORD with a number, REG_BINARY and REG_NONE with hex.
The value that was there is gone. Some values decide how the computer starts, or who may
use it. With an empty name it is the default value of the key.`,
		Example: `  adsctl registry write 'HKLM\SOFTWARE\Example' Line REG_DWORD 4 --yes -H 192.0.2.10 -t 192.0.2.10.1.1`,
		Args:    cobra.MinimumNArgs(4),
	}, atRegistry, func(args []string) (asked, error) {
		root, key, err := registryKey(args[0])
		if err == nil && key == "" {
			err = errs.Invalid("key %q: a value needs a key below the root", args[0])
		}
		if err == nil && args[1] != "" {
			err = registryName(args[1])
		}
		if err != nil {
			return nil, err
		}
		v, err := registryData(args[2], args[3:])
		v.Name = args[1]
		return func(ctx context.Context, c *client.Client, id ams.NetID) (string, any, error) {
			s := newRegistryValue(v)
			return fmt.Sprintf("wrote %q = %s (%s)", s.Name, s.text, s.Type), struct {
				Key string `json:"key"`
				registryValue
				outcome
			}{args[0], s, accepted}, c.SystemService(id).Registry().SetValue(ctx, root, key, v)
		}, err
	})
}

func newRegistryDeleteCmd(a *app) *cobra.Command {
	return a.changes(&cobra.Command{
		Use:   "delete <key>",
		Short: "Delete a key with everything below it (experimental)",
		Long: `Delete a key with all its values and keys. Nothing brings them back, and adsctl does not
look at what is there: run adsctl registry list before. A key directly below a root is
refused.`,
		Example: `  adsctl registry delete 'HKLM\SOFTWARE\Example' --yes -H 192.0.2.10 -t 192.0.2.10.1.1`,
		Args:    cobra.ExactArgs(1),
	}, atRegistry, func(args []string) (asked, error) {
		root, key, err := registryKey(args[0])
		return func(ctx context.Context, c *client.Client, id ams.NetID) (string, any, error) {
			return "deleted " + output.Safe(args[0]), struct {
				Key string `json:"key"`
				outcome
			}{args[0], accepted}, c.SystemService(id).Registry().DeleteKey(ctx, client.DeleteKey{Root: root, Key: key, Confirm: true})
		}, err
	})
}
