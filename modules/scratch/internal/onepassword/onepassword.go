// Package onepassword keeps the SSH identities of scratch VMs as SSH Key
// items in 1Password, through the op CLI. 1Password generates the key, so
// the private half never touches the disk; ssh reaches it through the
// 1Password SSH agent, and every Mac signed in to the vault can use it.
package onepassword

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"github.com/thebromo/nixos-config/scratch/internal/access"
	"github.com/thebromo/nixos-config/scratch/internal/run"
)

// Tag marks the items scratch created, so Find never matches a hand-made
// item that happens to share the title.
const Tag = "scratch"

// Op implements access.KeyStore with the op CLI.
type Op struct {
	Runner run.Runner
	Op     string
}

var _ access.KeyStore = Op{}

// Create implements access.KeyStore.
func (o Op) Create(ctx context.Context, vault, title string) (access.Key, error) {
	out, err := o.op(ctx, "item", "create", "--category", "SSH Key", "--ssh-generate-key", "ed25519",
		"--vault", vault, "--title", title, "--tags", Tag, "--format", "json")
	if err != nil {
		return access.Key{}, fmt.Errorf("creating the SSH key in 1Password vault %s: %w", vault, err)
	}
	var item struct {
		ID     string `json:"id"`
		Fields []struct {
			ID    string `json:"id"`
			Value string `json:"value"`
		} `json:"fields"`
	}
	if err := json.Unmarshal(out, &item); err != nil {
		return access.Key{}, fmt.Errorf("decoding the new 1Password item: %w", err)
	}
	key := access.Key{ID: item.ID}
	for _, f := range item.Fields {
		if f.ID == "public_key" {
			key.PublicKey = strings.TrimSpace(f.Value)
		}
	}
	if key.ID == "" || key.PublicKey == "" {
		return access.Key{}, errors.New("1Password returned the new SSH key without an ID or public key")
	}
	return key, nil
}

// Find implements access.KeyStore.
func (o Op) Find(ctx context.Context, vault, title string) ([]access.Key, error) {
	out, err := o.op(ctx, "item", "list", "--vault", vault, "--categories", "SSH Key", "--tags", Tag, "--format", "json")
	if err != nil {
		return nil, fmt.Errorf("listing SSH keys in 1Password vault %s: %w", vault, err)
	}
	var items []struct {
		ID    string `json:"id"`
		Title string `json:"title"`
	}
	if err := json.Unmarshal(out, &items); err != nil {
		return nil, fmt.Errorf("decoding the 1Password item list: %w", err)
	}
	var keys []access.Key
	for _, it := range items {
		if it.Title != title {
			continue
		}
		pub, err := o.PublicKey(ctx, vault, it.ID)
		if err != nil {
			return nil, err
		}
		keys = append(keys, access.Key{ID: it.ID, PublicKey: pub})
	}
	return keys, nil
}

// PublicKey implements access.KeyStore. It reads only the public field, so
// the private key is never requested.
func (o Op) PublicKey(ctx context.Context, vault, id string) (string, error) {
	out, err := o.op(ctx, "read", "op://"+vault+"/"+id+"/public key")
	if err != nil {
		return "", fmt.Errorf("reading the public key of 1Password item %s: %w", id, err)
	}
	return strings.TrimSpace(string(out)), nil
}

// Delete implements access.KeyStore. An item that is already gone is fine.
func (o Op) Delete(ctx context.Context, vault, id string) error {
	_, err := o.op(ctx, "item", "delete", id, "--vault", vault)
	var exit *run.ExitError
	if errors.As(err, &exit) && strings.Contains(exit.Stderr, "isn't an item") {
		return nil
	}
	if err != nil {
		return fmt.Errorf("deleting the SSH key from 1Password: %w", err)
	}
	return nil
}

// op runs the CLI with its output kept out of the log: item JSON can carry
// the private key.
func (o Op) op(ctx context.Context, args ...string) ([]byte, error) {
	return o.Runner.Run(ctx, run.Command{Name: o.Op, Args: args, Quiet: true})
}
