// SPDX-License-Identifier: MIT

package cmd

import (
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"strconv"
	"strings"

	"github.com/spf13/cobra"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/client"

	"github.com/otfabric/adsctl/internal/errs"
	"github.com/otfabric/adsctl/internal/output"
)

type parameter struct {
	Name    string `json:"name"`
	Type    string `json:"type"`
	Size    uint32 `json:"size"`
	Comment string `json:"comment"`
}

type method struct {
	Name       string      `json:"name"`
	Inputs     []parameter `json:"inputs"`
	ReturnType string      `json:"returnType,omitempty"`
	Outputs    []parameter `json:"outputs"`
	Callable   bool        `json:"callable"`
	Reason     string      `json:"reason,omitempty"` // why not
	Comment    string      `json:"comment"`
}

// maxAliases is more than any type that go-ads converts has in a row.
const maxAliases = 100

// methodsOf returns the methods that the device lists for a type, or for the
// type that an alias stands for.
func methodsOf(types *adscodec.Types, typ string) ([]adscodec.Method, error) {
	for range maxAliases {
		e, ok := types.Lookup(typ)
		if !ok {
			break
		}
		if e.Flags&adscodec.TypeFlagMethods != 0 {
			if e.Methods == nil {
				return nil, errs.New(errs.Protocol, "invalid_answer", "the device describes the methods of %s in a way that adsctl cannot read", e.Name)
			}
			return e.Methods, nil
		}
		if len(e.Dimensions)+len(e.Members) > 0 {
			break
		}
		typ = e.Type
	}
	return nil, nil
}

// maxChecked bounds the work to find out which methods adsctl can call: the parts
// of the values that it converts for that. It is enough for four methods with the
// largest values that go-ads converts, or for many thousands of usual ones.
const maxChecked = 4 * maxWork

// maxWork is what go-ads does at most for one method: it refuses values of more
// than a million parts or 16 MiB.
const maxWork = 2 << 20

// maxReason bounds a reason, in characters: it can hold names of the device that
// belong to a type, and come back with every method.
const maxReason = 300

// describer describes the methods of one type.
type describer struct {
	types     *adscodec.Types
	names     map[string]int   // how many methods have a name, in upper case
	parts     map[string]int64 // of a value, by the name of its type
	left      int64            // of maxChecked
	unchecked int              // methods
}

func newDescriber(types *adscodec.Types, list []adscodec.Method) *describer {
	d := &describer{types: types, names: map[string]int{}, parts: map[string]int64{}, left: maxChecked}
	for _, m := range list {
		d.names[strings.ToUpper(m.Name)]++
	}
	return d
}

// count returns about how many parts a value has: structures, elements and
// members, on every level. NewTypes has made sure that this ends.
func (d *describer) count(item adscodec.DataType) int64 {
	e, ok := d.types.Composed(item)
	if !ok {
		return 1
	}
	own := len(item.Dimensions) > 0 // it can be an array without a type of its own
	if n, ok := d.parts[item.Type]; ok && !own {
		return n
	}
	n := int64(1)
	if len(e.Dimensions) > 0 {
		n = d.count(adscodec.DataType{Type: e.Type})
		for _, dimension := range e.Dimensions {
			n = min(n*int64(max(dimension.Length, 1)), maxChecked) // both have at most 32 bits
		}
	}
	for _, m := range e.Members {
		n++
		if m.Offset != adscodec.OffsetNone && m.Flags&(adscodec.TypeFlagStatic|adscodec.TypeFlagProperty) == 0 {
			n += d.count(m)
		}
	}
	n = min(n, maxChecked)
	if !own {
		d.parts[item.Type] = n
	}
	return n
}

// check returns why adsctl cannot call a method, or nil.
func (d *describer) check(m adscodec.Method) error {
	if d.names[strings.ToUpper(m.Name)] > 1 { // call refuses it
		return errors.New("two methods have this name")
	}
	work := d.count(adscodec.DataType{Type: m.ReturnType}) + int64(m.ReturnSize)/16
	for _, p := range m.Parameters {
		work += d.count(adscodec.DataType{Type: p.Type}) + int64(p.Size)/16
	}
	if work = min(work, maxWork); work > d.left {
		d.unchecked++
		return errors.New("not checked: the methods of this type have too many or too large values to check them all")
	}
	d.left -= work
	_, err := d.types.MethodCodec(m)
	return err
}

