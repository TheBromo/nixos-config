// Package access manages the SSH files on the operator's machine that let it
// reach a scratch VM. The operator is the person running scrat. For each VM
// there are three things:
//
//   - An ed25519 SSH key used only for this VM.
//   - The VM's SSH host keys, read from the GCP Compute API and saved in a
//     known_hosts file. Pinning them this way means ssh never has to trust a
//     host key on first use.
//   - An SSH alias in ~/.ssh/scratch/<name>.conf. It connects through a
//     tunnel of the Identity-Aware Proxy (IAP), so the VM needs no open SSH
//     port on the internet.
//
// The SSH key is either a key file in the VM's state directory or an item in
// a key store such as 1Password. With a key store, ssh uses the key through
// the store's SSH agent and only the public key is on disk. Other Macs signed
// in to the same vault can then attach to the VM with the same key.
//
// ~/.ssh/config gets one Include line for the alias directory. It is added
// once and the rest of the file is left alone. Everything else belongs to one
// VM, and `scrat down` removes it.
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

// IncludeLine is the line added to ~/.ssh/config so that OpenSSH, and Rex
// through it, can find the scratch aliases.
const IncludeLine = "Include ~/.ssh/scratch/*.conf"

// Key is an SSH key kept in a key store.
type Key struct {
	// ID identifies the item in the key store.
	ID string
	// PublicKey is the public key in OpenSSH authorized_keys format.
	PublicKey string
}

// KeyStore keeps SSH private keys somewhere other than the local disk, such
// as 1Password. The vault argument names the part of the store that holds
// an item.
type KeyStore interface {
	// Create generates a new key inside the store, so the private key never
	// touches the local disk.
	Create(ctx context.Context, vault, title string) (Key, error)
	// Find returns the scratch keys titled title.
	Find(ctx context.Context, vault, title string) ([]Key, error)
	// Delete removes the item with the given ID.
	Delete(ctx context.Context, vault, id string) error
}

// ErrNoKeyStore means a key store is needed but none is available. Either
// the VM's key is in a key store this run cannot use, or attach was requested
// without a key store configured.
var ErrNoKeyStore = errors.New("no SSH key store configured")

// ErrManagedSSHConfig means ~/.ssh/config is a symbolic link, usually to a
// file another tool such as Home Manager manages. scrat does not edit it.
var ErrManagedSSHConfig = errors.New("~/.ssh/config is managed elsewhere (a symlink)")

// Local implements lifecycle.Access on the operator's machine.
type Local struct {
	Runner run.Runner
	Store  state.Store
	// Home is the operator's home directory.
	Home string
	// Gcloud, SSH and SSHKeygen are the paths of the gcloud, ssh and
	// ssh-keygen binaries.
	Gcloud    string
	SSH       string
	SSHKeygen string
	// ControlDir holds the SSH control sockets, which let several commands
	// share one connection. Keep the path short: Unix socket paths are
	// limited to about 100 bytes.
	ControlDir string
	// Keys is the key store for new SSH keys. If Keys and Vault are both
	// set, a new VM gets its key in Vault and ssh reaches it through the
	// SSH agent socket at Agent. Otherwise a new VM gets a key file.
	Keys  KeyStore
	Vault string
	Agent string
}

var _ lifecycle.Access = (*Local)(nil)

// aliasConfigPath returns the path of the SSH config file for the VM's alias.
func (l *Local) aliasConfigPath(name string) string {
	return filepath.Join(l.Home, ".ssh", "scratch", name+".conf")
}

