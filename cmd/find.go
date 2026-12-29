// SPDX-License-Identifier: MIT

package cmd

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"github.com/otfabric/go-ads/adscodec"
	"github.com/otfabric/go-ads/client"

	"github.com/otfabric/adsctl/internal/errs"
	"github.com/otfabric/adsctl/internal/output"
)

// maxWarnings is how many directories file find names on stderr: the JSON has all.
const maxWarnings = 10

type foundFile struct {
	Path string `json:"path"`
	fileEntry
}

// notListed is a directory whose content is missing in the result, or a part of it.
type notListed struct {
	Path  string      `json:"path"`
	Error *errs.Error `json:"error"`
}

// foundFiles is what file find prints, also when it is not everything.
type foundFiles struct {
	Files      []foundFile `json:"files"`
	Complete   bool        `json:"complete"`
	Incomplete []notListed `json:"incomplete"`
	rows       [][]string
}

func newFileFindCmd(a *app) *cobra.Command {
	cmd := &cobra.Command{
		Use:   "find <path>",
		Short: "List a directory of a device with everything below it",
		Long: `List a file or directory, and everything below it, with whole paths. --max-depth 1 stops at
what is directly in the directory, and --max-depth 0 only looks whether the path exists.
End the path with a separator for the root of a drive, which has no entry itself: adsctl
cannot tell an empty one from one that does not exist, and fails for both.

Each directory takes requests of its own, so this is no snapshot. adsctl stops at
--max-entries files and directories, or at --max-bytes of answers, and goes down 64
directories without --max-depth. It does not follow a directory whose name cannot be
sent, whose path would have more than 255 bytes, or that the device refuses to list.
Whatever is missing for such a reason, or because the device stopped to answer, has a
warning and an entry in "incomplete", and the exit code is 7. What --max-depth leaves out
is not missing.`,
		Example: `  adsctl file find 'C:\TwinCAT\3.1\Boot' -H 192.0.2.10 -t 192.0.2.10.1.1`,
		Args:    cobra.ExactArgs(1),
	}
	f := newFiles(cmd, false)
	var depth, limit, size uint
	cmd.Flags().UintVar(&depth, "max-depth", maxDepth, "How many directories to go down")
	cmd.Flags().UintVar(&limit, "max-entries", 100_000, "Stop after so many files and directories, 1 to 1000000")
	cmd.Flags().UintVar(&size, "max-bytes", 64<<20, "Stop after so many bytes of answers, 1 to 1073741824")
	cmd.RunE = func(cmd *cobra.Command, args []string) error {
		if limit < 1 || limit > 1_000_000 {
			return errs.New(errs.Usage, "usage", "--max-entries %d: want 1 to 1000000", limit)
		}
		if size < 1 || size > 1<<30 {
			return errs.New(errs.Usage, "usage", "--max-bytes %d: want 1 to 1073741824", size)
		}
		if err := adscodec.CheckFilePath(args[0], false); err != nil {
			return errs.Invalid("%w", err)
		}
		return a.connect(cmd.Context(), &f.target, func(ctx context.Context, c *client.Client, d *client.Device) error {
			// Each answer has one entry at most, and the client counts also those before a failure.
			received := func() uint64 { return c.Stats().Answers * adscodec.FileEntryLen }
			found, err := find(ctx, f.of(c, d), received, args[0], bounds{depth, cmd.Flags().Changed("max-depth"), int(limit), uint64(size)})
			if err != nil {
				return errs.File(err)
			}
			for i, d := range found.Incomplete {
				if i == maxWarnings {
					a.warn("incomplete: %d more directories", len(found.Incomplete)-i)
					break
				}
				a.warn("incomplete: %q: %s", d.Path, output.Safe(d.Error.Message))
			}
			if err := a.result("file find", output.Table(found.rows), found); err != nil || found.Complete {
				return err
			}
			return errs.ErrPartial
		})
	}
	return cmd
}

// maxDepth is how many directories file find goes down unless it is told.
const maxDepth = 64

type bounds struct {
	depth   uint
	chosen  bool // the user gave the depth, so nothing is missing below it
	entries int
	bytes   uint64
}

const tooManyBytes = "--max-bytes was reached"

// noEntry reports whether a path without the separator at its end is one that no search
// finds: the root of a drive or a share, "." and "..".
func noEntry(path string) bool {
	parts := strings.FieldsFunc(path, func(r rune) bool { return r == '/' || r == '\\' })
	if len(parts) == 0 {
		return true
	}
	last := parts[len(parts)-1]
	share := strings.HasPrefix(path, `\\`) && len(parts) <= 2
	return share || last == "." || last == ".." || strings.HasSuffix(last, ":")
}

