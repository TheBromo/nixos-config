package lifecycle

import (
	"cmp"
	"context"
	"fmt"
	"strings"

	"github.com/thebromo/nixos-config/scratch/internal/state"
)

// Attach gives this machine SSH and Rex access to a VM that another machine
// created. If the VM's Rex server is on the tailnet, the Rex host uses the
// tailnet address first. It uses the VM's SSH key from the shared key store (1Password).
// Attach reads from GCP but never changes anything there: the machine that
// created the VM still owns the VM, its OpenTofu state and its key. Running
// Attach again refreshes the access, for example after the VM was recreated.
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
		return inst, fmt.Errorf("%s: %w; `scrat up %s` manages it", name, ErrNotAttached, name)
	}
	project = cmp.Or(project, s.Defaults.Project)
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
	s.say("attaching to %s in %s (created by %s)", r.Name, r.Zone, cmp.Or(r.Owner, "unknown"))

	if err := s.Access.AttachKey(ctx, &inst, authorized); err != nil {
		return inst, err
	}
	if err := s.advance(&inst, state.PhaseProvisioned, "attached to instance "+r.ID); err != nil {
		return inst, err
	}
	if err := s.connect(ctx, &inst); err != nil {
		return inst, s.fail(&inst, err)
	}
	s.findTailnet(ctx, &inst)
	if err := s.register(ctx, &inst); err != nil {
		return inst, s.fail(&inst, err)
	}
	return inst, nil
}

// remoteAccess returns the guest account on r and the public keys that may
// log in as that account.
func (s *Service) remoteAccess(ctx context.Context, r RemoteVM) (state.Account, []string, error) {
	if r.OSLogin {
		account, err := s.Cloud.OSLoginAccount(ctx, r.Project)
		if err != nil {
			return account, nil, err
		}
		keys, err := s.Cloud.OSLoginKeys(ctx, r.Project)
		return account, keys, err
	}
	// scrat writes exactly one "user:key" entry. If it is missing, keys
	// stays empty and AttachKey finds no authorized key.
	var user string
	var keys []string
	for _, entry := range r.SSHKeys {
		u, key, _ := strings.Cut(entry, ":")
		user, keys = u, append(keys, strings.TrimSpace(key))
	}
	return state.Account{Mode: state.AccountMetadata, User: user, Home: "/home/" + user}, keys, nil
}

// DetachResult reports what Detach found.
type DetachResult struct {
	// Found is false when there was no local record, so there was nothing
	// to do.
	Found bool
}

// Detach removes this machine's access to an attached VM: the Rex host, the
// SSH alias and the pinned host keys, and then the record. The VM and its
// key stay. Detach of a name without a record succeeds and does nothing.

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
		return DetachResult{Found: true}, fmt.Errorf("%s: %w; `scrat down %s` deletes it", name, ErrNotAttached, name)
	}
	if err := s.cleanupLocal(ctx, &inst); err != nil {
		return DetachResult{Found: true}, s.fail(&inst, err)
	}
	if err := s.Store.Remove(name); err != nil {
		return DetachResult{Found: true}, fmt.Errorf("removing the record: %w", err)
	}
	return DetachResult{Found: true}, nil
}