// EnsureKey implements lifecycle.Access. It returns the public key of the
// VM's SSH key and creates the key first if it does not exist yet. A new key
// goes into the key store if one is configured, otherwise into a key file.
func (l *Local) EnsureKey(ctx context.Context, inst *state.Instance) (string, error) {
	if inst.Artifacts.KeyItem != "" {
		pub, err := os.ReadFile(inst.Artifacts.IdentityFile)
		if err != nil {
			return "", fmt.Errorf("reading the SSH identity: %w", err)
		}
		return strings.TrimSpace(string(pub)), nil
	}
	if l.Keys != nil && l.Vault != "" {
		key, err := l.Keys.Create(ctx, l.Vault, inst.SSHAlias)
		if err != nil {
			return "", err
		}
		return key.PublicKey, l.useStoredKey(inst, l.Vault, key)
	}
	return l.fileKey(ctx, inst)
}

// fileKey creates the key file in the VM's state directory if it is missing
// and returns its public key.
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

// useStoredKey records key as the VM's SSH key and writes its public key to
// disk. The SSH alias names that file as its IdentityFile. Together with
// IdentitiesOnly, this makes ssh ask the agent for this one key only.
func (l *Local) useStoredKey(inst *state.Instance, vault string, key Key) error {
	path := filepath.Join(l.Store.Dir(inst.Name), "id_ed25519.pub")
	if err := writeFile(path, []byte(strings.TrimSpace(key.PublicKey)+"\n")); err != nil {
		return err
	}
	inst.Artifacts.IdentityFile = path
	inst.Artifacts.KeyVault = vault
	inst.Artifacts.KeyItem = key.ID
	return nil
}

// AttachKey implements lifecycle.Access. It looks in the key store for the
// VM's key whose public key is in authorized, the keys the VM accepts, and
// uses it on this machine. Comments on the keys are ignored when comparing.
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
		"if it was created with a key file, run `scrat up %s` on that Mac with SCRATCH_SSH_VAULT set to move the key to 1Password",
		lifecycle.ErrKeyNotShared, len(keys), inst.SSHAlias, l.Vault, inst.InstanceName, inst.Name)
}

// keyBody returns the key type and key data of a public key, without the
// comment.
func keyBody(pub string) string {
	f := strings.Fields(pub)
	if len(f) < 2 {
		return pub
	}
	return f[0] + " " + f[1]
}

// Authorize implements lifecycle.Access. It only does work for OS Login
// accounts: it adds the VM's public key to the operator's OS Login profile.
// For metadata accounts the key is part of the VM's OpenTofu configuration
// instead. When the key has changed, the new key is added before the old one
// is removed, so access is never lost in between.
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

// fingerprint returns the SHA256 fingerprint of the public key file pub.
// OS Login uses fingerprints to identify keys.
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

