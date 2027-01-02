// Package scope resolves cwd to its git toplevel for an audit record's
// RepoRoot. Forensic-only: outside a repo it yields "" and a nil error, and a
// root that could not be resolved yields "" and an error.
package scope

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
)

// RepoRoot returns the git toplevel of cwd, "" outside a repo or when the root
// could not be resolved. Callers that must tell those apart use ResolveRepoRoot.
func RepoRoot(cwd string) string {
	root, _ := ResolveRepoRoot(cwd)
	return root
}

// ResolveRepoRoot is RepoRoot with an error when the root is unknown, so that
// outside a repo (nil error) differs from unresolvable (COI-1315). No `git`.
func ResolveRepoRoot(cwd string) (string, error) {
	if cwd == "" {
		return "", errors.New("no working directory to resolve")
	}
	dir, err := filepath.Abs(cwd)
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(dir); err == nil {
		dir = resolved
	}
	for {
		// A linked worktree and a submodule carry `.git` as a file rather than
		// a directory, and both make this directory a toplevel.
		_, err := os.Lstat(filepath.Join(dir, ".git"))
		if err == nil {
			return dir, nil
		}
		if !errors.Is(err, fs.ErrNotExist) {
			return "", err
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return "", nil
		}
		dir = parent
	}
}

// CWD returns the current working directory or empty on error. A caller that
// must report the error reads os.Getwd itself.
func CWD() string {
	wd, err := os.Getwd()
	if err != nil {
		return ""
	}
	return wd
}
