package state

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"time"
)

// Lock takes the lock for name, so that no other scrat process can work on
// the same name at the same time. It does not wait: if another process holds
// the lock, it returns an error that wraps ErrBusy. Call unlock to release
// the lock. The operating system also releases it when the process exits,
// so a crashed scrat never leaves a name locked.
func (s Store) Lock(name string) (unlock func(), err error) {
	dir := filepath.Join(s.Root, "locks")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, fmt.Errorf("creating %s: %w", dir, err)
	}
	path := filepath.Join(dir, name+".lock")
	f, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("opening %s: %w", path, err)
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close() //nolint:errcheck,gosec // reporting the lock failure
		if errors.Is(err, syscall.EWOULDBLOCK) {
			return nil, fmt.Errorf("%s: %w", name, ErrBusy)
		}
		return nil, fmt.Errorf("locking %s: %w", path, err)
	}
	return func() { f.Close() }, nil //nolint:errcheck,gosec // closing releases the lock
}

// LockWait takes the lock for name like Lock, but waits while another
// process holds it, trying again every poll. It stops when ctx is done.
// scrat uses it for the shared network, which two `up` runs for different
// VMs may both need for a short time.
func (s Store) LockWait(ctx context.Context, name string, poll time.Duration) (unlock func(), err error) {
	for {
		unlock, err := s.Lock(name)
		if !errors.Is(err, ErrBusy) {
			return unlock, err
		}
		t := time.NewTimer(poll)
		select {
		case <-ctx.Done():
			t.Stop()
			return nil, fmt.Errorf("waiting for %s: %w", name, ctx.Err())
		case <-t.C:
		}
	}
}
