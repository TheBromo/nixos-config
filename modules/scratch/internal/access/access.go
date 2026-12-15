// Package access owns the operator-side SSH artifacts of each instance: its
// own ed25519 identity, the host keys pinned from the Compute API, and an
// SSH alias in ~/.ssh/scratch/<name>.conf that tunnels through IAP.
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
}

var _ lifecycle.Access = (*Local)(nil)

func (l *Local) fragmentPath(name string) string {
	return filepath.Join(l.Home, ".ssh", "scratch", name+".conf")
}

// EnsureKey implements lifecycle.Access.
func (l *Local) EnsureKey(ctx context.Context, inst *state.Instance) (string, error) {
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

// Authorize implements lifecycle.Access. Metadata keys travel with the
// instance configuration; only OS Login needs the key on the profile.
func (l *Local) Authorize(ctx context.Context, inst *state.Instance, _ string) error {
	if inst.Account.Mode != state.AccountOSLogin || inst.Artifacts.OSLoginKey != "" {
		return nil
	}
	if _, err := l.Runner.Run(ctx, run.Command{Name: l.Gcloud, Args: []string{
		"compute", "os-login", "ssh-keys", "add", "--project", inst.Spec.Project,
		"--key-file", inst.Artifacts.IdentityFile + ".pub",
	}, Quiet: true}); err != nil {
		return fmt.Errorf("adding the key to the OS Login profile: %w", err)
	}
	fp, err := l.fingerprint(ctx, inst.Artifacts.IdentityFile+".pub")
	if err != nil {
		return err
	}
	inst.Artifacts.OSLoginKey = fp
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
  IdentityAgent none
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
		if _, err := l.Runner.Run(ctx, run.Command{Name: l.Gcloud, Args: []string{
			"compute", "os-login", "ssh-keys", "remove", "--project", inst.Spec.Project, "--key", inst.Artifacts.OSLoginKey,
		}}); err != nil {
			return fmt.Errorf("removing the key from the OS Login profile: %w", err)
		}
		inst.Artifacts.OSLoginKey = ""
	}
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
		if err := errors.Join(removeFile(id), removeFile(id+".pub")); err != nil {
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
