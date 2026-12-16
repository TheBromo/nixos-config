package lifecycle

import (
	"context"
	"fmt"
	"strings"

	"github.com/thebromo/nixos-config/scratch/internal/state"
)

// Attach gives this machine SSH and Rex access to a VM created on another
// one, using the VM's key from the shared key store. It reads the cloud but
// never changes it: the creating machine still owns the VM, its OpenTofu
// state and its key. Running it again refreshes the access, for instance
// after the VM was recreated.
func (s *Service) Attach(ctx context.Context, name, project string) (state.Instance, error) {
	if err := state.ValidateName(name); err != nil {
		return state.Instance{}, err
	}
	unlock, err := s.Store.Lock(name)
	if err != nil {
		return state.Instance{}, err
	}
	defer unlock()

	inst, exists, err := s.Store.Load(name)
	if err != nil {
		return inst, err
	}
	if exists && !inst.Attached {
		return inst, fmt.Errorf("%s: %w; `scratch up %s` manages it", name, ErrNotAttached, name)
	}
	project = or(project, s.Defaults.Project)
	r, err := s.Cloud.Describe(ctx, project, name)
	if err != nil {
		return inst, err
	}
	account, authorized, err := s.remoteAccess(ctx, r)
	if err != nil {
		return inst, err
	}

	if !exists {
		now := s.Clock.Now()
		inst = state.Instance{Name: name, Attached: true, CreatedAt: now}
	} else if inst.InstanceID != r.ID {
		s.say("%s was recreated (instance %s, was %s); refreshing access", name, r.ID, inst.InstanceID)
		inst.Bootstrap = nil
	}
	inst.InstanceName, inst.SSHAlias = r.Name, AliasPrefix+name
	inst.Spec = state.Spec{Project: r.Project, Zone: r.Zone, MachineType: r.MachineType}
	inst.Generation, inst.InstanceID, inst.BootDisk = r.Generation, r.ID, r.BootDisk
	inst.Account = account
	s.say("attaching to %s in %s (created by %s)", r.Name, r.Zone, or(r.Owner, "unknown"))

	if err := s.Access.AttachKey(ctx, &inst, authorized); err != nil {
		return inst, err
	}
	if err := s.advance(&inst, state.PhaseProvisioned, "attached to instance "+r.ID); err != nil {
		return inst, err
	}
	if err := s.connect(ctx, &inst); err != nil {
		return inst, s.fail(&inst, err)
	}
	if err := s.register(ctx, &inst); err != nil {
		return inst, s.fail(&inst, err)
	}
	return inst, nil
}

// remoteAccess is the guest account of r and the public keys that may log in
// to it.
func (s *Service) remoteAccess(ctx context.Context, r Remote) (state.Account, []string, error) {
	if r.OSLogin {
		account, err := s.Cloud.OSLoginAccount(ctx, r.Project)
		if err != nil {
			return account, nil, err
		}
		keys, err := s.Cloud.OSLoginKeys(ctx, r.Project)
		return account, keys, err
	}
	var user string
	var keys []string
	for _, entry := range r.SSHKeys {
		u, key, ok := strings.Cut(entry, ":")
		if !ok {
			continue
		}
		if user != "" && u != user {
			return state.Account{}, nil, fmt.Errorf("%s has SSH keys for more than one user (%s, %s); not a VM scratch configured", r.Name, user, u)
		}
		user = u
		keys = append(keys, strings.TrimSpace(key))
	}
	if user == "" {
		return state.Account{}, nil, fmt.Errorf("%s has no SSH key in its metadata", r.Name)
	}
	return state.Account{Mode: state.AccountMetadata, User: user, Home: "/home/" + user}, keys, nil
}

// DetachResult says what `detach` found.
type DetachResult struct {
	Found bool
}

// Detach removes this machine's access to an attached VM: the Rex host, the
// SSH alias and the pinned host keys. The VM and its key stay.
func (s *Service) Detach(ctx context.Context, name string) (DetachResult, error) {
	if err := state.ValidateName(name); err != nil {
		return DetachResult{}, err
	}
	unlock, err := s.Store.Lock(name)
	if err != nil {
		return DetachResult{}, err
	}
	defer unlock()

	inst, exists, err := s.Store.Load(name)
	if err != nil || !exists {
		return DetachResult{}, err
	}
	if !inst.Attached {
		return DetachResult{Found: true}, fmt.Errorf("%s: %w; `scratch down %s` deletes it", name, ErrNotAttached, name)
	}
	if err := s.cleanupLocal(ctx, &inst); err != nil {
		return DetachResult{Found: true}, s.fail(&inst, err)
	}
	if err := s.Store.Remove(name); err != nil {
		return DetachResult{Found: true}, fmt.Errorf("removing the record: %w", err)
	}
	return DetachResult{Found: true}, nil
}
