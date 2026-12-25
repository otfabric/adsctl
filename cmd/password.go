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

// password asks for a password on the terminal, or reads the first line of
// stdin when fromStdin is set. It is no argument and no environment variable:
// other users of the machine can see the one, and child processes the other.
func (a *app) password(ctx context.Context, fromStdin bool, prompt string) (string, error) {
	t, read := a.terminal, a.passwordLine
	switch {
	case t != nil:
		_, _ = fmt.Fprint(a.prompt, output.Safe(prompt))
		defer func() { _, _ = fmt.Fprintln(a.prompt) }()
		read = t.readPassword
	case !fromStdin:
		return "", errs.New(errs.Usage, "usage", "stdin is no terminal to ask for the password: use --password-stdin")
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
	s, err := bufio.NewReader(io.LimitReader(a.in, maxPassword+1)).ReadString('\n')
	switch {
	case len(s) > maxPassword:
		return "", fmt.Errorf("the line on stdin has more than %d bytes", maxPassword)
	case errors.Is(err, io.EOF) && s == "":
		return "", errors.New("stdin is empty")
	case err != nil && !errors.Is(err, io.EOF):
		return "", err
	}
	return strings.TrimSuffix(strings.TrimSuffix(s, "\n"), "\r"), nil
}
