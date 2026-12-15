package state

import (
	"context"
	"errors"
	"testing"
	"time"
)

func TestValidateName(t *testing.T) {
	t.Parallel()
	for name, ok := range map[string]bool{
		"experiment": true, "a": true, "a-1": true, "x123456789012345678901234567890": false,
		"": false, "1a": false, "a-": false, "A": false, "a_b": false, FoundationName: false, "../x": false,
	} {
		if err := ValidateName(name); (err == nil) != ok {
			t.Errorf("ValidateName(%q) = %v, want ok=%v", name, err, ok)
		}
		if err := ValidateName(name); err != nil && !errors.Is(err, ErrInvalidName) {
			t.Errorf("ValidateName(%q) error is not ErrInvalidName", name)
		}
	}
}

func TestSaveLoadListRemove(t *testing.T) {
	t.Parallel()
	s := Store{Root: t.TempDir()}
	at := time.Date(2026, 1, 2, 3, 4, 5, 0, time.UTC)
	inst := Instance{Name: "b", Spec: Spec{Zone: "europe-west6-b"}}
	inst.Advance(at, PhaseProvisioning, "x")
	if err := s.Save(inst); err != nil {
		t.Fatal(err)
	}
	if err := s.Save(Instance{Name: "a"}); err != nil {
		t.Fatal(err)
	}
	got, ok, err := s.Load("b")
	if err != nil || !ok || got.Phase != PhaseProvisioning || got.Spec.Region() != "europe-west6" || len(got.History) != 1 {
		t.Fatalf("load: %+v %v %v", got, ok, err)
	}
	list, err := s.List()
	if err != nil || len(list) != 2 || list[0].Name != "a" {
		t.Fatalf("list: %+v %v", list, err)
	}
	if err := s.Remove("b"); err != nil {
		t.Fatal(err)
	}
	if _, ok, _ := s.Load("b"); ok {
		t.Fatal("still there after remove")
	}
}

func TestLockIsExclusive(t *testing.T) {
	t.Parallel()
	s := Store{Root: t.TempDir()}
	unlock, err := s.Lock("x")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.Lock("x"); !errors.Is(err, ErrBusy) {
		t.Fatalf("second lock: %v", err)
	}
	other, err := s.Lock("y")
	if err != nil {
		t.Fatal(err)
	}
	other()
	unlock()
	again, err := s.Lock("x")
	if err != nil {
		t.Fatal(err)
	}
	again()
}

func TestLockWaitWaitsForTheHolder(t *testing.T) {
	t.Parallel()
	s := Store{Root: t.TempDir()}
	unlock, err := s.Lock("f")
	if err != nil {
		t.Fatal(err)
	}
	got := make(chan error, 1)
	go func() {
		u, err := s.LockWait(context.Background(), "f", time.Millisecond)
		if err == nil {
			u()
		}
		got <- err
	}()
	select {
	case err := <-got:
		t.Fatalf("LockWait returned while the lock was held: %v", err)
	case <-time.After(20 * time.Millisecond):
	}
	unlock()
	if err := <-got; err != nil {
		t.Fatal(err)
	}

	ctx, cancel := context.WithCancel(context.Background())
	held, err := s.Lock("f")
	if err != nil {
		t.Fatal(err)
	}
	defer held()
	cancel()
	if _, err := s.LockWait(ctx, "f", time.Millisecond); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled LockWait: %v", err)
	}
}
