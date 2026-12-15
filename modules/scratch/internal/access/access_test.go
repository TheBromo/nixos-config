package access

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/thebromo/nixos-config/scratch/internal/run"
	"github.com/thebromo/nixos-config/scratch/internal/state"
)

type noRunner struct{}

func (noRunner) Run(context.Context, run.Command) ([]byte, error) {
	return nil, errors.New("unexpected command")
}

func newLocal(t *testing.T) (*Local, state.Instance) {
	t.Helper()
	home := t.TempDir()
	l := &Local{Runner: noRunner{}, Store: state.Store{Root: filepath.Join(home, "state")}, Home: home, Gcloud: "/bin/gcloud", ControlDir: home}
	inst := state.Instance{
		Name: "exp", InstanceName: "nixscratch-exp", SSHAlias: "scratch-exp",
		Spec:    state.Spec{Project: "proj", Zone: "europe-west6-b"},
		Account: state.Account{Mode: state.AccountMetadata, User: "manuel"},
	}
	inst.Artifacts.IdentityFile = filepath.Join(home, "state", "exp", "id_ed25519")
	return l, inst
}

func TestConfigureAddsTheIncludeOnceAtTheTop(t *testing.T) {
	t.Parallel()
	l, inst := newLocal(t)
	cfg := filepath.Join(l.Home, ".ssh", "config")
	existing := "Host *\n  IdentityAgent agent.sock\n"
	if err := os.MkdirAll(filepath.Dir(cfg), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfg, []byte(existing), 0o644); err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := l.Configure(context.Background(), &inst, []string{"ssh-ed25519 AAAA"}); err != nil {
			t.Fatal(err)
		}
	}
	data, err := os.ReadFile(cfg)
	if err != nil {
		t.Fatal(err)
	}
	got := string(data)
	if strings.Count(got, IncludeLine) != 1 || !strings.HasSuffix(got, existing) || strings.Index(got, IncludeLine) > strings.Index(got, "Host *") {
		t.Fatalf("ssh config:\n%s", got)
	}
	if info, _ := os.Stat(cfg); info.Mode().Perm() != 0o644 {
		t.Fatalf("mode changed to %v", info.Mode().Perm())
	}
	frag, err := os.ReadFile(inst.Artifacts.SSHConfig)
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"Host scratch-exp\n", "IdentityAgent none", "StrictHostKeyChecking yes", "ProxyCommand /usr/bin/env PATH=/bin:/usr/bin:/bin:/usr/sbin:/sbin /bin/gcloud compute start-iap-tunnel nixscratch-exp 22 --listen-on-stdin --project=proj --zone=europe-west6-b"} {
		if !strings.Contains(string(frag), want) {
			t.Errorf("fragment lacks %q", want)
		}
	}
	known, err := os.ReadFile(inst.Artifacts.KnownHosts)
	if err != nil || string(known) != "scratch-exp ssh-ed25519 AAAA\n" {
		t.Fatalf("known_hosts %q %v", known, err)
	}
}

func TestConfigureRefusesAManagedSSHConfig(t *testing.T) {
	t.Parallel()
	l, inst := newLocal(t)
	cfg := filepath.Join(l.Home, ".ssh", "config")
	if err := os.MkdirAll(filepath.Dir(cfg), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/nix/store/x-ssh-config", cfg); err != nil {
		t.Fatal(err)
	}
	if err := l.Configure(context.Background(), &inst, nil); !errors.Is(err, ErrManagedSSHConfig) {
		t.Fatalf("got %v", err)
	}
}

func TestRemoveIsIdempotent(t *testing.T) {
	t.Parallel()
	l, inst := newLocal(t)
	if err := l.Configure(context.Background(), &inst, []string{"ssh-ed25519 AAAA"}); err != nil {
		t.Fatal(err)
	}
	// No control master in a test, so the -O exit attempt fails harmlessly.
	for range 2 {
		if err := l.Remove(context.Background(), &inst); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := os.Stat(l.fragmentPath("exp")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("fragment still there: %v", err)
	}
}
