// Package run executes external commands (gcloud, tofu, ssh, rex) and keeps
// their complete output in the operation log rather than on the terminal.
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

// GracePeriod is how long an interrupted command may take to exit.
const GracePeriod = 3 * time.Minute

// Command is one process invocation.
type Command struct {
	Name  string
	Args  []string
	Env   []string // added to the inherited environment
	Dir   string
	Stdin io.Reader
	// Quiet keeps stdout out of the log, for output that is parsed (JSON)
	// or sensitive. Stderr is always logged.
	Quiet bool
}

func (c Command) String() string {
	return strings.Join(append([]string{c.Name}, c.Args...), " ")
}

// Runner runs commands. Tests replace it with a fake.
type Runner interface {
	Run(ctx context.Context, cmd Command) ([]byte, error)
}

// ExitError is a command that ran and failed.
type ExitError struct {
	Command string
	Code    int
	// Stderr is the tail of the standard error output.
	Stderr string
}

func (e *ExitError) Error() string {
	msg := fmt.Sprintf("%s: exit status %d", e.Command, e.Code)
	if e.Stderr != "" {
		msg += ": " + e.Stderr
	}
	return msg
}

// Exec runs real processes, appending their output to Log.
type Exec struct {
	Log io.Writer
}

// Run returns stdout. Stdout and stderr are both appended to the log.
func (r Exec) Run(ctx context.Context, cmd Command) ([]byte, error) {
	c := exec.CommandContext(ctx, cmd.Name, cmd.Args...)
	// On cancellation ask politely and wait: a killed `tofu apply` can lose
	// the state of resources it just created.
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

// firstArg is the subcommand, if the command has one.
func firstArg(args []string) string {
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		return ""
	}
	return args[0]
}

func tail(s string, lines int) string {
	parts := strings.Split(strings.TrimRight(s, "\n"), "\n")
	if len(parts) > lines {
		parts = parts[len(parts)-lines:]
	}
	return strings.TrimSpace(strings.Join(parts, "\n"))
}
