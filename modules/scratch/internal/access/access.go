// Package access owns the operator-side SSH artifacts of each instance: its
// own ed25519 identity, the host keys pinned from the Compute API, and an
// SSH alias in ~/.ssh/scratch/<name>.conf that tunnels through IAP.
//
// The identity is either a key file in the state directory or, with a key
// store (1Password), an item there that ssh uses through the store's agent.
// Only the public half is then on disk, and other Macs signed in to the same
// vault can attach to the VM with it.
//
// ~/.ssh/config gets one Include line for that directory, added once and
// otherwise untouched. Everything else is per instance and removed by `down`.
package access

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"text/template"

	"github.com/thebromo/nixos-config/scratch/internal/lifecycle"
	"github.com/thebromo/nixos-config/scratch/internal/run"
	"github.com/thebromo/nixos-config/scratch/internal/state"
)

// IncludeLine is added to ~/.ssh/config so OpenSSH (and Rex) know the aliases.
const IncludeLine = "Include ~/.ssh/scratch/*.conf"

// Key is an SSH identity in a key store.
type Key struct {
	ID        string
	PublicKey string
}

// KeyStore keeps SSH identities outside the disk (1Password). Vault names
// where an item lives; Create generates the key inside the store.
type KeyStore interface {
	Create(ctx context.Context, vault, title string) (Key, error)
	// Find returns the scratch keys titled title.
	Find(ctx context.Context, vault, title string) ([]Key, error)
	PublicKey(ctx context.Context, vault, id string) (string, error)
	Delete(ctx context.Context, vault, id string) error
}

// ErrNoKeyStore means the instance's key is in a key store this run cannot
// use, or attach was asked for without one.
var ErrNoKeyStore = errors.New("no SSH key store configured")

// ErrManagedSSHConfig means ~/.ssh/config is not a regular file we may edit.
var ErrManagedSSHConfig = errors.New("~/.ssh/config is managed elsewhere (a symlink)")

// Local implements lifecycle.Access for this machine.
type Local struct {
	Runner run.Runner
	Store  state.Store
	// Home is the operator's home directory.
	Home      string
	Gcloud    string
	SSH       string
	SSHKeygen string
	// ControlDir holds SSH control sockets; keep it short (sun_path limit).
	ControlDir string
	// Keys, when set, holds new identities in Vault and ssh reaches them
	// through Agent. Without Vault new identities are key files.
	Keys  KeyStore
	Vault string
	Agent string
}

var _ lifecycle.Access = (*Local)(nil)

func (l *Local) fragmentPath(name string) string {
	return filepath.Join(l.Home, ".ssh", "scratch", name+".conf")
}

// EnsureKey implements lifecycle.Access. With a vault configured a new
// instance gets its key there; an existing key file is replaced by one (the
// next apply puts the new public key on the VM) and deleted.
func (l *Local) EnsureKey(ctx context.Context, inst *state.Instance) (string, error) {
	if inst.Artifacts.KeyItem != "" {
		return l.storedKey(ctx, inst)
	}
	if l.Keys != nil && l.Vault != "" {
		key, err := l.Keys.Create(ctx, l.Vault, inst.SSHAlias)
		if err != nil {
			return "", err
		}
		oldFile := inst.Artifacts.IdentityFile
		if err := l.useStoredKey(inst, l.Vault, key); err != nil {
			return "", err
		}
		if oldFile != "" && oldFile != inst.Artifacts.IdentityFile {
			if err := removeFile(oldFile); err != nil {
				return "", err
			}
		}
		return key.PublicKey, nil
	}
	return l.fileKey(ctx, inst)
}

func (l *Local) fileKey(ctx context.Context, inst *state.Instance) (string, error) {
	key := filepath.Join(l.Store.Dir(inst.Name), "id_ed25519")
	if _, err := os.Stat(key); errors.Is(err, os.ErrNotExist) {
		if err := os.MkdirAll(filepath.Dir(key), 0o700); err != nil {
			return "", fmt.Errorf("creating %s: %w", filepath.Dir(key), err)
		}
		if _, err := l.Runner.Run(ctx, run.Command{Name: l.SSHKeygen, Args: []string{"-q", "-t", "ed25519", "-N", "", "-C", inst.SSHAlias, "-f", key}}); err != nil {
			return "", fmt.Errorf("creating the SSH identity: %w", err)
		}
	} else if err != nil {
		return "", err
	}
	inst.Artifacts.IdentityFile = key
	pub, err := os.ReadFile(key + ".pub")
	if err != nil {
		return "", fmt.Errorf("reading the SSH identity: %w", err)
	}
	return strings.TrimSpace(string(pub)), nil
}

