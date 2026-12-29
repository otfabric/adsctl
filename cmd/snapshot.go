// SPDX-License-Identifier: MIT

package cmd

import (
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/ams"
	"github.com/otfabric/go-ads/client"
	"github.com/otfabric/go-ads/snapshot"

	"github.com/otfabric/adsctl/internal/buildinfo"
	"github.com/otfabric/adsctl/internal/errs"
	"github.com/otfabric/adsctl/internal/output"
)

func newSnapshotCmd(a *app) *cobra.Command {
	cmd := group("snapshot", "Save, compare and restore persistent variables", `Keep the persistent variables of a PLC in a file, see what changed since, and write
them back.

A snapshot is not from one moment: adsctl reads the variables one command after the
other, while the PLC goes on. It has no pointers, and it does not replace a backup of the
project.

No TwinCAT device was tested. A file can have what is secret in a
plant, such as recipes: adsctl makes it readable only for you.`, `  adsctl snapshot save before.json -H 192.0.2.10 -t 192.0.2.10.1.1`)
	cmd.AddCommand(newSnapshotSaveCmd(a), newSnapshotInspectCmd(a), newSnapshotDiffCmd(a), newSnapshotValidateCmd(a), newSnapshotRestoreCmd(a))
	return cmd
}

// snapshotError replaces a hint that is about something else.
func snapshotError(err error) error {
	if code, ok := errors.AsType[adscodec.ReturnCode](err); !ok || code != adscodec.CodeServiceNotSupported {
		return err
	}
	e := *errs.Classify(err)
	e.Hint = "when the device has no sum commands, use --single-requests"
	return &e
}

// largeFlag lets a command read a snapshot above the default limits of the library.
func largeFlag(cmd *cobra.Command, large *bool) {
	cmd.Flags().BoolVar(large, "large", false, "Read also a snapshot file of more than 8 MiB, 20,000 variables or 10,000 types and members. It takes more memory")
}

// mostSnapshot is the largest file that the library reads: MaxFile, or MaxFile32 where an
// address has 32 bits.
const mostSnapshot = snapshot.MaxFile32 + (snapshot.MaxFile-snapshot.MaxFile32)*(strconv.IntSize/64)

// openSnapshot reads a file, with the default limits of the library or the most it has.
func openSnapshot(name string, large bool) (*snapshot.Snapshot, error) {
	f, err := openNamed(name)
	if err != nil {
		return nil, localError(err)
	}
	defer func() { _ = f.Close() }()
	var l snapshot.Limits
	if large {
		l = snapshot.Limits{File: mostSnapshot, Variables: snapshot.MaxVariables, Types: snapshot.MaxTypes}
	}
	s, err := snapshot.ReadWithin(localReader{f}, l)
	if err != nil {
		err = fmt.Errorf("%s: %w", name, err)
		if !large && errors.Is(err, snapshot.ErrLimit) {
			e := *errs.Classify(err)
			e.Hint = "--large reads a larger snapshot, with more memory"
			return nil, &e
		}
		return nil, err
	}
	return s, nil
}

// warnLarge says that a snapshot that was just written needs --large to be read.
func (a *app) warnLarge(name string) {
	if _, err := openSnapshot(name, false); errors.Is(err, snapshot.ErrLimit) {
		a.warn("%s is a large snapshot: the commands that read it need --large", output.Safe(name))
	}
}

// lasting is a snapshot or an archive.
type lasting interface{ Write(w io.Writer) error }

// keep writes a snapshot or an archive to a file, on the disk, and reads it back from there.
func keep(s lasting, name string, overwrite bool) error {
	f, err := newDownload(name, overwrite)
	if err != nil {
		return err
	}
	defer f.discard()
	var b bytes.Buffer
	if err = s.Write(io.MultiWriter(&b, outWriter{f.file})); err == nil {
		err = f.finish()
	}
	if err != nil {
		return err
	}
	if err := syncDir(filepath.Dir(name), (*os.File).Sync); err != nil {
		return errs.New(errs.Internal, "output", "%s is written, and its name may not last a power failure: %w", name, err)
	}
	return readBack(name, b.Bytes())
}

// syncDir makes the names in a directory last. Windows has nothing for that, and some file
// systems do not either: they say so, and that is no error. Any other failure is one.
func syncDir(name string, sync func(*os.File) error) error {
	dir, err := openNamed(name)
	if err != nil {
		return err
	}
	defer func() { _ = dir.Close() }()
	if err = sync(dir); runtime.GOOS == "windows" || errors.Is(err, errors.ErrUnsupported) || errors.Is(err, syscall.EINVAL) {
		return nil
	}
	return err
}

