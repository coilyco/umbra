// The chmod operand grammar of paths-within: the files, not the mode word.

package execverb

import (
	"fmt"
	"io/fs"
	"path/filepath"
	"strings"
)

// chmodWalkLimit bounds the entries a recursive chmod is searched for a protected
// run. A tree past it is refused, since an unfinished search proves nothing.
var chmodWalkLimit = 200000

type chmodCall struct {
	files     []string
	recursive bool
	follows   bool // -L: links below an operand are traversed
}

// scanChmod reads chmod's argv. The first word that is not an option is the mode,
// even one that starts with "-" such as -x, unless --reference stands in for it.
func scanChmod(argv []string) chmodCall {
	var c chmodCall
	modeSeen := chmodUsesReference(argv)
	done := false
	for i := 0; i < len(argv); i++ {
		w := argv[i]
		switch {
		case done:
		case w == "--":
			done = true
			continue
		case strings.HasPrefix(w, "--"):
			name, _, hasValue := strings.Cut(w[2:], "=")
			c.recursive = c.recursive || longFlagIs(name, "recursive")
			if longFlagIs(name, "reference") && !hasValue {
				i++
			}
			continue
		case isChmodShortFlags(w):
			c.recursive = c.recursive || strings.Contains(w, "R")
			c.follows = c.follows || strings.Contains(w, "L")
			continue
		}
		if !modeSeen {
			modeSeen = true
			continue
		}
		c.files = append(c.files, w)
	}
	return c
}

// longFlagIs reports whether a getopt spelling names the flag: unique prefixes
// count, and three letters keep "rec" and "ref" apart from the ambiguous "re".
func longFlagIs(name, full string) bool {
	return len(name) >= 3 && strings.HasPrefix(full, name)
}

func chmodUsesReference(argv []string) bool {
	for _, w := range argv {
		if w == "--" {
			return false
		}
		if name, _, _ := strings.Cut(strings.TrimPrefix(w, "--"), "="); strings.HasPrefix(w, "--") && longFlagIs(name, "reference") {
			return true
		}
	}
	return false
}

// isChmodShortFlags is a bundle made only of chmod's own letters. "-x" is a mode.
func isChmodShortFlags(w string) bool {
	if len(w) < 2 || w[0] != '-' || w[1] == '-' {
		return false
	}
	return strings.Trim(w[1:], "cfvRHLP") == ""
}

// chmodRefusal names why a recursive chmod cannot be checked, or is "".
func (g pathsWithin) chmodRefusal(argv []string) string {
	if g.operands != operandsChmod {
		return ""
	}
	if c := scanChmod(argv); c.recursive && c.follows {
		return "-R with -L traverses links below the operands, so it cannot be checked"
	}
	return ""
}

// recursiveRefusal is the protected run a recursive chmod would reach below an
// operand, which no argv word names. It is "" for any other call.
func (g pathsWithin) recursiveRefusal(argv []string, resolved string) string {
	if g.operands != operandsChmod || len(g.protect) == 0 || !scanChmod(argv).recursive {
		return ""
	}
	seen, hit := 0, ""
	//nolint:gosec // reads names below an operand the roots check already passed
	_ = filepath.WalkDir(resolved, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return fs.SkipDir // only a directory that cannot be read lands here
		}
		if !d.IsDir() {
			return nil
		}
		if seen++; seen > chmodWalkLimit {
			hit = fmt.Sprintf("a tree of over %d directories", chmodWalkLimit)
			return fs.SkipAll
		}
		if run := g.endsInProtectedRun(p); run != "" {
			hit = run
			return fs.SkipAll
		}
		return nil
	})
	return hit
}

// endsInProtectedRun is the run a path names in full as its last components.
func (g pathsWithin) endsInProtectedRun(p string) string {
	comps := strings.Split(strings.Trim(p, string(filepath.Separator)), string(filepath.Separator))
	for _, run := range g.protect {
		if len(comps) >= len(run) && sameComponents(comps[len(comps)-len(run):], run) {
			return strings.Join(run, "/")
		}
	}
	return ""
}
