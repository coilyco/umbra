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

// findValuePredicates take the next word as a value, so a "-delete" there is a
// value and not the action.
var findValuePredicates = map[string]bool{
	"-name": true, "-iname": true, "-path": true, "-ipath": true, "-wholename": true, "-iwholename": true,
	"-regex": true, "-iregex": true, "-lname": true, "-ilname": true, "-type": true, "-xtype": true,
	"-user": true, "-group": true, "-perm": true, "-size": true, "-newer": true, "-links": true,
	"-mtime": true, "-atime": true, "-ctime": true, "-mmin": true, "-amin": true, "-cmin": true,
	"-maxdepth": true, "-mindepth": true, "-inum": true, "-samefile": true, "-uid": true, "-gid": true,
}

// protectedFindArgs puts `-not -ipath` tests for every protected run ahead of each
// -delete, so a find from above a repository skips what the gate cannot see.
func protectedFindArgs(g Grant, args []string) []string {
	skip := protectedFindSkips(g)
	if len(skip) == 0 {
		return args
	}
	var out []string
	for i := 0; i < len(args); i++ {
		n := findWordSpan(args, i)
		if args[i] == "-delete" {
			out = append(out, skip...)
		}
		out = append(out, args[i:i+n]...)
		i += n - 1
	}
	return out
}

// protectedFindSkips is the exclusion tests for a find grant's protected runs.
func protectedFindSkips(g Grant) []string {
	var skip []string
	for _, gs := range g.Gates {
		if gs.Name != gatePathsWithin {
			continue
		}
		pw, err := pathsWithinOptions(gs.Options)
		if err != nil || pw.operands != operandsFind {
			continue
		}
		for _, run := range pw.protect {
			joined := "*" + strings.Join(run, "/")
			skip = append(skip, "-not", "-ipath", joined, "-not", "-ipath", joined+"/*")
		}
	}
	return skip
}

// findWordSpan is how many words from i belong together: an -exec through its
// terminator, a value predicate with its value, otherwise one.
func findWordSpan(args []string, i int) int {
	switch {
	case execPredicates[args[i]]:
		j := i + 1
		for j < len(args) && args[j] != ";" && args[j] != "+" {
			j++
		}
		return min(j+1, len(args)) - i
	case findValuePredicates[args[i]]:
		return min(i+2, len(args)) - i
	}
	return 1
}
