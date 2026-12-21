// Package state keeps the local records of scratch VMs and of the shared
// network they use. It decides where the records live on disk, writes them
// safely, and provides per-name locks so that two scrat processes never
// work on the same VM at once.
//
// Files under the root directory (by default ~/.local/state/scratch):
//
//	<name>/instance.json         the Instance record
//	<name>/tofu/                 OpenTofu working directory and local state
//	<name>/known_hosts           the VM's pinned SSH host keys
//	<name>/id_ed25519[.pub]      the VM's SSH key (only .pub if 1Password holds it)
//	<name>/source.tar.gz         the repository snapshot sent to the VM
//	_foundation/foundation.json  the Foundation record of the shared network
//	_foundation/tofu/            OpenTofu working directory for the network
//	logs/                        one log file per scrat command
//	locks/<name>.lock            lock files for Store.Lock, never deleted
package state

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"time"
)

// Phase is how far an instance has come. During `up` the phase only moves
// forward, in the order of the constants below, except that a recreated VM
// starts again at PhaseProvisioned. `down` moves it to PhaseDestroying and
// then PhaseCleanupPending.
type Phase string

const (
	// PhaseProvisioning means OpenTofu started creating the VM. The VM may
	// or may not exist yet.
	PhaseProvisioning Phase = "provisioning"
	// PhaseProvisioned means the VM exists and its ID, which GCP never
	// changes, is recorded.
	PhaseProvisioned Phase = "provisioned"
	// PhaseReachable means SSH through Identity-Aware Proxy (IAP) works with
	// the key this record owns.
	PhaseReachable Phase = "reachable"
	// PhaseBootstrapped means Nix is installed and the Home Manager profile
	// is active.
	PhaseBootstrapped Phase = "bootstrapped"
	// PhaseReady means the VM is registered in Rex and a test command
	// started through Rex has run on it.
	PhaseReady Phase = "ready"
	// PhaseDestroying means `down` started. The VM may still exist.
	PhaseDestroying Phase = "destroying"
	// PhaseCleanupPending means the VM and its disk are confirmed deleted,
	// but local leftovers such as the Rex host and SSH files still need to
	// be removed. The record stays until `down` finishes that cleanup.
	PhaseCleanupPending Phase = "cleanup-pending"
)

// AccountMode says how the user account on the VM is created.
type AccountMode string

const (
	// AccountMetadata means the Google guest agent on the VM creates the
	// user from the public SSH key in the instance metadata.
	AccountMetadata AccountMode = "metadata"
	// AccountOSLogin means the project enforces OS Login, which maps Google
	// identities to Linux accounts. The account is the one OS Login assigns
	// to the operator's Google identity.
	AccountOSLogin AccountMode = "oslogin"
)

// Account is the user account on the VM that the developer works in.
type Account struct {
	Mode AccountMode `json:"mode"`
	User string      `json:"user"`
	Home string      `json:"home"`
}

// Spec is the machine configuration an instance was created with. It is
// recorded at creation and not changed afterwards, so a later `up` with
// different defaults never replaces a working VM.
type Spec struct {
	Project     string `json:"project"`
	Zone        string `json:"zone"`
	MachineType string `json:"machine_type"`
	DiskSizeGB  int    `json:"disk_size_gb"`
	DiskType    string `json:"disk_type"`
	// Image is the full GCP URL (the "self link") of one specific image. It
	// is looked up once from the image family when the VM is created.
	Image string `json:"image"`
}

// Region returns the zone without its trailing "-x" letter suffix, for
// example "europe-west6" for "europe-west6-b".
func (s Spec) Region() string {
	if i := len(s.Zone) - 2; i > 0 && s.Zone[i] == '-' {
		return s.Zone[:i]
	}
	return s.Zone
}

// Artifacts records what an instance owns outside its OpenTofu state, on
// this machine and elsewhere, so `down` can remove exactly these things.
type Artifacts struct {
	// SSHConfig is the path of the SSH config file that defines the VM's
	// alias.
	SSHConfig string `json:"ssh_config,omitempty"`
	// KnownHosts is the path of the file with the VM's pinned host keys.
	KnownHosts string `json:"known_hosts,omitempty"`
	// IdentityFile is the file that ssh's IdentityFile option names. It is
	// the private key file, or the public key file when the private key is
	// kept in 1Password.
	IdentityFile string `json:"identity_file,omitempty"`
	// KeyVault and KeyItem locate the SSH key in 1Password, if it is kept
	// there.
	KeyVault string `json:"key_vault,omitempty"`
	KeyItem  string `json:"key_item,omitempty"`
	// OSLoginKey is the fingerprint of the key added to the operator's OS
	// Login profile. It is set only in AccountOSLogin mode.
	OSLoginKey string `json:"oslogin_key,omitempty"`
	// RexHostID is the ID of the Rex host that scrat added. `down` checks it
	// so it never removes a host that someone else created with the same
	// label.
	RexHostID string `json:"rex_host_id,omitempty"`
	// TailnetURL is the address of the VM's Rex server on the operator's
	// tailnet, such as https://nixscratch-experiment.example.ts.net. It is
	// set once the server has signed in to Tailscale.
	TailnetURL string `json:"tailnet_url,omitempty"`
}