func readBack(name string, want []byte) error {
	got, err := readNamed(name)
	if err == nil && !bytes.Equal(got, want) {
		err = errors.New("it has something else")
	}
	if err != nil {
		return errs.New(errs.Internal, "output", "%s cannot be read back: %w", name, err)
	}
	return nil
}

// snapshotInfo is where a snapshot is from.
type snapshotInfo struct {
	NetID         string   `json:"netId"`
	Port          uint16   `json:"port"`
	DeviceName    string   `json:"deviceName"`
	DeviceVersion string   `json:"deviceVersion"`
	Begin         string   `json:"begin"`
	End           string   `json:"end"`
	By            string   `json:"by"`
	Commands      int      `json:"commands"`
	Changing      []string `json:"changing"`
	Variables     int      `json:"variables"`
	Complete      bool     `json:"complete"`
}

func newSnapshotInfo(s *snapshot.Snapshot) snapshotInfo {
	return snapshotInfo{
		NetID: s.Device.Addr.NetID.String(), Port: s.Device.Addr.Port, DeviceName: s.Device.Name, DeviceVersion: s.Device.Version,
		Begin: s.Taken.Begin.Format(time.RFC3339Nano), End: s.Taken.End.Format(time.RFC3339Nano), By: s.Taken.By, Commands: s.Taken.Commands,
		Changing: append([]string{}, s.Taken.Changing...), Variables: len(s.Variables), Complete: s.Complete(),
	}
}

func (i snapshotInfo) String() string {
	text := fmt.Sprintf("%d variables of %s:%d, %s %s, %s to %s, by %s", i.Variables, i.NetID, i.Port, output.Safe(i.DeviceName), output.Safe(i.DeviceVersion), i.Begin, i.End, output.Safe(i.By))
	if !i.Complete {
		text += ", not complete"
	}
	return text
}

type missingVariable struct {
	Name   string `json:"name"`
	Reason string `json:"reason"`
}

func newSnapshotSaveCmd(a *app) *cobra.Command {
	var t target
	var o snapshot.Options
	var overwrite bool
	cmd := &cobra.Command{
		Use:   "save <file> [pattern...]",
		Short: "Save the persistent variables of a PLC to a file",
		Long: `Save the persistent variables, or those that the patterns name, as in adsctl find. The
file has the value, the bytes and the whole type of each.

The values are not from one moment. --read-twice reads everything a second time and names
what changed in between.

What has no value in the file is listed with its reason. The exit code is then 7, unless it
is only what --exclude names. Pointers and references are such a case: an address means nothing
after a restart.`,
		Example: `  adsctl snapshot save before.json -H 192.0.2.10 -t 192.0.2.10.1.1
  adsctl snapshot save recipes.json 'Recipes.**' --exclude '**.password' -H 192.0.2.10 -t 192.0.2.10.1.1`,
		Args: cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			o.Patterns, o.By = args[1:], "adsctl "+buildinfo.Get("adsctl").Version
			if exists, err := onlyFile(args[0]); err != nil {
				return err
			} else if exists && !overwrite {
				return localExists(args[0])
			}
			return a.connect(cmd.Context(), &t, func(ctx context.Context, _ *client.Client, d *client.Device) error {
				s, err := snapshot.Take(ctx, d, o)
				if err != nil {
					return snapshotError(err)
				}
				if err := keep(s, args[0], overwrite); err != nil {
					return err
				}
				a.warnLarge(args[0])
				missing, failed := []missingVariable{}, false
				for _, v := range s.Variables {
					if v.Missing == "" {
						continue
					}
					missing = append(missing, missingVariable{v.Symbol.Name, v.Missing})
					if v.Missing != string(snapshot.LeftOut) {
						failed = true
						if len(missing) <= maxWarnings {
							a.warn("%s is not in the snapshot: %s", output.Safe(v.Symbol.Name), output.Safe(v.Missing))
						}
					}
				}
				for _, name := range s.Taken.Changing[:min(len(s.Taken.Changing), maxWarnings)] {
					a.warn("%s changed while it was saved", output.Safe(name))
				}
				info := newSnapshotInfo(s)
				if err := a.result("snapshot save", fmt.Sprintf("saved %s to %s", info, output.Safe(args[0])), struct {
					File string `json:"file"`
					snapshotInfo
					Missing []missingVariable `json:"missing"`
				}{args[0], info, missing}); err != nil {
					return err
				}
				if failed {
					return errs.ErrPartial
				}
				return nil
			})
		},
	}
	t.flags(cmd)
	excludeFlag(cmd, &o.Except)
	cmd.Flags().BoolVar(&overwrite, "overwrite", false, "Replace the file when it exists")
	cmd.Flags().BoolVar(&o.ReadTwice, "read-twice", false, "Read everything a second time and name what changed")
	return cmd
}

