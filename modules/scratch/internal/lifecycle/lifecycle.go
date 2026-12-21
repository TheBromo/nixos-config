// Package lifecycle implements the scrat commands up, down, attach, detach,
// list and auth. It decides the order of the steps, saves the instance record
// after each one, and lets a failed command continue where it stopped when it
// is run again.
//
// The package does no I/O of its own. It reaches GCP, the operator's SSH
// setup, the guest, Rex and GitHub only through the interfaces it defines,
// such as Cloud, Access, Guest and Rex, so tests can replace them with fakes.
package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"io"
	"time"

	"github.com/thebromo/nixos-config/scratch/internal/state"
)

// Names of the cloud resources and local entries that belong to an instance.
const (
	// InstancePrefix starts the GCP name of every scratch VM, so the VM
	// "nixscratch-NAME" stands apart from other VMs in the project.
	InstancePrefix = "nixscratch-"
	// AliasPrefix starts the SSH alias and the Rex host label, "scratch-NAME".
	AliasPrefix = "scratch-"
	// NetworkName is the VPC network that all scratch VMs share.
	NetworkName = "nixscratch"
	// TargetTag is the network tag on every scratch VM. The firewall rule
	// that admits SSH from Identity-Aware Proxy (IAP) applies only to VMs
	// with this tag.
	TargetTag = "nixscratch"
)

// Label keys and the managed-by value set on every VM and boot disk.
// `scrat list` finds scratch VMs by these labels, and they tell anyone
// reviewing the project which VMs scratch created and for whom.
const (
	LabelManagedBy  = "managed-by"
	LabelName       = "scratch-name"
	LabelGeneration = "scratch-generation"
	LabelOwner      = "scratch-owner"
	ManagedByValue  = "scratch"
)

// Defaults holds the settings for a new instance. Command-line flags
// override them.
type Defaults struct {
	Project     string
	Zone        string
	MachineType string
	DiskSizeGB  int
	DiskType    string
	// ImageProject and ImageFamily name an image family. It is resolved
	// to one specific image when the VM is created.
	ImageProject string
	ImageFamily  string
	// User is the guest account name when OS Login is not enforced.
	User string
}

// Policy is what the preflight checks learned about the project and the
// operator, the person running scrat.
type Policy struct {
	// Operator is the operator's gcloud account. It becomes the
	// scratch-owner label.
	Operator string
	// OSLoginEnforced reports whether the project requires OS Login, which
	// ties SSH logins to the operator's Google account.
	OSLoginEnforced bool
}

// Observation is the current state in GCP of a recorded instance.
type Observation struct {
	Exists     bool
	ID         string
	Status     string
	Generation string
	// DiskExists reports whether the recorded boot disk still exists.
	DiskExists bool
}

// OwnedVM is a VM that carries the scratch labels, whether or not this
// machine has a record for it.
type OwnedVM struct {
	Name, Zone, ID, Status, ScratchName, Owner string
}

// RemoteVM describes a scratch VM as GCP reports it. Attach uses it to reach
// a VM that another machine created.
type RemoteVM struct {
	OwnedVM
	Project     string
	MachineType string
	Generation  string
	BootDisk    string
	// OSLogin reports whether the VM's enable-oslogin metadata is on.
	OSLogin bool
	// SSHKeys are the VM's ssh-keys metadata entries, each "user:key".
	SSHKeys []string
}

// ApplyResult identifies the VM and boot disk that applying the instance
// configuration produced.
type ApplyResult struct {
	InstanceID string
	BootDisk   string
}