// directory is one that find has yet to list.
type directory struct {
	path  string
	depth uint // how many more to go down
}

// find goes through the directories. No loop of links can keep it: its depth is bounded, and each
// directory that is listed is one of the entries, which are bounded too. Only the list of one
// directory can go past a bound before it is noticed, and that has a limit in go-ads. received
// says how many bytes came until now. An error is one about path itself; for any other the result
// says what is missing.
func find(ctx context.Context, files *client.Files, received func() uint64, path string, most bounds) (*foundFiles, error) {
	separator := `\`
	if strings.Contains(path, "/") && !strings.Contains(path, separator) {
		separator = "/"
	}
	all := &foundFiles{Files: []foundFile{}, Incomplete: []notListed{}, rows: [][]string{{"PATH", "SIZE", "MODIFIED"}}}
	add := func(path string, e adscodec.FileEntry) {
		all.Files = append(all.Files, foundFile{path, newFileEntry(e)})
		all.rows = append(all.rows, fileRow(path, e))
	}
	missing := func(path string, err error) {
		all.Incomplete = append(all.Incomplete, notListed{path, errs.Classify(errs.File(err))})
	}
	name := strings.TrimRight(path, separator)
	inside := name != path // only what is in it is asked for
	list := func(directory string) ([]adscodec.FileEntry, error) {
		return files.List(ctx, strings.TrimSuffix(directory, separator)+separator+"*")
	}
	var first []adscodec.FileEntry // of a root, which is listed once
	if noEntry(name) {
		// There is no entry to look for. The library looks up a directory that lists nothing,
		// but a root has to prove with its content that it exists.
		var err error
		first, err = list(path)
		if root := name == "" || strings.HasSuffix(name, ":"); root && err == nil && len(first) == 0 {
			err = fmt.Errorf("%q is empty or does not exist, which the device does not tell apart: %w", path, adscodec.CodeNotFound)
		}
		if err != nil {
			return nil, err
		}
	} else {
		e, err := files.Stat(ctx, name)
		switch {
		case err != nil:
			return nil, err
		case inside && !e.IsDir():
			return nil, errs.Invalid("%q is a file: leave out the %q at its end", name, separator)
		case !inside:
			add(path, e)
		}
		if !e.IsDir() {
			all.Complete = true
			return all, nil
		}
	}
	stopped := "" // why, when it did
	for left := []directory{{path, most.depth}}; len(left) > 0; {
		at := left[len(left)-1]
		left = left[:len(left)-1]
		if at.depth == 0 {
			if !most.chosen {
				missing(at.path, errs.New(errs.Unsupported, "depth", "not followed: %d directories down, see --max-depth", maxDepth))
			}
			continue
		}
		if stopped != "" {
			missing(at.path, errs.New(errs.Unsupported, "stopped", "not listed: the search stopped before, because %s", stopped))
			continue
		}
		below := strings.TrimSuffix(at.path, separator) + separator
		if err := adscodec.CheckFilePath(below+"*", true); err != nil {
			missing(at.path, errs.New(errs.Unsupported, "path", "not followed: %w", err))
			continue
		}
		entries, err := first, error(nil)
		if first = nil; entries == nil {
			entries, err = list(at.path)
		}
		if err != nil {
			missing(at.path, err)
			// Without an answer to this one there is none to be expected for the others.
			if errs.Changed(err).Outcome != errs.Refused && !errors.Is(err, client.ErrLimit) {
				stopped = "the device did not answer"
			} else if received() >= most.bytes {
				stopped = tooManyBytes
			}
			continue
		}
		if room := most.entries - len(all.Files); len(entries) > room {
			missing(at.path, errs.New(errs.Unsupported, "limit", "stopped at %d files and directories, see --max-entries", most.entries))
			entries, stopped = entries[:room], "--max-entries was reached"
		}
		if received() >= most.bytes && stopped == "" {
			stopped = tooManyBytes
		}
		for _, e := range entries {
			add(below+string(e.Name), e)
		}
		for _, e := range slices.Backward(entries) { // so that the first one is next
			if e.IsDir() && (at.depth > 1 || !most.chosen) {
				left = append(left, directory{below + string(e.Name), at.depth - 1})
			}
		}
	}
	all.Complete = len(all.Incomplete) == 0
	return all, nil
}
