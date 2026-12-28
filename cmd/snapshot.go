// SPDX-License-Identifier: MIT

package cmd

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strings"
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
	cmd := group("snapshot", "Save, compare and restore persistent variables (experimental)", `Keep the persistent variables of a PLC in a file, see what changed since, and write
them back.

A snapshot is not from one moment: adsctl reads the variables one command after the
other, while the PLC goes on. It has no pointers, and it does not replace a backup of the
project.

This is experimental, and no TwinCAT device was tested. A file can have what is secret in a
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

// openSnapshot reads a file.
func openSnapshot(name string) (*snapshot.Snapshot, error) {
	f, err := os.Open(name)
	if err != nil {
		return nil, localError(err)
	}
	defer func() { _ = f.Close() }()
	s, err := snapshot.Read(localReader{f})
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	return s, nil
}

// keep writes a snapshot to a file, on the disk, and reads it back from there.
func keep(s *snapshot.Snapshot, name string, overwrite bool) error {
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
	if dir, err := os.Open(filepath.Dir(name)); err == nil {
		_ = dir.Sync() // for the name of the file; not every system can
		_ = dir.Close()
	}
	return readBack(name, b.Bytes())
}

func readBack(name string, want []byte) error {
	got, err := os.ReadFile(name)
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
		NetID: s.Device.Address.NetID.String(), Port: s.Device.Address.Port, DeviceName: s.Device.Name, DeviceVersion: s.Device.Version,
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
		Short: "Save the persistent variables of a PLC to a file (experimental)",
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

// savedVariable is a variable of a snapshot as inspect prints it.
type savedVariable struct {
	value
	Missing string `json:"missing,omitempty"`
}

func newSnapshotInspectCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "inspect <file> [pattern...]",
		Short: "Print what is in a snapshot (experimental)",
		Long: `Print where a snapshot is from, and its variables, or those that a pattern names as a
whole. It needs no device.`,
		Example: `  adsctl snapshot inspect before.json 'Main.*'`,
		Args:    cobra.MinimumNArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			s, err := openSnapshot(args[0])
			if err != nil {
				return err
			}
			info, list := newSnapshotInfo(s), []savedVariable{}
			rows := [][]string{{"NAME", "TYPE", "VALUE"}}
			for _, v := range s.Variables {
				if len(args) > 1 && !matches(v.Symbol.Name, args[1:]) {
					continue
				}
				out, text := savedVariable{Missing: v.Missing}, "(missing: "+output.Safe(v.Missing)+")"
				if v.Missing == "" {
					out.value = newValue(s.Types, v.Symbol, v.Data)
					text = out.text
				} else {
					out.Name, out.Type = v.Symbol.Name, v.Symbol.Type
				}
				list = append(list, out)
				rows = append(rows, []string{output.Safe(v.Symbol.Name), output.Safe(v.Symbol.Type), text})
			}
			if len(list) == 0 && len(args) > 1 {
				return fmt.Errorf("%w: %q", snapshot.ErrNotFound, args[1:])
			}
			return a.result("snapshot inspect", info.String()+"\n"+output.Table(rows), struct {
				snapshotInfo
				List []savedVariable `json:"list"`
			}{info, list})
		},
	}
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
	types   *adscodec.Types
	symbols map[string]adscodec.Symbol
}

func newSide(s *snapshot.Snapshot) side {
	out := side{s.Types, make(map[string]adscodec.Symbol, len(s.Variables))}
	for _, v := range s.Variables {
		out.symbols[strings.ToLower(v.Symbol.Name)] = v.Symbol
	}
	return out
}

func (s side) show(name string, b []byte) *value {
	if b == nil {
		return nil
	}
	v := newValue(s.types, s.symbols[strings.ToLower(name)], b)
	return &v
}

// comparison is a list of differences for people and for JSON, without what is the same.
func comparison(list []snapshot.Difference, old, now side) ([]compared, map[string]int, string) {
	out, counts := []compared{}, map[string]int{}
	rows := [][]string{{"NAME", "STATUS", "OLD", "NEW"}}
	text := func(v *value) string {
		if v == nil {
			return "-"
		}
		return v.text
	}
	for _, d := range list {
		counts[string(d.Status)]++
		if d.Status == snapshot.Same {
			continue
		}
		c := compared{d.Name, string(d.Status), d.Detail, old.show(d.Name, d.Old), now.show(d.Name, d.New)}
		status := c.Status
		if c.Detail != "" {
			status += ": " + output.Safe(c.Detail)
		}
		out, rows = append(out, c), append(rows, []string{output.Safe(c.Name), status, text(c.Old), text(c.New)})
	}
	if len(out) == 0 {
		return out, counts, fmt.Sprintf("%d variables, all the same", len(list))
	}
	return out, counts, output.Table(rows) + fmt.Sprintf("\n%d of %d variables are the same", counts[string(snapshot.Same)], len(list))
}

type snapshotDiff struct {
	Counts      map[string]int `json:"counts"`
	Differences []compared     `json:"differences"`
}

func newSnapshotDiffCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "diff <old-file> <new-file>",
		Short: "Compare two snapshots (experimental)",
		Long: `Compare two snapshots by the names of their variables, with their whole types. It needs no
device. The exit code is 11 when anything differs, and 0 when nothing does.`,
		Example: `  adsctl snapshot diff before.json after.json`,
		Args:    cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			old, err := openSnapshot(args[0])
			if err != nil {
				return err
			}
			now, err := openSnapshot(args[1])
			if err != nil {
				return err
			}
			list, counts, text := comparison(snapshot.Diff(old, now), newSide(old), newSide(now))
			if err := a.result("snapshot diff", text, snapshotDiff{counts, list}); err != nil || len(list) == 0 {
				return err
			}
			return errs.ErrOther
		},
	}
}

// snapshotCheck is how a snapshot compares with a device.
type snapshotCheck struct {
	State       string `json:"adsStateName"`
	SameAddress bool   `json:"sameAddress"`
	Detection   bool   `json:"onlineChangeDetection"`
	Restorable  bool   `json:"restorable"`
	snapshotDiff
}

// checked describes a plan. What the device has now has the type of the snapshot, or no bytes.
func checked(s *snapshot.Snapshot, p *snapshot.Plan, device ams.Addr) (snapshotCheck, string) {
	list, counts, text := comparison(p.Variables, newSide(s), newSide(s))
	c := snapshotCheck{p.State.ADS.String(), s.Device.Address == device, p.Program.OnlineChanges != nil, len(p.Problems()) == 0, snapshotDiff{counts, list}}
	text += "\nOLD is the snapshot, NEW is the device, which is in " + c.State
	if !c.SameAddress {
		text += fmt.Sprintf("\nThe snapshot is of another device, %s: a restore needs --other-device", s.Device.Address)
	}
	if p.State.ADS == adscodec.StateRun {
		text += "\nThe PLC runs: a restore needs --while-running"
	}
	if !c.Detection {
		text += "\nThe device does not tell about online changes: a restore needs --allow-undetected-online-change"
	}
	if n := len(p.Problems()); n > 0 {
		text += fmt.Sprintf("\n%d variables stop a restore: --exclude leaves them out", n)
	}
	return c, text
}

func newSnapshotValidateCmd(a *app) *cobra.Command {
	var t target
	var except []string
	cmd := &cobra.Command{
		Use:   "validate <file>",
		Short: "Compare a snapshot with a PLC, and write nothing (experimental)",
		Long: `Compare every variable of a snapshot with the device, and tell which ones a restore would
write, and what it needs. Nothing is written.

The exit code is 0 when no variable stops a restore, also when values differ, and 11 when one
does: it is missing, read-only, has another type, or has no value in the snapshot.`,
		Example: `  adsctl snapshot validate before.json -H 192.0.2.10 -t 192.0.2.10.1.1`,
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			s, err := openSnapshot(args[0])
			if err != nil {
				return err
			}
			return a.connect(cmd.Context(), &t, func(ctx context.Context, _ *client.Client, d *client.Device) error {
				p, err := s.Validate(ctx, d, except)
				if err != nil {
					return snapshotError(err)
				}
				c, text := checked(s, p, d.Addr())
				if err := a.result("snapshot validate", text, c); err != nil || c.Restorable {
					return err
				}
				return errs.ErrOther
			})
		},
	}
	t.flags(cmd)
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

type snapshotRestore struct {
	Complete bool        `json:"complete"`
	Backup   string      `json:"backupFile,omitempty"`
	Writes   []restored  `json:"writes"`
	Covered  []string    `json:"covered"`
	Error    *errs.Error `json:"error,omitempty"`
}

// outcomeNames has the outcomes as the other commands print them.
var outcomeNames = map[snapshot.Outcome]string{
	snapshot.Written: errs.Accepted, snapshot.Refused: errs.Refused, snapshot.NotSent: errs.NotSent, snapshot.OutcomeUnknown: errs.Unknown,
}

func newSnapshotRestore(s *snapshot.Snapshot, r *snapshot.Result, backup string, failed error) (snapshotRestore, string) {
	out := snapshotRestore{Complete: failed == nil && r.Complete(), Backup: backup, Writes: []restored{}, Covered: append([]string{}, r.Covered...)}
	if len(r.Writes) == 0 {
		return out, "nothing to restore: the device has the values of the snapshot"
	}
	if failed != nil {
		out.Error = errs.Classify(failed)
	}
	values, with := map[string]snapshot.Difference{}, newSide(s)
	for _, d := range r.Plan.Variables {
		values[d.Name] = d
	}
	rows, good := [][]string{{"NAME", "OUTCOME", "VERIFICATION", "OLD", "NEW"}}, 0
	for _, w := range r.Writes {
		d := values[w.Name]
		one := restored{w.Name, outcomeNames[w.Outcome], strings.ReplaceAll(string(w.Verification), " ", "_"), nil, with.show(d.Name, d.New), with.show(d.Name, d.Old)}
		if w.Err != nil {
			one.Error = errs.Classify(w.Err)
		}
		if w.Outcome == snapshot.Written && w.Verification == snapshot.Verified {
			good++
		}
		out.Writes = append(out.Writes, one)
		rows = append(rows, []string{output.Safe(one.Name), one.Outcome, one.Verification, one.Old.text, one.New.text})
	}
	text := output.Table(rows) + fmt.Sprintf("\n%d of %d variables are written and verified. The values from before are in %s", good, len(r.Writes), output.Safe(backup))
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
	var yes bool
	var backup string
	var o snapshot.RestoreOptions
	cmd := &cobra.Command{
		Use:   "restore <file>",
		Short: "Write the values of a snapshot back to a PLC (experimental)",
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
                     the device gives no handles: write by index group and offset, which can
                     be those of another variable after an online change

There is no undo. adsctl saves the values that it replaces to a snapshot first, reads that
file back, and writes nothing when that fails. Its name is that of <file> with the time, or
--backup-file. Restore it to go back.

This is not atomic. adsctl writes by handle. Before each request that writes it looks at the
state of the PLC and the revision of its program, and stops when they changed. Nothing is
sent twice. After each it reads those variables again. The exit code is 0 only when all are written and verified.`,
		Example: `  adsctl snapshot restore before.json --yes -H 192.0.2.10 -t 192.0.2.10.1.1`,
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return change(func(sent *bool) error {
				s, err := openSnapshot(args[0])
				if err != nil {
					return err
				}
				if !yes {
					return a.connect(cmd.Context(), &t, func(ctx context.Context, _ *client.Client, d *client.Device) error {
						p, err := s.Validate(ctx, d, o.Except)
						if err != nil {
							return snapshotError(err)
						}
						if _, text := checked(s, p, d.Addr()); !a.json { // there it is one document: the error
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
					saved = backup
					return nil
				}
				return a.connect(cmd.Context(), &t, func(ctx context.Context, _ *client.Client, d *client.Device) error {
					r, err := s.Restore(ctx, d, o)
					if r == nil {
						return a.notRestored(err)
					}
					*sent = true
					out, text := newSnapshotRestore(s, r, saved, err)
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
	cmd.Flags().BoolVar(&yes, "yes", false, "Do it: without this flag adsctl only shows what a restore would write")
	excludeFlag(cmd, &o.Except)
	cmd.Flags().StringVar(&backup, "backup-file", "", "File for the values that are replaced. It must not exist")
	cmd.Flags().BoolVar(&o.OtherDevice, "other-device", false, "Restore also a snapshot of another AMS NetID or port")
	cmd.Flags().BoolVar(&o.WhileRunning, "while-running", false, "Restore also while the PLC runs")
	cmd.Flags().BoolVar(&o.UndetectedOnlineChange, "allow-undetected-online-change", false, "Restore also when the device has no counter of online changes: only while nobody changes the PLC program")
	cmd.Flags().BoolVar(&o.ByAddress, "allow-unverified-addresses", false, "Write by index group and offset, for a device that gives no handles")
	return cmd
}

// notRestored names the variables that stopped a restore.
func (a *app) notRestored(err error) error {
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
			e.Hint = "a device that gives no handles needs --allow-unverified-addresses, and --exclude leaves a variable out"
			return &e
		}
	}
	return snapshotError(err)
}