func excludeFlag(cmd *cobra.Command, except *[]string) {
	cmd.Flags().StringArrayVar(except, "exclude", nil, "Leave out what matches this pattern. Repeatable")
}

// shown makes the values of a result, as many as fit in a limit. The variables stay in the
// result: only values are left out, and counted.
type shown struct {
	limit, left int
	dropped     int
	json        bool
}

func (a *app) shown() *shown {
	if a.json {
		return &shown{maxRendered, maxRendered, 0, true}
	}
	limit := cmp.Or(a.listed, maxListed)
	return &shown{limit, limit, 0, false}
}

func (l *shown) value(types *adscodec.Types, s adscodec.Symbol, b []byte) *value {
	if b == nil {
		return nil
	}
	if l.left > 0 {
		v := newValue(types, s, b)
		size := len(v.text)
		if doc, _ := v.Value.(json.RawMessage); l.json {
			size = len(v.Hex) + len(doc) + 2*(len(v.Name)+len(v.Type)+len(v.EnumName))
		}
		if l.left -= size; l.left >= 0 {
			return &v
		}
	}
	l.dropped++
	return nil
}

// text returns the cell of a value of which the snapshot has the bytes b.
func (l *shown) text(v *value, b []byte) string {
	switch {
	case v != nil:
		return v.text
	case b != nil:
		return "(not shown)"
	}
	return "-"
}

// table is the table for people. In JSON mode nobody sees one, so none is made.
type table struct {
	rows [][]string
	off  bool
}

func (t *table) row(cells ...string) {
	if !t.off {
		t.rows = append(t.rows, cells)
	}
}

// warnDropped tells about values that are not in the output.
func (a *app) warnDropped(l *shown) {
	if l.dropped > 0 {
		a.warn("%d values are not shown: all together they take more than %d KiB", l.dropped, l.limit>>10)
	}
}

// savedVariable is a variable of a snapshot as inspect prints it.
type savedVariable struct {
	*value
	Name    string `json:"name"`
	Type    string `json:"type"`
	Missing string `json:"missing,omitempty"`
}

func newSnapshotInspectCmd(a *app) *cobra.Command {
	var large bool
	cmd := &cobra.Command{
		Use:   "inspect <file> [pattern...]",
		Short: "Print what is in a snapshot",
		Long: `Print where a snapshot is from, and its variables, or those that a pattern names as a
whole. It needs no device. When the values take too much space, some are left out, with a
warning and the exit code 7: name fewer variables then.`,
		Example: `  adsctl snapshot inspect before.json 'Main.*'`,
		Args:    cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			s, err := openSnapshot(args[0], large)
			if err != nil {
				return err
			}
			info, list := newSnapshotInfo(s), []savedVariable{}
			values, t := a.shown(), table{off: a.json}
			t.row("NAME", "TYPE", "VALUE")
			for _, v := range s.Variables {
				if len(args) > 1 && !matches(v.Symbol.Name, args[1:]) {
					continue
				}
				out := savedVariable{values.value(s.Types, v.Symbol, v.Data), v.Symbol.Name, v.Symbol.Type, v.Missing}
				list = append(list, out)
				text := values.text(out.value, v.Data)
				if v.Missing != "" {
					text = "(missing: " + output.Safe(v.Missing) + ")"
				}
				t.row(output.Safe(v.Symbol.Name), output.Safe(v.Symbol.Type), text)
			}
			if len(list) == 0 && len(args) > 1 {
				return fmt.Errorf("%w: %q", snapshot.ErrNotFound, args[1:])
			}
			a.warnDropped(values)
			err = a.result("snapshot inspect", info.String()+"\n"+output.Table(t.rows), struct {
				snapshotInfo
				ValuesLeftOut int             `json:"valuesLeftOut"`
				List          []savedVariable `json:"list"`
			}{info, values.dropped, list})
			if err == nil && values.dropped > 0 {
				err = errs.ErrPartial
			}
			return err
		},
	}
	largeFlag(cmd, &large)
	return cmd
}

