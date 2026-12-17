package source

import (
	"archive/tar"
	"compress/gzip"
	"context"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"sort"
	"testing"

	"github.com/thebromo/nixos-config/scratch/internal/run"
)

// gitRepo creates a git repository with one commit that looks like a
// nixos-config checkout, including a file in secrets/. It returns the
// repository path and the path of the git binary.
func gitRepo(t *testing.T) (string, string) {
	t.Helper()
	gitBin, err := exec.LookPath("git")
	if err != nil {
		t.Skip("git not available")
	}
	repo := t.TempDir()
	files := map[string]string{
		"flake.nix":                         "{}",
		"flake.lock":                        "{}",
		"modules/hosts/scratch/default.nix": "{}",
		"secrets/TX-02.tar.xz":              "plaintext secret",
		"docs/note.md":                      "committed",
	}
	for name, body := range files {
		p := filepath.Join(repo, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, args := range [][]string{
		{"init", "-q"},
		{"add", "."},
		{"-c", "user.name=t", "-c", "user.email=t@t", "-c", "commit.gpgsign=false", "commit", "-q", "-m", "init"},
	} {
		cmd := exec.Command(gitBin, append([]string{"-C", repo}, args...)...)
		if out, err := cmd.CombinedOutput(); err != nil {
			t.Fatalf("git %v: %v %s", args, err, out)
		}
	}
	return repo, gitBin
}

// names returns the sorted names of the files and symlinks in a .tar.gz
// archive.
func names(t *testing.T, archive string) []string {
	t.Helper()
	f, err := os.Open(archive)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close() //nolint:errcheck // read-only
	gz, err := gzip.NewReader(f)
	if err != nil {
		t.Fatal(err)
	}
	tr := tar.NewReader(gz)
	var out []string
	for {
		h, err := tr.Next()
		if errors.Is(err, io.EOF) {
			break
		}
		if err != nil {
			t.Fatal(err)
		}
		if h.Typeflag != tar.TypeDir && h.Typeflag != tar.TypeXGlobalHeader {
			out = append(out, h.Name)
		}
	}
	sort.Strings(out)
	return out
}

func TestCaptureExcludesSecretsAndOutsideSymlinks(t *testing.T) {
	t.Parallel()
	repo, gitBin := gitRepo(t)
	if err := os.WriteFile(filepath.Join(repo, "docs", "note.md"), []byte("changed"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(repo, "new.nix"), []byte("{}"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink("/nix/store/x-result", filepath.Join(repo, "result")); err != nil {
		t.Fatal(err)
	}
	g := &Git{Runner: run.Exec{}, Git: gitBin, Repo: repo}
	ctx := context.Background()
	dir := t.TempDir()

	committed, err := g.Capture(ctx, filepath.Join(dir, "c.tar.gz"), false)
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"docs/note.md", "flake.lock", "flake.nix", "modules/hosts/scratch/default.nix"}
	if got := names(t, committed.Archive); !slices.Equal(got, want) {
		t.Fatalf("committed archive: %v, want %v", got, want)
	}
	if committed.Source.Dirty || committed.Source.ID() != committed.Source.Revision[:12] {
		t.Fatalf("committed source %+v", committed.Source)
	}

	local, err := g.Capture(ctx, filepath.Join(dir, "l.tar.gz"), true)
	if err != nil {
		t.Fatal(err)
	}
	want = []string{"docs/note.md", "flake.lock", "flake.nix", "modules/hosts/scratch/default.nix", "new.nix"}
	if got := names(t, local.Archive); !slices.Equal(got, want) {
		t.Fatalf("local archive: %v, want %v", got, want)
	}
	again, err := g.Capture(ctx, filepath.Join(dir, "l2.tar.gz"), true)
	if err != nil {
		t.Fatal(err)
	}
	if again.Source != local.Source || !local.Source.Dirty {
		t.Fatalf("local snapshot not deterministic: %+v vs %+v", local.Source, again.Source)
	}
}

func TestCaptureRefusesOtherRepositories(t *testing.T) {
	t.Parallel()
	g := &Git{Runner: run.Exec{}, Git: "git", Repo: t.TempDir()}
	if _, err := g.Capture(context.Background(), filepath.Join(t.TempDir(), "a"), false); !errors.Is(err, ErrNotScratchRepo) {
		t.Fatalf("got %v", err)
	}
}