// Cloud is everything the lifecycle needs from GCP. The Apply and Destroy
// methods run OpenTofu with the configuration and state kept in dir.
type Cloud interface {
	// CheckAccess checks the credentials, the IAM permissions and the
	// organization policy for project.
	CheckAccess(ctx context.Context, project string) (Policy, error)
	// OSLoginAccount returns the operator's OS Login POSIX account, the
	// Linux user that OS Login creates on the guest.
	OSLoginAccount(ctx context.Context, project string) (state.Account, error)
	// PrepareCreate resolves the image and checks the CPU quota for a new
	// VM, before anything is created.
	PrepareCreate(ctx context.Context, spec *state.Spec, d Defaults) error
	// LiveSubnets returns the subnets of the shared network that exist in
	// GCP, whichever machine created them, as a map from region to IP range
	// (CIDR).
	LiveSubnets(ctx context.Context, project, network string) (map[string]string, error)
	// ApplyFoundation creates or updates the shared network. It takes over
	// the parts another machine already created instead of creating them
	// again. It returns the self link, the full resource URL, of the subnet
	// in each region.
	ApplyFoundation(ctx context.Context, dir string, f state.Foundation) (map[string]string, error)
	// ApplyInstance creates the VM, or updates an existing one to match in.
	// It refuses to delete or replace an existing VM unless allowReplace is
	// true.
	ApplyInstance(ctx context.Context, dir string, in InstanceInput, allowReplace bool) (ApplyResult, error)
	// Observe reads the current state of a recorded VM and its boot disk.
	Observe(ctx context.Context, inst state.Instance) (Observation, error)
	// HostKeys returns the SSH host keys that the guest agent on the VM
	// published. Until the agent has published them, it returns no keys or
	// an error.
	HostKeys(ctx context.Context, inst state.Instance) ([]string, error)
	// DestroyInstance deletes exactly the resources in the OpenTofu state in
	// dir. It never looks resources up by name.
	DestroyInstance(ctx context.Context, dir string) error
	// ListOwned lists VMs carrying the scratch labels.
	ListOwned(ctx context.Context, project string) ([]OwnedVM, error)
	// Describe finds the scratch VM named name (by its labels and instance
	// name) in any zone of project.
	Describe(ctx context.Context, project, name string) (RemoteVM, error)
	// OSLoginKeys lists the public keys on the operator's OS Login profile.
	OSLoginKeys(ctx context.Context, project string) ([]string, error)
}

// InstanceInput is everything ApplyInstance needs to configure the VM.
type InstanceInput struct {
	Instance   state.Instance
	Subnetwork string
	PublicKey  string
	Labels     map[string]string
}

// Access manages SSH access from the operator's machine to a VM: the VM's
// own SSH key, the pinned host keys and the SSH alias.
type Access interface {
	// EnsureKey creates the instance's own SSH key if it does not exist yet
	// and returns its public key.
	EnsureKey(ctx context.Context, inst *state.Instance) (string, error)
	// Authorize adds the key to the operator's OS Login profile when the
	// instance uses OS Login. Otherwise the key reaches the VM through its
	// metadata and Authorize has nothing to do.
	Authorize(ctx context.Context, inst *state.Instance, publicKey string) error
	// Configure pins hostKeys, so SSH accepts only those keys from the VM,
	// and writes the instance's SSH alias.
	Configure(ctx context.Context, inst *state.Instance, hostKeys []string) error
	// Reachable runs a trivial command over SSH once and returns its error.
	Reachable(ctx context.Context, inst state.Instance) error
	// AttachKey finds the VM's key in the shared key store (1Password) whose
	// public key is one of authorized, and uses it on this machine. Attach
	// calls it for a VM that another machine created.
	AttachKey(ctx context.Context, inst *state.Instance, authorized []string) error
	// Remove deletes the instance's local SSH files and its key on the OS
	// Login profile. It also deletes the key from the key store, unless the
	// instance is attached: the machine that created the VM owns that key.
	Remove(ctx context.Context, inst *state.Instance) error
}

// Clock tells the time and waits. Tests use a fake clock so that waiting
// takes no real time.
type Clock interface {
	Now() time.Time
	Sleep(ctx context.Context, d time.Duration) error
}

