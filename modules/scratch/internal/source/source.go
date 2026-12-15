// Package source captures the repository snapshot a scratch VM is built
// from: by default `git archive` of HEAD, so the guest gets exactly a commit
// and its flake.lock; with --local a bounded snapshot of the working tree.
//
// secrets/ and the git-crypt key are never included. The scratch profile does
// not need them, and a local snapshot would otherwise carry decrypted files.
package source

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/thebromo/nixos-config/scratch/internal/lifecycle"
	"github.com/thebromo/nixos-config/scratch/internal/run"
	"github.com/thebromo/nixos-config/scratch/internal/state"
)

// MaxLocalBytes bounds a working-tree snapshot (uncompressed).
const MaxLocalBytes = 64 << 20

// Excluded paths, as repository-relative prefixes.
var excluded = []string{"secrets/", "secret-key", ".git/"}

// ErrTooLarge means the working tree exceeds MaxLocalBytes.
var ErrTooLarge = errors.New("working-tree snapshot too large")

// ErrNotScratchRepo means the directory is not this repository.
var ErrNotScratchRepo = errors.New("not a nixos-config checkout with the scratch profile")

// Git implements lifecycle.Sources.
type Git struct {
	Runner run.Runner
	Git    string
	Repo   string
	// Warn receives notes such as uncommitted changes being left out.
	Warn io.Writer
}

var _ lifecycle.Sources = (*Git)(nil)

// Head implements lifecycle.Sources.
func (g *Git) Head(ctx context.Context) (string, error) {
	out, err := g.git(ctx, true, "rev-parse", "--verify", "HEAD^{commit}")
	return strings.TrimSpace(string(out)), err
}

// Capture implements lifecycle.Sources.
func (g *Git) Capture(ctx context.Context, dest string, local bool) (lifecycle.Snapshot, error) {
	if _, err := os.Stat(filepath.Join(g.Repo, "modules", "hosts", "scratch", "default.nix")); err != nil {
		return lifecycle.Snapshot{}, fmt.Errorf("%s: %w (set SCRATCH_REPO)", g.Repo, ErrNotScratchRepo)
	}
	head, err := g.Head(ctx)
	if err != nil {
		return lifecycle.Snapshot{}, err
	}
	if err := os.MkdirAll(filepath.Dir(dest), 0o700); err != nil {
		return lifecycle.Snapshot{}, err
	}
	src := state.Source{Revision: head, Dirty: local}
	if local {
		err = g.captureWorkingTree(ctx, dest)
	} else {
		g.warnDirty(ctx)
		_, err = g.git(ctx, false, "archive", "--format=tar.gz", "-o", dest, head, "--", ".", ":(exclude)secrets", ":(exclude)secret-key")
	}
	if err != nil {
		return lifecycle.Snapshot{}, err
	}
	digest, size, err := digestFile(dest)
	if err != nil {
		return lifecycle.Snapshot{}, err
	}
	src.Digest = digest
	return lifecycle.Snapshot{Source: src, Archive: dest, Bytes: size}, nil
}

func (g *Git) warnDirty(ctx context.Context) {
	out, err := g.git(ctx, true, "status", "--porcelain", "--untracked-files=no")
	if err == nil && len(bytes.TrimSpace(out)) > 0 && g.Warn != nil {
		fmt.Fprintln(g.Warn, "==> note: uncommitted changes are not deployed; use --local to include them") //nolint:errcheck // note
	}
}

// captureWorkingTree tars the tracked and untracked-but-not-ignored files as
// they are on disk, deterministically (sorted, fixed times and owners).
func (g *Git) captureWorkingTree(ctx context.Context, dest string) error {
	out, err := g.git(ctx, true, "ls-files", "-z", "--cached", "--others", "--exclude-standard")
	if err != nil {
		return err
	}
	var files []string
	for _, f := range strings.Split(string(out), "\x00") {
		if f != "" && !isExcluded(f) {
			files = append(files, f)
		}
	}
	sort.Strings(files)
	seen := map[string]bool{}

	tmp := dest + ".partial"
	f, err := os.Create(tmp)
	if err != nil {
		return err
	}
	defer os.Remove(tmp) //nolint:errcheck // gone after the rename
	gz := gzip.NewWriter(f)
	tw := tar.NewWriter(gz)
	var total int64
	for _, name := range files {
		if seen[name] {
			continue
		}
		seen[name] = true
		n, err := addFile(tw, g.Repo, name)
		if err != nil {
			f.Close() //nolint:errcheck,gosec // reporting err
			return err
		}
		if total += n; total > MaxLocalBytes {
			f.Close() //nolint:errcheck,gosec // reporting the limit
			return fmt.Errorf("%w: more than %d MiB", ErrTooLarge, MaxLocalBytes>>20)
		}
	}
	if err := errors.Join(tw.Close(), gz.Close(), f.Close()); err != nil {
		return err
	}
	return os.Rename(tmp, dest)
}

func isExcluded(name string) bool {
	for _, e := range excluded {
		if name == strings.TrimSuffix(e, "/") || strings.HasPrefix(name, e) {
			return true
		}
	}
	return false
}

var epoch = time.Unix(0, 0)

// addFile adds one regular file or in-repo symlink; deleted files and
// symlinks leaving the repository (such as nix build's ./result) are skipped.
func addFile(tw *tar.Writer, repo, name string) (int64, error) {
	path := filepath.Join(repo, name)
	info, err := os.Lstat(path)
	if errors.Is(err, os.ErrNotExist) {
		return 0, nil
	}
	if err != nil {
		return 0, err
	}
	hdr := &tar.Header{Name: name, ModTime: epoch, Uid: 0, Gid: 0, Format: tar.FormatPAX}
	switch {
	case info.Mode()&os.ModeSymlink != 0:
		target, err := os.Readlink(path)
		if err != nil {
			return 0, err
		}
		if filepath.IsAbs(target) || strings.HasPrefix(filepath.Clean(filepath.Join(filepath.Dir(name), target)), "..") {
			return 0, nil
		}
		hdr.Typeflag, hdr.Linkname, hdr.Mode = tar.TypeSymlink, target, 0o777
		return 0, tw.WriteHeader(hdr)
	case info.Mode().IsRegular():
		hdr.Typeflag, hdr.Size, hdr.Mode = tar.TypeReg, info.Size(), 0o644
		if info.Mode()&0o111 != 0 {
			hdr.Mode = 0o755
		}
		if err := tw.WriteHeader(hdr); err != nil {
			return 0, err
		}
		f, err := os.Open(path)
		if err != nil {
			return 0, err
		}
		defer f.Close() //nolint:errcheck // read-only
		return io.Copy(tw, f)
	default:
		return 0, nil
	}
}

func digestFile(path string) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close() //nolint:errcheck // read-only
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

func (g *Git) git(ctx context.Context, quiet bool, args ...string) ([]byte, error) {
	return g.Runner.Run(ctx, run.Command{Name: g.Git, Args: append([]string{"-C", g.Repo}, args...), Quiet: quiet})
}