// storedKey returns the public half of the recorded key-store identity,
// restoring the .pub file ssh selects it by if it went missing.
func (l *Local) storedKey(ctx context.Context, inst *state.Instance) (string, error) {
	if pub, err := os.ReadFile(l.publicKeyPath(inst.Name)); err == nil {
		inst.Artifacts.IdentityFile = l.publicKeyPath(inst.Name)
		return strings.TrimSpace(string(pub)), nil
	}
	if l.Keys == nil {
		return "", fmt.Errorf("%w: the key of %s is in 1Password vault %s, but op is not on PATH", ErrNoKeyStore, inst.Name, inst.Artifacts.KeyVault)
	}
	pub, err := l.Keys.PublicKey(ctx, inst.Artifacts.KeyVault, inst.Artifacts.KeyItem)
	if err != nil {
		return "", err
	}
	return pub, l.useStoredKey(inst, inst.Artifacts.KeyVault, Key{ID: inst.Artifacts.KeyItem, PublicKey: pub})
}

// useStoredKey records key and writes its public half, which IdentityFile
// names: with IdentitiesOnly, ssh then asks the agent for that key only.
func (l *Local) useStoredKey(inst *state.Instance, vault string, key Key) error {
	path := l.publicKeyPath(inst.Name)
	if err := writeFile(path, []byte(strings.TrimSpace(key.PublicKey)+"\n")); err != nil {
		return err
	}
	inst.Artifacts.IdentityFile = path
	inst.Artifacts.KeyVault = vault
	inst.Artifacts.KeyItem = key.ID
	return nil
}

func (l *Local) publicKeyPath(name string) string {
	return filepath.Join(l.Store.Dir(name), "id_ed25519.pub")
}

// AttachKey implements lifecycle.Access: it adopts the stored scratch key
// for the instance whose public half is one of authorized.
func (l *Local) AttachKey(ctx context.Context, inst *state.Instance, authorized []string) error {
	if l.Keys == nil || l.Vault == "" {
		return fmt.Errorf("%w: attaching needs the VM's key in 1Password; set SCRATCH_SSH_VAULT (and put op on PATH)", ErrNoKeyStore)
	}
	keys, err := l.Keys.Find(ctx, l.Vault, inst.SSHAlias)
	if err != nil {
		return err
	}
	allowed := map[string]bool{}
	for _, k := range authorized {
		allowed[keyBody(k)] = true
	}
	for _, k := range keys {
		if allowed[keyBody(k.PublicKey)] {
			return l.useStoredKey(inst, l.Vault, k)
		}
	}
	return fmt.Errorf("%w: none of the %d %q item(s) in 1Password vault %s is authorized on %s; "+
		"if it was created with a key file, run `scratch up %s` on that Mac with SCRATCH_SSH_VAULT set to move the key to 1Password",
		lifecycle.ErrKeyNotShared, len(keys), inst.SSHAlias, l.Vault, inst.InstanceName, inst.Name)
}

// keyBody is the key type and data without the comment.
func keyBody(pub string) string {
	f := strings.Fields(pub)
	if len(f) < 2 {
		return pub
	}
	return f[0] + " " + f[1]
}

// Authorize implements lifecycle.Access. Metadata keys travel with the
// instance configuration; only OS Login needs the key on the profile. A
// replaced key is added before the old one is removed.
func (l *Local) Authorize(ctx context.Context, inst *state.Instance, _ string) error {
	if inst.Account.Mode != state.AccountOSLogin {
		return nil
	}
	pub := strings.TrimSuffix(inst.Artifacts.IdentityFile, ".pub") + ".pub"
	fp, err := l.fingerprint(ctx, pub)
	if err != nil {
		return err
	}
	if fp == inst.Artifacts.OSLoginKey {
		return nil
	}
	if _, err := l.Runner.Run(ctx, run.Command{Name: l.Gcloud, Args: []string{
		"compute", "os-login", "ssh-keys", "add", "--project", inst.Spec.Project, "--key-file", pub,
	}, Quiet: true}); err != nil {
		return fmt.Errorf("adding the key to the OS Login profile: %w", err)
	}
	if old := inst.Artifacts.OSLoginKey; old != "" {
		if err := l.removeOSLoginKey(ctx, inst.Spec.Project, old); err != nil {
			return err
		}
	}
	inst.Artifacts.OSLoginKey = fp
	return nil
}

