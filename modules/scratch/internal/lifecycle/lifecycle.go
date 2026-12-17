// Package lifecycle coordinates `scratch up`, `down` and `list`: the order of
// steps, what is recorded after each one, and how a retry resumes. Every
// external effect goes through the Cloud and Access interfaces.
package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/thebromo/nixos-config/scratch/internal/state"
)

// Naming of the cloud and local artifacts derived from an instance name.
const (
	// InstancePrefix keeps scratch VMs apart from other VMs in the project.
	InstancePrefix = "nixscratch-"
	// AliasPrefix is the SSH alias and Rex label prefix.
	AliasPrefix = "scratch-"
	// NetworkName is the shared foundation VPC.
	NetworkName = "nixscratch"
	// TargetTag is the network tag the IAP firewall applies to.
	TargetTag = "nixscratch"
)

// Labels set on every VM and boot disk. Keys are the contract with
// `scratch list` and with anyone auditing the project.
const (
	LabelManagedBy  = "managed-by"
	LabelName       = "scratch-name"
	LabelGeneration = "scratch-generation"
	LabelOwner      = "scratch-owner"
	ManagedByValue  = "scratch"
)

// Defaults for a new instance; flags override them.
type Defaults struct {
	Project     string
	Zone        string
	MachineType string
	DiskSizeGB  int
	DiskType    string
	// ImageProject/ImageFamily resolve to a specific image at creation.
	ImageProject string
	ImageFamily  string
	// User is the account name when OS Login is not enforced.
	User string
}

// Policy is what preflight learned about the project and the operator.
type Policy struct {
	// Operator is the gcloud account, used for the owner label.
	Operator        string
	OSLoginEnforced bool
}

// Observation is the live cloud view of a recorded instance.
type Observation struct {
	Exists     bool
	ID         string
	Status     string
	Generation string
	// DiskExists reports whether the recorded boot disk still exists.
	DiskExists bool
}

// Owned is a VM carrying the scratch labels, whether or not it is recorded.
type Owned struct {
	Name, Zone, ID, Status, ScratchName, Owner string
}

// Remote is a scratch VM as the cloud describes it, for attaching to one
// created elsewhere.
type Remote struct {
	Owned
	Project     string
	MachineType string
	Generation  string
	BootDisk    string
	// OSLogin is the VM's enable-oslogin metadata.
	OSLogin bool
	// SSHKeys are the VM's ssh-keys metadata entries, "user:key".
	SSHKeys []string
}

// Applied is the result of applying the instance configuration.
type Applied struct {
	InstanceID string
	BootDisk   string
}

// Cloud is the provider-facing side.
type Cloud interface {
	// CheckAccess validates credentials, permissions and org policy.
	CheckAccess(ctx context.Context, project string) (Policy, error)
	// OSLoginAccount resolves the operator's OS Login POSIX account.
	OSLoginAccount(ctx context.Context, project string) (state.Account, error)
	// PrepareCreate resolves the image and checks quota for a new VM.
	PrepareCreate(ctx context.Context, spec *state.Spec, d Defaults) error
	// LiveSubnets returns the region => CIDR of the shared network's
	// subnetworks as they exist, created from any machine.
	LiveSubnets(ctx context.Context, project, network string) (map[string]string, error)
	// ApplyFoundation creates or updates the shared network, adopting parts
	// another machine created, and returns the subnetwork self link per
	// region.
	ApplyFoundation(ctx context.Context, dir string, f state.Foundation) (map[string]string, error)
	// ApplyInstance creates or reconciles the VM. It refuses to delete or
	// replace an existing VM unless allowReplace is set.
	ApplyInstance(ctx context.Context, dir string, in InstanceInput, allowReplace bool) (Applied, error)
	// Observe reads the live state of a recorded VM and its disk.
	Observe(ctx context.Context, inst state.Instance) (Observation, error)
	// HostKeys returns the SSH host keys the guest agent published, or none
	// yet.
	HostKeys(ctx context.Context, inst state.Instance) ([]string, error)
	// DestroyInstance destroys exactly what the instance state owns.
	DestroyInstance(ctx context.Context, dir string) error
	// ListOwned lists VMs carrying the scratch labels.
	ListOwned(ctx context.Context, project string) ([]Owned, error)
	// Describe finds the scratch VM named name (by its labels and instance
	// name) in any zone of project.
	Describe(ctx context.Context, project, name string) (Remote, error)
	// OSLoginKeys lists the public keys on the operator's OS Login profile.
	OSLoginKeys(ctx context.Context, project string) ([]string, error)
}

