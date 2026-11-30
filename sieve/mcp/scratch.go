package mcp

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"time"

	"sieve/ident"
	"sieve/logger"
)

// scratchSpace is where answer runs make files: root/{container}/{run}/, one
// directory per run, so two runs on one container never share or wipe each
// other's files. root is shared by every Sieve instance on the machine (it
// lives under os.TempDir()), so nothing here removes a directory it cannot
// prove is its own or stale.
type scratchSpace struct {
	root string
}

// newScratchSpace is the scratch space under os.TempDir()/sieve.
func newScratchSpace() scratchSpace {
	return scratchSpace{root: filepath.Join(os.TempDir(), "sieve")}
}

// create makes a new, empty run directory for container, mode 0700, and returns
// its path with every symlink resolved, so the CLI's --add-dir, its Write rule
// and os.OpenRoot all name the same real path. root and root/{container} are
// refused when they exist as symlinks, since the temp directory is shared.
func (sp scratchSpace) create(container string) (string, error) {
	if container == "" || filepath.Base(container) != container || container == "." || container == ".." {
		return "", fmt.Errorf("scratch: %q is not a container id", container)
	}
	parent := sp.root
	for _, dir := range []string{parent, filepath.Join(parent, container)} {
		if err := sp.ensureDir(dir); err != nil {
			return "", err
		}
	}
	dir := filepath.Join(parent, container, ident.New())
	if err := os.Mkdir(dir, 0o700); err != nil {
		return "", fmt.Errorf("scratch: %w", err)
	}
	real, err := filepath.EvalSymlinks(dir)
	if err != nil {
		_ = os.Remove(dir)
		return "", fmt.Errorf("scratch: %w", err)
	}
	return real, nil
}

// ensureDir makes dir (mode 0700) unless it is already a real directory, and
// refuses it when it is a symlink or anything else.
func (sp scratchSpace) ensureDir(dir string) error {
	info, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		if err := os.Mkdir(dir, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
			return fmt.Errorf("scratch: %w", err)
		}
		info, err = os.Lstat(dir)
	}
	if err != nil {
		return fmt.Errorf("scratch: %w", err)
	}
	if !info.IsDir() || info.Mode()&os.ModeSymlink != 0 {
		return fmt.Errorf("scratch: %s is not a plain directory", dir)
	}
	return nil
}

// remove deletes the run directory dir and everything in it, then its container
// directory when that is left empty. An empty dir removes nothing.
func (sp scratchSpace) remove(dir string) {
	if dir == "" {
		return
	}
	if err := os.RemoveAll(dir); err != nil {
		logger.Warn("sieve mcp: could not remove a run's scratch directory", "dir", dir, "err", err)
	}
	_ = os.Remove(filepath.Dir(dir)) // fails, harmlessly, while another run still holds one
}

// sweep removes every run directory under root last modified before olderThan
// ago, and each container directory it leaves empty: what a crashed run left
// behind. A younger run directory may belong to a live run of this or another
// Sieve instance, and is kept.
func (sp scratchSpace) sweep(olderThan time.Duration) {
	containers, err := os.ReadDir(sp.root)
	if err != nil {
		return
	}
	cutoff := time.Now().Add(-olderThan)
	for _, c := range containers {
		if !c.IsDir() {
			continue
		}
		cdir := filepath.Join(sp.root, c.Name())
		runs, err := os.ReadDir(cdir)
		if err != nil {
			continue
		}
		for _, r := range runs {
			info, err := r.Info()
			if err != nil || !r.IsDir() || info.ModTime().After(cutoff) {
				continue
			}
			if err := os.RemoveAll(filepath.Join(cdir, r.Name())); err != nil {
				logger.Warn("sieve mcp: could not sweep a stale scratch directory", "dir", filepath.Join(cdir, r.Name()), "err", err)
			}
		}
		_ = os.Remove(cdir)
	}
}
