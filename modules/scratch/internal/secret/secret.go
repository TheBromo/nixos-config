// Package secret reads credentials, such as a GitHub token, on the
// operator's machine. scrat sends them to a VM only over SSH. This package
// never writes them anywhere, and keeps them out of the operation log.
package secret

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode"

	"github.com/thebromo/nixos-config/scratch/internal/lifecycle"
	"github.com/thebromo/nixos-config/scratch/internal/run"
)

// KeychainService is the service name of the macOS keychain items that hold
// the GitHub tokens. Each item's account is a GitHub hostname, such as
// "github.com".
const KeychainService = "scratch-github"

// errSecItemNotFound is the exit status of security(1) when the keychain
// item does not exist.
const errSecItemNotFound = 44

// CommandVar is the environment variable that holds a shell command which
// prints the GitHub token.
const CommandVar = "SCRATCH_GITHUB_TOKEN_COMMAND"

// GitHub reads the GitHub token that scrat gives to the VMs.
//
// If Command is set, it runs Command with sh and reads the token from its
// standard output. The command finds the GitHub hostname in the
// SCRATCH_GITHUB_HOST environment variable. Otherwise GitHub reads the token
// from the macOS login keychain with the security tool.
type GitHub struct {
	Runner run.Runner
	// Security is the path of the macOS security(1) tool.
	Security string
	// Command is a shell command that prints the token, usually the value
	// of CommandVar.
	Command string
}

// Token returns the token for hostname, checked with Validate. If the
// keychain has no item for hostname, the error wraps lifecycle.ErrNoToken
// and explains how to add one.
func (g GitHub) Token(ctx context.Context, hostname string) (string, error) {
	var cmd run.Command
	if g.Command != "" {
		// Pass the command to sh through the environment. The log then shows
		// only the variable name, even if the command contains a token.
		cmd = run.Command{
			Name: "sh", Args: []string{"-c", `eval "$` + CommandVar + `"`},
			Env: []string{CommandVar + "=" + g.Command, "SCRATCH_GITHUB_HOST=" + hostname},
		}
	} else {
		cmd = run.Command{Name: g.Security, Args: []string{"find-generic-password", "-s", KeychainService, "-a", hostname, "-w"}}
	}
	cmd.Quiet = true
	out, err := g.Runner.Run(ctx, cmd)
	var exit *run.ExitError
	if g.Command == "" && errors.As(err, &exit) && exit.Code == errSecItemNotFound {
		return "", fmt.Errorf("%w for %s in the keychain; store a fine-grained token with\n  security add-generic-password -U -s %s -a %s -w",
			lifecycle.ErrNoToken, hostname, KeychainService, hostname)
	}
	if err != nil {
		return "", fmt.Errorf("reading the GitHub token: %w", err)
	}
	return Validate(string(out))
}

// Validate removes trailing line breaks from raw and checks that what is
// left is a single word of printable characters. This way the output of a
// wrong command is never sent as a token. An empty token returns
// lifecycle.ErrNoToken.
func Validate(raw string) (string, error) {
	token := strings.TrimRight(raw, "\r\n")
	if token == "" {
		return "", lifecycle.ErrNoToken
	}
	for _, r := range token {
		if unicode.IsSpace(r) || !unicode.IsPrint(r) {
			return "", errors.New("the GitHub token source printed more than one token (whitespace or control characters)")
		}
	}
	return token, nil
}