// method describes a method, and tells whether adsctl can call it.
func (d *describer) method(m adscodec.Method) method {
	out := method{Name: m.Name, ReturnType: m.ReturnType, Comment: m.Comment, Inputs: []parameter{}, Outputs: []parameter{}}
	for _, p := range m.Parameters {
		described := parameter{p.Name, p.Type, p.Size, p.Comment}
		if p.Flags&adscodec.ParameterFlagIn != 0 {
			out.Inputs = append(out.Inputs, described)
		}
		if p.Flags&adscodec.ParameterFlagOut != 0 {
			out.Outputs = append(out.Outputs, described)
		}
	}
	err := d.check(m)
	if out.Callable = err == nil; err != nil {
		out.Reason = err.Error()
		if r := []rune(out.Reason); len(r) > maxReason {
			out.Reason = string(r[:maxReason]) + "..."
		}
	}
	return out
}

// row returns the cells of a method for people.
func (m method) row() []string {
	returns, callable := "-", "yes"
	if m.ReturnType != "" {
		returns = output.Safe(m.ReturnType)
	}
	if !m.Callable {
		callable = "no: " + output.Safe(m.Reason)
	}
	return []string{output.Safe(m.Name), signature(m.Inputs), returns, signature(m.Outputs), callable, output.Safe(m.Comment)}
}

// maxListed bounds the table of methods for people, in bytes.
const maxListed = 4 << 20

// methodTable returns the table of as many methods as fit in limit.
func methodTable(d *describer, list []adscodec.Method, limit int) string {
	rows := [][]string{{"METHOD", "INPUTS", "RETURNS", "OUTPUTS", "CALLABLE", "COMMENT"}}
	for i, m := range list {
		row := d.method(m).row()
		for _, cell := range row {
			limit -= len(cell) + output.MaxColumn + 2 // at most
		}
		if limit < 0 {
			return output.Table(rows) + fmt.Sprintf("%d more methods are not shown: --format=json lists them all", len(list)-i)
		}
		rows = append(rows, row)
	}
	return output.Table(rows)
}

func signature(list []parameter) string {
	if len(list) == 0 {
		return "-"
	}
	texts := make([]string, len(list))
	for i, p := range list {
		texts[i] = output.Safe(p.Name) + ": " + output.Safe(p.Type)
	}
	return strings.Join(texts, ", ")
}

func newMethodsCmd(a *app) *cobra.Command {
	var t target
	cmd := &cobra.Command{
		Use:   "methods instance",
		Short: "List the methods of a function block instance (experimental)",
		Long: `List the methods that the device describes for the type of a symbol, with their
inputs, return value and outputs, and whether adsctl can call them. Nothing is
called.

A device lists only the methods that the PLC program allows calls of, with the
attribute TcRpcEnable, and may leave out those that a function block inherits.`,
		Example: "  adsctl methods Main.pump -H 192.0.2.10 -t 192.0.2.10.1.1",
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return a.connect(cmd.Context(), &t, func(ctx context.Context, _ *client.Client, d *client.Device) error {
				table := &typeTable{a: a, d: d}
				if err := table.fetch(ctx); err != nil {
					return err
				}
				symbol, err := d.Symbol(ctx, args[0])
				if err != nil {
					return err
				}
				if err := table.check(ctx, 0); err != nil {
					return err
				}
				list, err := methodsOf(table.codec, symbol.Type)
				if err != nil {
					return err
				}
				of := output.Safe(symbol.Name) + " (" + output.Safe(symbol.Type) + ")"
				describe, found, text := newDescriber(table.codec, list), []method{}, of+": the device lists no methods"
				switch {
				case a.json:
					for _, m := range list {
						found = append(found, describe.method(m))
					}
				case len(list) > 0:
					text = of + "\n" + methodTable(describe, list, maxListed)
				}
				if describe.unchecked > 0 {
					a.warn("adsctl did not check whether it can call %d of the methods, and gives them as not callable: their values are too many or too large", describe.unchecked)
				}
				return a.result("methods", text, struct {
					Instance string   `json:"instance"`
					Type     string   `json:"type"`
					Methods  []method `json:"methods"`
				}{symbol.Name, symbol.Type, found})
			})
		},
	}
	t.flags(cmd)
	return cmd
}

