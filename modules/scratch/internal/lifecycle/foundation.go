package lifecycle

import (
	"context"
	"fmt"

	"github.com/thebromo/nixos-config/scratch/internal/state"
)

// subnetCIDR gives the n-th region its own /24, so regions never overlap.
func subnetCIDR(n int) string { return fmt.Sprintf("10.88.%d.0/24", n) }

// freeCIDR is the first /24 no region uses.
func freeCIDR(used map[string]string) string {
	taken := map[string]bool{}
	for _, c := range used {
		taken[c] = true
	}
	for n := 0; ; n++ {
		if c := subnetCIDR(n); !taken[c] {
			return c
		}
	}
}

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
	// Another machine may have created the network or added regions; their
	// ranges win, so this state adopts them unchanged.
	live, err := s.Cloud.LiveSubnets(ctx, f.Project, f.Network)
	if err != nil {
		return "", fmt.Errorf("scratch network: %w", err)
	}
	for r, cidr := range live {
		f.Subnets[r] = cidr
	}
	region := spec.Region()
	if _, has := f.Subnets[region]; !has {
		f.Subnets[region] = freeCIDR(f.Subnets)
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
