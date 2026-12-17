package lifecycle

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/thebromo/nixos-config/scratch/internal/state"
)

// Step is one step of the bootstrap, the setup that `up` runs on the guest
// over SSH to install Nix and the Home Manager profile.
type Step string

// The bootstrap steps. Steps marked "per source" depend on the deployed
// source snapshot, so they run again when a different snapshot is deployed
// with `up --update`. The other steps run once per VM.
const (
	// StepNix installs the pinned release of multi-user Nix.
	StepNix Step = "nix"
	// StepSource uploads and unpacks the source snapshot. Per source.
	StepSource Step = "source"
	// StepCaches installs the binary caches listed in the snapshot's
	// nixCustomConf as a root-owned file. Per source.
	StepCaches Step = "caches"
	// StepLinger keeps the account's systemd user manager, and with it the
	// Rex server, running without a login session and after a reboot.
	StepLinger Step = "linger"
	// StepDocker runs dockerd from the snapshot's nixpkgs as a root service
	// and adds the account to the docker group. Per source.
	StepDocker Step = "docker"
	// StepActivate builds and activates the Home Manager profile. Per
	// source.
	StepActivate Step = "activate"
	// StepShell makes the profile's zsh the login shell.
	StepShell Step = "shell"
	// StepVerify checks the installed tools and writes a file on the guest
	// that marks it as ready. Per source.
	StepVerify Step = "verify"
)

// Steps lists the bootstrap steps in the order they run.
var Steps = []Step{StepNix, StepSource, StepCaches, StepLinger, StepDocker, StepActivate, StepShell, StepVerify}

// dependsOnSource reports whether the step depends on the deployed source.
func (s Step) dependsOnSource() bool {
	switch s {
	case StepSource, StepCaches, StepDocker, StepActivate, StepVerify:
		return true
	case StepNix, StepLinger, StepShell:
		return false
	}
	return true
}

// key is the entry that marks the step as done in Instance.Bootstrap. For a
// per-source step it includes the snapshot ID, so the step counts as done
// only for that snapshot.
func (s Step) key(src state.Source) string {
	if s.dependsOnSource() {
		return string(s) + "@" + src.ID()
	}
	return string(s)
}

// Snapshot is a copy of the repository, packed and ready to upload to the
// guest.
type Snapshot struct {
	// Source identifies the copied revision.
	Source state.Source
	// Archive is the path of the packed copy on this machine.
	Archive string
}

// Sources makes snapshots of the repository.
type Sources interface {
	// Capture packs the repository into an archive at dest. If local is
	// true, it packs the working tree, including uncommitted files, instead
	// of the last commit.
	Capture(ctx context.Context, dest string, local bool) (Snapshot, error)
	// Head returns the revision that Capture would deploy now without
	// local.
	Head(ctx context.Context) (string, error)
}

// Guest runs bootstrap steps on the guest over SSH.
type Guest interface {
	// Run runs step on inst, using the files in snap.
	Run(ctx context.Context, inst state.Instance, step Step, snap Snapshot) error
}

// archivePath is where the snapshot of the named instance is stored.
func (s *Service) archivePath(name string) string {
	return filepath.Join(s.Store.Dir(name), "source.tar.gz")
}

// snapshot returns the snapshot to deploy. A bootstrap that is continued
// keeps the snapshot it started with, as long as its archive still exists,
// even if the repository has changed since. A new VM, or a run with
// `--update`, gets a new snapshot.
func (s *Service) snapshot(ctx context.Context, inst *state.Instance, opts UpOptions) (Snapshot, error) {
	archive := s.archivePath(inst.Name)
	if inst.Source != nil && !opts.Update {
		if _, err := os.Stat(archive); err == nil {
			return Snapshot{Source: *inst.Source, Archive: archive}, nil
		}
	}
	snap, err := s.Sources.Capture(ctx, archive, opts.Local)
	if err != nil {
		return Snapshot{}, fmt.Errorf("capturing the source: %w", err)
	}
	if inst.Source != nil && *inst.Source != snap.Source {
		s.say("deploying %s (was %s)", snap.Source.ID(), inst.Source.ID())
	}
	inst.Source = &snap.Source
	return snap, nil
}

// bootstrap runs every step not yet marked as done for the current snapshot,
// saving the record after each one. A VM that is already bootstrapped is left
// alone unless `--update` is given.
func (s *Service) bootstrap(ctx context.Context, inst *state.Instance, opts UpOptions) error {
	if inst.Source != nil && !opts.Update && allDone(*inst, *inst.Source) {
		s.noteDrift(ctx, *inst)
		return s.advanceTo(inst, state.PhaseBootstrapped, "source "+inst.Source.ID())
	}
	snap, err := s.snapshot(ctx, inst, opts)
	if err != nil {
		return err
	}
	if err := s.save(inst); err != nil {
		return err
	}
	for _, step := range Steps {
		key := step.key(snap.Source)
		if inst.StepDone(key) {
			continue
		}
		s.say("bootstrap: %s", step)
		if err := s.Guest.Run(ctx, *inst, step, snap); err != nil {
			return fmt.Errorf("bootstrap step %s: %w", step, err)
		}
		inst.Bootstrap = append(inst.Bootstrap, key)
		if err := s.save(inst); err != nil {
			return err
		}
	}
	return s.advanceTo(inst, state.PhaseBootstrapped, "source "+snap.Source.ID())
}

// allDone reports whether every step is marked as done for src. A step added
// in a newer version of scrat is therefore still run on an existing VM.
func allDone(inst state.Instance, src state.Source) bool {
	for _, step := range Steps {
		if !inst.StepDone(step.key(src)) {
			return false
		}
	}
	return true
}

// noteDrift tells the operator when the repository has moved on from the
// deployed revision. It only prints a note. Deploying the new revision needs
// `--update`.
func (s *Service) noteDrift(ctx context.Context, inst state.Instance) {
	head, err := s.Sources.Head(ctx)
	if err != nil || head == inst.Source.Revision && !inst.Source.Dirty {
		return
	}
	s.say("note: %s runs %s, the repository is at %s; `scrat up %s --update` deploys it", inst.Name, inst.Source.ID(), short(head), inst.Name)
}

// short shortens a revision to 12 characters for display.
func short(rev string) string {
	if len(rev) > 12 {
		return rev[:12]
	}
	return rev
}
