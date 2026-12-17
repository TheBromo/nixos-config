// Package run starts external commands such as gcloud, tofu, ssh and rex.
// It writes their full output to the operation log instead of the terminal,
// so the terminal shows only progress while the log keeps every detail.
package run

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// GracePeriod is how long an interrupted command gets to exit on its own
// before it is killed.
const GracePeriod = 3 * time.Minute

// Command describes one process to start.
type Command struct {
	// Name is the program to run, either a path or a name looked up on PATH.
	Name string
	Args []string
	// Env holds extra "KEY=value" entries added to the environment that
	// scrat itself runs with.
	Env []string
	// Dir is the working directory. Empty means the current directory.
	Dir   string
	Stdin io.Reader
	// Quiet keeps stdout out of the log. Use it for output that is parsed,
	// such as JSON, or that holds secrets. Stderr is always logged.
	Quiet bool
}

// String returns the program and its arguments separated by spaces, as
// written to the log.
func (c Command) String() string {
	return strings.Join(append([]string{c.Name}, c.Args...), " ")
}

// Runner runs a command and returns its standard output. Exec is the real
// implementation. Tests use fakes that return prepared output.
type Runner interface {
	Run(ctx context.Context, cmd Command) ([]byte, error)
}

// ExitError reports a command that started but exited with a non-zero
// status.
type ExitError struct {
	// Command is the program's base name and its subcommand, if any, such
	// as "gcloud compute".
	Command string
	// Code is the exit status.
	Code int
	// Stderr holds the last few lines of the standard error output.
	Stderr string
}

func (e *ExitError) Error() string {
	msg := fmt.Sprintf("%s: exit status %d", e.Command, e.Code)
	if e.Stderr != "" {
		msg += ": " + e.Stderr
	}
	return msg
}

// Exec is the Runner that starts real processes. It appends each command
// line and its output to Log. A nil Log discards them.
type Exec struct {
	Log io.Writer
}

// Run starts cmd, waits for it and returns its stdout. If the command exits
// with a non-zero status, the error is an *ExitError. If ctx is cancelled,
// the process is sent an interrupt signal and given GracePeriod to exit.
func (r Exec) Run(ctx context.Context, cmd Command) ([]byte, error) {
	c := exec.CommandContext(ctx, cmd.Name, cmd.Args...)
	// On cancellation, send an interrupt and wait instead of killing the
	// process. A killed `tofu apply` can lose track of resources it just
	// created.
	c.Cancel = func() error { return c.Process.Signal(os.Interrupt) }
	c.WaitDelay = GracePeriod
	c.Env = append(os.Environ(), cmd.Env...)
	c.Dir = cmd.Dir
	c.Stdin = cmd.Stdin
	var stdout, stderr bytes.Buffer
	log := r.Log
	if log == nil {
		log = io.Discard
	}
	fmt.Fprintf(log, "\n$ %s\n", cmd) //nolint:errcheck // best-effort log
	if cmd.Quiet {
		c.Stdout = &stdout
	} else {
		c.Stdout = io.MultiWriter(&stdout, log)
	}
	c.Stderr = io.MultiWriter(&stderr, log)
	err := c.Run()
	if ctxErr := ctx.Err(); ctxErr != nil && err != nil {
		return stdout.Bytes(), fmt.Errorf("%s interrupted: %w", filepath.Base(cmd.Name), ctxErr)
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) {
		return stdout.Bytes(), &ExitError{Command: strings.TrimSpace(filepath.Base(cmd.Name) + " " + firstArg(cmd.Args)), Code: exitErr.ExitCode(), Stderr: tail(stderr.String(), 6)}
	}
	if err != nil {
		return stdout.Bytes(), fmt.Errorf("running %s: %w", cmd.Name, err)
	}
	return stdout.Bytes(), nil
}

// firstArg returns the first argument if it looks like a subcommand, that
// is, if it does not start with "-".
func firstArg(args []string) string {
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		return ""
	}
	return args[0]
}

// tail returns the last lines of s, without surrounding whitespace.
func tail(s string, lines int) string {
	parts := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(parts) > lines {
		parts = parts[len(parts)-lines:]
	}
	return strings.TrimSpace(strings.Join(parts, "\n"))
}
