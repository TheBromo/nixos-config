package lifecycle

import (
	"context"
	"fmt"
	"os"
	"path/filepath"

	"github.com/thebromo/nixos-config/scratch/internal/state"
)

// Step is one bootstrap step on the guest.
type Step string

// The bootstrap steps, in order. Steps marked per-source run again when a
// different source is deployed (`up --update`).
const (
	// StepNix installs the pinned multi-user Nix.
	StepNix Step = "nix"
	// StepSource uploads and unpacks the source snapshot. Per source.
	StepSource Step = "source"
	// StepCaches installs the root-owned binary caches from the source's
	// nixCustomConf. Per source.
	StepCaches Step = "caches"
	// StepLinger keeps the account's systemd user manager, and so the Rex
	// server, running without a login session and across reboots.
	StepLinger Step = "linger"
	// StepDocker runs dockerd from the source's nixpkgs as a root service and
	// adds the account to the docker group. Per source.
	StepDocker Step = "docker"
	// StepActivate builds and activates the Home Manager profile. Per source.
	StepActivate Step = "activate"
	// StepShell makes the profile's zsh the login shell.
	StepShell Step = "shell"
	// StepVerify probes the environment and writes the guest readiness
	// record. Per source.
	StepVerify Step = "verify"
)

// Steps is the bootstrap order.
var Steps = []Step{StepNix, StepSource, StepCaches, StepLinger, StepDocker, StepActivate, StepShell, StepVerify}

// perSource reports whether the step depends on the deployed source.
func (s Step) perSource() bool {
	switch s {
	case StepSource, StepCaches, StepDocker, StepActivate, StepVerify:
		return true
	case StepNix, StepLinger, StepShell:
		return false
	}
	return true
}

// key is how a completed step is recorded in Instance.Bootstrap.
func (s Step) key(src state.Source) string {
	if s.perSource() {
		return string(s) + "@" + src.ID()
	}
	return string(s)
}

// Snapshot is a captured source ready for upload.
type Snapshot struct {
	Source  state.Source
	Archive string
	Bytes   int64
}

// Sources captures repository snapshots.
type Sources interface {
	// Capture writes the archive to dest. local includes uncommitted files.
	Capture(ctx context.Context, dest string, local bool) (Snapshot, error)
	// Head is the revision a committed capture would deploy now.
	Head(ctx context.Context) (string, error)
}

// Guest runs bootstrap steps over SSH.
type Guest interface {
	Run(ctx context.Context, inst state.Instance, step Step, snap Snapshot) error
}

func (s *Service) archivePath(name string) string {
	return filepath.Join(s.Store.Dir(name), "source.tar.gz")
}

// snapshot returns the source to deploy: the recorded one while a bootstrap
// is resumed, a new capture for a new VM or `--update`.
func (s *Service) snapshot(ctx context.Context, inst *state.Instance, opts UpOptions) (Snapshot, error) {
	archive := s.archivePath(inst.Name)
	if inst.Source != nil && !opts.Update {
		if info, err := os.Stat(archive); err == nil {
			return Snapshot{Source: *inst.Source, Archive: archive, Bytes: info.Size()}, nil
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

// bootstrap runs every step not yet recorded for the current source. A
// bootstrapped VM is only touched again with `--update`.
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

// allDone reports whether every step is recorded for src. Steps added by a
// newer scratch therefore still run on an existing VM.
func allDone(inst state.Instance, src state.Source) bool {
	for _, step := range Steps {
		if !inst.StepDone(step.key(src)) {
			return false
		}
	}
	return true
}

// noteDrift tells the operator when the repository moved past the deployed
// revision. Never acted on without `--update`.
func (s *Service) noteDrift(ctx context.Context, inst state.Instance) {
	if inst.Source == nil {
		return
	}
	head, err := s.Sources.Head(ctx)
	if err != nil || head == inst.Source.Revision && !inst.Source.Dirty {
		return
	}
	s.say("note: %s runs %s, the repository is at %s; `scratch up %s --update` deploys it", inst.Name, inst.Source.ID(), short(head), inst.Name)
}

func short(rev string) string {
	if len(rev) > 12 {
		return rev[:12]
	}
	return rev
}