// input is an argument name=value of a call.
type input struct{ name, text string }

func parseInputs(args []string) ([]input, error) {
	var list []input
	for _, arg := range args {
		name, text, ok := strings.Cut(arg, "=")
		if !ok || name == "" {
			return nil, errs.New(errs.Usage, "usage", "%q: want name=value for an input of the method", arg)
		}
		for _, other := range list {
			if strings.EqualFold(other.name, name) {
				return nil, errs.Invalid("input %q comes twice", name)
			}
		}
		list = append(list, input{name, text})
	}
	return list, nil
}

// convertInputs converts the texts for the inputs of a method. go-ads checks
// that the values fit, and that none is missing.
func convertInputs(types *adscodec.Types, m adscodec.Method, list []input) (map[string]any, error) {
	values := map[string]any{}
next:
	for _, in := range list {
		for _, p := range m.Parameters {
			if p.Flags&adscodec.ParameterFlagIn == 0 || !strings.EqualFold(p.Name, in.name) {
				continue
			}
			var v any
			var err error
			if p.LengthIs != 0 { // a pointer to as many bytes as another input says
				v, err = parseHex("value", in.text)
			} else {
				v, err = textValue(types, p.Type, in.text)
			}
			if err != nil {
				e := *errs.Classify(err)
				e.Message = "input " + p.Name + ": " + e.Message
				return nil, &e
			}
			values[p.Name] = v
			continue next
		}
		return nil, errs.Invalid("%s has no input %q: adsctl methods lists them", m.Name, in.name)
	}
	return values, nil
}

// returned is a value that a method returned. There are no bytes to it: go-ads
// has converted them.
type returned struct {
	Name     string `json:"name,omitempty"`
	Type     string `json:"type"`
	Value    any    `json:"value"`
	EnumName string `json:"enumName,omitempty"`
}

type callResult struct {
	Instance  string     `json:"instance"`
	Method    string     `json:"method"`
	Return    *returned  `json:"return,omitempty"`
	Outputs   []returned `json:"outputs"`
	Outcome   string     `json:"outcome"`
	Detection bool       `json:"onlineChangeDetection"`
}

// tooLong is the error of a call with a result that takes too much to print.
func tooLong() error {
	return errs.New(errs.Partial, errs.ResultUnavailable, "the device answered the call with a success, and the result cannot be shown: all its values together take more than %d MiB", maxRendered>>20)
}

// showResult fills in the values of r and returns the text for people. All values
// together have the room that one value of read has.
func showResult(types *adscodec.Types, m adscodec.Method, got client.MethodResult, r *callResult) (string, error) {
	left := maxRendered
	show := func(name, typ string, v any) (returned, string, error) {
		shown := value{Name: name, Type: typ}
		ok := false
		if b, isBytes := v.([]byte); isBytes { // behind a pointer
			shown.text, ok = "0x"+hex.EncodeToString(b), 2*len(b) <= left
			shown.Value = json.RawMessage(strconv.Quote(shown.text))
		} else {
			ok = shown.show(types, v, left)
		}
		text := shown.text + " (" + output.Safe(typ) + ")"
		doc, _ := shown.Value.(json.RawMessage)
		if left -= max(len(doc), len(text)); !ok || left < 0 {
			return returned{}, "", tooLong()
		}
		return returned{name, typ, shown.Value, shown.EnumName}, text, nil
	}
	address := output.Safe(r.Instance + "#" + r.Method)
	lines := []string{address + " was acknowledged, it has no return value"}
	if m.ReturnType != "" {
		v, text, err := show("the return value", m.ReturnType, got.Return)
		if err != nil {
			return "", err
		}
		v.Name = ""
		r.Return, lines[0] = &v, address+" returned "+text
	}
	for _, p := range m.Parameters {
		if p.Flags&adscodec.ParameterFlagOut == 0 {
			continue
		}
		v, text, err := show(p.Name, p.Type, got.Outputs[p.Name])
		if err != nil {
			return "", err
		}
		r.Outputs = append(r.Outputs, v)
		lines = append(lines, output.Safe(p.Name)+" = "+text)
	}
	return strings.Join(lines, "\n"), nil
}

