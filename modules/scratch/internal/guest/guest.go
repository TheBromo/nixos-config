// Package guest runs commands on a scratch VM, called the guest, over its
// SSH alias. It runs the bootstrap steps that install Nix and the Home
// Manager profile, and it sets up GitHub access and the repository clones.
//
// Each step is a shell script from scripts/, sent over SSH. The scripts are
// safe to run again: a step that failed halfway can be retried, and it
// finishes the work instead of failing on what is already done.
package guest

import (
	"bytes"
	"context"
	"embed"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/thebromo/nixos-config/scratch/internal/access"
	"github.com/thebromo/nixos-config/scratch/internal/lifecycle"
	"github.com/thebromo/nixos-config/scratch/internal/run"
	"github.com/thebromo/nixos-config/scratch/internal/state"
)

// NixVersion is the Nix release installed on the guest. NixSHA256 is the
// SHA-256 checksum of its installer archive, as published in the .sha256
// file on releases.nixos.org. The guest refuses an archive that does not
// match.
const (
	NixVersion = "2.35.6"
	NixSHA256  = "b12ab64a291e41846b9da37b7f56eafa7683deaa267bafb2ed43440ab2f45f13"
)

// scripts holds the step scripts, built into the binary.
//
//go:embed scripts/*.sh
var scripts embed.FS

// SSH implements lifecycle.Guest, lifecycle.ProbeReader and
// lifecycle.Workspace by running commands over SSH.
type SSH struct {
	Runner run.Runner
	// Access builds the ssh commands and closes shared connections.
	Access *access.Local
}

var (
	_ lifecycle.Guest       = (*SSH)(nil)
	_ lifecycle.ProbeReader = (*SSH)(nil)
	_ lifecycle.Workspace   = (*SSH)(nil)
)

// CloneRepos implements lifecycle.Workspace. It clones the profile's
// repositories that are not on the guest yet. If some clones fail, the error
// wraps lifecycle.ErrReposMissing.
func (g *SSH) CloneRepos(ctx context.Context, inst state.Instance) error {
	err := g.script(ctx, inst, "repos.sh", "sh", nil)
	if exit := (*run.ExitError)(nil); errors.As(err, &exit) && exit.Code == reposMissingExit {
		return fmt.Errorf("%w: %s", lifecycle.ErrReposMissing, strings.TrimSpace(exit.Stderr))
	}
	return err
}

// reposMissingExit is the exit status of repos.sh when some clones failed.
const reposMissingExit = 3

// LoginGitHub implements lifecycle.Workspace. It logs gh on the guest in to
// hostname with token. The token is sent only on standard input. It never
// appears in a command argument, an environment variable or the log.
func (g *SSH) LoginGitHub(ctx context.Context, inst state.Instance, hostname, token string) error {
	return g.script(ctx, inst, "github.sh", "sh", strings.NewReader(token+"\n"), hostname)
}

// StoreAgentKeys implements lifecycle.Workspace. Like the GitHub token, the
// keys are sent only on standard input.
func (g *SSH) StoreAgentKeys(ctx context.Context, inst state.Instance, keys []byte) error {
	return g.script(ctx, inst, "agents.sh", "sh", bytes.NewReader(keys))
}

// ReadProbe implements lifecycle.ProbeReader. It returns the contents of
// lifecycle.ProbeFile on the guest.
func (g *SSH) ReadProbe(ctx context.Context, inst state.Instance) (string, error) {
	cmd := g.Access.Command(inst, "cat \"$HOME\"/"+quote(lifecycle.ProbeFile))
	cmd.Quiet = true
	out, err := g.Runner.Run(ctx, cmd)
	return strings.TrimSpace(string(out)), err
}

// Run implements lifecycle.Guest. It runs one bootstrap step.
func (g *SSH) Run(ctx context.Context, inst state.Instance, step lifecycle.Step, snap lifecycle.Snapshot) error {
	id := snap.Source.ID()
	switch step {
	case lifecycle.StepNix:
		return g.script(ctx, inst, "nix.sh", "bash", nil, NixVersion, NixSHA256)
	case lifecycle.StepSource:
		f, err := os.Open(snap.Archive)
		if err != nil {
			return err
		}
		defer f.Close() //nolint:errcheck // read-only
		return g.script(ctx, inst, "source.sh", "bash", f, id)
	case lifecycle.StepCaches:
		return g.script(ctx, inst, "caches.sh", "bash", nil, id)
	case lifecycle.StepLinger:
		return g.script(ctx, inst, "linger.sh", "bash", nil)
	case lifecycle.StepDocker:
		if err := g.script(ctx, inst, "docker.sh", "bash", nil, id); err != nil {
			return err
		}
		// Membership in the docker group only takes effect on a new
		// login, so close the shared connection.
		g.Access.Disconnect(ctx, inst)
		return nil
	case lifecycle.StepActivate:
		if inst.Tailscale {
			return g.script(ctx, inst, "activate.sh", "bash", nil, id, inst.InstanceName)
		}
		return g.script(ctx, inst, "activate.sh", "bash", nil, id)
	case lifecycle.StepShell:
		if inst.Account.Mode == state.AccountOSLogin {
			// OS Login manages the account's passwd entry, so its login
			// shell cannot be changed. bash loads the profile instead.
			return nil
		}
		if err := g.script(ctx, inst, "shell.sh", "bash", nil); err != nil {
			return err
		}
		g.Access.Disconnect(ctx, inst)
		return nil
	case lifecycle.StepVerify:
		return g.script(ctx, inst, "verify.sh", "sh", nil, id, string(inst.Account.Mode))
	}
	return fmt.Errorf("unknown bootstrap step %q", step)
}

// script runs scripts/name on the guest with the interpreter interp and the
// given arguments. Without input, the script is sent on standard input.
// With input, such as an archive or a token, input goes to standard input
// and the script is passed on the command line instead.
func (g *SSH) script(ctx context.Context, inst state.Instance, name, interp string, input io.Reader, args ...string) error {
	body, err := scripts.ReadFile("scripts/" + name)
	if err != nil {
		return err
	}
	var remote string
	stdin := input
	if input == nil {
		remote = interp + " -s -- " + quoteAll(args)
		stdin = strings.NewReader(string(body))
	} else {
		remote = interp + " -c " + quote(string(body)) + " " + quote(name) + " " + quoteAll(args)
	}
	cmd := g.Access.Command(inst, remote)
	cmd.Stdin = stdin
	_, err = g.Runner.Run(ctx, cmd)
	return err
}

// quoteAll quotes each argument and joins them with spaces.
func quoteAll(args []string) string {
	q := make([]string, len(args))
	for i, a := range args {
		q[i] = quote(a)
	}
	return strings.Join(q, " ")
}

// quote wraps s in single quotes for the remote login shell, so the shell
// passes it on unchanged. It works in any POSIX shell.
func quote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
