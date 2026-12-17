package lifecycle

import (
	"context"
	"errors"
	"fmt"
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
// servers they point to. Hosts are found by label.
type Rex interface {
	// Hosts returns the operator's Rex hosts.
	Hosts(ctx context.Context) ([]RexHost, error)
	// Add adds a host that reaches its server at endpoint.
	Add(ctx context.Context, label, endpoint string) error
	// SetEndpoint sets the endpoint of a host to endpoint.
	SetEndpoint(ctx context.Context, label, endpoint string) error
	// Remove deletes a host from the list.
	Remove(ctx context.Context, label string) error
	// StartProbe starts command in a short-lived session on the host's server.
	StartProbe(ctx context.Context, label, command string) error
	// EndProbe ends the session that StartProbe started. Errors are ignored.
	EndProbe(ctx context.Context, label string)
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

// rexEndpoint is the Rex endpoint of inst. It goes through the SSH alias.
func rexEndpoint(inst state.Instance) string { return "ssh://" + inst.SSHAlias }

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
// h has the recorded ID, or if its only endpoint is the instance's endpoint.
// That endpoint goes through the SSH alias that scratch manages, so a host
// with only that endpoint reaches this VM, whoever added it. This covers a
// host added by hand in the Rex app, which gets its own ID. The app does not
// show hosts added with `rex hosts add`, so the operator has to add the host
// there too.
func ownsRexHost(inst state.Instance, h RexHost) bool {
	if inst.Artifacts.RexHostID != "" && h.ID == inst.Artifacts.RexHostID {
		return true
	}
	return len(h.Endpoints) == 1 && h.Endpoints[0] == rexEndpoint(inst)
}

// register makes sure the instance has a working Rex host. It adds the host
// if it is missing, takes over a matching host added in the Rex app, or
// resets an edited endpoint. Then it checks that a command runs through the
// host. It never changes a host that somebody else created.
func (s *Service) register(ctx context.Context, inst *state.Instance) error {
	label, endpoint := inst.SSHAlias, rexEndpoint(*inst)
	hosts, err := s.Rex.Hosts(ctx)
	if err != nil {
		return err
	}
	h, found := findRexHost(hosts, label)
	switch {
	case !found:
		s.say("registering Rex host %s", label)
		if err := s.Rex.Add(ctx, label, endpoint); err != nil {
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
	case len(h.Endpoints) != 1 || h.Endpoints[0] != endpoint:
		s.say("repairing the endpoint of Rex host %s", label)
		if err := s.Rex.SetEndpoint(ctx, label, endpoint); err != nil {
			return err
		}
	}
	inst.Artifacts.RexHostID = h.ID
	if err := s.save(inst); err != nil {
		return err
	}
	return s.probeRex(ctx, inst)
}

// probeRex runs a real command through the Rex host that writes a random
// value on the guest, then reads the value back over SSH. `rex hosts check`
// is not enough, because it also succeeds for hosts it cannot reach. Once
// the check passes, the instance is ready.
func (s *Service) probeRex(ctx context.Context, inst *state.Instance) error {
	nonce := s.NewGeneration()
	s.say("checking a command through Rex host %s", inst.SSHAlias)
	command := fmt.Sprintf(`mkdir -p "$HOME/%s" && printf %%s %s > "$HOME/%s"`, ProbeFile[:strings.LastIndex(ProbeFile, "/")], nonce, ProbeFile)
	var lastErr error
	err := s.poll(ctx, s.SSHTimeout, func() (bool, error) {
		if lastErr = s.Rex.StartProbe(ctx, inst.SSHAlias, command); lastErr != nil {
			return false, nil //nolint:nilerr // retried until the timeout, then reported
		}
		got, err := s.Probe.ReadProbe(ctx, *inst)
		s.Rex.EndProbe(ctx, inst.SSHAlias)
		if err != nil || got != nonce {
			lastErr = fmt.Errorf("probe result %q, want %q: %w", got, nonce, err)
			return false, nil
		}
		return true, nil
	})
	if err != nil {
		return fmt.Errorf("running a command through Rex host %s: %w", inst.SSHAlias, errors.Join(err, lastErr))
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
