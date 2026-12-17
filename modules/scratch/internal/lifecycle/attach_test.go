package lifecycle

import (
	"context"
	"errors"
	"testing"

	"github.com/thebromo/nixos-config/scratch/internal/state"
)

// twoMacs is a VM created by one machine and a second machine sharing its
// project and key store but nothing local.
func twoMacs(t *testing.T) (creator, other fixture) {
	t.Helper()
	creator, other = newFixture(t), newFixture(t)
	other.svc.Cloud = creator.cloud
	other.cloud = creator.cloud
	other.access.vault = []string{"ssh-ed25519 KEY"}
	if _, err := creator.svc.Up(context.Background(), "exp", UpOptions{}); err != nil {
		t.Fatal(err)
	}
	return creator, other
}

func TestAttachGivesAccessWithoutTouchingTheVM(t *testing.T) {
	t.Parallel()
	creator, other := twoMacs(t)
	ctx := context.Background()
	applies := creator.cloud.applies

	inst, err := other.svc.Attach(ctx, "exp", "")
	if err != nil {
		t.Fatal(err)
	}
	created, _ := creator.load(t, "exp")
	if !inst.Attached || inst.Phase != state.PhaseReady || inst.InstanceID != created.InstanceID {
		t.Fatalf("attached %+v", inst)
	}
	if inst.Account != created.Account || inst.Spec.Zone != created.Spec.Zone {
		t.Fatalf("account %+v spec %+v, creator has %+v %+v", inst.Account, inst.Spec, created.Account, created.Spec)
	}
	if !other.access.configured["exp"] || len(other.rex.hosts) != 1 {
		t.Fatal("no SSH alias or Rex host on the attached machine")
	}
	if creator.cloud.applies != applies || len(other.guest.ran) != 0 {
		t.Fatal("attach changed the VM")
	}
	// Repeating it refreshes rather than fails.
	if _, err := other.svc.Attach(ctx, "exp", ""); err != nil {
		t.Fatal(err)
	}
}

func TestAttachNeedsTheKeyInTheStore(t *testing.T) {
	t.Parallel()
	_, other := twoMacs(t)
	other.access.vault = []string{"ssh-ed25519 SOMETHING-ELSE"}
	if _, err := other.svc.Attach(context.Background(), "exp", ""); !errors.Is(err, ErrKeyNotShared) {
		t.Fatalf("got %v", err)
	}
	if _, ok := other.load(t, "exp"); ok {
		t.Fatal("a failed attach left a record")
	}
}

func TestAttachUnknownName(t *testing.T) {
	t.Parallel()
	_, other := twoMacs(t)
	if _, err := other.svc.Attach(context.Background(), "nope", ""); !errors.Is(err, ErrNoRemote) {
		t.Fatalf("got %v", err)
	}
}

func TestAttachRefusesAVMCreatedHere(t *testing.T) {
	t.Parallel()
	creator, _ := twoMacs(t)
	if _, err := creator.svc.Attach(context.Background(), "exp", ""); !errors.Is(err, ErrNotAttached) {
		t.Fatalf("got %v", err)
	}
}

func TestAttachedVMIsNotChangedOrDeletedFromTheOtherMac(t *testing.T) {
	t.Parallel()
	creator, other := twoMacs(t)
	ctx := context.Background()
	if _, err := other.svc.Attach(ctx, "exp", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := other.svc.Up(ctx, "exp", UpOptions{}); !errors.Is(err, ErrAttached) {
		t.Fatalf("up on the attached machine: %v", err)
	}
	if _, err := other.svc.Down(ctx, "exp"); !errors.Is(err, ErrAttached) {
		t.Fatalf("down on the attached machine: %v", err)
	}
	if _, err := creator.svc.Detach(ctx, "exp"); !errors.Is(err, ErrNotAttached) {
		t.Fatalf("detach on the creating machine: %v", err)
	}
	if _, ok := creator.cloud.vms[InstancePrefix+"exp"]; !ok {
		t.Fatal("the VM is gone")
	}
}

func TestDetachRemovesOnlyLocalAccess(t *testing.T) {
	t.Parallel()
	creator, other := twoMacs(t)
	ctx := context.Background()
	if _, err := other.svc.Attach(ctx, "exp", ""); err != nil {
		t.Fatal(err)
	}
	res, err := other.svc.Detach(ctx, "exp")
	if err != nil || !res.Found {
		t.Fatalf("detach: %+v %v", res, err)
	}
	if _, ok := other.load(t, "exp"); ok || other.access.configured["exp"] || len(other.rex.hosts) != 0 {
		t.Fatal("local access left behind")
	}
	if len(other.access.deleted) != 0 {
		t.Fatalf("detach deleted the shared key: %v", other.access.deleted)
	}
	if _, ok := creator.cloud.vms[InstancePrefix+"exp"]; !ok {
		t.Fatal("detach deleted the VM")
	}
	if res, err := other.svc.Detach(ctx, "exp"); err != nil || res.Found {
		t.Fatalf("second detach: %+v %v", res, err)
	}
}

func TestDetachWorksAfterTheVMIsGone(t *testing.T) {
	t.Parallel()
	creator, other := twoMacs(t)
	ctx := context.Background()
	if _, err := other.svc.Attach(ctx, "exp", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := creator.svc.Down(ctx, "exp"); err != nil {
		t.Fatal(err)
	}
	if _, err := other.svc.Detach(ctx, "exp"); err != nil {
		t.Fatal(err)
	}
}

func TestUpAdoptsTheNetworkAnotherMachineCreated(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	// The other machine created the network with two regions.
	f.cloud.liveSubnets = map[string]string{"europe-west6": "10.88.0.0/24", "us-central1": "10.88.1.0/24"}
	if _, err := f.svc.Up(context.Background(), "exp", UpOptions{Spec: state.Spec{Zone: "europe-west1-b"}}); err != nil {
		t.Fatal(err)
	}
	found, _, err := f.svc.Store.LoadFoundation()
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"europe-west6": "10.88.0.0/24", "us-central1": "10.88.1.0/24", "europe-west1": "10.88.2.0/24"}
	for r, c := range want {
		if found.Subnets[r] != c {
			t.Fatalf("subnets %v, want %v", found.Subnets, want)
		}
	}
}
