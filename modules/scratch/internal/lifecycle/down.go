package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/thebromo/nixos-config/scratch/internal/state"
)

// DownResult says what `down` found.
type DownResult struct {
	// Found is false when there was no local record: nothing to do.
	Found bool
}

// Down destroys the VM and its disk, then removes the local artifacts and
// finally the record. Each stage is recorded, so a failure at any point is
// retried by running Down again:
//
//   - destroy fails: the record, SSH access and OpenTofu state stay as they
//     were (phase destroying); `up` or `down` can continue from there.
//   - local cleanup fails after the VM is gone: the record stays as a
//     cleanup-pending tombstone and the next Down only retries the cleanup.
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
		return DownResult{Found: true}, fmt.Errorf("%s is %w; `scratch detach %s` removes the access here, the creating machine deletes the VM", name, ErrAttached, name)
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

func (s *Service) destroy(ctx context.Context, inst *state.Instance) error {
	if err := s.advance(inst, state.PhaseDestroying, "down"); err != nil {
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
		// A recorded VM without state cannot be destroyed by ownership; do
		// not guess by name.
		return fmt.Errorf("%w, but instance %s (%s) was recorded; delete it by hand after checking it", ErrNoState, inst.InstanceName, inst.InstanceID)
	}
	// An apply that never recorded an ID may still have created the VM, so
	// the observation below runs in every case.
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

func (s *Service) cleanupLocal(ctx context.Context, inst *state.Instance) error {
	// Rex first: it reaches the host through the SSH alias removed below.
	if err := s.unregister(ctx, inst); err != nil {
		return fmt.Errorf("removing the Rex host: %w", err)
	}
	s.say("removing local access for %s", inst.SSHAlias)
	if err := s.Access.Remove(ctx, inst); err != nil {
		return err
	}
	return s.save(inst)
}