func (l *Local) removeOSLoginKey(ctx context.Context, project, fingerprint string) error {
	if _, err := l.Runner.Run(ctx, run.Command{Name: l.Gcloud, Args: []string{
		"compute", "os-login", "ssh-keys", "remove", "--project", project, "--key", fingerprint,
	}}); err != nil {
		return fmt.Errorf("removing the key from the OS Login profile: %w", err)
	}
	return nil
}

func (l *Local) fingerprint(ctx context.Context, pub string) (string, error) {
	out, err := l.Runner.Run(ctx, run.Command{Name: l.SSHKeygen, Args: []string{"-l", "-E", "sha256", "-f", pub}, Quiet: true})
	if err != nil {
		return "", fmt.Errorf("fingerprinting the key: %w", err)
	}
	fields := strings.Fields(string(out))
	if len(fields) < 2 {
		return "", errors.New("unexpected ssh-keygen -l output")
	}
	return fields[1], nil
}

var fragment = template.Must(template.New("ssh").Parse(`# Owned by ` + "`scratch`" + ` (nixos-config); removed by ` + "`scratch down {{.Name}}`" + `.
Host {{.Alias}}
  HostName {{.Instance}}
  User {{.User}}
  IdentityFile {{.Identity}}
  IdentitiesOnly yes
  IdentityAgent {{.Agent}}
  ForwardAgent no
  HostKeyAlias {{.Alias}}
  UserKnownHostsFile {{.KnownHosts}}
  StrictHostKeyChecking yes
  ServerAliveInterval 30
  ServerAliveCountMax 4
  ProxyCommand /usr/bin/env PATH={{.ProxyPath}} {{.Gcloud}} compute start-iap-tunnel {{.Instance}} 22 --listen-on-stdin --project={{.Project}} --zone={{.Zone}} --quiet
`))

// Configure implements lifecycle.Access.
func (l *Local) Configure(_ context.Context, inst *state.Instance, hostKeys []string) error {
	known := filepath.Join(l.Store.Dir(inst.Name), "known_hosts")
	var kh strings.Builder
	for _, k := range hostKeys {
		fmt.Fprintf(&kh, "%s %s\n", inst.SSHAlias, strings.TrimSpace(k))
	}
	if err := writeFile(known, []byte(kh.String())); err != nil {
		return err
	}
	inst.Artifacts.KnownHosts = known

	var buf bytes.Buffer
	if err := fragment.Execute(&buf, map[string]string{
		"Name": inst.Name, "Alias": inst.SSHAlias, "Instance": inst.InstanceName,
		"User": inst.Account.User, "Identity": inst.Artifacts.IdentityFile, "KnownHosts": known,
		"Gcloud": l.Gcloud, "ProxyPath": l.proxyPath(), "Project": inst.Spec.Project, "Zone": inst.Spec.Zone,
		"Agent": l.agent(*inst),
	}); err != nil {
		return fmt.Errorf("rendering the SSH alias: %w", err)
	}
	path := l.fragmentPath(inst.Name)
	if err := writeFile(path, buf.Bytes()); err != nil {
		return err
	}
	inst.Artifacts.SSHConfig = path
	return l.ensureInclude()
}

// agent is the IdentityAgent value: the key store's agent for a stored key,
// otherwise none, so no agent key is ever offered.
func (l *Local) agent(inst state.Instance) string {
	if inst.Artifacts.KeyItem == "" {
		return "none"
	}
	return `"` + l.Agent + `"`
}

// systemPath is where gcloud's wrapper finds realpath, dirname and friends.
const systemPath = "/usr/bin:/bin:/usr/sbin:/sbin"

// proxyPath is the PATH the IAP ProxyCommand runs with. The Rex app starts
// ssh without the login PATH, and gcloud's wrapper fails without one.
func (l *Local) proxyPath() string {
	return filepath.Dir(l.Gcloud) + ":" + systemPath
}

