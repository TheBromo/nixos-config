package access

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/thebromo/nixos-config/scratch/internal/lifecycle"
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

// fakeKeys is an in-memory key store.
type fakeKeys struct {
	items   map[string]Key // by ID
	titles  map[string]string
	deleted []string
}

func newFakeKeys() *fakeKeys {
	return &fakeKeys{items: map[string]Key{}, titles: map[string]string{}}
}

func (k *fakeKeys) Create(_ context.Context, vault, title string) (Key, error) {
	id := "item" + string(rune('0'+len(k.items)))
	key := Key{ID: id, PublicKey: "ssh-ed25519 PUB" + id + " " + title}
	k.items[id], k.titles[id] = key, vault+"/"+title
	return key, nil
}

func (k *fakeKeys) Find(_ context.Context, vault, title string) ([]Key, error) {
	var out []Key
	for id, key := range k.items {
		if k.titles[id] == vault+"/"+title {
			out = append(out, key)
		}
	}
	return out, nil
}

func (k *fakeKeys) PublicKey(_ context.Context, _, id string) (string, error) {
	return k.items[id].PublicKey, nil
}

func (k *fakeKeys) Delete(_ context.Context, _, id string) error {
	k.deleted = append(k.deleted, id)
	delete(k.items, id)
	return nil
}

func TestVaultKeyKeepsOnlyThePublicHalfOnDisk(t *testing.T) {
	t.Parallel()
	l, inst := newLocal(t)
	keys := newFakeKeys()
	l.Keys, l.Vault, l.Agent = keys, "Personal", "/agent dir/agent.sock"
	inst.Artifacts.IdentityFile = ""

	pub, err := l.EnsureKey(context.Background(), &inst)
	if err != nil {
		t.Fatal(err)
	}
	if inst.Artifacts.KeyItem != "item0" || inst.Artifacts.KeyVault != "Personal" || !strings.HasSuffix(inst.Artifacts.IdentityFile, ".pub") {
		t.Fatalf("artifacts %+v", inst.Artifacts)
	}
	onDisk, err := os.ReadFile(inst.Artifacts.IdentityFile)
	if err != nil || strings.TrimSpace(string(onDisk)) != pub {
		t.Fatalf("public key file %q %v", onDisk, err)
	}
	// Repeating reuses the item.
	if again, err := l.EnsureKey(context.Background(), &inst); err != nil || again != pub || len(keys.items) != 1 {
		t.Fatalf("second EnsureKey: %q %v, %d items", again, err, len(keys.items))
	}
	if err := l.Configure(context.Background(), &inst, []string{"ssh-ed25519 AAAA"}); err != nil {
		t.Fatal(err)
	}
	frag, _ := os.ReadFile(inst.Artifacts.SSHConfig)
	for _, want := range []string{`IdentityAgent "/agent dir/agent.sock"`, "IdentityFile " + inst.Artifacts.IdentityFile + "\n", "IdentitiesOnly yes"} {
		if !strings.Contains(string(frag), want) {
			t.Errorf("fragment lacks %q:\n%s", want, frag)
		}
	}
	if err := l.Remove(context.Background(), &inst); err != nil {
		t.Fatal(err)
	}
	if len(keys.deleted) != 1 || inst.Artifacts.KeyItem != "" {
		t.Fatalf("deleted %v, artifacts %+v", keys.deleted, inst.Artifacts)
	}
}

func TestVaultReplacesAnExistingKeyFile(t *testing.T) {
	t.Parallel()
	l, inst := newLocal(t)
	priv := inst.Artifacts.IdentityFile
	if err := writeFile(priv, []byte("PRIVATE")); err != nil {
		t.Fatal(err)
	}
	if err := writeFile(priv+".pub", []byte("ssh-ed25519 OLD")); err != nil {
		t.Fatal(err)
	}
	l.Keys, l.Vault = newFakeKeys(), "Personal"
	pub, err := l.EnsureKey(context.Background(), &inst)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(priv); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("private key file still there: %v", err)
	}
	if onDisk, _ := os.ReadFile(priv + ".pub"); strings.TrimSpace(string(onDisk)) != pub {
		t.Fatalf("public key file %q, want %q", onDisk, pub)
	}
}

func TestAttachKeyPicksTheAuthorizedItemAndNeverDeletesIt(t *testing.T) {
	t.Parallel()
	l, inst := newLocal(t)
	keys := newFakeKeys()
	l.Keys, l.Vault = keys, "Personal"
	stale, _ := keys.Create(context.Background(), "Personal", inst.SSHAlias)
	live, _ := keys.Create(context.Background(), "Personal", inst.SSHAlias)

	if err := l.AttachKey(context.Background(), &inst, []string{"ssh-rsa OTHER", strings.Fields(live.PublicKey)[0] + " " + strings.Fields(live.PublicKey)[1] + " other-comment"}); err != nil {
		t.Fatal(err)
	}
	if inst.Artifacts.KeyItem != live.ID {
		t.Fatalf("attached %s, want %s (not the stale %s)", inst.Artifacts.KeyItem, live.ID, stale.ID)
	}
	inst.Attached = true
	if err := l.Remove(context.Background(), &inst); err != nil {
		t.Fatal(err)
	}
	if len(keys.deleted) != 0 {
		t.Fatalf("an attached machine deleted the key: %v", keys.deleted)
	}
}

func TestAttachKeyWithoutAMatch(t *testing.T) {
	t.Parallel()
	l, inst := newLocal(t)
	if err := l.AttachKey(context.Background(), &inst, nil); !errors.Is(err, ErrNoKeyStore) {
		t.Fatalf("no vault: %v", err)
	}
	l.Keys, l.Vault = newFakeKeys(), "Personal"
	if err := l.AttachKey(context.Background(), &inst, []string{"ssh-ed25519 X"}); !errors.Is(err, lifecycle.ErrKeyNotShared) {
		t.Fatalf("got %v", err)
	}
}
