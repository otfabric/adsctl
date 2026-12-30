// SPDX-License-Identifier: MIT

// Package cmd is the command tree of adsctl.
package cmd

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/otfabric/adsctl/internal/buildinfo"
	"github.com/otfabric/adsctl/internal/errs"
	"github.com/otfabric/adsctl/internal/output"
)

// defaultTimeout is that of --timeout. The tests have a longer one: see TestMain.
var defaultTimeout = 5 * time.Second

// SetBuildMeta is called from main before Execute; values come from ldflags -X main.*.
func SetBuildMeta(version, tag, commit, buildDate string) {
	buildinfo.Set(version, tag, commit, buildDate)
}

// app is one run of adsctl.
type app struct {
	in          io.Reader
	terminal    terminal // of in, or nil
	out, errOut io.Writer
	prompt      io.Writer // stderr, also with --quiet
	format      string
	json        bool
	verbose     int
	quiet       bool
	started     bool // the command line was valid
	stream      bool // the output is a stream of records
	logger      *slog.Logger
	timeout     time.Duration
	utf8        bool // every STRING of the device is UTF-8
	listed      int  // the limit of the values in a table, or 0 for maxListed
}

func env(name, def string) string {
	if v := os.Getenv(name); v != "" {
		return v
	}
	return def
}

func newRootCmd() *cobra.Command { return newRoot(&app{out: io.Discard, errOut: io.Discard}) }

func newRoot(a *app) *cobra.Command {
	root := &cobra.Command{
		Use:   "adsctl",
		Short: "Command-line tool for ADS, the protocol of Beckhoff TwinCAT devices",
		Long: `adsctl talks ADS, the protocol of Beckhoff TwinCAT devices: it reads the state
and the symbols of a device, reads, writes and watches variables, calls methods,
finds devices, manages their routes and files, and can play a device itself.

A device is named by two addresses: --host, the TCP address of its AMS router,
and --target, its AMS NetID and port. The router answers only clients it has a
route to: --source is the AMS address adsctl uses for itself.

Commands that change a device need --yes. No request is ever repeated.
ADS has no encryption and no authentication: use it on protected networks.
Secure ADS has both: see --tls-cert of each command.`,
		SilenceUsage:  true,
		SilenceErrors: true,
		PersistentPreRunE: func(*cobra.Command, []string) error {
			if a.format != "text" && a.format != "json" {
				return errs.New(errs.Usage, "usage", "--format %q: want text or json", a.format)
			}
			if a.timeout <= 0 {
				return errs.New(errs.Usage, "usage", "--timeout %v: must be positive", a.timeout)
			}
			a.json, a.started = a.format == "json", true
			level := slog.LevelWarn
			if a.verbose > 0 {
				level = slog.LevelInfo
			}
			if a.quiet {
				a.errOut = io.Discard
			}
			a.logger = slog.New(slog.NewTextHandler(a.errOut, &slog.HandlerOptions{Level: level}))
			return nil
		},
	}
	f := root.PersistentFlags()
	f.StringVar(&a.format, "format", env("ADSCTL_FORMAT", "text"), "Output `format`: text or json (env ADSCTL_FORMAT)")
	f.DurationVar(&a.timeout, "timeout", defaultTimeout, "Time limit of connecting and of each request")
	f.CountVarP(&a.verbose, "verbose", "v", "Log connections to stderr")
	f.BoolVarP(&a.quiet, "quiet", "q", false, "Write no warnings or log to stderr")
	_ = root.RegisterFlagCompletionFunc("format", cobra.FixedCompletions([]string{"text", "json"}, cobra.ShellCompDirectiveNoFileComp))
	root.AddCommand(newInfoCmd(a), newStateCmd(a), newControlCmd(a), newSymbolsCmd(a), newReadCmd(a), newWriteCmd(a), newWatchCmd(a), newSumCmd(a), newMethodsCmd(a), newCallCmd(a), newDiscoverCmd(a), newFingerprintCmd(a), newDoctorCmd(a), newMemoryCmd(a), newRouteCmd(a), newFileCmd(a), newSnapshotCmd(a), newProjectCmd(a), newCaptureCmd(a), newSystemCmd(a), newRegistryCmd(a), newDiagnosisCmd(a), newRealtimeCmd(a), newRouterCmd(a), newLicenseCmd(a), newLogCmd(a), newEtherCATCmd(a), newAxisCmd(a), newRequestCmd(a), newServeCmd(a), newGenerateCmd(a), newVersionCmd(a))
	return root
}

func newVersionCmd(a *app) *cobra.Command {
	var asJSON bool
	cmd := &cobra.Command{
		Use:   "version",
		Short: "Print the version of adsctl",
		Args:  cobra.NoArgs,
		RunE: func(*cobra.Command, []string) error {
			info := buildinfo.Get("adsctl")
			line := info.String()
			if asJSON || a.json {
				line = info.JSON()
			}
			_, err := fmt.Fprintln(a.out, line)
			return written(err)
		},
	}
	cmd.Flags().BoolVar(&asJSON, "json", false, "Print the version as one JSON object, like --format json")
	return cmd
}

