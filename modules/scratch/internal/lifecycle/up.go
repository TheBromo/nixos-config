package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/thebromo/nixos-config/scratch/internal/state"
)

// UpOptions are the per-run choices of `scratch up`.
type UpOptions struct {
	// Spec fields that are set override the defaults for a new instance and
	// must match an existing one.
	Spec state.Spec
	// Replace allows OpenTofu to delete and recreate an existing VM.
	Replace bool
	// Local deploys the working tree including uncommitted changes.
	Local bool
	// Update redeploys the current source to a bootstrapped VM.
	Update bool
}

// Up creates the instance or resumes it from its recorded phase.
func (s *Service) Up(ctx context.Context, name string, opts UpOptions) (state.Instance, error) {
	if err := state.ValidateName(name); err != nil {
		return state.Instance{}, err
	}
	unlock, err := s.Store.Lock(name)
	if err != nil {
		return state.Instance{}, err
	}
	defer unlock()

	inst, policy, err := s.prepare(ctx, name, opts)
	if err != nil {
		return inst, err
	}
	if err := s.provision(ctx, &inst, policy, opts.Replace); err != nil {
		return inst, s.fail(&inst, err)
	}
	if err := s.connect(ctx, &inst); err != nil {
		return inst, s.fail(&inst, err)
	}
	if err := s.bootstrap(ctx, &inst, opts); err != nil {
		return inst, s.fail(&inst, err)
	}
	if err := s.workspace(ctx, &inst); err != nil {
		return inst, s.fail(&inst, err)
	}
	// Every run reconciles the registration, which repairs a host removed
	// or edited in Rex without touching the guest.
	if err := s.register(ctx, &inst); err != nil {
		return inst, s.fail(&inst, err)
	}
	return inst, nil
}

// prepare loads or creates the record and runs the preflight. Nothing in the
// cloud is created before it succeeds.
func (s *Service) prepare(ctx context.Context, name string, opts UpOptions) (state.Instance, Policy, error) {
	inst, exists, err := s.Store.Load(name)
	if err != nil {
		return inst, Policy{}, err
	}
	if exists && inst.Attached {
		return inst, Policy{}, fmt.Errorf("%s is %w; `scratch attach %s` refreshes the access, the creating machine runs `up`", name, ErrAttached, name)
	}
	if exists && inst.Phase == state.PhaseCleanupPending {
		return inst, Policy{}, fmt.Errorf("%w; run `scratch down %s` first", ErrTeardownPending, name)
	}
	if exists {
		if err := checkSpec(inst.Spec, opts.Spec); err != nil {
			return inst, Policy{}, err
		}
	} else {
		inst = s.newInstance(name, opts.Spec)
	}

	policy, err := s.Cloud.CheckAccess(ctx, inst.Spec.Project)
	if err != nil {
		return inst, policy, err
	}
	if !exists {
		return inst, policy, s.prepareNew(ctx, &inst, policy)
	}
	if policy.OSLoginEnforced != (inst.Account.Mode == state.AccountOSLogin) {
		return inst, policy, fmt.Errorf("OS Login enforcement changed since %s was created; run `scratch down %s` and create it again: %w", name, name, ErrSpecConflict)
	}
	return inst, policy, nil
}

func (s *Service) newInstance(name string, override state.Spec) state.Instance {
	d := s.Defaults
	spec := state.Spec{
		Project:     or(override.Project, d.Project),
		Zone:        or(override.Zone, d.Zone),
		MachineType: or(override.MachineType, d.MachineType),
		DiskType:    or(override.DiskType, d.DiskType),
		DiskSizeGB:  override.DiskSizeGB,
	}
	if spec.DiskSizeGB == 0 {
		spec.DiskSizeGB = d.DiskSizeGB
	}
	now := s.Clock.Now()
	return state.Instance{
		Name:         name,
		InstanceName: InstancePrefix + name,
		SSHAlias:     AliasPrefix + name,
		Spec:         spec,
		Generation:   s.NewGeneration(),
		CreatedAt:    now,
		UpdatedAt:    now,
	}
}

