// SPDX-License-Identifier: MIT

package cmd

import (
	"context"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"time"

	"github.com/spf13/cobra"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/client"

	"github.com/otfabric/adsctl/internal/errs"
	"github.com/otfabric/adsctl/internal/output"
)

func newFileCmd(a *app) *cobra.Command {
	cmd := group("file", "List, read and change files of a device (experimental)", `Files of a TwinCAT device, through its system service at AMS port 10000: a port in
--target is not used.

This is experimental. Beckhoff does not publish the bytes of these requests, and no
TwinCAT device was tested.

A path is that of the device, such as 'C:\TwinCAT\3.1\Boot\x.xml': put it in quotes,
because a shell changes backslashes. With --boot it is relative to the boot directory
of TwinCAT. Only printable ASCII can be sent, 255 characters at most.`, `  adsctl file list 'C:\Recipes\*'`)
	cmd.AddCommand(newFileListCmd(a), newFileFindCmd(a), newFileReadCmd(a), newFileWriteCmd(a), newFileAppendCmd(a), newFileRenameCmd(a), newFileDeleteCmd(a))
	return cmd
}

// files is what the commands of a file have in common.
type files struct {
	target
	boot bool
	yes  bool
}

func newFiles(cmd *cobra.Command, changes bool) *files {
	f := &files{target: target{system: true}}
	f.flags(cmd)
	cmd.Flags().BoolVar(&f.boot, "boot", false, "Paths are relative to the boot directory of TwinCAT")
	if changes {
		yesFlag(cmd, &f.yes)
	}
	return f
}

func (f *files) connect(a *app, ctx context.Context, do func(context.Context, *client.Files) error) error {
	return a.connect(ctx, &f.target, func(ctx context.Context, c *client.Client, d *client.Device) error {
		return do(ctx, f.of(c, d))
	})
}

func (f *files) of(c *client.Client, d *client.Device) *client.Files {
	s := c.SystemService(d.Addr().NetID)
	if f.boot {
		return s.BootFiles()
	}
	return s.Files()
}

// change runs a command that changes a file, once the user has confirmed it.
func (f *files) change(a *app, ctx context.Context, what string, do func(context.Context, *client.Files) error) error {
	return change(func(sent *bool) error {
		if err := confirmed(f.yes, what); err != nil {
			return err
		}
		return f.connect(a, ctx, func(ctx context.Context, files *client.Files) error {
			*sent = true
			return do(ctx, files)
		})
	})
}

type fileEntry struct {
	Name       string `json:"name"`
	NameHex    string `json:"nameHex,omitempty"`
	Directory  bool   `json:"directory"`
	Size       uint64 `json:"size"`
	Modified   string `json:"modified,omitempty"`
	Attributes uint32 `json:"attributes"`
}

func newFileEntry(e adscodec.FileEntry) fileEntry {
	f := fileEntry{Name: string(e.Name), Directory: e.IsDir(), Size: e.Size, Attributes: e.Attributes}
	if adscodec.CheckFilePath(f.Name, true) != nil { // how the device encodes it is not known
		f.NameHex = hex.EncodeToString(e.Name)
	}
	if !e.Modified.IsZero() {
		f.Modified = e.Modified.UTC().Format(time.RFC3339Nano)
	}
	return f
}

func fileRow(name string, e adscodec.FileEntry) []string {
	size, modified := strconv.FormatUint(e.Size, 10), "-"
	if e.IsDir() {
		size = "<dir>"
	}
	if !e.Modified.IsZero() {
		modified = e.Modified.UTC().Format("2006-01-02T15:04:05Z")
	}
	return []string{output.Safe(name), size, modified}
}