// matches reports whether a pattern names a variable as a whole.
func matches(name string, patterns []string) bool {
	for _, p := range patterns {
		for _, err := range (*adscodec.Types)(nil).Find([]adscodec.Symbol{{Name: name}}, p) {
			if err == nil {
				return true
			}
		}
	}
	return false
}

// compared is a variable on both sides.
type compared struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	Detail string `json:"detail,omitempty"`
	Old    *value `json:"old,omitempty"`
	New    *value `json:"new,omitempty"`
}

// side finds the variables of a snapshot, to show their bytes.
type side struct {
	values  *shown
	types   *adscodec.Types
	symbols map[string]adscodec.Symbol
}

func newSide(l *shown, s *snapshot.Snapshot) side {
	out := side{l, s.Types, make(map[string]adscodec.Symbol, len(s.Variables))}
	for _, v := range s.Variables {
		out.symbols[strings.ToLower(v.Symbol.Name)] = v.Symbol
	}
	return out
}

func (s side) show(name string, b []byte) *value {
	return s.values.value(s.types, s.symbols[strings.ToLower(name)], b)
}

// comparison is a list of differences for people and for JSON, without what is the same.
func (a *app) comparison(list []snapshot.Difference, l *shown, old, now side) (snapshotDiff, string) {
	out, t := snapshotDiff{Counts: map[string]int{}, Differences: []compared{}}, table{off: a.json}
	t.row("NAME", "STATUS", "OLD", "NEW")
	for _, d := range list {
		out.Counts[string(d.Status)]++
		if d.Status == snapshot.Same {
			continue
		}
		c := compared{d.Name, string(d.Status), d.Detail, old.show(d.Name, d.Old), now.show(d.Name, d.New)}
		status := c.Status
		if c.Detail != "" {
			status += ": " + output.Safe(c.Detail)
		}
		out.Differences = append(out.Differences, c)
		t.row(output.Safe(c.Name), status, l.text(c.Old, d.Old), l.text(c.New, d.New))
	}
	a.warnDropped(l)
	out.ValuesLeftOut = l.dropped
	if len(out.Differences) == 0 {
		return out, fmt.Sprintf("%d variables, all the same", len(list))
	}
	return out, output.Table(t.rows) + fmt.Sprintf("\n%d of %d variables are the same", out.Counts[string(snapshot.Same)], len(list))
}

type snapshotDiff struct {
	Counts        map[string]int `json:"counts"`
	Differences   []compared     `json:"differences"`
	ValuesLeftOut int            `json:"valuesLeftOut"`
}

func newSnapshotDiffCmd(a *app) *cobra.Command {
	var large bool
	cmd := &cobra.Command{
		Use:   "diff <old-file> <new-file>",
		Short: "Compare two snapshots",
		Long: `Compare two snapshots by the names of their variables, with their whole types. It needs no
device. The exit code is 1 when anything differs, and 0 when nothing does.`,
		Example: `  adsctl snapshot diff before.json after.json`,
		Args:    cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			old, err := openSnapshot(args[0], large)
			if err != nil {
				return err
			}
			now, err := openSnapshot(args[1], large)
			if err != nil {
				return err
			}
			values := a.shown()
			diff, text := a.comparison(snapshot.Diff(old, now), values, newSide(values, old), newSide(values, now))
			if err := a.result("snapshot diff", text, diff); err != nil || len(diff.Differences) == 0 {
				return err
			}
			return errs.ErrFindings
		},
	}
	largeFlag(cmd, &large)
	return cmd
}

// snapshotCheck is how a snapshot compares with a device.
type snapshotCheck struct {
	State       string `json:"adsStateName"`
	SameAddress bool   `json:"sameAddress"`
	Detection   bool   `json:"onlineChangeDetection"`
	// Compatible and StateSupported are what a restore cannot do without. NeedsFlags is what it
	// has to be told, and NotChecked what only the restore itself finds out, before it writes.
	Compatible     bool     `json:"compatible"`
	StateSupported bool     `json:"stateSupported"`
	NeedsFlags     []string `json:"needsFlags"`
	NotChecked     []string `json:"notChecked"`
	snapshotDiff
}

