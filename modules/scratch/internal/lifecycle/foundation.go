package lifecycle

import (
	"context"
	"fmt"

	"github.com/thebromo/nixos-config/scratch/internal/state"
)

// subnetCIDR gives the n-th region its own /24, so regions never overlap.
func subnetCIDR(n int) string { return fmt.Sprintf("10.88.%d.0/24", n) }

// ensureFoundation prepares the shared network for the instance's region and
// returns its subnetwork. It runs on every `up`: an unchanged foundation is a
// no-op apply, and a deleted one is recreated.
func (s *Service) ensureFoundation(ctx context.Context, spec state.Spec) (string, error) {
	// Waits: a concurrent `up` of another name holds it only while applying.
	unlock, err := s.Store.LockWait(ctx, state.FoundationName, s.PollInterval)
	if err != nil {
		return "", fmt.Errorf("scratch network: %w", err)
	}
	defer unlock()

	f, ok, err := s.Store.LoadFoundation()
	if err != nil {
		return "", err
	}
	if !ok {
		f = state.Foundation{Project: spec.Project, Network: NetworkName, Subnets: map[string]string{}}
	}
	if f.Project != spec.Project {
		return "", fmt.Errorf("the scratch network belongs to project %s, not %s: %w", f.Project, spec.Project, ErrSpecConflict)
	}
	region := spec.Region()
	if _, has := f.Subnets[region]; !has {
		f.Subnets[region] = subnetCIDR(len(f.Subnets))
		s.say("preparing the scratch network in %s", region)
	}
	f.UpdatedAt = s.Clock.Now()
	// Recorded before applying, so a failed apply retries the same ranges.
	if err := s.Store.SaveFoundation(f); err != nil {
		return "", err
	}
	subnets, err := s.Cloud.ApplyFoundation(ctx, s.tofuDir(state.FoundationName), f)
	if err != nil {
		return "", fmt.Errorf("scratch network: %w", err)
	}
	subnet, has := subnets[region]
	if !has {
		return "", fmt.Errorf("scratch network has no subnet in %s after apply", region)
	}
	return subnet, nil
}
