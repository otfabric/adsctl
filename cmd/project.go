// SPDX-License-Identifier: MIT

package cmd

import (
	"bytes"
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/ams"
	"github.com/otfabric/go-ads/bootproject"
	"github.com/otfabric/go-ads/client"

	"github.com/otfabric/adsctl/internal/buildinfo"
	"github.com/otfabric/adsctl/internal/errs"
	"github.com/otfabric/adsctl/internal/output"
)

func newProjectCmd(a *app) *cobra.Command {
	cmd := group("project", "Back up, compare and restore the boot project (experimental)", `Keep the boot directory of a TwinCAT device in an archive, see what changed since, and
put it back. It has the program that runs after the next start, its configuration and the
persistent data.

An archive is a ZIP with a manifest and a checksum for each file. It is not from one moment:
adsctl reads one file after the other. It is no replacement for the project in TwinCAT
XAE, which has the source.

This is experimental, and no TwinCAT device was tested. An archive can have know-how and
secrets of a plant: adsctl makes it readable only for you, and does not encrypt it.`, `  adsctl project backup machine.zip -H 192.0.2.10 -t 192.0.2.10.1.1`)
	cmd.AddCommand(newProjectBackupCmd(a), newProjectInspectCmd(a), newProjectDiffCmd(a), newProjectValidateCmd(a), newProjectRestoreCmd(a))
	return cmd
}

func openProject(name string) (*bootproject.Archive, error) {
	b, err := os.ReadFile(name)
	if err != nil {
		return nil, localError(err)
	}
	p, err := bootproject.Read(bytes.NewReader(b), int64(len(b)))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", name, err)
	}
	return p, nil
}

// projectInfo is where an archive is from.
type projectInfo struct {
	NetID         string   `json:"netId"`
	DeviceName    string   `json:"deviceName"`
	DeviceVersion string   `json:"deviceVersion"`
	Begin         string   `json:"begin"`
	End           string   `json:"end"`
	By            string   `json:"by"`
	Changed       []string `json:"changed"`
	Files         int      `json:"files"`
	Bytes         int      `json:"bytes"`
	Complete      bool     `json:"complete"`
}

func newProjectInfo(p *bootproject.Archive) projectInfo {
	i := projectInfo{
		NetID: p.Device.NetID.String(), DeviceName: p.Device.Name, DeviceVersion: p.Device.Version,
		Begin: p.Taken.Begin.Format(time.RFC3339Nano), End: p.Taken.End.Format(time.RFC3339Nano), By: p.Taken.By,
		Changed: append([]string{}, p.Taken.Changed...), Files: len(p.Files), Complete: p.Complete(),
	}
	for _, f := range p.Files {
		i.Bytes += len(f.Data)
	}
	return i
}

func (i projectInfo) String() string {
	text := fmt.Sprintf("%d files with %d bytes of %s, %s %s, %s to %s, by %s", i.Files, i.Bytes, i.NetID, output.Safe(i.DeviceName), output.Safe(i.DeviceVersion), i.Begin, i.End, output.Safe(i.By))
	if !i.Complete {
		text += ", not complete"
	}
	return text
}

// archivedFile is a file of an archive. A missing one has no checksum.
type archivedFile struct {
	Path     string `json:"path"`
	Size     int    `json:"size"`
	Modified string `json:"modified"`
	SHA256   string `json:"sha256,omitempty"`
	Missing  string `json:"missing,omitempty"`
}

// leftOutFile is what an archive says of a file that --exclude names.
const leftOutFile = "left out"

