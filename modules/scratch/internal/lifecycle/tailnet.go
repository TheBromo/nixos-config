package lifecycle

import (
	"context"
	"errors"
	"fmt"

	"github.com/thebromo/nixos-config/scratch/internal/state"
)

// Tailnet is what a Rex server reports about its built-in Tailscale device.
type Tailnet struct {
	// State is one of the TailnetState constants.
	State TailnetState
	// AuthURL is the link that signs the device in to Tailscale. Rex sets it
	// while State is TailnetNeedsLogin.
	AuthURL string
	// URL is the server's HTTPS address on the tailnet, such as
	// https://nixscratch-experiment.example.ts.net. Rex sets it once the
	// address is ready to use.
	URL string
}

// TailnetState is the state of a Rex server's Tailscale device, as
// `rex server status` reports it.
type TailnetState string

// The states that scrat acts on. Rex may report others, such as "starting".
// scrat treats those as "not ready yet".
const (
	// TailnetDisabled means the server runs without Tailscale.
	TailnetDisabled TailnetState = "disabled"
	// TailnetNeedsLogin means the device waits for someone to open the
	// sign-in link.
	TailnetNeedsLogin TailnetState = "needs_login"
	// TailnetNeedsApproval means a tailnet admin must approve the device.
	TailnetNeedsApproval TailnetState = "needs_machine_approval"
	// TailnetRunning means the device is on the tailnet.
	TailnetRunning TailnetState = "running"
)

// ErrTailscaleOff means the VM's Rex server runs without Tailscale, although
// the record says it should use it.
var ErrTailscaleOff = errors.New("the VM's Rex server runs without Tailscale")

// joinTailnet waits until the VM's Rex server is on the tailnet and records
// its address. It asks over SSH, because the tailnet address is not known
// yet. While the server waits for a sign-in, joinTailnet prints the sign-in
// link for the operator to open. A server that is already on the tailnet
// answers at once.
func (s *Service) joinTailnet(ctx context.Context, inst *state.Instance) error {
	server := sshEndpoint(*inst)
	var (
		last    Tailnet
		lastErr error
	)
	err := s.poll(ctx, s.TailnetTimeout, func() (bool, error) {
		t, err := s.Rex.Tailnet(ctx, server)
		if err != nil {
			// The server restarts after an activation, so keep asking.
			lastErr = err
			return false, nil //nolint:nilerr // retried until the timeout, then reported
		}
		lastErr = nil
		switch {
		case t.State == TailnetDisabled:
			return false, fmt.Errorf("%w; run `scrat up %s --update` to activate the profile again", ErrTailscaleOff, inst.Name)
		case t.State == TailnetNeedsLogin && t.AuthURL != "" && t.AuthURL != last.AuthURL:
			s.say("open this link to add %s to your tailnet:\n\n    %s\n", inst.InstanceName, t.AuthURL)
		case t.State == TailnetNeedsApproval && last.State != TailnetNeedsApproval:
			s.say("waiting for a tailnet admin to approve %s in the Tailscale admin console", inst.InstanceName)
		}
		last = t
		return t.State == TailnetRunning && t.URL != "", nil
	})
	if err != nil {
		return fmt.Errorf("joining the tailnet: %w", errors.Join(err, lastErr))
	}
	if inst.Artifacts.TailnetURL != last.URL {
		s.say("%s is on the tailnet at %s", inst.InstanceName, last.URL)
	}
	inst.Artifacts.TailnetURL = last.URL
	return s.save(inst)
}

// findTailnet records whether the Rex server of an attached VM is on the
// tailnet. Attach never signs a VM in, so a VM that is not on the tailnet
// yet is used through SSH only.
func (s *Service) findTailnet(ctx context.Context, inst *state.Instance) {
	t, err := s.Rex.Tailnet(ctx, sshEndpoint(*inst))
	if err != nil {
		s.say("note: could not ask the VM's Rex server about Tailscale (%v); using SSH only", err)
	}
	inst.Tailscale = err == nil && t.State == TailnetRunning && t.URL != ""
	inst.Artifacts.TailnetURL = ""
	if inst.Tailscale {
		inst.Artifacts.TailnetURL = t.URL
	}
}

// leaveTailnet signs the VM's Rex server out of Tailscale before the VM is
// deleted, so its device does not stay behind in the tailnet. A failure only
// prints a note, because it must not keep `down` from deleting the VM.
func (s *Service) leaveTailnet(ctx context.Context, inst *state.Instance) error {
	if inst.Artifacts.TailnetURL == "" {
		return nil
	}
	s.say("removing %s from the tailnet", inst.InstanceName)
	if err := s.Rex.LeaveTailnet(ctx, sshEndpoint(*inst)); err != nil {
		s.say("note: could not sign %s out of Tailscale (%v); remove it in the Tailscale admin console", inst.InstanceName, err)
	}
	inst.Artifacts.TailnetURL = ""
	return s.save(inst)
}