// checked describes a plan. What the device has now has the type of the snapshot, or no bytes.
func (a *app) checked(s *snapshot.Snapshot, p *snapshot.Plan, device ams.Addr) (snapshotCheck, string) {
	values := a.shown()
	diff, text := a.comparison(p.Variables, values, newSide(values, s), newSide(values, s))
	problems := len(p.Problems())
	c := snapshotCheck{
		State: p.State.ADS.String(), SameAddress: s.Device.Addr == device, Detection: p.Program.OnlineChanges != nil,
		Compatible: problems == 0, StateSupported: p.State.ADS == adscodec.StateStop || p.State.ADS == adscodec.StateRun,
		NeedsFlags: []string{}, NotChecked: []string{"handles", "overlapping_variables"}, snapshotDiff: diff,
	}
	text += "\nOLD is the snapshot, NEW is the device, which is in " + c.State
	needs := func(flag, why string) {
		c.NeedsFlags = append(c.NeedsFlags, flag)
		text += "\n" + why + ": a restore needs " + flag
	}
	if !c.SameAddress {
		needs("--other-device", fmt.Sprintf("The snapshot is of another device, %s", s.Device.Addr))
	}
	if p.State.ADS == adscodec.StateRun {
		needs("--while-running", "The PLC runs")
	}
	if !c.Detection {
		needs("--allow-undetected-online-change", "The device does not tell about online changes")
	}
	if !c.StateSupported {
		text += "\nA restore is NOT possible in this state: the PLC has to be in Stop or Run"
	}
	if !c.Compatible {
		text += fmt.Sprintf("\n%d variables stop a restore: --exclude leaves them out", problems)
	}
	return c, text + "\nNot checked: whether the device gives a handle for each variable, and whether variables that share bytes agree. A restore checks that before it writes"
}

func newSnapshotValidateCmd(a *app) *cobra.Command {
	var t target
	var large bool
	var except []string
	cmd := &cobra.Command{
		Use:   "validate <file>",
		Short: "Compare a snapshot with a PLC, and write nothing",
		Long: `Compare every variable of a snapshot with the device, and tell which ones a restore would
write, and what it needs. Nothing is written.

The exit code is 1 when a restore is not possible now: a variable is missing, read-only, has
another type, or has no value in the snapshot, or the PLC is neither in Stop nor in Run. It is
0 otherwise, also when values differ or a restore needs flags. That is no promise: whether the
device gives handles is found out by the restore, before it writes.`,
		Example: `  adsctl snapshot validate before.json -H 192.0.2.10 -t 192.0.2.10.1.1`,
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			s, err := openSnapshot(args[0], large)
			if err != nil {
				return err
			}
			return a.connect(cmd.Context(), &t, func(ctx context.Context, _ *client.Client, d *client.Device) error {
				p, err := s.Validate(ctx, d, except)
				if err != nil {
					return snapshotError(err)
				}
				c, text := a.checked(s, p, d.Addr())
				if err := a.result("snapshot validate", text, c); err != nil || c.Compatible && c.StateSupported {
					return err
				}
				return errs.ErrFindings
			})
		},
	}
	t.flags(cmd)
	largeFlag(cmd, &large)
	excludeFlag(cmd, &except)
	return cmd
}

type restored struct {
	Name         string      `json:"name"`
	Outcome      string      `json:"outcome"`
	Verification string      `json:"verification"`
	Error        *errs.Error `json:"error,omitempty"`
	Old          *value      `json:"old,omitempty"` // what the device had
	New          *value      `json:"new,omitempty"`
}

// snapshotRestore is what a restore did. Complete is about the selected variables, which are
// those that are not in Excluded.
type snapshotRestore struct {
	Complete      bool        `json:"complete"`
	Selected      int         `json:"selected"`
	Excluded      []string    `json:"excluded"`
	Access        string      `json:"access,omitempty"` // when there was something to write
	Backup        string      `json:"backupFile,omitempty"`
	Writes        []restored  `json:"writes"`
	Covered       []string    `json:"covered"`
	ValuesLeftOut int         `json:"valuesLeftOut"`
	Error         *errs.Error `json:"error,omitempty"`
}

// outcomeNames has the outcomes as the other commands print them.
var outcomeNames = map[snapshot.Outcome]string{
	snapshot.Written: errs.Accepted, snapshot.Refused: errs.Refused, snapshot.NotSent: errs.NotSent, snapshot.OutcomeUnknown: errs.Unknown,
}