func newProjectBackupCmd(a *app) *cobra.Command {
	t := target{system: true}
	var o bootproject.Options
	var overwrite bool
	cmd := &cobra.Command{
		Use:   "backup <file.zip>",
		Short: "Save the boot project of a device to an archive (experimental)",
		Long: `Save all files of the boot directory of a device, with the directories below it. Nothing
on the device is changed.

A file that cannot be read, or changes while it is read, is in the archive with the reason and
without content. At the end adsctl lists the directories again and names what is new, gone or
different. In both cases the archive is not complete and the exit code is 7, unless it is
only what --exclude names.`,
		Example: `  adsctl project backup machine.zip -H 192.0.2.10 -t 192.0.2.10.1.1`,
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			o.By = "adsctl " + buildinfo.Get("adsctl").Version
			if exists, err := onlyFile(args[0]); err != nil {
				return err
			} else if exists && !overwrite {
				return localExists(args[0])
			}
			return a.connect(cmd.Context(), &t, func(ctx context.Context, c *client.Client, d *client.Device) error {
				p, err := bootproject.Backup(ctx, c.SystemService(d.Addr().NetID), o)
				if err != nil {
					return err
				}
				if err := keep(p, args[0], overwrite); err != nil {
					return err
				}
				missing, failed := []archivedFile{}, len(p.Taken.Changed) > 0
				for _, f := range p.Files {
					if f.Missing == "" {
						continue
					}
					missing = append(missing, newArchivedFile(f))
					if f.Missing != leftOutFile {
						failed = true
						if len(missing) <= maxWarnings {
							a.warn("%s is not in the archive: %s", output.Safe(f.Path), output.Safe(f.Missing))
						}
					}
				}
				for _, s := range p.Taken.Changed[:min(len(p.Taken.Changed), maxWarnings)] {
					a.warn("while it was saved: %s", output.Safe(s))
				}
				info := newProjectInfo(p)
				if err := a.result("project backup", fmt.Sprintf("saved %s to %s", info, output.Safe(args[0])), struct {
					File string `json:"file"`
					projectInfo
					Missing []archivedFile `json:"missing"`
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
	excludeFile(cmd, &o.Except)
	cmd.Flags().BoolVar(&overwrite, "overwrite", false, "Replace the archive when it exists")
	return cmd
}

func excludeFile(cmd *cobra.Command, except *[]string) {
	cmd.Flags().StringArrayVar(except, "exclude", nil, "Leave out the file with this path below the boot directory. Repeatable")
}

func newArchivedFile(f bootproject.File) archivedFile {
	out := archivedFile{Path: f.Path, Size: len(f.Data), Modified: f.Modified.Format(time.RFC3339), Missing: f.Missing}
	if f.Missing == "" {
		out.SHA256 = hex.EncodeToString(f.SHA256[:])
	}
	return out
}

func newProjectInspectCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "inspect <file.zip>",
		Short: "Print what is in an archive, and check it (experimental)",
		Long: `Print where an archive is from and its files, once all of it has the right checksums. It
needs no device. The checksums find damage, and do not prove who made the archive.`,
		Example: `  adsctl project inspect machine.zip`,
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			p, err := openProject(args[0])
			if err != nil {
				return err
			}
			info, list := newProjectInfo(p), []archivedFile{}
			rows := [][]string{{"PATH", "SIZE", "MODIFIED", "SHA-256"}}
			for _, f := range p.Files {
				x := newArchivedFile(f)
				list = append(list, x)
				sum := x.SHA256
				if x.Missing != "" {
					sum = "(missing: " + output.Safe(x.Missing) + ")"
				}
				rows = append(rows, []string{output.Safe(x.Path), fmt.Sprint(x.Size), x.Modified, sum})
			}
			text := info.String() + "\n" + output.Table(rows)
			for _, s := range info.Changed {
				text += "\nwhile it was saved: " + output.Safe(s)
			}
			return a.result("project inspect", text, struct {
				projectInfo
				List []archivedFile `json:"list"`
			}{info, list})
		},
	}
}

// projectSide is a file on one side of a comparison.
type projectSide struct {
	Size     int64  `json:"size"`
	Modified string `json:"modified"`
}

type projectDifference struct {
	Path   string       `json:"path"`
	Status string       `json:"status"`
	Detail string       `json:"detail,omitempty"`
	Old    *projectSide `json:"old,omitempty"`
	New    *projectSide `json:"new,omitempty"`
}

type projectDiff struct {
	Counts      map[string]int      `json:"counts"`
	Differences []projectDifference `json:"differences"`
}

// compareProjects is a list of differences for people and for JSON, without what is the same.
func compareProjects(list []bootproject.Difference) (projectDiff, string) {
	out, rows := projectDiff{map[string]int{}, []projectDifference{}}, [][]string{{"PATH", "STATUS", "OLD", "NEW"}}
	side := func(v bootproject.Version) (*projectSide, string) {
		if v == (bootproject.Version{}) {
			return nil, "-"
		}
		s := &projectSide{v.Size, v.Modified.Format(time.RFC3339)}
		return s, fmt.Sprintf("%d bytes, %s", s.Size, s.Modified)
	}
	for _, d := range list {
		out.Counts[string(d.Status)]++
		if d.Status == bootproject.Same {
			continue
		}
		old, oldText := side(d.Old)
		now, newText := side(d.New)
		status := string(d.Status)
		if d.Detail != "" {
			status += ": " + output.Safe(d.Detail)
		}
		out.Differences = append(out.Differences, projectDifference{d.Path, string(d.Status), d.Detail, old, now})
		rows = append(rows, []string{output.Safe(d.Path), status, oldText, newText})
	}
	if len(out.Differences) == 0 {
		return out, fmt.Sprintf("%d files, all the same", len(list))
	}
	return out, output.Table(rows) + fmt.Sprintf("\n%d of %d files are the same", out.Counts[string(bootproject.Same)], len(list))
}

func newProjectDiffCmd(a *app) *cobra.Command {
	return &cobra.Command{
		Use:   "diff <old.zip> <new.zip>",
		Short: "Compare two archives (experimental)",
		Long: `Compare the files of two archives by their content. It needs no device. The exit code is 11
when anything differs, and 0 when nothing does.`,
		Example: `  adsctl project diff before.zip after.zip`,
		Args:    cobra.ExactArgs(2),
		RunE: func(cmd *cobra.Command, args []string) error {
			old, err := openProject(args[0])
			if err != nil {
				return err
			}
			now, err := openProject(args[1])
			if err != nil {
				return err
			}
			diff, text := compareProjects(bootproject.Diff(old, now))
			if err := a.result("project diff", text, diff); err != nil || len(diff.Differences) == 0 {
				return err
			}
			return errs.ErrOther
		},
	}
}

// projectCheck is how an archive compares with a device.
type projectCheck struct {
	State      string `json:"adsStateName"`
	SameDevice bool   `json:"sameDevice"`
	// Compatible is what a restore cannot do without, and NeedsFlags what it has to be told.
	Compatible bool     `json:"compatible"`
	NeedsFlags []string `json:"needsFlags"`
	projectDiff
}

func checkedProject(p *bootproject.Archive, plan *bootproject.Plan, device ams.NetID) (projectCheck, string) {
	diff, text := compareProjects(plan.Files)
	problems := len(plan.Problems())
	c := projectCheck{State: plan.State.ADS.String(), SameDevice: p.Device.NetID == device, Compatible: problems == 0, NeedsFlags: []string{}, projectDiff: diff}
	text += "\nOLD is the archive, NEW is the device, whose TwinCAT is in " + c.State
	needs := func(flag, why string) {
		c.NeedsFlags = append(c.NeedsFlags, flag)
		text += "\n" + why + ": a restore needs " + flag
	}
	if !c.SameDevice {
		needs("--other-device", fmt.Sprintf("The archive is of another device, %s", p.Device.NetID))
	}
	if plan.State.ADS != adscodec.StateConfig {
		needs("--not-in-config", "TwinCAT is not in Config, and can write its own files over the restored ones")
	}
	if n := diff.Counts[string(bootproject.OnlyThere)]; n > 0 {
		text += fmt.Sprintf("\n%d files are only on the device: a restore leaves them there, and they can matter for the next start", n)
	}
	if !c.Compatible {
		text += fmt.Sprintf("\n%d files stop a restore: --exclude leaves them out", problems)
	}
	return c, text
}

func newProjectValidateCmd(a *app) *cobra.Command {
	t := target{system: true}
	var except []string
	cmd := &cobra.Command{
		Use:   "validate <file.zip>",
		Short: "Compare an archive with a device, and write nothing (experimental)",
		Long: `Compare every file of an archive with the device by its content, and tell which ones a
restore would write, and what it needs. Nothing is written.

The exit code is 11 when a restore is not possible: a file is not in the archive, cannot be
read, or belongs to a directory that the device does not have. adsctl cannot make a
directory, because no request for it is published: make it on the device first. The exit code is
0 otherwise, also when files differ or a restore needs flags.`,
		Example: `  adsctl project validate machine.zip -H 192.0.2.10 -t 192.0.2.10.1.1`,
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			p, err := openProject(args[0])
			if err != nil {
				return err
			}
			return a.connect(cmd.Context(), &t, func(ctx context.Context, c *client.Client, d *client.Device) error {
				plan, err := p.Validate(ctx, c.SystemService(d.Addr().NetID), except)
				if err != nil {
					return err
				}
				check, text := checkedProject(p, plan, d.Addr().NetID)
				if err := a.result("project validate", text, check); err != nil || check.Compatible {
					return err
				}
				return errs.ErrOther
			})
		},
	}
	t.flags(cmd)
	excludeFile(cmd, &except)
	return cmd
}

type restoredFile struct {
	Path    string `json:"path"`
	Outcome string `json:"outcome"`
	// Verified says that the file was read back under its name.
	Verified  bool        `json:"verified"`
	Temporary string      `json:"temporaryFile,omitempty"`
	Error     *errs.Error `json:"error,omitempty"`
}

// projectRestore is what a restore did. Complete is about the files that are not in Excluded.
type projectRestore struct {
	Complete  bool           `json:"complete"`
	Excluded  []string       `json:"excluded"`
	OnlyThere []string       `json:"onlyOnDevice"`
	Backup    string         `json:"backupFile,omitempty"`
	Writes    []restoredFile `json:"writes"`
	Error     *errs.Error    `json:"error,omitempty"`
}

// fileOutcomes has the outcomes as the other commands print them.
var fileOutcomes = map[bootproject.Outcome]string{
	bootproject.Written: errs.Accepted, bootproject.NotVerified: errs.Accepted, bootproject.NotWritten: errs.Refused,
	bootproject.NotSent: errs.NotSent, bootproject.OutcomeUnknown: errs.Unknown,
}

func newProjectRestore(r *bootproject.Result, backup string, failed error) (projectRestore, string) {
	out := projectRestore{Complete: failed == nil && r.Complete(), Excluded: []string{}, OnlyThere: []string{}, Backup: backup, Writes: []restoredFile{}}
	for _, d := range r.Plan.Files {
		switch d.Status {
		case bootproject.LeftOut:
			out.Excluded = append(out.Excluded, d.Path)
		case bootproject.OnlyThere:
			out.OnlyThere = append(out.OnlyThere, d.Path)
		}
	}
	more := ""
	if n := len(out.Excluded); n > 0 {
		more += fmt.Sprintf("\n%d files were excluded, not compared and not written", n)
	}
	if n := len(out.OnlyThere); n > 0 {
		more += fmt.Sprintf("\n%d files are only on the device and stay there: adsctl project validate names them", n)
	}
	if len(r.Writes) == 0 {
		return out, "nothing to restore: the device has the files of the archive" + more
	}
	if failed != nil {
		out.Error = errs.Classify(failed)
	}
	rows, good := [][]string{{"PATH", "OUTCOME", "VERIFIED", "LEFT BEHIND"}}, 0
	for _, w := range r.Writes {
		x := restoredFile{Path: w.Path, Outcome: fileOutcomes[w.Outcome], Verified: w.Outcome == bootproject.Written, Temporary: w.Temporary}
		if w.Err != nil {
			x.Error = errs.Classify(w.Err)
		}
		verified, left := "no", "-"
		if x.Verified {
			good++
			verified = "yes"
		}
		if x.Temporary != "" {
			left = output.Safe(x.Temporary)
		}
		out.Writes = append(out.Writes, x)
		rows = append(rows, []string{output.Safe(x.Path), x.Outcome, verified, left})
	}
	text := output.Table(rows) + fmt.Sprintf("\n%d of %d files are written and verified. The replaced files are in %s", good, len(r.Writes), output.Safe(backup)) + more
	if !out.Complete {
		return out, text + "\nThe restore is NOT complete: the boot directory can have files of two projects. Do not start TwinCAT before it is repaired"
	}
	return out, text + "\nTwinCAT uses the files from its next start. adsctl does not start it"
}

// end is the error that a restore ends with, once the result has the details.
func (r projectRestore) end(failed error) error {
	switch {
	case r.Complete:
		return nil
	case errors.Is(failed, context.Canceled):
		return errs.ErrStopped
	}
	return errs.ErrPartial
}

func newProjectRestoreCmd(a *app) *cobra.Command {
	t := target{system: true}
	var yes bool
	var backup string
	var o bootproject.RestoreOptions
	cmd := &cobra.Command{
		Use:   "restore <file.zip>",
		Short: "Write the files of an archive back to a device (experimental)",
		Long: `Write the files of an archive that the device does not have, or has with other content. It
REPLACES THE PROGRAM that the machine runs after its next start: look at adsctl project
validate first. Without --yes adsctl shows the same list and writes nothing.

adsctl compares every file first, and writes nothing when one of them is not in the archive,
cannot be read, or belongs to a directory that the device does not have. --exclude leaves
out such a file. Each of these needs a flag of its own:

  --other-device     the archive is of another AMS NetID, as after a controller was
                     replaced
  --not-in-config    TwinCAT is not in Config, and can write its own files, such as the
                     persistent data when it stops, over the restored ones
  --allow-undetected-restart
                     the device does not tell when TwinCAT starts

There is no undo. adsctl saves the files that it replaces to an archive first, reads that
back, and writes nothing when that fails. Its name is that of <file.zip> with the time, or
--backup-file. Restore it to go back.

This is not atomic. Each file is written under a temporary name, compared, renamed, and read
once more. Before each, adsctl looks at the state of TwinCAT, and stops when it changed.
After the first failure nothing more is sent, and nothing is sent twice. No file is deleted: one
that only the device has stays. adsctl never starts or stops TwinCAT.

The exit code is 0 only when all that had to be written is written and was read back.`,
		Example: `  adsctl project restore machine.zip --yes -H 192.0.2.10 -t 192.0.2.10.1.1`,
		Args:    cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			return change(func(sent *bool) error {
				p, err := openProject(args[0])
				if err != nil {
					return err
				}
				if !yes {
					return a.connect(cmd.Context(), &t, func(ctx context.Context, c *client.Client, d *client.Device) error {
						plan, err := p.Validate(ctx, c.SystemService(d.Addr().NetID), o.Except)
						if err != nil {
							return err
						}
						if _, text := checkedProject(p, plan, d.Addr().NetID); !a.json { // there it is one document: the error
							if err := a.result("", text, nil); err != nil {
								return err
							}
						}
						return confirmed(false, "project restore")
					})
				}
				if backup == "" {
					backup = strings.TrimSuffix(args[0], filepath.Ext(args[0])) + ".before-" + time.Now().UTC().Format("20060102T150405.000Z") + ".zip"
				}
				if exists, err := onlyFile(backup); err != nil {
					return err
				} else if exists {
					return errs.New(errs.InvalidInput, "local_file_exists", "%s exists: give another --backup-file", backup)
				}
				saved := ""
				o.Backup = func(_ context.Context, before *bootproject.Archive) error {
					if err := keep(before, backup, false); err != nil {
						return err
					}
					saved = backup
					return nil
				}
				return a.connect(cmd.Context(), &t, func(ctx context.Context, c *client.Client, d *client.Device) error {
					r, err := p.Restore(ctx, c.SystemService(d.Addr().NetID), o)
					if r == nil {
						return a.projectNotRestored(err)
					}
					*sent = true
					out, text := newProjectRestore(r, saved, err)
					if err != nil {
						a.warn("the restore stopped: %s", output.Safe(err.Error()))
					}
					if err := a.result("project restore", text, out); err != nil {
						return errs.WithOutcome(err, errs.Unknown) // some may be written
					}
					return out.end(err)
				})
			})
		},
	}
	t.flags(cmd)
	cmd.Flags().BoolVar(&yes, "yes", false, "Do it: without this flag adsctl only shows what a restore would write")
	excludeFile(cmd, &o.Except)
	cmd.Flags().StringVar(&backup, "backup-file", "", "Archive for the files that are replaced. It must not exist")
	cmd.Flags().BoolVar(&o.OtherDevice, "other-device", false, "Restore also an archive of another AMS NetID")
	cmd.Flags().BoolVar(&o.NotInConfig, "not-in-config", false, "Restore also while TwinCAT is not in Config, where it can write its own files over the restored ones")
	cmd.Flags().BoolVar(&o.UndetectedRestart, "allow-undetected-restart", false, "Restore also when the device does not tell about its starts: only while nobody starts TwinCAT")
	return cmd
}

// projectNotRestored names the files that stopped a restore.
func (a *app) projectNotRestored(err error) error {
	if e, ok := errors.AsType[*bootproject.ProblemsError](err); ok {
		for i, d := range e.Problems {
			if i == maxWarnings {
				a.warn("%d more: adsctl project validate has all", len(e.Problems)-i)
				break
			}
			a.warn("%s: %s %s", output.Safe(d.Path), d.Status, output.Safe(d.Detail))
		}
	}
	return err
}