func newFileListCmd(a *app) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "list <pattern>",
		Short: "List files and directories of a device (experimental)",
		Long: `List what fits a pattern, with * for any characters and ? for one in the last part of
the path. A path without them lists the one file or directory with that name. The list is
empty when nothing fits, and also when the directory does not exist: the device gives the
same answer.`,
		Example: `  adsctl file list 'C:\Recipes\*' -H 192.0.2.10 -t 192.0.2.10.1.1`,
		Args:    cobra.ExactArgs(1),
	}
	f := newFiles(cmd, false)
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		return f.connect(a, cmd.Context(), func(ctx context.Context, files *client.Files) error {
			list, err := files.List(ctx, args[0])
			if err != nil {
				return errs.File(err)
			}
			entries := []fileEntry{}
			rows := [][]string{{"NAME", "SIZE", "MODIFIED"}}
			for _, e := range list {
				entry := newFileEntry(e)
				entries = append(entries, entry)
				rows = append(rows, fileRow(entry.Name, e))
			}
			return a.result("file list", output.Table(rows), struct {
				Files []fileEntry `json:"files"`
			}{entries})
		})
	}
	return cmd
}

func newFileReadCmd(a *app) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "read <path> [local-file]",
		Short: "Read a file of a device to stdout or to a local file (experimental)",
		Long: `Read a file. Without a local file, or with -, its bytes go to stdout as they are; after
an error a part of them can be there.

A local file gets its name only when all of the content has arrived. One that exists is
replaced only with --overwrite.

adsctl compares size and time of the file on the device before and after, and fails with
file_changed when they differ. This is no snapshot: a change that leaves both as they
were is not noticed.`,
		Example: `  adsctl file read 'C:\Recipes\7.xml' 7.xml -H 192.0.2.10 -t 192.0.2.10.1.1`,
		Args:    cobra.RangeArgs(1, 2),
	}
	f := newFiles(cmd, false)
	var overwrite, growing bool
	cmd.Flags().BoolVar(&overwrite, "overwrite", false, "Replace the local file when it exists")
	cmd.Flags().BoolVar(&growing, "allow-growing", false, "Do not compare the file before and after, for one that is written meanwhile, such as a log")
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		opts := client.ReadOptions{AllowGrowing: growing}
		if len(args) < 2 || args[1] == "-" {
			if a.json {
				return errs.New(errs.Usage, "usage", "--format json needs a local file for the content")
			}
			return f.connect(a, cmd.Context(), func(ctx context.Context, files *client.Files) error {
				_, err := files.ReadFile(ctx, args[0], outWriter{a.out}, opts)
				return errs.File(err)
			})
		}
		local, err := newDownload(args[1], overwrite)
		if err != nil {
			return err
		}
		defer local.discard()
		return f.connect(a, cmd.Context(), func(ctx context.Context, files *client.Files) error {
			n, err := files.ReadFile(ctx, args[0], outWriter{local.file}, opts)
			if err != nil {
				return errs.File(err)
			}
			if err := local.finish(); err != nil {
				return err
			}
			return a.result("file read", fmt.Sprintf("read %d bytes from %s to %s", n, output.Safe(args[0]), output.Safe(args[1])), struct {
				Path  string `json:"path"`
				Local string `json:"localFile"`
				Bytes int64  `json:"bytes"`
			}{args[0], args[1], n})
		})
	}
	return cmd
}

// outWriter gives an error of a write the code of a failed output.
type outWriter struct{ w io.Writer }

func (o outWriter) Write(b []byte) (int, error) {
	n, err := o.w.Write(b)
	return n, written(err)
}

// download is a local file under a temporary name until it is complete.
type download struct {
	file      *os.File
	name      string
	overwrite bool
}

func newDownload(name string, overwrite bool) (*download, error) {
	exists, err := onlyFile(name)
	switch {
	case err != nil:
		return nil, err
	case exists && !overwrite:
		return nil, localExists(name)
	}
	f, err := os.CreateTemp(filepath.Dir(name), ".adsctl-*")
	if err != nil {
		return nil, localError(err)
	}
	return &download{f, name, overwrite}, nil
}

// onlyFile reports whether a file has the name, and an error for anything else
// that has it.
func onlyFile(name string) (bool, error) {
	info, err := os.Lstat(name)
	switch {
	case errors.Is(err, fs.ErrNotExist):
		return false, nil
	case err != nil:
		return false, localError(err)
	case !info.Mode().IsRegular():
		return true, errs.New(errs.InvalidInput, "local_file", "%s is a directory, a link or a device: give the name of a file", name)
	}
	return true, nil
}

func localExists(name string) error {
	return errs.New(errs.InvalidInput, "local_file_exists", "%s exists: add --overwrite to replace it", name)
}

