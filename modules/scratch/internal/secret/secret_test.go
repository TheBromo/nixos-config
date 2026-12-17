package secret

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/thebromo/nixos-config/scratch/internal/lifecycle"
	"github.com/thebromo/nixos-config/scratch/internal/run"
)

type fakeRunner struct {
	out []byte
	err error
	got run.Command
}

func (f *fakeRunner) Run(_ context.Context, cmd run.Command) ([]byte, error) {
	f.got = cmd
	return f.out, f.err
}

func TestValidate(t *testing.T) {
	t.Parallel()
	for raw, ok := range map[string]bool{
		"github_pat_abc\n": true,
		"ghp_x":            true,
		"":                 false,
		"\n":               false,
		"two words":        false,
		"a\nb":             false,
		"tab\there":        false,
	} {
		_, err := Validate(raw)
		if (err == nil) != ok {
			t.Errorf("Validate(%q) = %v, want ok=%v", raw, err, ok)
		}
	}
}

func TestKeychainIsQuietAndKeyedByHost(t *testing.T) {
	t.Parallel()
	r := &fakeRunner{out: []byte("github_pat_1\n")}
	tok, err := GitHub{Runner: r, Security: "security"}.Token(context.Background(), "github.com")
	if err != nil || tok != "github_pat_1" {
		t.Fatalf("got %q %v", tok, err)
	}
	if !r.got.Quiet {
		t.Fatal("token output would be logged")
	}
	want := []string{"find-generic-password", "-s", KeychainService, "-a", "github.com", "-w"}
	for i, a := range want {
		if r.got.Args[i] != a {
			t.Fatalf("args %v, want %v", r.got.Args, want)
		}
	}
}

func TestMissingKeychainItemExplainsHowToStoreIt(t *testing.T) {
	t.Parallel()
	r := &fakeRunner{err: &run.ExitError{Command: "security", Code: errSecItemNotFound}}
	_, err := GitHub{Runner: r, Security: "security"}.Token(context.Background(), "github.com")
	if !errors.Is(err, lifecycle.ErrNoToken) {
		t.Fatalf("got %v", err)
	}
	r.err = &run.ExitError{Command: "security", Code: 51}
	if _, err := (GitHub{Runner: r, Security: "security"}).Token(context.Background(), "github.com"); errors.Is(err, lifecycle.ErrNoToken) {
		t.Fatalf("a denied keychain prompt reported as missing: %v", err)
	}
}

func TestCommandGetsTheHost(t *testing.T) {
	t.Parallel()
	r := &fakeRunner{out: []byte("tok\n")}
	if _, err := (GitHub{Runner: r, Command: "op read x"}).Token(context.Background(), "github.zhaw.ch"); err != nil {
		t.Fatal(err)
	}
	if r.got.Name != "sh" || r.got.Env[1] != "SCRATCH_GITHUB_HOST=github.zhaw.ch" || !r.got.Quiet {
		t.Fatalf("command %+v", r.got)
	}
	if strings.Contains(r.got.String(), "op read") {
		t.Fatalf("the token command would be logged: %s", r.got)
	}
}