func or(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

// checkSpec rejects explicit settings that differ from the existing VM, so a
// typo never turns into a replacement.
func checkSpec(have, want state.Spec) error {
	var diffs []string
	check := func(field, h, w string) {
		if w != "" && w != h {
			diffs = append(diffs, fmt.Sprintf("%s is %s, not %s", field, h, w))
		}
	}
	check("project", have.Project, want.Project)
	check("zone", have.Zone, want.Zone)
	check("machine type", have.MachineType, want.MachineType)
	check("disk type", have.DiskType, want.DiskType)
	if want.DiskSizeGB != 0 && want.DiskSizeGB != have.DiskSizeGB {
		diffs = append(diffs, fmt.Sprintf("disk size is %d GB, not %d", have.DiskSizeGB, want.DiskSizeGB))
	}
	if len(diffs) > 0 {
		return fmt.Errorf("%w: %s", ErrSpecConflict, strings.Join(diffs, "; "))
	}
	return nil
}

func (s *Service) prepareNew(ctx context.Context, inst *state.Instance, policy Policy) error {
	if policy.OSLoginEnforced {
		account, err := s.Cloud.OSLoginAccount(ctx, inst.Spec.Project)
		if err != nil {
			return err
		}
		inst.Account = account
		s.say("OS Login is enforced; the guest account is %s", account.User)
	} else {
		inst.Account = state.Account{Mode: state.AccountMetadata, User: s.Defaults.User, Home: "/home/" + s.Defaults.User}
	}
	if err := s.Cloud.PrepareCreate(ctx, &inst.Spec, s.Defaults); err != nil {
		return err
	}
	// The record exists from here on, so an interrupted create is resumed
	// (and `down` can clean it up) instead of being forgotten.
	return s.advance(inst, state.PhaseProvisioning, "record created")
}

// provision applies the foundation and the VM and records its identity.
func (s *Service) provision(ctx context.Context, inst *state.Instance, policy Policy, replace bool) error {
	if inst.Phase == state.PhaseDestroying {
		s.say("a previous `scratch down %s` did not finish; reconciling the VM instead", inst.Name)
	}
	subnet, err := s.ensureFoundation(ctx, inst.Spec)
	if err != nil {
		return err
	}
	pub, err := s.Access.EnsureKey(ctx, inst)
	if err != nil {
		return err
	}
	if err := s.Access.Authorize(ctx, inst, pub); err != nil {
		return err
	}
	if err := s.save(inst); err != nil {
		return err
	}

	if inst.InstanceID != "" {
		obs, err := s.Cloud.Observe(ctx, *inst)
		if err != nil {
			return err
		}
		if !obs.Exists {
			s.say("%s no longer exists (deleted outside scratch); creating a new VM", inst.InstanceName)
			s.resetForNewVM(inst)
			inst.Generation = s.NewGeneration()
		}
	}

	s.say("applying %s in %s", inst.InstanceName, inst.Spec.Zone)
	applied, err := s.Cloud.ApplyInstance(ctx, s.tofuDir(inst.Name), InstanceInput{
		Instance:   *inst,
		Subnetwork: subnet,
		PublicKey:  pub,
		Labels:     s.labels(*inst, policy),
	}, replace)
	if err != nil {
		return err
	}
	if inst.InstanceID != "" && inst.InstanceID != applied.InstanceID {
		s.resetForNewVM(inst)
	}
	inst.InstanceID = applied.InstanceID
	inst.BootDisk = applied.BootDisk
	return s.advanceTo(inst, state.PhaseProvisioned, "instance "+applied.InstanceID)
}

// advanceTo moves forward to phase unless the instance is already there or
// further along.
func (s *Service) advanceTo(inst *state.Instance, phase state.Phase, note string) error {
	if reached(*inst, phase) {
		return s.save(inst)
	}
	return s.advance(inst, phase, note)
}

// resetForNewVM forgets everything that belonged to a VM that is gone.
func (s *Service) resetForNewVM(inst *state.Instance) {
	inst.InstanceID = ""
	inst.Bootstrap = nil
	inst.Source = nil
	inst.Advance(s.Clock.Now(), state.PhaseProvisioning, "previous VM gone")
}

// connect pins the host keys, writes the SSH alias and waits for SSH.
func (s *Service) connect(ctx context.Context, inst *state.Instance) error {
	keys, err := s.waitHostKeys(ctx, *inst)
	if err != nil {
		return err
	}
	if err := s.Access.Configure(ctx, inst, keys); err != nil {
		return err
	}
	if err := s.save(inst); err != nil {
		return err
	}
	s.say("waiting for SSH through IAP (%s)", inst.SSHAlias)
	if err := s.poll(ctx, s.SSHTimeout, func() (bool, error) {
		return s.Access.Reachable(ctx, *inst) == nil, nil
	}); err != nil {
		lastErr := s.Access.Reachable(ctx, *inst)
		return fmt.Errorf("SSH to %s: %w", inst.SSHAlias, errors.Join(err, lastErr))
	}
	return s.advanceTo(inst, state.PhaseReachable, "ssh ok")
}

func (s *Service) waitHostKeys(ctx context.Context, inst state.Instance) ([]string, error) {
	var keys []string
	err := s.poll(ctx, s.HostKeyTimeout, func() (bool, error) {
		var err error
		keys, err = s.Cloud.HostKeys(ctx, inst)
		if err != nil {
			// Guest attributes are 404 until the agent first writes them.
			return false, nil //nolint:nilerr // retried until the timeout
		}
		return len(keys) > 0, nil
	})
	if err != nil {
		return nil, fmt.Errorf("waiting for the guest agent to publish SSH host keys: %w", err)
	}
	return keys, nil
}

// poll calls check until it reports done or the timeout passes.
func (s *Service) poll(ctx context.Context, timeout time.Duration, check func() (bool, error)) error {
	deadline := s.Clock.Now().Add(timeout)
	for {
		done, err := check()
		if err != nil {
			return err
		}
		if done {
			return nil
		}
		if !s.Clock.Now().Before(deadline) {
			return fmt.Errorf("%w after %s", ErrNotReady, timeout)
		}
		if err := s.Clock.Sleep(ctx, s.PollInterval); err != nil {
			return err
		}
	}
}

var labelInvalid = regexp.MustCompile(`[^a-z0-9_-]+`)

// labelValue turns an arbitrary string (an e-mail address) into a valid
// label value.
func labelValue(s string) string {
	v := strings.Trim(labelInvalid.ReplaceAllString(strings.ToLower(s), "_"), "_")
	if len(v) > 63 {
		v = v[:63]
	}
	return v
}

func (s *Service) labels(inst state.Instance, policy Policy) map[string]string {
	return map[string]string{
		LabelManagedBy:  ManagedByValue,
		LabelName:       inst.Name,
		LabelGeneration: inst.Generation,
		LabelOwner:      labelValue(policy.Operator),
	}
}
