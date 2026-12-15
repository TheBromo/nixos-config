// Package secret reads credentials on the operator's machine. They are only
// ever sent to a guest over SSH; nothing here writes them anywhere.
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

// KeychainService is the macOS keychain item name for scratch's GitHub
// tokens; the item's account is the GitHub hostname.
const KeychainService = "scratch-github"

const errSecItemNotFound = 44

// CommandVar names the environment variable holding the token command.
const CommandVar = "SCRATCH_GITHUB_TOKEN_COMMAND"

// ErrNoToken means no token is stored for the hostname.
var ErrNoToken = lifecycle.ErrNoToken

// GitHub reads the token scratch hands to guests: from Command if set (run
// with sh, SCRATCH_GITHUB_HOST in its environment, the token on stdout),
// otherwise from the login keychain.
type GitHub struct {
	Runner   run.Runner
	Security string
	Command  string
}

// Token returns the token for hostname.
func (g GitHub) Token(ctx context.Context, hostname string) (string, error) {
	var cmd run.Command
	if g.Command != "" {
		// The command reaches sh through the environment, so the operation
		// log shows only the variable name, even if it holds a literal token.
		cmd = run.Command{
			Name: "sh", Args: []string{"-c", `eval "$` + CommandVar + `"`},
			Env: []string{CommandVar + "=" + g.Command, "SCRATCH_GITHUB_HOST=" + hostname},
		}
	} else {
		cmd = run.Command{Name: g.Security, Args: []string{"find-generic-password", "-s", KeychainService, "-a", hostname, "-w"}}
	}
	cmd.Quiet = true
	out, err := g.Runner.Run(ctx, cmd)
	// security(1) exits 44 when the item does not exist.
	var exit *run.ExitError
	if g.Command == "" && errors.As(err, &exit) && exit.Code == errSecItemNotFound {
		return "", fmt.Errorf("%w for %s in the keychain; store a fine-grained token with\n  security add-generic-password -U -s %s -a %s -w",
			ErrNoToken, hostname, KeychainService, hostname)
	}
	if err != nil {
		return "", fmt.Errorf("reading the GitHub token: %w", err)
	}
	return Validate(string(out))
}

// Validate trims a trailing newline and rejects anything that is not one
// printable word, so a wrong command's output is never sent as a token.
func Validate(raw string) (string, error) {
	token := strings.TrimRight(raw, "\r\n")
	if token == "" {
		return "", ErrNoToken
	}
	for _, r := range token {
		if unicode.IsSpace(r) || !unicode.IsPrint(r) {
			return "", errors.New("the GitHub token source printed more than one token (whitespace or control characters)")
		}
	}
	return token, nil
}
