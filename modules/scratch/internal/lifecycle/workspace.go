package lifecycle

import (
	"context"
	"errors"
	"fmt"

	"github.com/thebromo/nixos-config/scratch/internal/state"
)

// Workspace sets up GitHub access and the repository checkouts for the
// account on a guest.
type Workspace interface {
	// LoginGitHub logs gh on the guest in to hostname with token. git uses
	// gh to get credentials, so git can use the token too.
	LoginGitHub(ctx context.Context, inst state.Instance, hostname, token string) error
	// CloneRepos clones each repository listed by the profile in
	// ~/.config/scratch/repos whose path does not exist yet. It returns
	// ErrReposMissing if some clones failed.
	CloneRepos(ctx context.Context, inst state.Instance) error
	// StoreAgentKeys stores the API keys for claude_api and codex_api on the
	// guest.
	StoreAgentKeys(ctx context.Context, inst state.Instance, keys []byte) error
}

// TokenSource reads the GitHub token for hostname on the operator's
// machine.
type TokenSource func(ctx context.Context, hostname string) (string, error)

// Errors of the workspace step.
var (
	// ErrNoToken means no GitHub token is configured on this machine.
	ErrNoToken = errors.New("no GitHub token stored")
	// ErrReposMissing means some listed repositories could not be cloned.
	ErrReposMissing = errors.New("some repositories could not be cloned")
)

// GitHubHost is the GitHub host that `up` logs in to and that the
// repositories are cloned from.
const GitHubHost = "github.com"

// stepGitHub marks in Instance.Bootstrap that the guest has a token for
// GitHubHost. The token is handed over only once, so later runs of `up`
// don't ask for it again.
const stepGitHub = "github"

// stepAgentKeys marks in Instance.Bootstrap that the guest has the API keys
// of the agents. Like the GitHub token, `up` hands them over only once.
const stepAgentKeys = "agent-keys"

// reposKey marks in Instance.Bootstrap that the repositories listed by the
// snapshot src are cloned.
func reposKey(src state.Source) string { return "repos@" + src.ID() }

// workspace runs after the bootstrap. It hands the guest a GitHub token once,
// if one is configured, then clones the listed repositories and hands over the
// agents' API keys. A failed clone or missing API keys are reported but do not
// stop `up`: the VM is usable, and the next `up` tries again.
func (s *Service) workspace(ctx context.Context, inst *state.Instance) error {
	if !inst.StepDone(stepGitHub) {
		err := s.loginGitHub(ctx, inst, GitHubHost)
		if errors.Is(err, ErrNoToken) {
			s.say("note: no GitHub token configured on this machine; private repositories clone only if the VM already has one (`scrat auth %s`)", inst.Name)
		} else if err != nil {
			return err
		}
	}
	if err := s.cloneRepos(ctx, inst); err != nil {
		return err
	}
	if !inst.StepDone(stepAgentKeys) {
		if err := s.storeAgentKeys(ctx, inst); err != nil {
			s.say("note: %v; `scrat auth %s` tries again", err, inst.Name)
		}
	}
	return nil
}

// storeAgentKeys reads the agents' API keys on this machine and stores them
// on the guest. It does nothing when no source for them is configured.
func (s *Service) storeAgentKeys(ctx context.Context, inst *state.Instance) error {
	if s.AgentKeys == nil {
		return nil
	}
	keys, err := s.AgentKeys(ctx)
	if err != nil {
		return err
	}
	s.say("storing the API keys for claude_api and codex_api on %s", inst.SSHAlias)
	if err := s.Workspace.StoreAgentKeys(ctx, *inst, keys); err != nil {
		return fmt.Errorf("storing the agents' API keys: %w", err)
	}
	if inst.StepDone(stepAgentKeys) {
		return nil
	}
	inst.Bootstrap = append(inst.Bootstrap, stepAgentKeys)
	return s.save(inst)
}

// loginGitHub reads the token for hostname on this machine and logs gh on
// the guest in with it. It returns ErrNoToken when no token source is
// configured.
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

// cloneRepos clones the listed repositories unless that is already marked as
// done for the current snapshot. A failure only prints a note.
func (s *Service) cloneRepos(ctx context.Context, inst *state.Instance) error {
	if inst.Source == nil || inst.StepDone(reposKey(*inst.Source)) {
		return nil
	}
	s.say("cloning repositories")
	if err := s.Workspace.CloneRepos(ctx, *inst); err != nil {
		s.say("note: %v; `scrat up %s` tries again", err, inst.Name)
		return nil
	}
	inst.Bootstrap = append(inst.Bootstrap, reposKey(*inst.Source))
	return s.save(inst)
}

// AuthGitHub implements `scrat auth`. It logs gh on the guest in to hostname
// with a fresh token, then, for GitHubHost, clones the repositories that are
// still missing and replaces the agents' API keys. It holds the instance
// lock, so it cannot run at the same time as `down`. It reads the token only
// after checking that the VM is bootstrapped.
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
		return fmt.Errorf("no scratch VM %q here; create it with `scrat up %s`", name, name)
	}
	if inst.Phase != state.PhaseBootstrapped && inst.Phase != state.PhaseReady {
		return fmt.Errorf("%w: %s is %s; run `scrat up %s` first", ErrNotReady, name, inst.Phase, name)
	}
	if err := s.loginGitHub(ctx, &inst, hostname); err != nil {
		return err
	}
	if hostname != GitHubHost {
		return nil
	}
	if err := s.cloneRepos(ctx, &inst); err != nil {
		return err
	}
	return s.storeAgentKeys(ctx, &inst)
}
