// The protect option of paths-within: a path run no operand may name or sit under.

package execverb

import (
	"fmt"
	"path/filepath"
	"strings"
)

// parseProtect reads each `protect` value as a run of path components such as
// ".git/hooks". A component of "", "." or ".." could never match a resolved path.
func parseProtect(values []string) ([][]string, error) {
	var out [][]string
	for _, v := range values {
		parts := strings.Split(v, "/")
		for _, p := range parts {
			if p == "" || p == "." || p == ".." {
				return nil, fmt.Errorf("%s: protect %q must be relative components like .git/hooks", gatePathsWithin, v)
			}
		}
		out = append(out, parts)
	}
	return out, nil
}

// protectedRun is the run a resolved path names or sits under, else "". An operand
// ending partway into a run (".git" of ".git/hooks") is hit too: it takes the rest.
func (g pathsWithin) protectedRun(resolved string) string {
	comps := strings.Split(strings.Trim(resolved, string(filepath.Separator)), string(filepath.Separator))
	for _, run := range g.protect {
		for i := range comps {
			k := min(len(run), len(comps)-i)
			if (k == len(run) || i+k == len(comps)) && sameComponents(comps[i:i+k], run[:k]) {
				return strings.Join(run, "/")
			}
		}
	}
	return ""
}

// sameComponents compares ignoring case, so a case-insensitive volume cannot
// reach a protected path through a different spelling.
func sameComponents(a, b []string) bool {
	for i := range a {
		if !strings.EqualFold(a[i], b[i]) {
			return false
		}
	}
	return true
}
