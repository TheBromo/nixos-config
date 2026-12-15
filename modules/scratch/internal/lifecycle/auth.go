package lifecycle

import (
	"context"
	"fmt"

	"github.com/thebromo/nixos-config/scratch/internal/state"
)

// GitHubLogin stores a GitHub token for gh, and git through gh, on a guest.
type GitHubLogin interface {
	LoginGitHub(ctx context.Context, inst state.Instance, hostname, token string) error
}

// TokenSource reads a token for hostname on the operator's machine.
type TokenSource func(ctx context.Context, hostname string) (string, error)

// AuthGitHub logs gh on the guest in to hostname with the token from read.
// It holds the instance lock, so it cannot race `down`, and reads the token
// only once the VM is known to be bootstrapped.
func (s *Service) AuthGitHub(ctx context.Context, name, hostname string, read TokenSource) error {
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
	token, err := read(ctx, hostname)
	if err != nil {
		return err
	}
	s.say("logging gh on %s in to %s", inst.SSHAlias, hostname)
	return s.GitHub.LoginGitHub(ctx, inst, hostname, token)
}
