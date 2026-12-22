package lifecycle

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"

	"github.com/thebromo/nixos-config/scratch/internal/state"
)

// UpOptions holds the choices for one run of `scrat up`.
type UpOptions struct {
	// Spec holds the settings given on the command line. Each field that
	// is set overrides the default for a new instance and must match the
	// setting of an existing one.
	Spec state.Spec
	// Replace allows OpenTofu to delete and recreate an existing VM.
	Replace bool
	// Local deploys the working tree, including uncommitted changes,
	// instead of the last commit.
	Local bool
	// Update deploys the current source to a VM that is already
	// bootstrapped.
	Update bool
	// Tailscale makes the VM's Rex server join the operator's tailnet. It
	// can be turned on for an existing VM, but not off again.
	Tailscale bool
}

// Up creates the named instance, or continues from the phase its record
// shows. The steps are: preflight checks, the VM itself, SSH access, the
// bootstrap on the guest, the workspace and the Rex host. Each step is
// saved when it finishes, so after a failure the next Up continues with
// the step that failed. On a ready instance, Up does not bootstrap the
// guest again unless UpOptions.Update is set. It still checks the VM and
// the Rex host and repairs what has changed.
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
	// Every run checks the Rex host. This repairs a host that was removed
	// or edited in Rex, without touching the guest.
	if err := s.register(ctx, &inst); err != nil {
		return inst, s.fail(&inst, err)
	}
	return inst, nil
}

// prepare loads the record, or creates it for a new instance, and runs the
// preflight checks. Nothing in the cloud is created before they pass.
func (s *Service) prepare(ctx context.Context, name string, opts UpOptions) (state.Instance, Policy, error) {
	inst, exists, err := s.Store.Load(name)
	if err != nil {
		return inst, Policy{}, err
	}
	if exists && inst.Attached {
		return inst, Policy{}, fmt.Errorf("%s is %w; `scrat attach %s` refreshes the access, the creating machine runs `up`", name, ErrAttached, name)
	}
	if exists && inst.Phase == state.PhaseCleanupPending {
		return inst, Policy{}, fmt.Errorf("%w; run `scrat down %s` first", ErrCleanupPending, name)
	}
	if exists {
		if err := checkSpec(inst.Spec, opts.Spec); err != nil {
			return inst, Policy{}, err
		}
		if opts.Tailscale && !inst.Tailscale {
			s.enableTailscale(&inst)
		}
	} else {
		inst = s.newInstance(name, opts.Spec)
		inst.Tailscale = opts.Tailscale
	}

	policy, err := s.Cloud.CheckAccess(ctx, inst.Spec.Project)
	if err != nil {
		return inst, policy, err
	}
	if !exists {
		return inst, policy, s.prepareNew(ctx, &inst, policy)
	}
	if policy.OSLoginEnforced != (inst.Account.Mode == state.AccountOSLogin) {
		return inst, policy, fmt.Errorf("OS Login enforcement changed since %s was created; run `scrat down %s` and create it again: %w", name, name, ErrSpecConflict)
	}
	return inst, policy, nil
}

// newInstance returns the record of a new instance. Settings in override
// take the place of the defaults.
func (s *Service) newInstance(name string, override state.Spec) state.Instance {
	d := s.Defaults
	spec := state.Spec{
		Project:     cmp.Or(override.Project, d.Project),
		Zone:        cmp.Or(override.Zone, d.Zone),
		MachineType: cmp.Or(override.MachineType, d.MachineType),
		DiskType:    cmp.Or(override.DiskType, d.DiskType),
		DiskSizeGB:  cmp.Or(override.DiskSizeGB, d.DiskSizeGB),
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

// enableTailscale turns on Tailscale for an existing VM. It forgets the
// deployed snapshot, so `up` deploys the current one, as with `--update`.
// The snapshot already on the VM may predate the Tailscale setting of the
// profile, so activating it again would not be enough.
func (s *Service) enableTailscale(inst *state.Instance) {
	s.say("turning on Tailscale for %s: deploying the current revision; its Rex server restarts, which closes the terminals open on it", inst.Name)
	inst.Tailscale = true
	inst.Source = nil
}

// checkSpec rejects settings given on the command line that differ from
// those of the existing VM. A typo in a flag therefore never replaces a VM.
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

// prepareNew chooses the guest account, resolves the image, checks the quota
// and saves the first record of a new instance.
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
	// The record is saved before anything is created. If the create is
	// interrupted, the next `up` continues it, or `down` cleans it up.
	return s.advance(inst, state.PhaseProvisioning, "record created")
}

// provision makes sure the shared network and the VM exist and match the
// record, then records the VM's ID and boot disk. A VM that was deleted
// outside scratch is created again.
func (s *Service) provision(ctx context.Context, inst *state.Instance, policy Policy, replace bool) error {
	if inst.Phase == state.PhaseDestroying {
		s.say("a previous `scrat down %s` did not finish; bringing the VM back up instead", inst.Name)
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

// advanceTo moves inst forward to phase. If inst is already at phase or
// past it, advanceTo only saves the record.
func (s *Service) advanceTo(inst *state.Instance, phase state.Phase, note string) error {
	if reached(*inst, phase) {
		return s.save(inst)
	}
	return s.advance(inst, phase, note)
}

// resetForNewVM forgets everything that belonged to a VM that no longer
// exists, so the new VM is bootstrapped from the start.
func (s *Service) resetForNewVM(inst *state.Instance) {
	inst.InstanceID = ""
	inst.Bootstrap = nil
	inst.Source = nil
	inst.Artifacts.TailnetURL = ""
	inst.Advance(s.Clock.Now(), state.PhaseProvisioning, "previous VM gone")
}

// connect pins the VM's SSH host keys, writes the SSH alias and waits until
// SSH through IAP works.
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

// waitHostKeys waits until the guest agent has published the VM's SSH host
// keys and returns them. They are read from the Compute API, not from the
// first SSH connection, so they can be trusted.
func (s *Service) waitHostKeys(ctx context.Context, inst state.Instance) ([]string, error) {
	var keys []string
	err := s.poll(ctx, s.HostKeyTimeout, func() (bool, error) {
		var err error
		keys, err = s.Cloud.HostKeys(ctx, inst)
		if err != nil {
			// The API answers "not found" until the agent first
			// publishes the keys, so keep waiting.
			return false, nil //nolint:nilerr // retried until the timeout
		}
		return len(keys) > 0, nil
	})
	if err != nil {
		return nil, fmt.Errorf("waiting for the guest agent to publish SSH host keys: %w", err)
	}
	return keys, nil
}

// poll calls check every PollInterval until check reports done, returns an
// error, or the timeout passes.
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

// labelValue turns any string, such as an email address, into a valid GCP
// label value: lowercase letters, digits, "_" and "-", at most 63
// characters.
func labelValue(s string) string {
	v := strings.Trim(labelInvalid.ReplaceAllString(strings.ToLower(s), "_"), "_")
	if len(v) > 63 {
		v = v[:63]
	}
	return v
}

// labels returns the scratch labels for the VM and its boot disk.
func (s *Service) labels(inst state.Instance, policy Policy) map[string]string {
	return map[string]string{
		LabelManagedBy:  ManagedByValue,
		LabelName:       inst.Name,
		LabelGeneration: inst.Generation,
		LabelOwner:      labelValue(policy.Operator),
	}
}