func (a *app) newSnapshotRestore(s *snapshot.Snapshot, r *snapshot.Result, backup string, failed error) (snapshotRestore, string) {
	out := snapshotRestore{Complete: failed == nil && r.Complete(), Excluded: []string{}, Backup: backup, Writes: []restored{}, Covered: append([]string{}, r.Covered...)}
	plan, l := map[string]snapshot.Difference{}, a.shown()
	for _, d := range r.Plan.Variables {
		if plan[d.Name] = d; d.Status == snapshot.LeftOut {
			out.Excluded = append(out.Excluded, d.Name)
		}
	}
	out.Selected = len(r.Plan.Variables) - len(out.Excluded)
	excluded := ""
	if n := len(out.Excluded); n > 0 {
		names := make([]string, min(n, maxWarnings))
		for i := range names {
			names[i] = output.Safe(out.Excluded[i])
		}
		excluded = fmt.Sprintf("\n%d variables were excluded, not compared and not written: %s", n, strings.Join(names, ", "))
		if n > len(names) {
			excluded += fmt.Sprintf(" and %d more", n-len(names))
		}
	}
	if len(r.Writes) == 0 {
		return out, fmt.Sprintf("nothing to restore: the device has the values of the %d selected variables", out.Selected) + excluded
	}
	if failed != nil {
		out.Error = errs.Classify(failed)
	}
	with, t, good := newSide(l, s), table{off: a.json}, 0
	t.row("NAME", "OUTCOME", "VERIFICATION", "OLD", "NEW")
	out.Access = accessHandle
	for _, w := range r.Writes {
		d := plan[w.Name]
		if d.Detail != "" { // go-ads says there that it took the address
			out.Access = accessAddress
		}
		one := restored{w.Name, outcomeNames[w.Outcome], strings.ReplaceAll(string(w.Verification), " ", "_"), nil, with.show(d.Name, d.New), with.show(d.Name, d.Old)}
		if w.Err != nil {
			one.Error = errs.Classify(w.Err)
		}
		if w.Outcome == snapshot.Written && w.Verification == snapshot.Verified {
			good++
		}
		out.Writes = append(out.Writes, one)
		t.row(output.Safe(one.Name), one.Outcome, one.Verification, l.text(one.Old, d.New), l.text(one.New, d.Old))
	}
	a.warnDropped(l)
	out.ValuesLeftOut = l.dropped
	text := output.Table(t.rows) + fmt.Sprintf("\n%d of %d variables are written and verified, by %s. The values from before are in %s", good, len(r.Writes), out.Access, output.Safe(backup)) + excluded
	if !out.Complete {
		text += "\nThe restore is NOT complete"
	}
	return out, text + "\nTwinCAT writes persistent data to disk when it stops, or when the program asks for it"
}

// end is the error that a restore ends with, once the result has the details.
func (r snapshotRestore) end(failed error) error {
	switch {
	case r.Complete:
		return nil
	case errors.Is(failed, context.Canceled):
		return errs.ErrStopped
	}
	return errs.ErrPartial
}

