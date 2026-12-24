// SPDX-License-Identifier: MIT

// Package cmd is the command tree of adsctl.
package cmd

import (
	"errors"
	"fmt"
	"io"
	"os"

	"github.com/spf13/cobra"

	"github.com/otfabric/adsctl/internal/buildinfo"
)

// Process exit codes (docs/exitcodes.md).
const (
	ExitOK       = 0
	ExitUsage    = 2
	ExitInternal = 10
)

// errOutput marks a result that could not be written.
var errOutput = errors.New("cannot write the result")

// SetBuildMeta is called from main before Execute; values come from ldflags -X main.*.
func SetBuildMeta(version, tag, commit, buildDate string) {
	buildinfo.Set(version, tag, commit, buildDate)
}

func newRootCmd() *cobra.Command {
	root := &cobra.Command{
		Use:   "adsctl",
		Short: "Command-line tool for ADS, the protocol of Beckhoff TwinCAT devices",
		Long: `adsctl is a command-line tool for ADS, the protocol of Beckhoff TwinCAT devices.

It is at its start: it prints its version and cannot talk to a device yet.`,
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.AddCommand(newVersionCmd())
	return root
}

func newVersionCmd() *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "version",
		Short: "Print the version of adsctl",
		Args:  cobra.NoArgs,
		RunE: func(cmd *cobra.Command, _ []string) error {
			info := buildinfo.Get("adsctl")
			line := info.String()
			if asJSON {
				line = info.JSON()
			}
			if _, err := fmt.Fprintln(cmd.OutOrStdout(), line); err != nil {
				return fmt.Errorf("%w: %w", errOutput, err)
			}
			return nil
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "Print the version as one JSON object")
	return cmd
}

// Execute runs adsctl with the arguments of the process and returns its exit code.
func Execute() int {
	return Run(os.Args[1:], os.Stdout, os.Stderr)
}

// Run executes adsctl with args and returns the exit code.
func Run(args []string, stdout, stderr io.Writer) int {
	root := newRootCmd()
	root.SetArgs(args)
	root.SetOut(stdout)
	root.SetErr(stderr)
	err := root.Execute()
	if err == nil {
		return ExitOK
	}
	_, _ = fmt.Fprintln(stderr, "error:", err)
	if errors.Is(err, errOutput) {
		return ExitInternal
	}
	return ExitUsage
}
