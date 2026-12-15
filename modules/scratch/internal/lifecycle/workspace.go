package lifecycle

import (
	"context"
	"errors"
	"fmt"

	"github.com/thebromo/nixos-config/scratch/internal/state"
)

// Workspace sets up the account's GitHub access and checkouts on a guest.
type Workspace interface {
	// LoginGitHub stores a token for gh, and git through gh.
	LoginGitHub(ctx context.Context, inst state.Instance, hostname, token string) error
	// CloneRepos clones the profile's repository list (~/.config/scratch/
	// repos) where nothing exists yet; ErrReposMissing if some failed.
	CloneRepos(ctx context.Context, inst state.Instance) error
}

// TokenSource reads a token for hostname on the operator's machine.
type TokenSource func(ctx context.Context, hostname string) (string, error)

// Errors of the workspace stage.
var (
	// ErrNoToken means no GitHub token is configured on this machine.
	ErrNoToken = errors.New("no GitHub token stored")
	// ErrReposMissing means some listed repositories could not be cloned.
	ErrReposMissing = errors.New("some repositories could not be cloned")
)

// GitHubHost is the host `up` logs in to and the repositories come from.
const GitHubHost = "github.com"

// stepGitHub records that the guest has a token for GitHubHost; it is
// handed over once, so later runs of `up` don't ask for the token again.
const stepGitHub = "github"

func reposKey(src state.Source) string { return "repos@" + src.ID() }

// workspace runs after the bootstrap: it hands the guest a GitHub token,
// once, if one is configured, then clones the listed repositories. Clone
// failures are reported, not fatal: the VM is usable and the next `up`
// retries them.
func (s *Service) workspace(ctx context.Context, inst *state.Instance) error {
	if !inst.StepDone(stepGitHub) {
		err := s.loginGitHub(ctx, inst, GitHubHost)
		if errors.Is(err, ErrNoToken) {
			s.say("note: no GitHub token configured on this machine; private repositories clone only if the VM already has one (`scratch auth %s`)", inst.Name)
		} else if err != nil {
			return err
		}
	}
	return s.cloneRepos(ctx, inst)
}

func (s *Service) loginGitHub(ctx context.Context, inst *state.Instance, hostname string) error {
	if s.GitHubToken == nil {
		return ErrNoToken
	}
	token, err := s.GitHubToken(ctx, hostname)
	if err != nil {
		return err
	}
	s.say("logging gh on %s in to %s", inst.SSHAlias, hostname)
	if err := s.Workspace.LoginGitHub(ctx, *inst, hostname, token); err != nil {
		return fmt.Errorf("logging gh in to %s: %w", hostname, err)
	}
	if hostname != GitHubHost || inst.StepDone(stepGitHub) {
		return nil
	}
	inst.Bootstrap = append(inst.Bootstrap, stepGitHub)
	return s.save(inst)
}

func (s *Service) cloneRepos(ctx context.Context, inst *state.Instance) error {
	if inst.Source == nil || inst.StepDone(reposKey(*inst.Source)) {
		return nil
	}
	s.say("cloning repositories")
	if err := s.Workspace.CloneRepos(ctx, *inst); err != nil {
		s.say("note: %v; `scratch up %s` tries again", err, inst.Name)
		return nil
	}
	inst.Bootstrap = append(inst.Bootstrap, reposKey(*inst.Source))
	return s.save(inst)
}

// AuthGitHub logs gh on the guest in to hostname with a fresh token, then
// clones what is still missing. It holds the instance lock, so it cannot
// race `down`, and reads the token only once the VM is bootstrapped.
func (s *Service) AuthGitHub(ctx context.Context, name, hostname string) error {
	if err := state.ValidateName(name); err != nil {
		return err
	}
	unlock, err := s.Store.Lock(name)
	if err != nil {
		return err
	}
	defer unlock()
	inst, ok, err := s.Store.Load(name)
	if err != nil {
		return err
	}
	if !ok {
		return fmt.Errorf("no scratch VM %q here; create it with `scratch up %s`", name, name)
	}
	if inst.Phase != state.PhaseBootstrapped && inst.Phase != state.PhaseReady {
		return fmt.Errorf("%w: %s is %s; run `scratch up %s` first", ErrNotReady, name, inst.Phase, name)
	}
	if err := s.loginGitHub(ctx, &inst, hostname); err != nil {
		return err
	}
	if hostname != GitHubHost {
		return nil
	}
	return s.cloneRepos(ctx, &inst)
}
