// Package onepassword stores the SSH keys of scratch VMs as "SSH Key" items
// in 1Password, using the op command-line tool.
//
// 1Password generates each key itself, so the private key is never written
// to disk. ssh uses the key through the 1Password SSH agent, and so can any
// other Mac that is signed in to the same vault.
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

// Tag is the 1Password tag set on every item that scrat creates. Find only
// looks at tagged items, so it never matches an item someone created by hand
// with the same title.
const Tag = "scratch"

// CLI implements access.KeyStore with the op command-line tool.
type CLI struct {
	Runner run.Runner
	// Op is the path of the op binary.
	Op string
}

var _ access.KeyStore = CLI{}

// Create has 1Password generate a new Ed25519 SSH key as an item titled
// title in vault. It returns the item ID and the public key.
func (o CLI) Create(ctx context.Context, vault, title string) (access.Key, error) {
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

// Find returns the keys in vault that scrat created with exactly the title
// title. It reads only their public keys.
func (o CLI) Find(ctx context.Context, vault, title string) ([]access.Key, error) {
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
		// Read only the public key field, so the private key is never
		// requested.
		pub, err := o.op(ctx, "read", "op://"+vault+"/"+it.ID+"/public key")
		if err != nil {
			return nil, fmt.Errorf("reading the public key of 1Password item %s: %w", it.ID, err)
		}
		keys = append(keys, access.Key{ID: it.ID, PublicKey: strings.TrimSpace(string(pub))})
	}
	return keys, nil
}

// Delete removes the item id from vault. Deleting an item that no longer
// exists is not an error.
func (o CLI) Delete(ctx context.Context, vault, id string) error {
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

// op runs the op tool with args. Its standard output is kept out of the
// log, because item JSON can contain the private key.
func (o CLI) op(ctx context.Context, args ...string) ([]byte, error) {
	return o.Runner.Run(ctx, run.Command{Name: o.Op, Args: args, Quiet: true})
}
