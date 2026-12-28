// SPDX-License-Identifier: MIT

package cmd

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"
	"golang.org/x/term"

	"github.com/otfabric/adsctl/internal/errs"
	"github.com/otfabric/adsctl/internal/output"
)

// maxPassword bounds the line read from stdin.
const maxPassword = 1024

// terminal reads a password without showing it.
type terminal interface {
	readPassword() (string, error)
	restore() // makes the terminal show input again
}

type stdinTerminal struct {
	fd    int
	state *term.State
}

func (t stdinTerminal) readPassword() (string, error) {
	b, err := term.ReadPassword(t.fd)
	return string(b), err
}

func (t stdinTerminal) restore() { _ = term.Restore(t.fd, t.state) }

// newTerminal returns nil when in is no terminal.
func newTerminal(in io.Reader) terminal {
	f, ok := in.(*os.File)
	if !ok {
		return nil
	}
	fd := int(f.Fd())
	state, err := term.GetState(fd)
	if err != nil {
		return nil
	}
	return stdinTerminal{fd, state}
}

// passwordFileVariable names the file with the password of a device.
const passwordFileVariable = "ADSCTL_PASSWORD_FILE"

// passwordFile is where the password of a device comes from: --password-file,
// or the variable when the flag is not given.
type passwordFile struct {
	name  string
	stdin bool // --password-stdin, the older way to write --password-file -
	set   *pflag.FlagSet
}

func (f *passwordFile) flags(cmd *cobra.Command) {
	f.set = cmd.Flags()
	f.set.StringVar(&f.name, "password-file", env(passwordFileVariable, ""), "`File` with the password in its first line, - for stdin (env "+passwordFileVariable+")")
	f.set.BoolVar(&f.stdin, "password-stdin", false, "Deprecated: the same as --password-file -")
}

// named is what the user calls the place that the name of the file is from.
func (f *passwordFile) named() string {
	if f.set.Changed("password-file") {
		return "--password-file"
	}
	return passwordFileVariable
}

// password returns the password of a device: the first line of the file, or of
// stdin for the name "-", and without a file the answer to a question on the
// terminal. It is no argument and not the value of an environment variable:
// other users of the machine can see the one, and child processes the other.
// A terminal as stdin is asked also with "-", and does not show the answer.
func (a *app) password(ctx context.Context, from *passwordFile, prompt string) (string, error) {
	t, read := a.terminal, a.passwordLine
	if from.stdin { // also before the variable: it is on the command line
		if from.set.Changed("password-file") {
			return "", errs.New(errs.Usage, "usage", "--password-stdin and --password-file are two places for the password: want one")
		}
		from.name = "-"
	}
	switch {
	case from.name != "" && from.name != "-":
		return readPassword(from.named(), from.name)
	case t != nil:
		_, _ = fmt.Fprint(a.prompt, output.Safe(prompt))
		defer func() { _, _ = fmt.Fprintln(a.prompt) }()
		read = t.readPassword
	case from.name == "":
		return "", errs.New(errs.Usage, "usage", "stdin is no terminal to ask for the password: use --password-file, with - for stdin")
	}
	type answer struct {
		text string
		err  error
	}
	got := make(chan answer, 1)
	go func() {
		s, err := read()
		got <- answer{s, err}
	}()
	select {
	case <-ctx.Done(): // the read cannot be stopped; it ends with the process
		if t != nil {
			t.restore()
		}
		return "", ctx.Err()
	case r := <-got:
		if r.err != nil {
			return "", errs.Invalid("no password: %w", r.err)
		}
		return r.text, nil
	}
}

func (a *app) passwordLine() (string, error) {
	line, err := bufio.NewReader(io.LimitReader(a.in, maxPassword+2)).ReadString('\n') // with the end of the line
	s := strings.TrimSuffix(strings.TrimSuffix(line, "\n"), "\r")
	switch {
	case len(s) > maxPassword:
		return "", fmt.Errorf("the line on stdin has more than %d bytes", maxPassword)
	case errors.Is(err, io.EOF) && line == "":
		return "", errors.New("stdin is empty")
	case err != nil && !errors.Is(err, io.EOF):
		return "", err
	}
	return s, nil
}

// readPassword returns the first line of a file. flag is the flag or the
// variable that named it.
func readPassword(flag, name string) (string, error) {
	f, err := openNamed(name)
	if err != nil {
		return "", errs.Invalid("%s: %w", flag, err)
	}
	defer func() { _ = f.Close() }()
	s, err := (&app{in: f}).passwordLine()
	if err != nil {
		return "", errs.Invalid("%s %s: no password of at most %d bytes in its first line", flag, name, maxPassword)
	}
	return s, nil
}