func newSnapshotRestoreCmd(a *app) *cobra.Command {
	var t target
	var large bool
	var yes bool
	var backup string
	var o snapshot.RestoreOptions
	cmd := &cobra.Command{
		Use:   "restore <file>",
		Short: "Write the values of a snapshot back to a PLC",
		Long: `Write what differs from a snapshot. It changes a machine: look at adsctl snapshot validate
first. Without --yes adsctl shows the same list and writes nothing.

adsctl compares every variable first, and writes nothing when one of them is missing, is
read-only, has another type, or has no value in the snapshot. --exclude leaves out such a
variable. Each of these needs a flag of its own:

  --other-device     the snapshot is of another AMS NetID or port
  --while-running    the PLC runs, so its program can change a value again, or
                     work with half of them
  --allow-undetected-online-change
                     the device does not tell when its program changes
  --allow-unverified-addresses
                     the device has no handles at all: write by index group and offset, which
                     can be those of another variable after an online change. With a device
                     that has handles this changes nothing

There is no undo. adsctl saves the values that it replaces to a snapshot first, reads that
file back, and writes nothing when that fails. Its name is that of <file> with the time, or
--backup-file. Restore it to go back.

This is not atomic. adsctl writes by handle. Before each request that writes it looks at the
state of the PLC and the revision of its program, and stops when they changed. Nothing is
sent twice. After each it reads those variables again. The exit code is 0 only when all that had to be
written are written and verified. That is about the selected variables: those of --exclude are
named, and adsctl does not look whether they differ.`,
		Example: `  adsctl snapshot restore before.json --yes -H 192.0.2.10 -t 192.0.2.10.1.1`,
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return change(func(sent *bool) error {
				s, err := openSnapshot(args[0], large)
				if err != nil {
					return err
				}
				if !yes {
					return a.connect(cmd.Context(), &t, func(ctx context.Context, _ *client.Client, d *client.Device) error {
						p, err := s.Validate(ctx, d, o.Except)
						if err != nil {
							return snapshotError(err)
						}
						if _, text := a.checked(s, p, d.Addr()); !a.json { // there it is one document: the error
							if err := a.result("", text, nil); err != nil {
								return err
							}
						}
						return confirmed(false, "snapshot restore")
					})
				}
				if backup == "" {
					backup = strings.TrimSuffix(args[0], filepath.Ext(args[0])) + ".before-" + time.Now().UTC().Format("20060102T150405.000Z") + ".json"
				}
				if exists, err := onlyFile(backup); err != nil {
					return err
				} else if exists {
					return errs.New(errs.InvalidInput, "local_file_exists", "%s exists: give another --backup-file", backup)
				}
				saved := ""
				o.Backup = func(_ context.Context, before *snapshot.Snapshot) error {
					if err := keep(before, backup, false); err != nil {
						return err
					}
					a.warnLarge(backup)
					saved = backup
					return nil
				}
				return a.connect(cmd.Context(), &t, func(ctx context.Context, _ *client.Client, d *client.Device) error {
					r, err := s.Restore(ctx, d, o)
					if r == nil {
						return a.notRestored(err, o.ByAddress)
					}
					*sent = true
					out, text := a.newSnapshotRestore(s, r, saved, err)
					if out.Access == accessAddress {
						a.warn("the device has no handles for symbols: adsctl wrote to addresses, which nothing protects from a change of the PLC program")
					}
					if err != nil {
						a.warn("the restore stopped: %s", output.Safe(err.Error()))
					}
					if err := a.result("snapshot restore", text, out); err != nil {
						return errs.WithOutcome(err, errs.Unknown) // some may be written
					}
					return out.end(err)
				})
			})
		},
	}
	t.flags(cmd)
	largeFlag(cmd, &large)
	cmd.Flags().BoolVar(&yes, "yes", false, "Do it: without this flag adsctl only shows what a restore would write")
	excludeFlag(cmd, &o.Except)
	cmd.Flags().StringVar(&backup, "backup-file", "", "File for the values that are replaced. It must not exist")
	cmd.Flags().BoolVar(&o.OtherDevice, "other-device", false, "Restore also a snapshot of another AMS NetID or port")
	cmd.Flags().BoolVar(&o.WhileRunning, "while-running", false, "Restore also while the PLC runs")
	cmd.Flags().BoolVar(&o.UndetectedOnlineChange, "allow-undetected-online-change", false, "Restore also when the device has no counter of online changes: only while nobody changes the PLC program")
	cmd.Flags().BoolVar(&o.ByAddress, "allow-unverified-addresses", false, "When the device has no handles, write by index group and offset, which can belong to other variables after a change of the PLC program")
	return cmd
}

// notRestored names the variables that stopped a restore.
func (a *app) notRestored(err error, addresses bool) error {
	if e, ok := errors.AsType[*snapshot.ProblemsError](err); ok {
		for i, d := range e.Problems {
			if i == maxWarnings {
				a.warn("%d more: adsctl snapshot validate has all", len(e.Problems)-i)
				break
			}
			a.warn("%s: %s %s", output.Safe(d.Name), d.Status, output.Safe(d.Detail))
		}
		if slices.ContainsFunc(e.Problems, func(d snapshot.Difference) bool { return d.Status == snapshot.NoHandle }) {
			e := *errs.Classify(err)
			e.Hint = "a device that has no handles at all needs --allow-unverified-addresses, and --exclude leaves a variable out"
			if addresses {
				e.Hint = "--allow-unverified-addresses is for a device that has no handles at all, and this one has some or refused them; --exclude leaves a variable out"
			}
			return &e
		}
	}
	return snapshotError(err)
}
