// Package rexhost controls the operator's Rex terminal app through the rex
// command-line tool. It does two things:
//
//   - It manages the list of remote hosts with `rex hosts`. Rex syncs this
//     list to the operator's other devices through their Rex home.
//   - It runs commands on a VM's Rex server with `rex -S SERVER ...`, which
//     connects over the VM's SSH alias or its tailnet address.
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

// Add adds a Rex host named label that connects to each endpoint in turn,
// such as "ssh://scratch-experiment".
func (c *CLI) Add(ctx context.Context, label string, endpoints []string) error {
	args := append([]string{"hosts", "add", label}, endpoints...)
	_, err := c.Runner.Run(ctx, run.Command{Name: c.Rex, Args: args})
	return err
}

// SetEndpoints replaces the endpoints of the Rex host named label.
func (c *CLI) SetEndpoints(ctx context.Context, label string, endpoints []string) error {
	args := []string{"hosts", "edit", label}
	for _, e := range endpoints {
		args = append(args, "--endpoint", e)
	}
	_, err := c.Runner.Run(ctx, run.Command{Name: c.Rex, Args: args})
	return err
}

// Remove deletes the Rex host named label.
func (c *CLI) Remove(ctx context.Context, label string) error {
	_, err := c.Runner.Run(ctx, run.Command{Name: c.Rex, Args: []string{"hosts", "remove", label}})
	return err
}

// ProbeSession is the name of the short-lived Rex session that StartProbe
// uses to test that the VM's Rex server works.
const ProbeSession = "scratch-probe"

// remote builds a rex command that runs args on server, a host's label or a
// server address. With --autostart=false, rex does not start a server on the
// VM itself, so the command reaches only the server the VM already runs.
func (c *CLI) remote(server string, args ...string) run.Command {
	return run.Command{Name: c.Rex, Args: append([]string{"-S", server, "--autostart=false", "--timeout", c.RemoteTimeout}, args...)}
}

// StartProbe starts command with sh in the ProbeSession session on server.
// A Rex session stays open after its command finishes, so StartProbe first
// ends the session left over from an earlier call.
func (c *CLI) StartProbe(ctx context.Context, server, command string) error {
	c.EndProbe(ctx, server)
	_, err := c.Runner.Run(ctx, c.remote(server, "new", ProbeSession, "--", "sh", "-c", command))
	return err
}

// EndProbe ends the ProbeSession session on server. Errors are ignored,
// because the session may already be gone.
func (c *CLI) EndProbe(ctx context.Context, server string) {
	_, _ = c.Runner.Run(ctx, c.remote(server, "kill", ProbeSession)) //nolint:errcheck // absent is fine
}

// serverStatus is the part of the `rex server status --json` output that
// scrat reads.
type serverStatus struct {
	Tailscale struct {
		State   string `json:"state"`
		AuthURL string `json:"auth_url"`
		HTTPS   struct {
			State string `json:"state"`
			URL   string `json:"url"`
		} `json:"https"`
	} `json:"tailscale"`
}

// Tailnet reads the state of the Tailscale device of server from
// `rex server status`. The URL is set only once the HTTPS address is
// available, because the server cannot be reached over the tailnet before.
// An older server that reports no Tailscale state counts as disabled.
func (c *CLI) Tailnet(ctx context.Context, server string) (lifecycle.Tailnet, error) {
	cmd := c.remote(server, "server", "status", "--json")
	cmd.Quiet = true
	out, err := c.Runner.Run(ctx, cmd)
	if err != nil {
		return lifecycle.Tailnet{}, fmt.Errorf("reading the Rex server status: %w", err)
	}
	var st serverStatus
	if err := json.Unmarshal(out, &st); err != nil {
		return lifecycle.Tailnet{}, fmt.Errorf("decoding rex server status: %w", err)
	}
	ts := st.Tailscale
	t := lifecycle.Tailnet{State: lifecycle.TailnetState(ts.State), AuthURL: ts.AuthURL}
	if t.State == "" {
		t.State = lifecycle.TailnetDisabled
	}
	if ts.HTTPS.State == "available" {
		t.URL = ts.HTTPS.URL
	}
	return t, nil
}

// LeaveTailnet signs the Tailscale device of server out, which removes it
// from the tailnet.
func (c *CLI) LeaveTailnet(ctx context.Context, server string) error {
	_, err := c.Runner.Run(ctx, c.remote(server, "server", "tailscale", "logout"))
	return err
}
