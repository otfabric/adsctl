// SPDX-License-Identifier: MIT

package cmd

import (
	"context"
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

// newMethod describes a method of a type, and tells whether adsctl can call it.
func newMethod(types *adscodec.Types, typ string, m adscodec.Method) method {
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
	// By its name, as call does: that refuses a name that two methods have.
	found, err := types.Method(typ, m.Name)
	if err == nil {
		_, err = types.MethodCodec(found)
	}
	if out.Callable = err == nil; err != nil {
		out.Reason = err.Error()
	}
	return out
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
				found, rows := []method{}, [][]string{{"METHOD", "INPUTS", "RETURNS", "OUTPUTS", "CALLABLE", "COMMENT"}}
				for _, m := range list {
					m := newMethod(table.codec, symbol.Type, m)
					found = append(found, m)
					returns, callable := "-", "yes"
					if m.ReturnType != "" {
						returns = output.Safe(m.ReturnType)
					}
					if !m.Callable {
						callable = "no: " + output.Safe(m.Reason)
					}
					rows = append(rows, []string{output.Safe(m.Name), signature(m.Inputs), returns, signature(m.Outputs), callable, output.Safe(m.Comment)})
				}
				text := of + "\n" + output.Table(rows)
				if len(found) == 0 {
					text = of + ": the device lists no methods"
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
			v, err := textValue(types, p.Type, in.text)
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

// showResult fills in the values of r and returns the text for people.
func showResult(types *adscodec.Types, m adscodec.Method, got client.MethodResult, r *callResult) (string, error) {
	show := func(name, typ string, v any) (returned, string, error) {
		shown := value{Name: name, Type: typ}
		if !shown.show(types, v) {
			return returned{}, "", errs.New(errs.Partial, errs.ResultUnavailable, "the device answered the call with a success, and %s cannot be shown: as JSON it takes more than %d MiB", name, maxRendered>>20)
		}
		return returned{name, typ, shown.Value, shown.EnumName}, shown.text + " (" + output.Safe(typ) + ")", nil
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
default. A return value such as FALSE is a result, not an error: the exit code is 0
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
					return a.accepted("call", text, r)
				})
			})
		},
	}
	t.flags(cmd)
	yesFlag(cmd, &yes)
	cmd.Flags().BoolVar(&undetected, "allow-undetected-online-change", false, "Call also when the device has no counter of online changes: only while nobody changes the PLC program")
	return cmd
}
