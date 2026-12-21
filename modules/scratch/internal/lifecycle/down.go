package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/thebromo/nixos-config/scratch/internal/state"
)

// DownResult reports what Down found.
type DownResult struct {
	// Found is false when there was no local record, so there was nothing
	// to do.
	Found bool
}

// Down deletes the VM and its boot disk, then removes the local access (the
// Rex host, the SSH alias and the SSH key) and finally the record. The
// record notes each finished stage, so if a stage fails, running Down again
// continues where it stopped:
//
//   - If deleting the VM fails, the record, the SSH access and the OpenTofu
//     state are kept, and the phase is destroying. Both `up` and `down` can
//     continue from there.
//   - If the local cleanup fails after the VM is gone, the record is kept in
//     the cleanup-pending phase only to remember what is left to remove. The
//     next Down only retries the cleanup, and `up` refuses to run until then.
//
// Down of a name without a record succeeds and does nothing. Down refuses an
// attached instance, because only the machine that created the VM may
// delete it.
func (s *Service) Down(ctx context.Context, name string) (DownResult, error) {
	if err := state.ValidateName(name); err != nil {
		return DownResult{}, err
	}
	unlock, err := s.Store.Lock(name)
	if err != nil {
		return DownResult{}, err
	}
	defer unlock()

	inst, exists, err := s.Store.Load(name)
	if err != nil {
		return DownResult{}, err
	}
	if !exists {
		return DownResult{Found: false}, nil
	}
	if inst.Attached {
		return DownResult{Found: true}, fmt.Errorf("%s is %w; `scrat detach %s` removes the access here, the creating machine deletes the VM", name, ErrAttached, name)
	}

	if inst.Phase != state.PhaseCleanupPending {
		if err := s.destroy(ctx, &inst); err != nil {
			return DownResult{Found: true}, s.fail(&inst, err)
		}
	}
	if err := s.cleanupLocal(ctx, &inst); err != nil {
		return DownResult{Found: true}, s.fail(&inst, fmt.Errorf("%w: %w", ErrLocalCleanup, err))
	}
	if err := s.Store.Remove(name); err != nil {
		return DownResult{Found: true}, fmt.Errorf("%w: removing the record: %w", ErrLocalCleanup, err)
	}
	return DownResult{Found: true}, nil
}

// destroy signs the VM out of the tailnet, deletes the VM and its boot disk
// through the instance's OpenTofu state, then confirms through the API that
// both are gone.
func (s *Service) destroy(ctx context.Context, inst *state.Instance) error {
	if err := s.advance(inst, state.PhaseDestroying, "down"); err != nil {
		return err
	}
	if err := s.leaveTailnet(ctx, inst); err != nil {
		return err
	}
	if _, err := os.Stat(s.tofuDir(inst.Name) + "/terraform.tfstate"); err == nil {
		s.say("destroying %s and its boot disk", inst.InstanceName)
		if err := s.Cloud.DestroyInstance(ctx, s.tofuDir(inst.Name)); err != nil {
			return err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return err
	} else if inst.InstanceID != "" {
		// Without the state there is no safe way to know which VM is ours.
		// Deleting by name could hit somebody else's VM, so stop instead.
		return fmt.Errorf("%w, but instance %s (%s) was recorded; delete it by hand after checking it", ErrNoState, inst.InstanceName, inst.InstanceID)
	}
	// An apply may have created the VM even if its ID was never recorded,
	// so the check below runs in every case.
	obs, err := s.Cloud.Observe(ctx, *inst)
	if err != nil {
		return fmt.Errorf("confirming deletion: %w", err)
	}
	switch {
	case obs.Exists && (inst.InstanceID == "" || obs.ID == inst.InstanceID):
		return fmt.Errorf("%w: instance %s", ErrStillExists, inst.InstanceName)
	case obs.Exists:
		s.say("note: %s now has ID %s, not the recorded %s; that VM is not ours and is left alone", inst.InstanceName, obs.ID, inst.InstanceID)
	}
	if obs.DiskExists {
		return fmt.Errorf("%w: boot disk %s", ErrStillExists, inst.BootDisk)
	}
	return s.advance(inst, state.PhaseCleanupPending, "VM and boot disk deleted")
}

// cleanupLocal removes this machine's access to the VM: the Rex host, then
// everything Access.Remove deletes.
func (s *Service) cleanupLocal(ctx context.Context, inst *state.Instance) error {
	// Remove the Rex host first. Rex reaches it through the SSH alias,
	// which is removed below.

	if err := s.unregister(ctx, inst); err != nil {
		return fmt.Errorf("removing the Rex host: %w", err)
	}
	s.say("removing local access for %s", inst.SSHAlias)
	if err := s.Access.Remove(ctx, inst); err != nil {
		return err
	}
	return s.save(inst)
}
