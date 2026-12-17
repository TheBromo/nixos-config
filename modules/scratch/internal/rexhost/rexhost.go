// Package rexhost controls the operator's Rex terminal app through the rex
// command-line tool. It does two things:
//
//   - It manages the list of remote hosts with `rex hosts`. Rex syncs this
//     list to the operator's other devices through their Rex home.
//   - It runs commands on a VM's Rex server with `rex -S LABEL ...`, which
//     connects over the VM's SSH alias.
package rexhost

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/thebromo/nixos-config/scratch/internal/lifecycle"
	"github.com/thebromo/nixos-config/scratch/internal/run"
)

// CLI implements lifecycle.Rex with the rex command-line tool.
type CLI struct {
	Runner run.Runner
	// Rex is the path of the rex binary.
	Rex string
	// RemoteTimeout limits how long one connection to a VM's Rex server may
	// take, in the format rex's --timeout flag accepts, such as "60s". The
	// connection goes through SSH and Identity-Aware Proxy (IAP), which can
	// be slow.
	RemoteTimeout string
}

var _ lifecycle.Rex = (*CLI)(nil)

// hostList is the part of the `rex hosts list --json` output that scrat
// reads.
type hostList struct {
	Hosts []struct {
		Host struct {
			ID        string   `json:"id"`
			Label     string   `json:"label"`
			Endpoints []string `json:"endpoints"`
		} `json:"host"`
	} `json:"hosts"`
}

// Hosts returns the Rex hosts that this machine knows.
func (c *CLI) Hosts(ctx context.Context) ([]lifecycle.RexHost, error) {
	out, err := c.Runner.Run(ctx, run.Command{Name: c.Rex, Args: []string{"hosts", "list", "--json"}, Quiet: true})
	if err != nil {
		return nil, fmt.Errorf("listing Rex hosts: %w", err)
	}
	var list hostList
	if err := json.Unmarshal(out, &list); err != nil {
		return nil, fmt.Errorf("decoding rex hosts list: %w", err)
	}
	hosts := make([]lifecycle.RexHost, 0, len(list.Hosts))
	for _, h := range list.Hosts {
		hosts = append(hosts, lifecycle.RexHost{ID: h.Host.ID, Label: h.Host.Label, Endpoints: h.Host.Endpoints})
	}
	return hosts, nil
}

// Add adds a Rex host named label that connects to endpoint, such as
// "ssh://scratch-experiment".
func (c *CLI) Add(ctx context.Context, label, endpoint string) error {
	_, err := c.Runner.Run(ctx, run.Command{Name: c.Rex, Args: []string{"hosts", "add", label, endpoint}})
	return err
}

// SetEndpoint changes the endpoint of the Rex host named label.
func (c *CLI) SetEndpoint(ctx context.Context, label, endpoint string) error {
	_, err := c.Runner.Run(ctx, run.Command{Name: c.Rex, Args: []string{"hosts", "edit", label, "--endpoint", endpoint}})
	return err
}

// Remove deletes the Rex host named label.
func (c *CLI) Remove(ctx context.Context, label string) error {
	_, err := c.Runner.Run(ctx, run.Command{Name: c.Rex, Args: []string{"hosts", "remove", label}})
	return err
}

// ProbeSession is the name of the short-lived Rex session that Run uses to
// test that the VM's Rex server works.
const ProbeSession = "scratch-probe"

// remote builds a rex command that runs args on the Rex server of the host
// label. With --autostart=false, rex does not start a server on the host
// itself, so the command reaches only the server the VM already runs.
func (c *CLI) remote(label string, args ...string) run.Command {
	return run.Command{Name: c.Rex, Args: append([]string{"-S", label, "--autostart=false", "--timeout", c.RemoteTimeout}, args...)}
}

// StartProbe starts command with sh in the ProbeSession session on the Rex server
// of the host label. A Rex session stays open after its command finishes, so
// StartProbe first ends the session left over from an earlier call.
func (c *CLI) StartProbe(ctx context.Context, label, command string) error {
	c.EndProbe(ctx, label)
	_, err := c.Runner.Run(ctx, c.remote(label, "new", ProbeSession, "--", "sh", "-c", command))
	return err
}

// EndProbe ends the ProbeSession session on the host label. Errors are
// ignored, because the session may already be gone.
func (c *CLI) EndProbe(ctx context.Context, label string) {
	_, _ = c.Runner.Run(ctx, c.remote(label, "kill", ProbeSession)) //nolint:errcheck // absent is fine
}
