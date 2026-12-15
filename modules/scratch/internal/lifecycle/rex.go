package lifecycle

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"github.com/thebromo/nixos-config/scratch/internal/state"
)

// RexHost is one entry of `rex hosts`.
type RexHost struct {
	ID        string
	Label     string
	Endpoints []string
}

// Rex is the operator's Rex host list and the remote servers it reaches.
type Rex interface {
	Hosts(ctx context.Context) ([]RexHost, error)
	Add(ctx context.Context, label, endpoint string) error
	SetEndpoint(ctx context.Context, label, endpoint string) error
	Remove(ctx context.Context, label string) error
	// Run starts command in a throwaway session on the host's server.
	Run(ctx context.Context, label, command string) error
	// EndRun ends that session, best effort.
	EndRun(ctx context.Context, label string)
}

// ProbeReader reads back what the Rex probe wrote on the guest, over SSH.
type ProbeReader interface {
	ReadProbe(ctx context.Context, inst state.Instance) (string, error)
}

// ErrRexLabelTaken means a Rex host with the alias label exists and is not
// one this CLI created.
var ErrRexLabelTaken = errors.New("a Rex host with this label exists and was not added by scratch")

// ProbeFile is where the Rex probe writes its nonce, relative to $HOME.
const ProbeFile = ".local/state/scratch/rex-probe"

func rexEndpoint(inst state.Instance) string { return "ssh://" + inst.SSHAlias }

// findRexHost returns the host labeled like inst, ignoring case as Rex does.
func findRexHost(hosts []RexHost, label string) (RexHost, bool) {
	for _, h := range hosts {
		if strings.EqualFold(h.Label, label) {
			return h, true
		}
	}
	return RexHost{}, false
}

// ownsRexHost reports whether h is the host for this instance: the recorded
// ID, or exactly our single endpoint. The endpoint is the SSH alias scratch
// manages, so a host reaching only it points at this VM whoever created it.
// That covers the copy made in the Rex app, which has its own ID: the app
// does not show hosts added with `rex hosts add`, so it must be added there.
func ownsRexHost(inst state.Instance, h RexHost) bool {
	if inst.Artifacts.RexHostID != "" && h.ID == inst.Artifacts.RexHostID {
		return true
	}
	return len(h.Endpoints) == 1 && h.Endpoints[0] == rexEndpoint(inst)
}

// register adds, adopts or repairs the Rex host, then proves a command runs
// through it. It never touches a host somebody else created.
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
		return fmt.Errorf("%w: %s (%s); remove or rename it, then run `scratch up %s` again", ErrRexLabelTaken, h.Label, strings.Join(h.Endpoints, ", "), inst.Name)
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

// probeRex runs a real command through the Rex host and reads its result back
// over SSH. `rex hosts check` is not enough: it succeeds for unreachable hosts.
func (s *Service) probeRex(ctx context.Context, inst *state.Instance) error {
	nonce := s.NewGeneration()
	s.say("checking a command through Rex host %s", inst.SSHAlias)
	command := fmt.Sprintf(`mkdir -p "$HOME/%s" && printf %%s %s > "$HOME/%s"`, ProbeFile[:strings.LastIndex(ProbeFile, "/")], nonce, ProbeFile)
	var lastErr error
	err := s.poll(ctx, s.SSHTimeout, func() (bool, error) {
		if lastErr = s.Rex.Run(ctx, inst.SSHAlias, command); lastErr != nil {
			return false, nil //nolint:nilerr // retried until the timeout, then reported
		}
		got, err := s.Probe.ReadProbe(ctx, *inst)
		s.Rex.EndRun(ctx, inst.SSHAlias)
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

// unregister removes the Rex host if it is ours; a foreign host with the
// same label is left alone.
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
