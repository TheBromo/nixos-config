package onepassword

import (
	"context"
	"strings"
	"testing"

	"github.com/thebromo/nixos-config/scratch/internal/run"
)

// scriptRunner is a fake run.Runner. It answers each op call with the
// output and error stored under the call's first two arguments, such as
// "item create", and records every command it ran.
type scriptRunner struct {
	answers map[string]string
	errs    map[string]error
	ran     []run.Command
}

func (r *scriptRunner) Run(_ context.Context, cmd run.Command) ([]byte, error) {
	r.ran = append(r.ran, cmd)
	key := strings.Join(cmd.Args[:2], " ")
	return []byte(r.answers[key]), r.errs[key]
}

func TestCreateReturnsThePublicKeyAndKeepsOutputOutOfTheLog(t *testing.T) {
	t.Parallel()
	r := &scriptRunner{answers: map[string]string{
		"item create": `{"id":"abc","fields":[{"id":"private_key","value":"-----BEGIN"},{"id":"public_key","value":"ssh-ed25519 AAAA\n"}]}`,
	}}
	key, err := CLI{Runner: r, Op: "op"}.Create(context.Background(), "Personal", "scratch-exp")
	if err != nil || key.ID != "abc" || key.PublicKey != "ssh-ed25519 AAAA" {
		t.Fatalf("got %+v %v", key, err)
	}
	cmd := r.ran[0]
	if !cmd.Quiet {
		t.Fatal("item JSON (with the private key) would be logged")
	}
	args := strings.Join(cmd.Args, " ")
	for _, want := range []string{"--ssh-generate-key ed25519", "--vault Personal", "--title scratch-exp", "--tags " + Tag} {
		if !strings.Contains(args, want) {
			t.Errorf("args %q lack %q", args, want)
		}
	}
}

func TestFindMatchesTheTitleExactly(t *testing.T) {
	t.Parallel()
	r := &scriptRunner{answers: map[string]string{
		"item list":                       `[{"id":"a","title":"scratch-exp"},{"id":"b","title":"scratch-exp2"}]`,
		"read op://Personal/a/public key": "ssh-ed25519 A\n",
	}}
	keys, err := CLI{Runner: r, Op: "op"}.Find(context.Background(), "Personal", "scratch-exp")
	if err != nil || len(keys) != 1 || keys[0].ID != "a" || keys[0].PublicKey != "ssh-ed25519 A" {
		t.Fatalf("got %+v %v", keys, err)
	}
}

func TestDeleteOfAMissingItemIsFine(t *testing.T) {
	t.Parallel()
	r := &scriptRunner{errs: map[string]error{
		"item delete": &run.ExitError{Command: "op item", Code: 1, Stderr: `[ERROR] "abc" isn't an item in the "Personal" vault.`},
	}}
	if err := (CLI{Runner: r, Op: "op"}).Delete(context.Background(), "Personal", "abc"); err != nil {
		t.Fatal(err)
	}
}