// written wraps the error of a write to stdout.
func written(err error) error {
	if err == nil {
		return nil
	}
	return errs.New(errs.Internal, "output", "cannot write the result: %w", err)
}

func (a *app) result(command, text string, result any) error {
	return written(output.Result(a.out, a.json, command, text, result))
}

func (a *app) record(typ, text string, record any) error {
	return written(output.Record(a.out, a.json, typ, text, record))
}

func (a *app) warn(format string, args ...any) {
	_, _ = fmt.Fprintf(a.errOut, "warning: "+format+"\n", args...)
}

var outcomes = map[string]string{
	errs.NotSent:  "not_sent: the device did not get the change",
	errs.Unknown:  "unknown: the device may have made the change, so check before you repeat it",
	errs.Refused:  "refused: the device answered with an error",
	errs.Accepted: "accepted: the device accepted the request, so do not repeat it",
}

// change runs a command that changes the device. do sets sent when it calls
// the request that does it; every failure before that is one of a change that
// was not sent.
func change(do func(sent *bool) error) error {
	var sent bool
	err := do(&sent)
	if err == nil || sent {
		return err
	}
	return errs.WithOutcome(err, errs.NotSent)
}

// accepted reports a change that the device accepted.
func (a *app) accepted(command, text string, result any) error {
	if err := a.result(command, text, result); err != nil {
		return errs.WithOutcome(err, errs.Accepted)
	}
	return nil
}

// confirmed refuses a change without --yes.
func confirmed(yes bool, what string) error {
	if yes {
		return nil
	}
	return errs.New(errs.Usage, "confirmation_required", "%s changes the device: add --yes to do it", what)
}

func yesFlag(cmd *cobra.Command, yes *bool) {
	cmd.Flags().BoolVar(yes, "yes", false, "Do it: without this flag nothing is sent")
}

// outputGrace is how long a write may take after the signal that ends adsctl.
const outputGrace = time.Second

// Execute runs adsctl with the arguments of the process and returns its exit
// code. SIGINT and SIGTERM end it.
func Execute() int {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	signal.Ignore(syscall.SIGPIPE) // a closed pipe is an error to report, with what happened to the device
	context.AfterFunc(ctx, stop)   // a second signal ends the process at once
	return Run(ctx, os.Args[1:], os.Stdout, os.Stderr)
}

// Run executes adsctl with args and returns the exit code.
func Run(ctx context.Context, args []string, stdout, stderr io.Writer) int {
	return runWith(ctx, args, os.Stdin, newTerminal(os.Stdin), stdout, stderr)
}

func runWith(ctx context.Context, args []string, stdin io.Reader, t terminal, stdout, stderr io.Writer) int {
	// Goroutines of go-ads write the log, and a pipe that nobody reads must not
	// keep the process from ending.
	stdout, stderr = output.NewBounded(ctx, stdout, outputGrace), output.NewBounded(ctx, stderr, outputGrace)
	a := &app{in: stdin, terminal: t, out: stdout, errOut: stderr, prompt: stderr}
	root := newRoot(a)
	root.SetArgs(args)
	root.SetOut(stdout)
	root.SetErr(stderr)
	err := root.ExecuteContext(ctx)
	switch {
	case err == nil:
		return errs.ExitOK
	case errors.Is(err, errs.ErrStopped):
		return errs.ExitInterrupted
	case errors.Is(err, errs.ErrPartial):
		return errs.ExitPartial
	case errors.Is(err, errs.ErrFindings):
		return errs.ExitFindings
	}
	e := errs.Classify(err)
	if !a.started && e.Kind != errs.Usage { // cobra's own errors
		e = errs.New(errs.Usage, "usage", "%w", err)
	}
	if a.json || !a.started && wantsJSON(args) {
		if output.Error(stdout, a.stream, e) == nil || output.Error(stderr, true, e) == nil {
			return e.ExitCode()
		}
	}
	_, _ = fmt.Fprintln(stderr, "error:", output.Safe(e.Message))
	if e.Outcome != "" {
		_, _ = fmt.Fprintf(stderr, "outcome: %s\n", outcomes[e.Outcome])
	}
	if e.File != nil {
		_, _ = fmt.Fprintln(stderr, "file:", output.Safe(e.File.String()))
	}
	if e.Hint != "" {
		_, _ = fmt.Fprintln(stderr, "hint:", e.Hint)
	}
	if !a.started && strings.Contains(e.Message, "shorthand") {
		_, _ = fmt.Fprintln(stderr, "A negative value looks like a flag: put -- in front of the arguments, as in: adsctl write --yes -- Main.x -5")
	}
	return e.ExitCode()
}

// wantsJSON looks for the format on a command line that could not be parsed.
func wantsJSON(args []string) bool {
	format := os.Getenv("ADSCTL_FORMAT")
	for i, arg := range args {
		if arg == "--" {
			break
		}
		if v, ok := strings.CutPrefix(arg, "--format="); ok {
			format = v
		} else if arg == "--format" && i+1 < len(args) {
			format = args[i+1]
		}
	}
	return format == "json"
}
