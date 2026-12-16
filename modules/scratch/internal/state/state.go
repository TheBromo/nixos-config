// Package state owns the local record of every scratch instance and of the
// shared network foundation: where it lives on disk, how it is written, and
// how concurrent operations on the same name exclude each other.
//
// Layout under the root (default ~/.local/state/scratch):
//
//	<name>/instance.json   the Instance record
//	<name>/tofu/           OpenTofu working directory and local state
//	<name>/logs/           one log per operation
//	_foundation/           the shared network, same structure
//	locks/<name>.lock      flock(2) files, never deleted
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

// Phase is the lifecycle position of an instance. Phases only move forward
// during `up`, except that a recreated VM restarts at PhaseProvisioned.
type Phase string

const (
	// PhaseProvisioning: OpenTofu apply started; the VM may or may not exist.
	PhaseProvisioning Phase = "provisioning"
	// PhaseProvisioned: the VM exists and its immutable ID is recorded.
	PhaseProvisioned Phase = "provisioned"
	// PhaseReachable: SSH through IAP works with the owned identity.
	PhaseReachable Phase = "reachable"
	// PhaseBootstrapped: Nix is installed and Home Manager is active.
	PhaseBootstrapped Phase = "bootstrapped"
	// PhaseReady: registered in Rex and a command ran through it.
	PhaseReady Phase = "ready"
	// PhaseDestroying: `down` started; the VM may still exist.
	PhaseDestroying Phase = "destroying"
	// PhaseCleanupPending: the VM and disk are confirmed gone, but local
	// artifacts (Rex host, SSH files) still need removing. A tombstone.
	PhaseCleanupPending Phase = "cleanup-pending"
)

// AccountMode says how the SSH account on the guest is provisioned.
type AccountMode string

const (
	// AccountMetadata: the guest agent creates the user from the public key
	// in instance metadata.
	AccountMetadata AccountMode = "metadata"
	// AccountOSLogin: OS Login is enforced, so the POSIX account is the one
	// OS Login assigns to the operator's Google identity.
	AccountOSLogin AccountMode = "oslogin"
)

// Account is the development user on the guest.
type Account struct {
	Mode AccountMode `json:"mode"`
	User string      `json:"user"`
	Home string      `json:"home"`
}

// Spec is what the instance was created with. It is fixed at creation so a
// later `up` with different defaults never replaces a working VM.
type Spec struct {
	Project     string `json:"project"`
	Zone        string `json:"zone"`
	MachineType string `json:"machine_type"`
	DiskSizeGB  int    `json:"disk_size_gb"`
	DiskType    string `json:"disk_type"`
	// Image is a specific image self link, resolved from the family once.
	Image string `json:"image"`
}

// Region is the zone without its trailing "-x".
func (s Spec) Region() string {
	if i := len(s.Zone) - 2; i > 0 && s.Zone[i] == '-' {
		return s.Zone[:i]
	}
	return s.Zone
}

// Artifacts are the local and remote things this instance owns besides the
// cloud resources in its OpenTofu state.
type Artifacts struct {
	SSHConfig  string `json:"ssh_config,omitempty"`
	KnownHosts string `json:"known_hosts,omitempty"`
	// IdentityFile is what ssh's IdentityFile names: the private key file,
	// or for a key-store identity its public half.
	IdentityFile string `json:"identity_file,omitempty"`
	// KeyVault and KeyItem locate a key-store (1Password) identity.
	KeyVault string `json:"key_vault,omitempty"`
	KeyItem  string `json:"key_item,omitempty"`
	// OSLoginKey is the fingerprint of the key added to the operator's OS
	// Login profile, only in AccountOSLogin mode.
	OSLoginKey string `json:"oslogin_key,omitempty"`
	// RexHostID is the ID of the Rex host this CLI added, so `down` never
	// removes a host somebody else created under the same label.
	RexHostID string `json:"rex_host_id,omitempty"`
}

// Event is one entry of the instance history.
type Event struct {
	At    time.Time `json:"at"`
	Phase Phase     `json:"phase"`
	Note  string    `json:"note,omitempty"`
}