// Service runs the lifecycle operations. Its fields are the dependencies and
// settings that the scrat command fills in. Tests fill them with fakes.
type Service struct {
	Store   state.Store
	Cloud   Cloud
	Access  Access
	Sources Sources
	Guest   Guest
	Rex     Rex
	Probe   ProbeReader
	// Workspace and GitHubToken set up GitHub access and the repository
	// checkouts after the bootstrap. GitHubToken may be nil. Then no token
	// is handed to the guest.
	Workspace   Workspace
	GitHubToken TokenSource
	// AgentKeys reads the agents' API keys on the operator's machine, in the
	// format of agents.sh. It may be nil. Then no keys are handed to the guest.
	AgentKeys func(ctx context.Context) ([]byte, error)
	Clock     Clock
	// Out receives the progress messages.
	Out      io.Writer
	Defaults Defaults
	// NewGeneration returns a new random string. It becomes the generation
	// label of each new VM, so a recreated VM can be told apart from the
	// one before it, and the value the Rex check writes on the guest.
	NewGeneration func() string
	// HostKeyTimeout limits the wait for the guest agent to publish the SSH
	// host keys.
	HostKeyTimeout time.Duration
	// SSHTimeout limits the wait for SSH to work and for the Rex check to
	// pass.
	SSHTimeout time.Duration
	// TailnetTimeout limits the wait for a VM's Rex server to join the
	// tailnet, which includes the time the operator takes to sign it in.
	TailnetTimeout time.Duration
	// PollInterval is the pause between two checks while waiting.
	PollInterval time.Duration
}

// Errors that callers can check for with errors.Is.
var (
	ErrCleanupPending = errors.New("a previous `scrat down` did not finish its local cleanup")
	ErrSpecConflict   = errors.New("the instance already exists with different settings")
	ErrStillExists    = errors.New("cloud resources still exist after destroy")
	ErrLocalCleanup   = errors.New("the VM is deleted, but local cleanup failed")
	ErrNoState        = errors.New("no local OpenTofu state for this instance")
	ErrNotReady       = errors.New("not ready")
	ErrAttached       = errors.New("attached here; it was created on another machine")
	ErrNotAttached    = errors.New("created on this machine, not attached")
	ErrVMNotFound     = errors.New("no scratch VM with this name")
	ErrKeyNotShared   = errors.New("the VM's SSH key is not in the key store")
)

// phaseRank orders the phases that `up` moves through. The phases of `down`
// rank below all of them, so an instance that `down` left behind counts as
// having reached none of them.
var phaseRank = map[state.Phase]int{
	state.PhaseProvisioning:   0,
	state.PhaseProvisioned:    1,
	state.PhaseReachable:      2,
	state.PhaseBootstrapped:   3,
	state.PhaseReady:          4,
	state.PhaseDestroying:     -1,
	state.PhaseCleanupPending: -2,
}

// reached reports whether inst is at phase or past it on the way to ready.
func reached(inst state.Instance, phase state.Phase) bool {
	return phaseRank[inst.Phase] >= phaseRank[phase]
}

// say prints one progress line to Out.
func (s *Service) say(format string, args ...any) {
	fmt.Fprintf(s.Out, "==> "+format+"\n", args...) //nolint:errcheck // progress output
}

// advance moves inst to phase, adds a history entry with note, clears the
// last error and saves the record.
func (s *Service) advance(inst *state.Instance, phase state.Phase, note string) error {
	inst.Advance(s.Clock.Now(), phase, note)
	inst.LastError = ""
	return s.Store.Save(*inst)
}

// save stores inst with the current time as its update time.
func (s *Service) save(inst *state.Instance) error {
	inst.UpdatedAt = s.Clock.Now()
	return s.Store.Save(*inst)
}

// fail stores err as the instance's last error, so `scrat list` and the next
// run can show it, and returns err.
func (s *Service) fail(inst *state.Instance, err error) error {
	inst.LastError = err.Error()
	if saveErr := s.save(inst); saveErr != nil {
		return errors.Join(err, saveErr)
	}
	return err
}

// tofuDir is the directory that holds the OpenTofu configuration and state
// of the named instance.
func (s *Service) tofuDir(name string) string { return s.Store.Dir(name) + "/tofu" }