// ensureInclude puts IncludeLine at the top of ~/.ssh/config, where it
// applies to every host (an Include after a Host line would be scoped to it).
func (l *Local) ensureInclude() error {
	path := filepath.Join(l.Home, ".ssh", "config")
	info, err := os.Lstat(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return writeFile(path, []byte(includeBlock()))
	case err != nil:
		return err
	case info.Mode()&os.ModeSymlink != 0:
		return fmt.Errorf("%w; add %q to it there, e.g. programs.ssh.includes", ErrManagedSSHConfig, IncludeLine)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	for _, line := range strings.Split(string(data), "\n") {
		if strings.TrimSpace(line) == IncludeLine {
			return nil
		}
	}
	return writeFileMode(path, append([]byte(includeBlock()), data...), info.Mode().Perm())
}

func includeBlock() string {
	return "# Added by `scratch` (nixos-config): SSH aliases of scratch VMs.\n" + IncludeLine + "\n\n"
}

// Command builds an ssh invocation of the alias that reads only the owned
// fragment, so the operator's own config cannot interfere.
func (l *Local) Command(inst state.Instance, remote string, extra ...string) run.Command {
	args := []string{
		"-F", l.fragmentPath(inst.Name),
		"-o", "BatchMode=yes",
		"-o", "ConnectTimeout=30",
		"-o", "ControlMaster=auto",
		"-o", "ControlPath=" + filepath.Join(l.ControlDir, "%C"),
		"-o", "ControlPersist=120",
	}
	args = append(args, extra...)
	args = append(args, inst.SSHAlias, remote)
	return run.Command{Name: l.SSH, Args: args}
}

// Reachable implements lifecycle.Access.
func (l *Local) Reachable(ctx context.Context, inst state.Instance) error {
	if err := os.MkdirAll(l.ControlDir, 0o700); err != nil {
		return err
	}
	_, err := l.Runner.Run(ctx, l.Command(inst, "true"))
	return err
}

// Remove implements lifecycle.Access. It is idempotent.
func (l *Local) Remove(ctx context.Context, inst *state.Instance) error {
	l.Disconnect(ctx, *inst)
	if inst.Artifacts.OSLoginKey != "" {
		if err := l.removeOSLoginKey(ctx, inst.Spec.Project, inst.Artifacts.OSLoginKey); err != nil {
			return err
		}
		inst.Artifacts.OSLoginKey = ""
	}
	// An attached Mac only borrows the key; the Mac that created the VM
	// deletes it with the VM.
	if inst.Artifacts.KeyItem != "" && !inst.Attached {
		if l.Keys == nil {
			return fmt.Errorf("%w: cannot delete the key of %s from 1Password vault %s; op is not on PATH", ErrNoKeyStore, inst.Name, inst.Artifacts.KeyVault)
		}
		if err := l.Keys.Delete(ctx, inst.Artifacts.KeyVault, inst.Artifacts.KeyItem); err != nil {
			return err
		}
	}
	inst.Artifacts.KeyItem, inst.Artifacts.KeyVault = "", ""
	for _, p := range []*string{&inst.Artifacts.SSHConfig, &inst.Artifacts.KnownHosts} {
		if err := removeFile(*p); err != nil {
			return err
		}
		*p = ""
	}
	// Recorded or not, the fragment path is ours by name.
	if err := removeFile(l.fragmentPath(inst.Name)); err != nil {
		return err
	}
	if id := inst.Artifacts.IdentityFile; id != "" {
		if err := errors.Join(removeFile(id), removeFile(strings.TrimSuffix(id, ".pub")+".pub")); err != nil {
			return err
		}
		inst.Artifacts.IdentityFile = ""
	}
	return nil
}

// Disconnect ends the shared control connection, so the next command logs in
// afresh (the server reads the account, including its shell, per connection).
// Failures are harmless: there may be no connection.
func (l *Local) Disconnect(ctx context.Context, inst state.Instance) {
	if _, err := os.Stat(l.fragmentPath(inst.Name)); err != nil {
		return
	}
	cmd := l.Command(inst, "true", "-O", "exit")
	_, _ = l.Runner.Run(ctx, cmd) //nolint:errcheck // no master is fine
}

func removeFile(path string) error {
	if path == "" {
		return nil
	}
	// The *PathError already names the file.
	if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	return nil
}

func writeFile(path string, data []byte) error { return writeFileMode(path, data, 0o600) }

func writeFileMode(path string, data []byte, mode os.FileMode) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return fmt.Errorf("creating %s: %w", filepath.Dir(path), err)
	}
	tmp := path + ".scratch-tmp"
	if err := os.WriteFile(tmp, data, mode); err != nil {
		return fmt.Errorf("writing %s: %w", path, err)
	}
	if err := os.Rename(tmp, path); err != nil {
		return fmt.Errorf("writing %s: %w", path, err)
	}
	return nil
}
