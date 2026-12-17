// Package source packs the copy of this repository that a scratch VM is
// built from into a .tar.gz archive, called the snapshot.
//
// By default the snapshot is `git archive` of HEAD, so the VM gets exactly
// one commit and the flake.lock in it. With --local the snapshot is the
// working tree as it is on disk, including uncommitted changes, up to
// MaxLocalBytes.
//
// The secrets/ directory and the git-crypt key are never included. The
// scratch profile does not need them, and in a working tree the files in
// secrets/ are decrypted.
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

// MaxLocalBytes is the largest working-tree snapshot Capture creates,
// measured before compression.
const MaxLocalBytes = 64 << 20

// excluded lists the paths left out of a working-tree snapshot, relative to
// the repository root. An entry ending in "/" excludes a directory and
// everything in it.
var excluded = []string{"secrets/", "secret-key", ".git/"}

// ErrTooLarge means the working tree is larger than MaxLocalBytes.
var ErrTooLarge = errors.New("working-tree snapshot too large")

// ErrNotScratchRepo means the configured directory is not a checkout of
// nixos-config with the scratch host profile.
var ErrNotScratchRepo = errors.New("not a nixos-config checkout with the scratch profile")

// Git implements lifecycle.Sources with the git command.
type Git struct {
	Runner run.Runner
	// Git is the path of the git binary.
	Git string
	// Repo is the root of the nixos-config checkout.
	Repo string
	// Warn receives notes for the operator, such as a warning that
	// uncommitted changes are left out. It may be nil.
	Warn io.Writer
}

var _ lifecycle.Sources = (*Git)(nil)

// Head implements lifecycle.Sources. It returns the full commit hash of
// HEAD.
func (g *Git) Head(ctx context.Context) (string, error) {
	out, err := g.git(ctx, true, "rev-parse", "--verify", "HEAD^{commit}")
	return strings.TrimSpace(string(out)), err
}

// Capture implements lifecycle.Sources. It writes the snapshot to dest and
// returns the commit it is based on and the SHA-256 digest of the archive.
// If local is true, the snapshot is the working tree. Otherwise it is HEAD,
// and Capture warns if there are uncommitted changes it leaves out.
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
	if src.Digest, err = digestFile(dest); err != nil {
		return lifecycle.Snapshot{}, err
	}
	return lifecycle.Snapshot{Source: src, Archive: dest}, nil
}

// warnDirty tells the operator if tracked files have uncommitted changes.
func (g *Git) warnDirty(ctx context.Context) {
	out, err := g.git(ctx, true, "status", "--porcelain", "--untracked-files=no")
	if err == nil && len(bytes.TrimSpace(out)) > 0 && g.Warn != nil {
		fmt.Fprintln(g.Warn, "==> note: uncommitted changes are not deployed; use --local to include them") //nolint:errcheck // note
	}
}

// captureWorkingTree archives the files as they are on disk: tracked files,
// and untracked files that .gitignore does not ignore. The files are sorted
// and get fixed times and owners, so the same tree always gives the same
// archive and the same digest.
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

// isExcluded reports whether name is in excluded or inside an excluded
// directory.
func isExcluded(name string) bool {
	for _, e := range excluded {
		if name == strings.TrimSuffix(e, "/") || strings.HasPrefix(name, e) {
			return true
		}
	}
	return false
}

// epoch is the modification time of every file in a working-tree snapshot.
var epoch = time.Unix(0, 0)

// addFile adds one regular file, or one symlink that points inside the
// repository, to the archive. It returns the number of bytes of file data
// written. It skips deleted files, other file types and symlinks that point
// outside the repository, such as the ./result link of nix build.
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

// digestFile returns the SHA-256 digest of the file as a hex string.
func digestFile(path string) (string, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer f.Close() //nolint:errcheck // read-only
	h := sha256.New()
	if _, err := io.Copy(h, f); err != nil {
		return "", err
	}
	return hex.EncodeToString(h.Sum(nil)), nil
}

// git runs git in the repository and returns its standard output.
func (g *Git) git(ctx context.Context, quiet bool, args ...string) ([]byte, error) {
	return g.Runner.Run(ctx, run.Command{Name: g.Git, Args: append([]string{"-C", g.Repo}, args...), Quiet: quiet})
}
