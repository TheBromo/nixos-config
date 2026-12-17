package lifecycle

import (
	"context"
	"fmt"

	"github.com/thebromo/nixos-config/scratch/internal/state"
)

// freeCIDR returns the first /24 range under 10.88.0.0/16 that no region
// uses yet, so the subnets of different regions never overlap.
func freeCIDR(used map[string]string) string {
	taken := map[string]bool{}
	for _, c := range used {
		taken[c] = true
	}
	for n := 0; ; n++ {
		if c := fmt.Sprintf("10.88.%d.0/24", n); !taken[c] {
			return c
		}
	}
}

// ensureFoundation makes sure the shared network, called the foundation, has
// a subnet in the instance's region, and returns the subnet's self link. It
// runs on every `up`. When nothing has changed, the apply changes nothing,
// and a network that was deleted is created again.
func (s *Service) ensureFoundation(ctx context.Context, spec state.Spec) (string, error) {
	// Wait for the lock instead of failing. An `up` of another name holds
	// it only while it applies the network.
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
	// Another machine may have created the network or added regions. Their
	// ranges win, so they are copied into the local state unchanged.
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
	// Save before applying, so a failed apply is retried with the same
	// ranges.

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