// aliasConfig is the SSH config written for each VM. It accepts only the
// pinned host keys, offers only the VM's own key and reaches the VM through
// an IAP tunnel that gcloud opens.
var aliasConfig = template.Must(template.New("ssh").Parse(`# Owned by ` + "`scrat`" + ` (nixos-config); removed by ` + "`scrat down {{.Name}}`" + `.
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

// Configure implements lifecycle.Access. It writes the VM's known_hosts file
// with hostKeys and its SSH alias, and makes sure ~/.ssh/config includes the
// alias directory.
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
	if err := aliasConfig.Execute(&buf, map[string]string{
		"Name": inst.Name, "Alias": inst.SSHAlias, "Instance": inst.InstanceName,
		"User": inst.Account.User, "Identity": inst.Artifacts.IdentityFile, "KnownHosts": known,
		"Gcloud": l.Gcloud, "ProxyPath": l.proxyPath(), "Project": inst.Spec.Project, "Zone": inst.Spec.Zone,
		"Agent": l.identityAgent(*inst),
	}); err != nil {
		return fmt.Errorf("rendering the SSH alias: %w", err)
	}
	path := l.aliasConfigPath(inst.Name)
	if err := writeFile(path, buf.Bytes()); err != nil {
		return err
	}
	inst.Artifacts.SSHConfig = path
	return l.ensureInclude()
}

// identityAgent returns the IdentityAgent value for the SSH alias. A key in a key
// store uses the store's agent. A key file uses "none", so ssh never offers
// keys from any agent.
func (l *Local) identityAgent(inst state.Instance) string {
	if inst.Artifacts.KeyItem == "" {
		return "none"
	}
	return `"` + l.Agent + `"`
}

// systemPath holds the system tools, such as realpath and dirname, that the
// gcloud wrapper script needs.
const systemPath = "/usr/bin:/bin:/usr/sbin:/sbin"

// proxyPath returns the PATH that the IAP ProxyCommand runs with. The Rex
// app starts ssh without the PATH of a login shell, and the gcloud wrapper
// fails without one.
func (l *Local) proxyPath() string {
	return filepath.Dir(l.Gcloud) + ":" + systemPath
}

// ensureInclude adds IncludeLine at the top of ~/.ssh/config unless the file
// already has it. It must go at the top: an Include after a Host line only
// applies to that host. The file keeps its permissions. If the file is a
// symbolic link, it returns ErrManagedSSHConfig and changes nothing.
func (l *Local) ensureInclude() error {
	path := filepath.Join(l.Home, ".ssh", "config")
	info, err := os.Lstat(path)
	switch {
	case errors.Is(err, os.ErrNotExist):
		return writeFile(path, []byte(includeBlock()))
	case err != nil:
		return err
	case info.Mode()&os.ModeSymlink != 0:
		return fmt.Errorf("%w; add %q to it there, for example with programs.ssh.includes", ErrManagedSSHConfig, IncludeLine)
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

// Command returns an ssh command that runs remote on the VM through its
// alias, with extra ssh options before the host. It reads only the VM's own
// SSH config file, so the operator's ~/.ssh/config cannot change how it
// connects. Commands share one connection, which stays open for two
// minutes after the last command ends.
func (l *Local) Command(inst state.Instance, remote string, extra ...string) run.Command {
	args := []string{
		"-F", l.aliasConfigPath(inst.Name),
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

// Reachable implements lifecycle.Access. It runs true on the VM once over
// SSH.
func (l *Local) Reachable(ctx context.Context, inst state.Instance) error {
	if err := os.MkdirAll(l.ControlDir, 0o700); err != nil {
		return err
	}
	_, err := l.Runner.Run(ctx, l.Command(inst, "true"))
	return err
}

// Remove implements lifecycle.Access. It removes the VM's SSH files and its
// key on the OS Login profile. It also deletes the key from the key store,
// unless this machine only attached to the VM. Running it again after it
// succeeded changes nothing.
func (l *Local) Remove(ctx context.Context, inst *state.Instance) error {
	l.Disconnect(ctx, *inst)
	if inst.Artifacts.OSLoginKey != "" {
		if err := l.removeOSLoginKey(ctx, inst.Spec.Project, inst.Artifacts.OSLoginKey); err != nil {
			return err
		}
		inst.Artifacts.OSLoginKey = ""
	}
	// An attached Mac only borrows the key. The Mac that created the VM
	// deletes the key together with the VM.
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
	// Remove the alias file even if the state did not record it. Its path
	// is derived from the VM name, so it can only belong to this VM.
	if err := removeFile(l.aliasConfigPath(inst.Name)); err != nil {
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

// Disconnect closes the shared SSH connection, so the next command logs in
// again. This matters after the account changes, for example its login
// shell, because the server reads the account once per connection. Errors
// are ignored, because there may be no open connection.
func (l *Local) Disconnect(ctx context.Context, inst state.Instance) {
	if _, err := os.Stat(l.aliasConfigPath(inst.Name)); err != nil {
		return
	}
	cmd := l.Command(inst, "true", "-O", "exit")
	_, _ = l.Runner.Run(ctx, cmd) //nolint:errcheck // no master is fine
}

// removeFile deletes path. An empty path or a missing file is not an error.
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

// writeFile writes data to path, readable only by the owner.
func writeFile(path string, data []byte) error { return writeFileMode(path, data, 0o600) }

// writeFileMode writes data to a temporary file and renames it to path, so
// a reader never sees a half-written file. It creates missing parent
// directories.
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
