package lifecycle

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/thebromo/nixos-config/scratch/internal/state"
)

func TestUpCreatesAndRepeatedUpReusesTheVM(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ctx := context.Background()

	first, err := f.svc.Up(ctx, "exp", UpOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if first.Phase != state.PhaseReady || first.InstanceID == "" {
		t.Fatalf("after up: phase %s id %q", first.Phase, first.InstanceID)
	}
	if first.Account != (state.Account{Mode: state.AccountMetadata, User: "manuel", Home: "/home/manuel"}) {
		t.Fatalf("account %+v", first.Account)
	}
	second, err := f.svc.Up(ctx, "exp", UpOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if second.InstanceID != first.InstanceID || len(f.cloud.vms) != 1 {
		t.Fatalf("repeated up made a new VM: %s -> %s (%d VMs)", first.InstanceID, second.InstanceID, len(f.cloud.vms))
	}
}

func TestTwoNamesAreIndependent(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ctx := context.Background()
	for _, n := range []string{"a", "b"} {
		if _, err := f.svc.Up(ctx, n, UpOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := f.svc.Down(ctx, "a"); err != nil {
		t.Fatal(err)
	}
	if _, ok := f.cloud.vms[InstancePrefix+"b"]; !ok {
		t.Fatal("down a removed b")
	}
	if _, ok := f.load(t, "b"); !ok || !f.access.configured["b"] {
		t.Fatal("down a removed b's record or access")
	}
}

func TestUpRejectsConflictingSpec(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ctx := context.Background()
	if _, err := f.svc.Up(ctx, "exp", UpOptions{}); err != nil {
		t.Fatal(err)
	}
	_, err := f.svc.Up(ctx, "exp", UpOptions{Spec: state.Spec{Zone: "europe-west1-b"}})
	if !errors.Is(err, ErrSpecConflict) {
		t.Fatalf("got %v, want ErrSpecConflict", err)
	}
}

func TestUpRecreatesAnExternallyDeletedVM(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ctx := context.Background()
	first, err := f.svc.Up(ctx, "exp", UpOptions{})
	if err != nil {
		t.Fatal(err)
	}
	delete(f.cloud.vms, first.InstanceName)

	second, err := f.svc.Up(ctx, "exp", UpOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if second.InstanceID == first.InstanceID || second.Generation == first.Generation {
		t.Fatalf("expected a new VM and generation, got id %s gen %s", second.InstanceID, second.Generation)
	}
	if second.Phase != state.PhaseReady {
		t.Fatalf("phase %s", second.Phase)
	}
	// The new VM is bootstrapped from scratch, not assumed configured.
	if got := countPrefix(f.guest.ran, second.InstanceID+":"); got != len(Steps) {
		t.Fatalf("new VM ran %d steps, want %d: %v", got, len(Steps), f.guest.ran)
	}
}

func TestUpKeepsTheRecordWhenApplyFails(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ctx := context.Background()
	f.cloud.applyErr = errors.New("quota exceeded")
	if _, err := f.svc.Up(ctx, "exp", UpOptions{}); err == nil {
		t.Fatal("expected an error")
	}
	inst, ok := f.load(t, "exp")
	if !ok || inst.Phase != state.PhaseProvisioning || inst.LastError == "" {
		t.Fatalf("record after failed apply: ok=%v phase=%s err=%q", ok, inst.Phase, inst.LastError)
	}
	// down of a never-created VM succeeds and leaves nothing behind.
	if _, err := f.svc.Down(ctx, "exp"); err != nil {
		t.Fatal(err)
	}
	if _, ok := f.load(t, "exp"); ok {
		t.Fatal("record left after down")
	}
}

func TestUpTimesOutWhenSSHNeverComes(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.access.reachable = false
	_, err := f.svc.Up(context.Background(), "exp", UpOptions{})
	if !errors.Is(err, ErrNotReady) {
		t.Fatalf("got %v, want ErrNotReady", err)
	}
	inst, _ := f.load(t, "exp")
	if inst.Phase != state.PhaseProvisioned || inst.InstanceID == "" {
		t.Fatalf("phase %s id %q", inst.Phase, inst.InstanceID)
	}
}

func TestDownTwiceAndAfterExternalDeletion(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ctx := context.Background()
	inst, err := f.svc.Up(ctx, "exp", UpOptions{})
	if err != nil {
		t.Fatal(err)
	}
	delete(f.cloud.vms, inst.InstanceName)
	res, err := f.svc.Down(ctx, "exp")
	if err != nil || !res.Found {
		t.Fatalf("down after external deletion: %v %+v", err, res)
	}
	res, err = f.svc.Down(ctx, "exp")
	if err != nil || res.Found {
		t.Fatalf("second down: %v %+v", err, res)
	}
}

func TestFailedDestroyKeepsStateAndAccess(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ctx := context.Background()
	if _, err := f.svc.Up(ctx, "exp", UpOptions{}); err != nil {
		t.Fatal(err)
	}
	f.cloud.destroyErr = errors.New("backend error")
	if _, err := f.svc.Down(ctx, "exp"); err == nil {
		t.Fatal("expected an error")
	}
	inst, ok := f.load(t, "exp")
	if !ok || inst.Phase != state.PhaseDestroying || inst.Artifacts.SSHConfig == "" || !f.access.configured["exp"] {
		t.Fatalf("after failed destroy: ok=%v phase=%s artifacts=%+v", ok, inst.Phase, inst.Artifacts)
	}
	// up after a failed down keeps working with the same VM instead of
	// creating a new one.
	f.cloud.destroyErr = nil
	again, err := f.svc.Up(ctx, "exp", UpOptions{})
	if err != nil || again.InstanceID != inst.InstanceID {
		t.Fatalf("up after failed down: %v id %s", err, again.InstanceID)
	}
	if _, err := f.svc.Down(ctx, "exp"); err != nil {
		t.Fatal(err)
	}
}

func TestFailedLocalCleanupKeepsTheRecord(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ctx := context.Background()
	if _, err := f.svc.Up(ctx, "exp", UpOptions{}); err != nil {
		t.Fatal(err)
	}
	f.access.removeErr = errors.New("permission denied")
	_, err := f.svc.Down(ctx, "exp")
	if !errors.Is(err, ErrLocalCleanup) {
		t.Fatalf("got %v, want ErrLocalCleanup", err)
	}
	inst, ok := f.load(t, "exp")
	if !ok || inst.Phase != state.PhaseCleanupPending {
		t.Fatalf("cleanup record: ok=%v phase=%s", ok, inst.Phase)
	}
	if _, err := f.svc.Up(ctx, "exp", UpOptions{}); !errors.Is(err, ErrCleanupPending) {
		t.Fatalf("up during pending cleanup: %v", err)
	}
	applies := f.cloud.applies
	f.access.removeErr = nil
	if _, err := f.svc.Down(ctx, "exp"); err != nil {
		t.Fatal(err)
	}
	if f.cloud.applies != applies {
		t.Fatal("cleanup retry touched the cloud")
	}
	if _, ok := f.load(t, "exp"); ok {
		t.Fatal("record left after cleanup")
	}
}

func TestOSLoginUsesTheProfileAccount(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	f.cloud.osLogin = true
	inst, err := f.svc.Up(context.Background(), "exp", UpOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if inst.Account.Mode != state.AccountOSLogin || inst.Account.User != "op_example_com" {
		t.Fatalf("account %+v", inst.Account)
	}
}

func TestConcurrentOperationOnTheSameNameIsRejected(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	unlock, err := f.svc.Store.Lock("exp")
	if err != nil {
		t.Fatal(err)
	}
	defer unlock()
	if _, err := f.svc.Up(context.Background(), "exp", UpOptions{}); !errors.Is(err, state.ErrBusy) {
		t.Fatalf("up: %v", err)
	}
	if _, err := f.svc.Down(context.Background(), "exp"); !errors.Is(err, state.ErrBusy) {
		t.Fatalf("down: %v", err)
	}
}

func TestLabelValue(t *testing.T) {
	t.Parallel()
	for in, want := range map[string]string{
		"Manuel.Strenge@chipmind.ai": "manuel_strenge_chipmind_ai",
		"a--b":                       "a--b",
	} {
		if got := labelValue(in); got != want {
			t.Errorf("labelValue(%q) = %q, want %q", in, got, want)
		}
	}
}

func countPrefix(items []string, prefix string) int {
	n := 0
	for _, s := range items {
		if strings.HasPrefix(s, prefix) {
			n++
		}
	}
	return n
}

func TestInterruptedBootstrapResumesOnTheSameVM(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ctx := context.Background()
	f.guest.failAt = StepActivate
	if _, err := f.svc.Up(ctx, "exp", UpOptions{}); err == nil {
		t.Fatal("expected the interrupted bootstrap to fail")
	}
	first, _ := f.load(t, "exp")
	if first.Phase != state.PhaseReachable || !first.StepDone(string(StepNix)) || first.StepDone(StepActivate.key(*first.Source)) {
		t.Fatalf("after interruption: phase %s steps %v", first.Phase, first.Bootstrap)
	}
	// Meanwhile the repository moves on. The resumed bootstrap keeps the
	// source it captured, so one VM never mixes two revisions.
	f.sources.head = "rev2"
	inst, err := f.svc.Up(ctx, "exp", UpOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if inst.InstanceID != first.InstanceID || inst.Source.Revision != "rev1" || f.sources.captures != 1 {
		t.Fatalf("resume: id %s source %+v captures %d", inst.InstanceID, inst.Source, f.sources.captures)
	}
	for _, step := range Steps {
		if n := countPrefix(f.guest.ran, inst.InstanceID+":"+step.key(*inst.Source)); n != 1 {
			t.Errorf("step %s ran %d times", step, n)
		}
	}
	// Destroying after the failure and resume works as usual.
	if _, err := f.svc.Down(ctx, "exp"); err != nil {
		t.Fatal(err)
	}
}

func TestBootstrappedVMIsOnlyRedeployedWithUpdate(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ctx := context.Background()
	if _, err := f.svc.Up(ctx, "exp", UpOptions{}); err != nil {
		t.Fatal(err)
	}
	ran := len(f.guest.ran)
	f.sources.head = "rev2"
	inst, err := f.svc.Up(ctx, "exp", UpOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(f.guest.ran) != ran || inst.Source.Revision != "rev1" {
		t.Fatalf("plain up redeployed: %v", f.guest.ran[ran:])
	}
	inst, err = f.svc.Up(ctx, "exp", UpOptions{Update: true})
	if err != nil {
		t.Fatal(err)
	}
	if inst.Source.Revision != "rev2" {
		t.Fatalf("update kept %s", inst.Source.Revision)
	}
	var steps []string
	for _, r := range f.guest.ran[ran:] {
		steps = append(steps, strings.TrimPrefix(r, inst.InstanceID+":"))
	}
	for _, step := range Steps {
		want := 0
		if step.dependsOnSource() {
			want = 1
		}
		if n := countPrefix(steps, step.key(*inst.Source)); n != want {
			t.Errorf("update ran %s %d times, want %d (%v)", step, n, want, steps)
		}
	}
}

func TestUpRegistersAndRepairsTheRexHost(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ctx := context.Background()
	inst, err := f.svc.Up(ctx, "exp", UpOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(f.rex.hosts) != 1 || f.rex.hosts[0].ID != inst.Artifacts.RexHostID || f.rex.hosts[0].Endpoints[0] != "ssh://scratch-exp" {
		t.Fatalf("hosts %+v, recorded %q", f.rex.hosts, inst.Artifacts.RexHostID)
	}
	ran := len(f.guest.ran)

	// Edited endpoint: repaired in place.
	f.rex.hosts[0].Endpoints = []string{"ssh://elsewhere"}
	if _, err := f.svc.Up(ctx, "exp", UpOptions{}); err != nil {
		t.Fatal(err)
	}
	if f.rex.hosts[0].Endpoints[0] != "ssh://scratch-exp" {
		t.Fatalf("endpoint not repaired: %+v", f.rex.hosts)
	}
	// Removed in Rex: added again, same VM, no bootstrap.
	f.rex.hosts = nil
	again, err := f.svc.Up(ctx, "exp", UpOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if len(f.rex.hosts) != 1 || again.Artifacts.RexHostID != f.rex.hosts[0].ID || again.InstanceID != inst.InstanceID {
		t.Fatalf("not re-registered: %+v %+v", f.rex.hosts, again.Artifacts)
	}
	if len(f.guest.ran) != ran {
		t.Fatalf("repair re-ran bootstrap steps: %v", f.guest.ran[ran:])
	}
}

func TestForeignRexHostIsNeverTouched(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ctx := context.Background()
	foreign := RexHost{ID: "host:theirs", Label: "Scratch-Exp", Endpoints: []string{"studio.example"}}
	f.rex.hosts = []RexHost{foreign}
	_, err := f.svc.Up(ctx, "exp", UpOptions{})
	if !errors.Is(err, ErrRexLabelTaken) {
		t.Fatalf("got %v, want ErrRexLabelTaken", err)
	}
	inst, _ := f.load(t, "exp")
	if inst.Phase != state.PhaseBootstrapped {
		t.Fatalf("phase %s", inst.Phase)
	}
	if _, err := f.svc.Down(ctx, "exp"); err != nil {
		t.Fatal(err)
	}
	if len(f.rex.hosts) != 1 || f.rex.hosts[0].ID != foreign.ID || f.rex.hosts[0].Endpoints[0] != foreign.Endpoints[0] {
		t.Fatalf("foreign host changed: %+v", f.rex.hosts)
	}
}

// The Rex app ignores hosts added with `rex hosts add`, so the operator adds
// the same endpoint in the app, which stores it under a new ID.
func TestRexHostReAddedInTheAppIsAdopted(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ctx := context.Background()
	if _, err := f.svc.Up(ctx, "exp", UpOptions{}); err != nil {
		t.Fatal(err)
	}
	f.rex.hosts = []RexHost{{ID: "host:from-app", Label: "scratch-exp", Endpoints: []string{"ssh://scratch-exp"}}}
	inst, err := f.svc.Up(ctx, "exp", UpOptions{})
	if err != nil {
		t.Fatal(err)
	}
	if inst.Artifacts.RexHostID != "host:from-app" {
		t.Fatalf("not adopted: %+v", inst.Artifacts)
	}
	if _, err := f.svc.Down(ctx, "exp"); err != nil {
		t.Fatal(err)
	}
	if len(f.rex.hosts) != 0 {
		t.Fatalf("adopted host kept: %+v", f.rex.hosts)
	}
}

func TestFailedRexProbeIsRetryable(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ctx := context.Background()
	f.rex.runErr = errors.New("connection refused")
	if _, err := f.svc.Up(ctx, "exp", UpOptions{}); !errors.Is(err, ErrNotReady) {
		t.Fatalf("got %v, want ErrNotReady", err)
	}
	f.rex.runErr = nil
	inst, err := f.svc.Up(ctx, "exp", UpOptions{})
	if err != nil || inst.Phase != state.PhaseReady {
		t.Fatalf("retry: %v %s", err, inst.Phase)
	}
}

func TestDownRemovesTheRexHostAndRetriesAFailedRemoval(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ctx := context.Background()
	if _, err := f.svc.Up(ctx, "exp", UpOptions{}); err != nil {
		t.Fatal(err)
	}
	f.rex.removeErr = errors.New("home away")
	if _, err := f.svc.Down(ctx, "exp"); !errors.Is(err, ErrLocalCleanup) {
		t.Fatalf("got %v, want ErrLocalCleanup", err)
	}
	inst, _ := f.load(t, "exp")
	if inst.Phase != state.PhaseCleanupPending || !f.access.configured["exp"] {
		t.Fatalf("phase %s, access kept %v", inst.Phase, f.access.configured["exp"])
	}
	f.rex.removeErr = nil
	if _, err := f.svc.Down(ctx, "exp"); err != nil {
		t.Fatal(err)
	}
	if len(f.rex.hosts) != 0 || f.access.configured["exp"] {
		t.Fatalf("left behind: hosts %+v access %v", f.rex.hosts, f.access.configured)
	}
}

func TestAuthGitHubNeedsABootstrappedVM(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ctx := context.Background()
	reads := 0
	f.svc.GitHubToken = func(_ context.Context, host string) (string, error) { reads++; return "tok-" + host, nil }
	if err := f.svc.AuthGitHub(ctx, "exp", "github.com"); err == nil {
		t.Fatal("auth without a VM succeeded")
	}
	f.guest.failAt = StepActivate
	if _, err := f.svc.Up(ctx, "exp", UpOptions{}); err == nil {
		t.Fatal("up should have failed")
	}
	if err := f.svc.AuthGitHub(ctx, "exp", "github.com"); !errors.Is(err, ErrNotReady) {
		t.Fatalf("got %v, want ErrNotReady", err)
	}
	if reads != 0 {
		t.Fatalf("token read %d times before the VM was ready", reads)
	}
	if _, err := f.svc.Up(ctx, "exp", UpOptions{}); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.AuthGitHub(ctx, "exp", "github.zhaw.ch"); err != nil {
		t.Fatal(err)
	}
	want := []string{"exp@github.com=tok-github.com", "exp@github.zhaw.ch=tok-github.zhaw.ch"}
	if len(f.ws.logins) != 2 || f.ws.logins[0] != want[0] || f.ws.logins[1] != want[1] {
		t.Fatalf("logins %v, want %v", f.ws.logins, want)
	}
}

func TestUpHandsOverTheTokenOnceAndClones(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ctx := context.Background()
	reads := 0
	f.svc.GitHubToken = func(context.Context, string) (string, error) { reads++; return "tok", nil }
	for range 2 {
		inst, err := f.svc.Up(ctx, "exp", UpOptions{})
		if err != nil || inst.Phase != state.PhaseReady {
			t.Fatalf("up: %v %s", err, inst.Phase)
		}
	}
	if reads != 1 || len(f.ws.logins) != 1 || f.ws.clones != 1 {
		t.Fatalf("reads %d, logins %v, clones %d; want one each", reads, f.ws.logins, f.ws.clones)
	}
	// A new source clones what its list adds. The token is not read again.
	f.sources.head = "rev2"
	if _, err := f.svc.Up(ctx, "exp", UpOptions{Update: true}); err != nil {
		t.Fatal(err)
	}
	if reads != 1 || f.ws.clones != 2 {
		t.Fatalf("after update: reads %d, clones %d", reads, f.ws.clones)
	}
}

func TestUpWithoutATokenStillGetsReady(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ctx := context.Background()
	f.svc.GitHubToken = func(context.Context, string) (string, error) { return "", ErrNoToken }
	inst, err := f.svc.Up(ctx, "exp", UpOptions{})
	if err != nil || inst.Phase != state.PhaseReady {
		t.Fatalf("up: %v %s", err, inst.Phase)
	}
	if len(f.ws.logins) != 0 || f.ws.clones != 1 {
		t.Fatalf("logins %v, clones %d", f.ws.logins, f.ws.clones)
	}
}

func TestFailedTokenReadStopsUpBeforeReady(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ctx := context.Background()
	f.svc.GitHubToken = func(context.Context, string) (string, error) { return "", errors.New("touch id cancelled") }
	if _, err := f.svc.Up(ctx, "exp", UpOptions{}); err == nil {
		t.Fatal("up succeeded without the token")
	}
	inst, _ := f.load(t, "exp")
	if inst.Phase != state.PhaseBootstrapped {
		t.Fatalf("phase %s", inst.Phase)
	}
}

func TestAgentKeysAreHandedOverOnceAndReplacedByAuth(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ctx := context.Background()
	f.svc.GitHubToken = func(context.Context, string) (string, error) { return "tok", nil }
	f.svc.AgentKeys = func(context.Context) ([]byte, error) { return nil, errors.New("no such item") }
	if inst, err := f.svc.Up(ctx, "exp", UpOptions{}); err != nil || inst.Phase != state.PhaseReady {
		t.Fatalf("missing keys blocked up: %v %s", err, inst.Phase)
	}
	f.svc.AgentKeys = func(context.Context) ([]byte, error) { return nil, nil }
	for range 2 {
		if _, err := f.svc.Up(ctx, "exp", UpOptions{}); err != nil {
			t.Fatal(err)
		}
	}
	if f.ws.keys != 1 {
		t.Fatalf("up stored the keys %d times, want once", f.ws.keys)
	}
	if err := f.svc.AuthGitHub(ctx, "exp", "github.com"); err != nil {
		t.Fatal(err)
	}
	if f.ws.keys != 2 {
		t.Fatal("auth did not replace the keys")
	}
}

func TestFailedClonesAreRetried(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ctx := context.Background()
	f.ws.cloneErr = ErrReposMissing
	if inst, err := f.svc.Up(ctx, "exp", UpOptions{}); err != nil || inst.Phase != state.PhaseReady {
		t.Fatalf("a failed clone blocked up: %v %s", err, inst.Phase)
	}
	f.ws.cloneErr = nil
	f.svc.GitHubToken = func(context.Context, string) (string, error) { return "tok", nil }
	if err := f.svc.AuthGitHub(ctx, "exp", "github.com"); err != nil {
		t.Fatal(err)
	}
	if _, err := f.svc.Up(ctx, "exp", UpOptions{}); err != nil {
		t.Fatal(err)
	}
	if f.ws.clones != 2 {
		t.Fatalf("clones %d, want 2 (failed, then retried by auth only)", f.ws.clones)
	}
}
