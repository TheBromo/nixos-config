package lifecycle

import (
	"context"
	"errors"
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
	if first.Phase != state.PhaseReachable || first.InstanceID == "" {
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
	if second.Phase != state.PhaseReachable {
		t.Fatalf("phase %s", second.Phase)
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
	// up after a failed down reconciles the same VM instead of a new one.
	f.cloud.destroyErr = nil
	again, err := f.svc.Up(ctx, "exp", UpOptions{})
	if err != nil || again.InstanceID != inst.InstanceID {
		t.Fatalf("up after failed down: %v id %s", err, again.InstanceID)
	}
	if _, err := f.svc.Down(ctx, "exp"); err != nil {
		t.Fatal(err)
	}
}

func TestFailedLocalCleanupLeavesATombstone(t *testing.T) {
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
		t.Fatalf("tombstone: ok=%v phase=%s", ok, inst.Phase)
	}
	if _, err := f.svc.Up(ctx, "exp", UpOptions{}); !errors.Is(err, ErrTeardownPending) {
		t.Fatalf("up on a tombstone: %v", err)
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