// InstanceInput is everything the instance configuration needs.
type InstanceInput struct {
	Instance   state.Instance
	Subnetwork string
	PublicKey  string
	Labels     map[string]string
}

// Access is the operator-side SSH setup.
type Access interface {
	// EnsureKey creates the instance's own SSH identity if missing and
	// returns its public key.
	EnsureKey(ctx context.Context, inst *state.Instance) (string, error)
	// Authorize grants the key access (OS Login profile), if needed.
	Authorize(ctx context.Context, inst *state.Instance, publicKey string) error
	// Configure pins the host keys and writes the owned SSH alias.
	Configure(ctx context.Context, inst *state.Instance, hostKeys []string) error
	// Reachable runs a trivial command over SSH once.
	Reachable(ctx context.Context, inst state.Instance) error
	// AttachKey adopts the shared identity whose public key is one of
	// authorized, for a VM created on another machine.
	AttachKey(ctx context.Context, inst *state.Instance, authorized []string) error
	// Remove deletes every local and OS Login artifact of the instance,
	// and its key-store identity unless the instance is attached.
	Remove(ctx context.Context, inst *state.Instance) error
}

// Clock is the time source.
type Clock interface {
	Now() time.Time
	Sleep(ctx context.Context, d time.Duration) error
}

// Service runs the lifecycle operations.
type Service struct {
	Store   state.Store
	Cloud   Cloud
	Access  Access
	Sources Sources
	Guest   Guest
	Rex     Rex
	Probe   ProbeReader
	// Workspace and GitHubToken set up GitHub access and checkouts after
	// the bootstrap. GitHubToken may be nil: then no token is handed over.
	Workspace   Workspace
	GitHubToken TokenSource
	Clock       Clock
	Out         io.Writer
	Defaults    Defaults
	// NewGeneration returns a fresh random generation label.
	NewGeneration func() string
	// Timeouts.
	HostKeyTimeout time.Duration
	SSHTimeout     time.Duration
	PollInterval   time.Duration
}

// Errors callers branch on.
var (
	ErrTeardownPending = errors.New("a previous `scratch down` did not finish its local cleanup")
	ErrSpecConflict    = errors.New("the instance already exists with different settings")
	ErrStillExists     = errors.New("cloud resources still exist after destroy")
	ErrLocalCleanup    = errors.New("the VM is deleted, but local cleanup failed")
	ErrNoState         = errors.New("no local OpenTofu state for this instance")
	ErrNotReady        = errors.New("not ready")
	ErrAttached        = errors.New("attached here; it was created on another machine")
	ErrNotAttached     = errors.New("created on this machine, not attached")
	ErrNoRemote        = errors.New("no scratch VM with this name")
	ErrKeyNotShared    = errors.New("the VM's SSH key is not in the key store")
)

var phaseRank = map[state.Phase]int{
	state.PhaseProvisioning:   0,
	state.PhaseProvisioned:    1,
	state.PhaseReachable:      2,
	state.PhaseBootstrapped:   3,
	state.PhaseReady:          4,
	state.PhaseDestroying:     -1,
	state.PhaseCleanupPending: -2,
}

// reached reports whether inst is at or past phase on the `up` path.
func reached(inst state.Instance, phase state.Phase) bool {
	return phaseRank[inst.Phase] >= phaseRank[phase]
}

func (s *Service) say(format string, args ...any) {
	fmt.Fprintf(s.Out, "==> "+format+"\n", args...) //nolint:errcheck // progress output
}

func (s *Service) advance(inst *state.Instance, phase state.Phase, note string) error {
	inst.Advance(s.Clock.Now(), phase, note)
	inst.LastError = ""
	return s.Store.Save(*inst)
}

func (s *Service) save(inst *state.Instance) error {
	inst.UpdatedAt = s.Clock.Now()
	return s.Store.Save(*inst)
}

// fail records err on the instance so `list` and the next run can show it.
func (s *Service) fail(inst *state.Instance, err error) error {
	inst.LastError = err.Error()
	if saveErr := s.save(inst); saveErr != nil {
		return errors.Join(err, saveErr)
	}
	return err
}

func (s *Service) tofuDir(name string) string { return s.Store.Dir(name) + "/tofu" }