func newCallCmd(a *app) *cobra.Command {
	var t target
	var yes, undetected bool
	cmd := &cobra.Command{
		Use:   "call instance#method [input=value...]",
		Short: "Call a method of a function block instance (experimental)",
		Long: `Call a method of a function block instance once, and print what it returned. It
runs code in the PLC and can move a machine. The PLC program has to allow calls of
the method, with the attribute TcRpcEnable.

Every input needs a value, in the form that adsctl write takes: nothing has a
default. An array is JSON, and so is what is both an input and an output. A pointer to
bytes with the attribute TcRpcLengthIs takes the bytes in hex, and the input with their
length has to fit them. A return value such as FALSE is a result, not an error: the exit code is 0
when the device acknowledged the call.

The call is never repeated. An error says whether the method was not called, may
have run, or was acknowledged without a result that can be shown. Look at the state
of the machine before you call it again after the last two.

adsctl compares the revision of the PLC program before the call, and calls nothing
when it changed. A device without a counter of online changes does not tell about
all of them: adsctl then calls nothing, unless --allow-undetected-online-change is
given.

Experimental: tested with the ADS server of Beckhoff's .NET packages, and not with
a TwinCAT device.`,
		Example: "  adsctl call 'Main.pump#Start' speed=21.5 id=17 --yes -H 192.0.2.10 -t 192.0.2.10.1.1",
		Args:    cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return change(func(sent *bool) error {
				instance, name, err := adscodec.SplitMethodAddress(args[0])
				if err != nil {
					return errs.New(errs.Usage, "usage", "%q: want an instance and a method, such as Main.pump#Start", args[0])
				}
				inputs, err := parseInputs(args[1:])
				if err != nil {
					return err
				}
				if err := confirmed(yes, "call"); err != nil {
					return err
				}
				return a.connect(cmd.Context(), &t, func(ctx context.Context, _ *client.Client, d *client.Device) error {
					table := &typeTable{a: a, d: d}
					if err := table.fetch(ctx); err != nil {
						return err
					}
					var opts []client.MethodOption
					if undetected {
						opts = append(opts, client.AllowUndetectedOnlineChange())
					}
					h, err := d.OpenMethod(ctx, table.types, instance, name, opts...)
					if err != nil {
						return err
					}
					defer func() {
						if err := h.Close(context.WithoutCancel(ctx)); err != nil { // it says nothing about the call
							a.logger.Info("method handle not released", "method", args[0], "error", err)
						}
					}()
					m := h.Method()
					values, err := convertInputs(table.codec, m, inputs)
					if err != nil {
						return err
					}
					r := callResult{Instance: instance, Method: m.Name, Outputs: []returned{}, Outcome: errs.Accepted, Detection: h.Revision().HasOnlineChanges}
					if !r.Detection {
						a.warn("the device does not tell about online changes, so adsctl cannot notice one before it calls the method")
					}
					*sent = true
					got, err := h.Call(ctx, values)
					if err != nil {
						return errs.Called(err)
					}
					text, err := showResult(table.codec, m, got, &r)
					if err != nil {
						return errs.WithOutcome(err, errs.Accepted)
					}
					err = output.ResultWithin(a.out, a.json, "call", text, r, maxRendered)
					switch {
					case errors.Is(err, output.ErrTooLong):
						return errs.WithOutcome(tooLong(), errs.Accepted)
					case err != nil:
						return errs.WithOutcome(written(err), errs.Accepted)
					}
					return nil
				})
			})
		},
	}
	t.flags(cmd)
	yesFlag(cmd, &yes)
	cmd.Flags().BoolVar(&undetected, "allow-undetected-online-change", false, "Call also when the device has no counter of online changes: only while nobody changes the PLC program")
	return cmd
}