func localError(err error) error { return errs.New(errs.InvalidInput, "local_file", "%w", err) }

// openNamed opens a file or a directory of this computer that the operator names, in an
// argument, a flag or the configuration: to read it with the rights of the operator is what
// the name is for. Every such name goes through here.
func openNamed(name string) (*os.File, error) { return os.Open(name) }

// readNamed reads such a file whole.
func readNamed(name string) ([]byte, error) {
	f, err := openNamed(name)
	if err != nil {
		return nil, err
	}
	defer func() { _ = f.Close() }()
	return io.ReadAll(f)
}

// finish gives the file its name. Without overwrite that is a link, because it
// fails when another program has made the file since, and a rename does not. With
// it, adsctl looks once more what has the name. Another program can still change
// that between the look and the rename.
func (d *download) finish() error {
	if err := errors.Join(d.file.Sync(), d.file.Close()); err != nil {
		return written(err)
	}
	if d.overwrite {
		if _, err := onlyFile(d.name); err != nil {
			return err
		}
		return written(os.Rename(d.file.Name(), d.name))
	}
	err := os.Link(d.file.Name(), d.name)
	switch {
	case errors.Is(err, fs.ErrExist):
		return localExists(d.name)
	case err != nil:
		return errs.New(errs.Internal, "output", "cannot name the file without the risk to replace one, because the file system has no hard links; --overwrite does without: %w", err)
	}
	return nil
}

// discard removes the temporary name, which is one of two after a link and does
// not exist after a rename.
func (d *download) discard() {
	_ = d.file.Close()
	_ = os.Remove(d.file.Name())
}

// source opens what write and append send.
func (a *app) source(name string) (io.ReadCloser, error) {
	if name == "-" {
		return io.NopCloser(localReader{a.in}), nil
	}
	f, err := openNamed(name)
	if err != nil {
		return nil, localError(err)
	}
	if info, err := f.Stat(); err != nil || info.IsDir() {
		_ = f.Close()
		return nil, errs.New(errs.InvalidInput, "local_file", "%s is not a file that can be read", name)
	}
	return struct {
		io.Reader
		io.Closer
	}{localReader{f}, f}, nil
}

// localReader tells an error of the local file from one of the device.
type localReader struct{ r io.Reader }

func (l localReader) Read(b []byte) (int, error) {
	n, err := l.r.Read(b)
	if err != nil && !errors.Is(err, io.EOF) {
		err = localError(err)
	}
	return n, err
}

type changedFile struct {
	Path string `json:"path"`
	To   string `json:"to,omitempty"`
	*errs.FileReport
	Outcome string `json:"outcome"`
}

func (a *app) uploaded(command, verb, path string, r client.FileReport) error {
	how := "the size compared"
	if r.Verification == client.VerificationSHA256 {
		how = "read back and compared"
	}
	report := errs.NewFileReport(r)
	err := a.accepted(command, fmt.Sprintf("%s %d bytes to %s, %s\nSHA-256 of what was sent: %s", verb, r.Sent, output.Safe(path), how, report.SHA256), changedFile{path, "", report, errs.Accepted})
	if err != nil {
		return errs.WithFile(err, report)
	}
	return nil
}

const verifyUsage = "Compare the size only, and not the content: does not notice wrong bytes"

func newFileWriteCmd(a *app) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "write <path> <local-file>",
		Short: "Write a file of a device from a local file or stdin (experimental)",
		Long: `Write a whole file, from a local file, or from stdin with -.

adsctl writes a temporary file next to it on the device, reads it back, compares its
SHA-256, and then renames it. The old file is not touched before that. What the device
does in the rename is not published, so this is no promise of an atomic replacement.

A file that exists is replaced only with --overwrite. A file in the boot directory can
become the program that the device runs after its next start.

After an error, "target" says what is known about the file, and "temporary" names one
that may be left.`,
		Example: `  adsctl file write 'C:\Recipes\7.xml' 7.xml --overwrite --yes -H 192.0.2.10 -t 192.0.2.10.1.1`,
		Args:    cobra.ExactArgs(2),
	}
	f := newFiles(cmd, true)
	var opts client.WriteOptions
	cmd.Flags().BoolVar(&opts.Overwrite, "overwrite", false, "Replace the file when it exists")
	cmd.Flags().BoolVar(&opts.VerifySizeOnly, "verify-size-only", false, verifyUsage)
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		return a.upload(cmd.Context(), f, "file write", args, func(ctx context.Context, files *client.Files, r io.Reader) error {
			rep, err := files.WriteFile(ctx, args[0], r, opts)
			if err != nil {
				return errs.File(err)
			}
			return a.uploaded("file write", "wrote", args[0], rep)
		})
	}
	return cmd
}