// Event is one entry in an instance's history: when it moved to which
// phase, and why.
type Event struct {
	At    time.Time `json:"at"`
	Phase Phase     `json:"phase"`
	Note  string    `json:"note,omitempty"`
}

// Instance is the complete local record of one scratch VM.
type Instance struct {
	// Name is the name the user chose, such as "experiment".
	Name string `json:"name"`
	// InstanceName is the VM's name in GCP, such as "nixscratch-experiment".
	InstanceName string `json:"instance_name"`
	// SSHAlias is the host name used with ssh and Rex, such as
	// "scratch-experiment".
	SSHAlias string `json:"ssh_alias"`
	Spec     Spec   `json:"spec"`
	// Generation is a random value set as a VM label at creation. Together
	// with InstanceID it identifies exactly the VM this record created, even
	// if another VM with the same name exists later.
	Generation string `json:"generation"`
	InstanceID string `json:"instance_id,omitempty"`
	// BootDisk is the self link of the auto-deleting boot disk.
	BootDisk string  `json:"boot_disk,omitempty"`
	Account  Account `json:"account"`
	// Attached marks a VM that was created on another machine. The record
	// then holds only this machine's access (SSH alias and Rex host), and
	// scrat never changes the VM itself.
	Attached bool `json:"attached,omitempty"`
	// Tailscale marks a VM whose Rex server joins the operator's tailnet,
	// so Rex can reach it without SSH.
	Tailscale bool      `json:"tailscale,omitempty"`
	Artifacts Artifacts `json:"artifacts"`
	// Source is the repository snapshot that the bootstrap deployed.
	Source *Source `json:"source,omitempty"`
	// Bootstrap lists the setup steps already completed on the current VM,
	// so a later `up` can skip them.
	Bootstrap []string  `json:"bootstrap,omitempty"`
	Phase     Phase     `json:"phase"`
	LastError string    `json:"last_error,omitempty"`
	History   []Event   `json:"history"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Source identifies the snapshot of the repository that a VM was set up
// from.
type Source struct {
	// Revision is the commit the snapshot is based on.
	Revision string `json:"revision"`
	// Dirty marks a snapshot that includes uncommitted changes.
	Dirty bool `json:"dirty"`
	// Digest is the SHA-256 hash of the snapshot archive.
	Digest string `json:"digest"`
}

// ID returns a short name for the snapshot: the shortened commit, plus
// part of the digest when the snapshot is dirty. It is also the name of the
// snapshot's directory on the VM.
func (s Source) ID() string {
	rev := s.Revision
	if len(rev) > 12 {
		rev = rev[:12]
	}
	if !s.Dirty {
		return rev
	}
	digest := s.Digest
	if len(digest) > 12 {
		digest = digest[:12]
	}
	return rev + "-dirty-" + digest
}

// Advance moves the instance to phase at time at, and adds an Event with
// note to the history.
func (i *Instance) Advance(at time.Time, phase Phase, note string) {
	i.Phase = phase
	i.UpdatedAt = at
	i.History = append(i.History, Event{At: at, Phase: phase, Note: note})
}

// StepDone reports whether the bootstrap step has completed on the current
// VM.
func (i *Instance) StepDone(step string) bool {
	for _, s := range i.Bootstrap {
		if s == step {
			return true
		}
	}
	return false
}

// ErrBusy means another scrat process holds the lock for the name.
var ErrBusy = errors.New("another scrat operation is running for this name")

// ErrInvalidName is returned for a name that cannot be used for all of a
// GCP VM name, an SSH alias and a Rex label.
var ErrInvalidName = errors.New("invalid name")

var namePattern = regexp.MustCompile(`^[a-z]([a-z0-9-]{0,28}[a-z0-9])?$`)

// ValidateName checks a name given by the user. A valid name has 1 to 30
// characters: lowercase letters, digits and hyphens. It starts with a letter
// and does not end with a hyphen.
func ValidateName(name string) error {
	if !namePattern.MatchString(name) {
		return fmt.Errorf("%w %q: use 1-30 lowercase letters, digits and hyphens, starting with a letter", ErrInvalidName, name)
	}
	return nil
}

// FoundationName is the directory and lock name of the shared network.
// ValidateName never accepts it, so it cannot clash with a VM's name.
const FoundationName = "_foundation"

// Store reads and writes the records under one root directory.
type Store struct {
	// Root is the state directory, by default ~/.local/state/scratch.
	Root string
}

// Dir returns the directory of one instance, or of the shared network when
// name is FoundationName.
func (s Store) Dir(name string) string { return filepath.Join(s.Root, name) }

func (s Store) recordPath(name string) string {
	return filepath.Join(s.Dir(name), "instance.json")
}

// Load returns the record for name and whether it exists. A missing record
// is not an error.
func (s Store) Load(name string) (Instance, bool, error) {
	var inst Instance
	ok, err := readJSON(s.recordPath(name), &inst)
	return inst, ok, err
}

// Save writes the record. It writes a temporary file and renames it, so a
// crash never leaves a half-written record.
func (s Store) Save(inst Instance) error {
	return writeJSON(s.recordPath(inst.Name), inst)
}

// Remove deletes the instance's directory: the record, the OpenTofu state
// and its other local files. Call it only after the cloud resources are
// confirmed deleted, because without the OpenTofu state scrat cannot delete
// them anymore.
func (s Store) Remove(name string) error {
	return os.RemoveAll(s.Dir(name))
}

// List returns every instance record, sorted by name. Directories whose
// names are not valid instance names, such as the shared network's, are
// skipped.
func (s Store) List() ([]Instance, error) {
	entries, err := os.ReadDir(s.Root)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("reading %s: %w", s.Root, err)
	}
	var out []Instance
	for _, e := range entries {
		if !e.IsDir() || ValidateName(e.Name()) != nil {
			continue
		}
		inst, ok, err := s.Load(e.Name())
		if err != nil {
			return nil, err
		}
		if ok {
			out = append(out, inst)
		}
	}
	sort.Slice(out, func(a, b int) bool { return out[a].Name < out[b].Name })
	return out, nil
}

// Foundation is the record of the shared network (the "foundation") that
// all scratch VMs in a project use.
type Foundation struct {
	Project string `json:"project"`
	Network string `json:"network"`
	// Subnets maps a region to its subnet's IP range in CIDR notation.
	// Regions are only ever added, so an existing subnet keeps its range.
	Subnets   map[string]string `json:"subnets"`
	UpdatedAt time.Time         `json:"updated_at"`
}

func (s Store) foundationPath() string {
	return filepath.Join(s.Dir(FoundationName), "foundation.json")
}

// LoadFoundation returns the shared network's record and whether it exists.
func (s Store) LoadFoundation() (Foundation, bool, error) {
	var f Foundation
	ok, err := readJSON(s.foundationPath(), &f)
	return f, ok, err
}

// SaveFoundation writes the shared network's record the same safe way as
// Save.
func (s Store) SaveFoundation(f Foundation) error { return writeJSON(s.foundationPath(), f) }

// readJSON decodes the file at path into v. It returns false without an
// error if the file does not exist.
func readJSON(path string, v any) (bool, error) {
	data, err := os.ReadFile(path)
	if errors.Is(err, os.ErrNotExist) {
		return false, nil
	}
	if err != nil {
		return false, fmt.Errorf("reading %s: %w", path, err)
	}
	if err := json.Unmarshal(data, v); err != nil {
		return false, fmt.Errorf("decoding %s: %w", path, err)
	}
	return true, nil
}

// writeJSON encodes v as indented JSON and replaces the file at path
// atomically: it writes and syncs a temporary file in the same directory,
// then renames it over path.
func writeJSON(path string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return fmt.Errorf("encoding %s: %w", path, err)
	}
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return fmt.Errorf("creating %s: %w", dir, err)
	}
	tmp, err := os.CreateTemp(dir, ".tmp-*")
	if err != nil {
		return fmt.Errorf("writing %s: %w", path, err)
	}
	defer os.Remove(tmp.Name()) //nolint:errcheck // gone after the rename
	if _, err := tmp.Write(append(data, '\n')); err != nil {
		tmp.Close() //nolint:errcheck,gosec // the write error is the one to report
		return fmt.Errorf("writing %s: %w", path, err)
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close() //nolint:errcheck,gosec // the sync error is the one to report
		return fmt.Errorf("writing %s: %w", path, err)
	}
	if err := tmp.Close(); err != nil {
		return fmt.Errorf("writing %s: %w", path, err)
	}
	if err := os.Rename(tmp.Name(), path); err != nil {
		return fmt.Errorf("writing %s: %w", path, err)
	}
	return nil
}