// Instance is the complete local record of one scratch VM.
type Instance struct {
	Name         string `json:"name"`
	InstanceName string `json:"instance_name"`
	SSHAlias     string `json:"ssh_alias"`
	Spec         Spec   `json:"spec"`
	// Generation is a random label set at creation; together with InstanceID
	// it identifies exactly the VM this record created.
	Generation string `json:"generation"`
	InstanceID string `json:"instance_id,omitempty"`
	// BootDisk is the self link of the auto-deleting boot disk.
	BootDisk string  `json:"boot_disk,omitempty"`
	Account  Account `json:"account"`
	// Attached marks a VM created on another machine: this record holds
	// only local access (SSH alias, Rex host) and never changes the VM.
	Attached  bool      `json:"attached,omitempty"`
	Artifacts Artifacts `json:"artifacts"`
	// Source is the configuration deployed by the bootstrap.
	Source *Source `json:"source,omitempty"`
	// Bootstrap lists the completed bootstrap steps for the current VM.
	Bootstrap []string  `json:"bootstrap,omitempty"`
	Phase     Phase     `json:"phase"`
	LastError string    `json:"last_error,omitempty"`
	History   []Event   `json:"history"`
	CreatedAt time.Time `json:"created_at"`
	UpdatedAt time.Time `json:"updated_at"`
}

// Source identifies the repository snapshot a VM was configured from.
type Source struct {
	// Revision is the commit the snapshot is based on.
	Revision string `json:"revision"`
	// Dirty marks a local-change snapshot, which includes uncommitted files.
	Dirty bool `json:"dirty"`
	// Digest is the SHA-256 of the archive.
	Digest string `json:"digest"`
}

// ID names the snapshot: the commit, or commit plus content digest when
// dirty. It is also the source directory name on the guest.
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

// Advance moves the instance to phase and records why.
func (i *Instance) Advance(at time.Time, phase Phase, note string) {
	i.Phase = phase
	i.UpdatedAt = at
	i.History = append(i.History, Event{At: at, Phase: phase, Note: note})
}

// StepDone reports whether a bootstrap step completed on the current VM.
func (i *Instance) StepDone(step string) bool {
	for _, s := range i.Bootstrap {
		if s == step {
			return true
		}
	}
	return false
}

// ErrBusy means another scratch process holds the lock for the name.
var ErrBusy = errors.New("another scratch operation is running for this name")

// ErrInvalidName is returned for names that cannot become a GCE instance,
// SSH alias and Rex label.
var ErrInvalidName = errors.New("invalid name")

var namePattern = regexp.MustCompile(`^[a-z]([a-z0-9-]{0,28}[a-z0-9])?$`)

// ValidateName checks a user-supplied instance name.
func ValidateName(name string) error {
	if !namePattern.MatchString(name) {
		return fmt.Errorf("%w %q: use 1-30 lowercase letters, digits and hyphens, starting with a letter", ErrInvalidName, name)
	}
	return nil
}

// FoundationName is the reserved directory and lock name of the shared
// network. ValidateName can never accept it.
const FoundationName = "_foundation"

// Store is the state root.
type Store struct {
	Root string
}

// Dir is the directory of one instance (or of the foundation).
func (s Store) Dir(name string) string { return filepath.Join(s.Root, name) }

func (s Store) recordPath(name string) string {
	return filepath.Join(s.Dir(name), "instance.json")
}

// Load returns the record and whether it exists.
func (s Store) Load(name string) (Instance, bool, error) {
	var inst Instance
	ok, err := readJSON(s.recordPath(name), &inst)
	return inst, ok, err
}

// Save writes the record atomically.
func (s Store) Save(inst Instance) error {
	return writeJSON(s.recordPath(inst.Name), inst)
}

// Remove deletes everything of an instance: record, OpenTofu state, logs.
// Only call it once the cloud resources are confirmed deleted.
func (s Store) Remove(name string) error {
	return os.RemoveAll(s.Dir(name))
}

// List returns every instance record, sorted by name.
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

// Foundation is the record of the shared network.
type Foundation struct {
	Project string `json:"project"`
	Network string `json:"network"`
	// Subnets maps a region to its CIDR. Regions are only ever added, so an
	// existing subnet keeps its range.
	Subnets   map[string]string `json:"subnets"`
	UpdatedAt time.Time         `json:"updated_at"`
}

func (s Store) foundationPath() string {
	return filepath.Join(s.Dir(FoundationName), "foundation.json")
}

// LoadFoundation returns the foundation record and whether it exists.
func (s Store) LoadFoundation() (Foundation, bool, error) {
	var f Foundation
	ok, err := readJSON(s.foundationPath(), &f)
	return f, ok, err
}

// SaveFoundation writes the foundation record atomically.
func (s Store) SaveFoundation(f Foundation) error { return writeJSON(s.foundationPath(), f) }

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
