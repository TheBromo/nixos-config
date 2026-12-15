// Package guest runs the bootstrap steps on a scratch VM over its SSH alias.
// Each step is an idempotent script in scripts/, sent on stdin, so a retried
// step on a half-finished guest converges instead of failing.
package guest

import (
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

// The pinned Nix release, verified against releases.nixos.org's .sha256.
const (
	NixVersion = "2.35.6"
	NixSHA256  = "b12ab64a291e41846b9da37b7f56eafa7683deaa267bafb2ed43440ab2f45f13"
)

//go:embed scripts/*.sh
var scripts embed.FS

// SSH implements lifecycle.Guest.
type SSH struct {
	Runner run.Runner
	Access *access.Local
}

var (
	_ lifecycle.Guest       = (*SSH)(nil)
	_ lifecycle.ProbeReader = (*SSH)(nil)
	_ lifecycle.Workspace   = (*SSH)(nil)
)

// CloneRepos implements lifecycle.Workspace.
func (g *SSH) CloneRepos(ctx context.Context, inst state.Instance) error {
	err := g.script(ctx, inst, "repos.sh", "sh", nil)
	if exit := (*run.ExitError)(nil); errors.As(err, &exit) && exit.Code == reposMissingExit {
		return fmt.Errorf("%w: %s", lifecycle.ErrReposMissing, strings.TrimSpace(exit.Stderr))
	}
	return err
}

// reposMissingExit is repos.sh's exit status when some clones failed.
const reposMissingExit = 3

// LoginGitHub implements lifecycle.Workspace. The token travels on stdin
// only: never in an argument, the environment or the operation log.
func (g *SSH) LoginGitHub(ctx context.Context, inst state.Instance, hostname, token string) error {
	body, err := scripts.ReadFile("scripts/github.sh")
	if err != nil {
		return err
	}
	cmd := g.Access.Command(inst, "sh -c "+quote(string(body))+" github.sh "+quote(hostname))
	cmd.Stdin = strings.NewReader(token + "\n")
	_, err = g.Runner.Run(ctx, cmd)
	return err
}

// ReadProbe implements lifecycle.ProbeReader.
func (g *SSH) ReadProbe(ctx context.Context, inst state.Instance) (string, error) {
	cmd := g.Access.Command(inst, "cat \"$HOME\"/"+quote(lifecycle.ProbeFile))
	cmd.Quiet = true
	out, err := g.Runner.Run(ctx, cmd)
	return strings.TrimSpace(string(out)), err
}

// Run implements lifecycle.Guest.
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
		// The docker group applies to new logins only.
		g.Access.Disconnect(ctx, inst)
		return nil
	case lifecycle.StepActivate:
		return g.script(ctx, inst, "activate.sh", "bash", nil, id)
	case lifecycle.StepShell:
		if inst.Account.Mode == state.AccountOSLogin {
			// OS Login owns the passwd entry; bash loads the profile instead.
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

// script runs scripts/name with interp on the guest. Without input the
// script itself is stdin; with input (an archive) it is passed inline.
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

func quoteAll(args []string) string {
	q := make([]string, len(args))
	for i, a := range args {
		q[i] = quote(a)
	}
	return strings.Join(q, " ")
}

// quote is POSIX single-quoting for the remote login shell.
func quote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
