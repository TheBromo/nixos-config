package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/thebromo/nixos-config/scratch/internal/state"
)

// RexHost is one entry of the Rex host list, as `rex hosts` shows it.
type RexHost struct {
	ID        string
	Label     string
	Endpoints []string
}

// Rex manages the operator's list of Rex hosts and runs commands on the Rex
// servers they point to. Hosts are found by label. A server is a host's
// label or a server address, such as "ssh://scratch-experiment".
type Rex interface {
	// Hosts returns the operator's Rex hosts.
	Hosts(ctx context.Context) ([]RexHost, error)
	// Add adds a host that reaches its server at each endpoint in turn.
	Add(ctx context.Context, label string, endpoints []string) error
	// SetEndpoints replaces the endpoints of a host.
	SetEndpoints(ctx context.Context, label string, endpoints []string) error
	// Remove deletes a host from the list.
	Remove(ctx context.Context, label string) error
	// StartProbe starts command in a short-lived session on server.
	StartProbe(ctx context.Context, server, command string) error
	// EndProbe ends the session that StartProbe started. Errors are ignored.
	EndProbe(ctx context.Context, server string)
	// Tailnet reports whether server is on the tailnet.
	Tailnet(ctx context.Context, server string) (Tailnet, error)
	// LeaveTailnet signs server out of Tailscale, which removes its device
	// from the tailnet.
	LeaveTailnet(ctx context.Context, server string) error
}

// ProbeReader reads, over SSH, the value that the Rex check wrote on the
// guest.
type ProbeReader interface {
	ReadProbe(ctx context.Context, inst state.Instance) (string, error)
}

// ErrRexLabelTaken means that a Rex host with the instance's label exists
// but scratch did not create it, so scratch leaves it alone.
var ErrRexLabelTaken = errors.New("a Rex host with this label exists and was not added by scratch")

// ProbeFile is the file, relative to $HOME on the guest, where the Rex check
// writes its random value.
const ProbeFile = ".local/state/scratch/rex-probe"

// sshEndpoint is the Rex endpoint that goes through the instance's SSH
// alias.
func sshEndpoint(inst state.Instance) string { return "ssh://" + inst.SSHAlias }

// rexEndpoints lists the endpoints of the instance's Rex host, in the order
// Rex tries them: the tailnet address, if the VM has one, then the SSH alias.
func rexEndpoints(inst state.Instance) []string {
	if inst.Artifacts.TailnetURL != "" {
		return []string{inst.Artifacts.TailnetURL, sshEndpoint(inst)}
	}
	return []string{sshEndpoint(inst)}
}

// findRexHost returns the host with label, ignoring case as Rex does.
func findRexHost(hosts []RexHost, label string) (RexHost, bool) {
	for _, h := range hosts {
		if strings.EqualFold(h.Label, label) {
			return h, true
		}
	}
	return RexHost{}, false
}

// ownsRexHost reports whether h is the Rex host of inst. That is the case if
// h has the recorded ID, or if one of its endpoints is the instance's SSH
// alias. scrat manages that alias, so such a host reaches this VM, whoever
// added it. This covers a host added by hand in the Rex app, which gets its
// own ID, and the host that another Mac added for the same VM. The app does
// not show hosts added with `rex hosts add`, so the operator has to add the
// host there too.
func ownsRexHost(inst state.Instance, h RexHost) bool {
	if inst.Artifacts.RexHostID != "" && h.ID == inst.Artifacts.RexHostID {
		return true
	}
	return slices.Contains(h.Endpoints, sshEndpoint(inst))
}

// register makes sure the instance has a working Rex host. For a VM with
// Tailscale, it first waits until the VM's Rex server is on the tailnet. It
// adds the host if it is missing, takes over a matching host added in the
// Rex app, or resets edited endpoints. Then it checks that a command runs
// through the host's first endpoint. It never changes a host that somebody
// else created.
func (s *Service) register(ctx context.Context, inst *state.Instance) error {
	if inst.Tailscale && !inst.Attached {
		if err := s.joinTailnet(ctx, inst); err != nil {
			return err
		}
	}
	label, endpoints := inst.SSHAlias, rexEndpoints(*inst)
	hosts, err := s.Rex.Hosts(ctx)
	if err != nil {
		return err
	}
	h, found := findRexHost(hosts, label)
	switch {
	case !found:
		s.say("registering Rex host %s", label)
		if err := s.Rex.Add(ctx, label, endpoints); err != nil {
			return err
		}
		if hosts, err = s.Rex.Hosts(ctx); err != nil {
			return err
		}
		if h, found = findRexHost(hosts, label); !found {
			return fmt.Errorf("rex host %s missing right after adding it", label)
		}
	case !ownsRexHost(*inst, h):
		return fmt.Errorf("%w: %s (%s); remove or rename it, then run `scrat up %s` again", ErrRexLabelTaken, h.Label, strings.Join(h.Endpoints, ", "), inst.Name)
	case !slices.Equal(h.Endpoints, endpoints):
		s.say("setting the endpoints of Rex host %s to %s", label, strings.Join(endpoints, ", "))
		if err := s.Rex.SetEndpoints(ctx, label, endpoints); err != nil {
			return err
		}
	}
	inst.Artifacts.RexHostID = h.ID
	if err := s.save(inst); err != nil {
		return err
	}
	return s.probeRex(ctx, inst)
}

// probeRex runs a real command through the first endpoint of the Rex host,
// which writes a random value on the guest, then reads the value back over
// SSH. `rex hosts check` is not enough, because it also succeeds for hosts
// it cannot reach. The check skips the other endpoints, so a broken tailnet
// address is not hidden by the SSH fallback. Once the check passes, the
// instance is ready.
func (s *Service) probeRex(ctx context.Context, inst *state.Instance) error {
	server := rexEndpoints(*inst)[0]
	nonce := s.NewGeneration()
	s.say("checking a command through %s", server)
	command := fmt.Sprintf(`mkdir -p "$HOME/%s" && printf %%s %s > "$HOME/%s"`, ProbeFile[:strings.LastIndex(ProbeFile, "/")], nonce, ProbeFile)
	var lastErr error
	err := s.poll(ctx, s.SSHTimeout, func() (bool, error) {
		if lastErr = s.Rex.StartProbe(ctx, server, command); lastErr != nil {
			return false, nil //nolint:nilerr // retried until the timeout, then reported
		}
		got, err := s.Probe.ReadProbe(ctx, *inst)
		s.Rex.EndProbe(ctx, server)
		if err != nil || got != nonce {
			lastErr = fmt.Errorf("probe result %q, want %q: %w", got, nonce, err)
			return false, nil
		}
		return true, nil
	})
	if err != nil {
		return fmt.Errorf("running a command through %s: %w", server, errors.Join(err, lastErr))
	}
	return s.advanceTo(inst, state.PhaseReady, "rex host "+inst.Artifacts.RexHostID)
}

// unregister removes the instance's Rex host. A host with the same label
// that scratch did not create is left alone.
func (s *Service) unregister(ctx context.Context, inst *state.Instance) error {
	hosts, err := s.Rex.Hosts(ctx)
	if err != nil {
		return err
	}
	h, found := findRexHost(hosts, inst.SSHAlias)
	switch {
	case !found:
	case ownsRexHost(*inst, h):
		s.say("removing Rex host %s (if you added it in the Rex app, remove it there too)", h.Label)
		if err := s.Rex.Remove(ctx, h.Label); err != nil {
			return err
		}
	default:
		s.say("note: Rex host %s was not added by scratch; left alone", h.Label)
	}
	inst.Artifacts.RexHostID = ""
	return s.save(inst)
}