// upload opens the local file, before anything is sent, and connects.
func (a *app) upload(ctx context.Context, f *files, command string, args []string, do func(context.Context, *client.Files, io.Reader) error) error {
	r, err := a.source(args[1])
	if err != nil {
		return errs.WithOutcome(err, errs.NotSent)
	}
	defer func() { _ = r.Close() }()
	return f.change(a, ctx, command, func(ctx context.Context, files *client.Files) error { return do(ctx, files, r) })
}

func newFileAppendCmd(a *app) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "append <path> <local-file>",
		Short: "Add to the end of a file of a device (experimental)",
		Long: `Add the content of a local file, or of stdin with -, to the end of a file. It is
created when it does not exist.

This changes the file directly: after an error, a part of the content can be in it.
Afterwards adsctl reads the file, and compares its length and what was added. It does not
compare what was there before.`,
		Example: `  adsctl file append 'C:\Logs\notes.txt' - --yes -H 192.0.2.10 -t 192.0.2.10.1.1 < note.txt`,
		Args:    cobra.ExactArgs(2),
	}
	f := newFiles(cmd, true)
	var opts client.AppendOptions
	cmd.Flags().BoolVar(&opts.VerifySizeOnly, "verify-size-only", false, verifyUsage)
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		return a.upload(cmd.Context(), f, "file append", args, func(ctx context.Context, files *client.Files, r io.Reader) error {
			rep, err := files.AppendFile(ctx, args[0], r, opts)
			if err != nil {
				return errs.File(err)
			}
			return a.uploaded("file append", "added", args[0], rep)
		})
	}
	return cmd
}

func newFileRenameCmd(a *app) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "rename <path> <new-path>",
		Short: "Rename a file of a device (experimental)",
		Long: `Rename or move a file. A file that has the new name already is replaced only with
--overwrite. Directories are refused.

Do not repeat it when no answer came: look with adsctl file list which of the two names
is there.`,
		Example: `  adsctl file rename 'C:\Recipes\7.xml' 'C:\Recipes\7.old' --yes -H 192.0.2.10 -t 192.0.2.10.1.1`,
		Args:    cobra.ExactArgs(2),
	}
	f := newFiles(cmd, true)
	var opts client.RenameOptions
	cmd.Flags().BoolVar(&opts.Overwrite, "overwrite", false, "Replace the file that has the new name")
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		return f.change(a, cmd.Context(), "file rename", func(ctx context.Context, files *client.Files) error {
			if err := files.RenameFile(ctx, args[0], args[1], opts); err != nil {
				return errs.File(err)
			}
			return a.accepted("file rename", fmt.Sprintf("the device accepted to rename %s to %s", output.Safe(args[0]), output.Safe(args[1])), changedFile{args[0], args[1], nil, errs.Accepted})
		})
	}
	return cmd
}

func newFileDeleteCmd(a *app) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "delete <path>",
		Short: "Delete one file of a device (experimental)",
		Long: `Delete one file. It cannot be undone. There are no patterns, and directories are
refused.`,
		Example: `  adsctl file delete 'C:\Recipes\7.old' --yes -H 192.0.2.10 -t 192.0.2.10.1.1`,
		Args:    cobra.ExactArgs(1),
	}
	f := newFiles(cmd, true)
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		return f.change(a, cmd.Context(), "file delete", func(ctx context.Context, files *client.Files) error {
			if err := files.DeleteFile(ctx, args[0]); err != nil {
				return errs.File(err)
			}
			return a.accepted("file delete", "the device accepted to delete "+output.Safe(args[0]), changedFile{args[0], "", nil, errs.Accepted})
		})
	}
	return cmd
}
