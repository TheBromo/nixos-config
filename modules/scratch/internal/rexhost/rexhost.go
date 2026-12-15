// Package rexhost drives the operator's Rex through its CLI: the host list
// (`rex hosts`, which syncs through the Rex home) and commands on a remote
// host's server (`rex -S LABEL ...`, over the SSH alias).
package rexhost

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/thebromo/nixos-config/scratch/internal/lifecycle"
	"github.com/thebromo/nixos-config/scratch/internal/run"
)

// CLI implements lifecycle.Rex.
type CLI struct {
	Runner run.Runner
	Rex    string
	// RemoteTimeout bounds one connection to a remote server (IAP + SSH).
	RemoteTimeout string
}

var _ lifecycle.Rex = (*CLI)(nil)

type hostList struct {
	Hosts []struct {
		Host struct {
			ID        string   `json:"id"`
			Label     string   `json:"label"`
			Endpoints []string `json:"endpoints"`
		} `json:"host"`
	} `json:"hosts"`
}

// Hosts implements lifecycle.Rex.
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

// Add implements lifecycle.Rex.
func (c *CLI) Add(ctx context.Context, label, endpoint string) error {
	_, err := c.Runner.Run(ctx, run.Command{Name: c.Rex, Args: []string{"hosts", "add", label, endpoint}})
	return err
}

// SetEndpoint implements lifecycle.Rex.
func (c *CLI) SetEndpoint(ctx context.Context, label, endpoint string) error {
	_, err := c.Runner.Run(ctx, run.Command{Name: c.Rex, Args: []string{"hosts", "edit", label, "--endpoint", endpoint}})
	return err
}

// Remove implements lifecycle.Rex.
func (c *CLI) Remove(ctx context.Context, label string) error {
	_, err := c.Runner.Run(ctx, run.Command{Name: c.Rex, Args: []string{"hosts", "remove", label}})
	return err
}

// ProbeSession labels the throwaway session of Run.
const ProbeSession = "scratch-probe"

func (c *CLI) remote(label string, args ...string) run.Command {
	return run.Command{Name: c.Rex, Args: append([]string{"-S", label, "--autostart=false", "--timeout", c.RemoteTimeout}, args...)}
}

// Run implements lifecycle.Rex. A session outlives its finished command
// (with no windows), so an earlier probe's session is ended first.
func (c *CLI) Run(ctx context.Context, label, command string) error {
	c.EndRun(ctx, label)
	_, err := c.Runner.Run(ctx, c.remote(label, "new", ProbeSession, "--", "sh", "-c", command))
	return err
}

// EndRun implements lifecycle.Rex. Best effort: the session may be gone.
func (c *CLI) EndRun(ctx context.Context, label string) {
	_, _ = c.Runner.Run(ctx, c.remote(label, "kill", ProbeSession)) //nolint:errcheck // absent is fine
}
