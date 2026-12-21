// Role grants for the paths-within gate: one named file outside the roots, held
// by one role until a UTC time. See docs/execverb-paths-within.md.

package execverb

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/coilyco/umbra/internal/homedir"
)

const grantTimeLayout = "2006-01-02T15:04Z"

// grantPlainFlags are the flags a granted call may carry. A grant names one file,
// and -r, -t or --backup reach past it.
var grantPlainFlags = map[string]map[string]bool{
	operandsPositional: {"-f": true, "-v": true, "--force": true, "--verbose": true},
	operandsWithTarget: {"-f": true, "-v": true, "-n": true, "--force": true, "--verbose": true, "--no-clobber": true},
}

// grantAdmits reports whether a role grant covers one operand outside the roots.
// The rules are under grants-file in docs/execverb-paths-within.md.
func (g pathsWithin) grantAdmits(argv []string, operand, resolved string) bool {
	if g.grantsFile == "" {
		return false
	}
	use := grantUses(g.operands, argv)[operand]
	if use == "" {
		return false
	}
	if info, err := os.Stat(absUncleaned(operand)); err == nil && info.IsDir() { //nolint:gosec // tests the type only
		return false
	}
	return g.grants()[grantKey{use, resolved}]
}

type grantKey struct{ use, path string }

// grantUses names the grant each operand of a plain call needs, or nothing when the
// call is not plain: rm deletes each operand, mv deletes its source and writes its name.
func grantUses(operands string, argv []string) map[string]string {
	words, plain := plainWords(grantPlainFlags[operands], argv)
	if !plain {
		return nil
	}
	uses := map[string]string{}
	switch operands {
	case operandsPositional:
		for _, w := range words {
			uses[w] = "delete"
		}
	case operandsWithTarget:
		if len(words) != 2 || !isRegularFile(words[0]) {
			return nil
		}
		uses[words[0]], uses[words[1]] = "delete", "write"
	}
	return uses
}

// plainWords is the non-flag words of argv, and false when a flag is not in plain.
func plainWords(plain map[string]bool, argv []string) (words []string, ok bool) {
	flagsDone := false
	for _, arg := range argv {
		switch {
		case flagsDone || arg == "-" || !strings.HasPrefix(arg, "-"):
			words = append(words, arg)
		case arg == "--":
			flagsDone = true
		case !plain[arg]:
			return nil, false
		}
	}
	return words, true
}

// isRegularFile is false for a link, which mv would move rather than its target.
func isRegularFile(path string) bool {
	info, err := os.Lstat(absUncleaned(path)) //nolint:gosec // tests the type only
	return err == nil && info.Mode().IsRegular()
}

// grants reads the grant file now, for this role. An unreadable file, an empty
// role, a line that does not parse and an ended grant each grant nothing.
func (g pathsWithin) grants() map[grantKey]bool {
	out := map[grantKey]bool{}
	role := os.Getenv(g.grantsRoleEnv)
	path := g.grantsFile
	if rest, ok := strings.CutPrefix(path, "~/"); ok {
		home, err := homedir.Dir()
		if err != nil {
			return out
		}
		path = filepath.Join(home, rest)
	}
	data, err := os.ReadFile(path) //nolint:gosec // the guardfile names this file
	if err != nil || role == "" {
		return out
	}
	now := time.Now().UTC()
	for _, line := range strings.Split(string(data), "\n") {
		use, rest := cutWord(strings.TrimSpace(line))
		who, rest := cutWord(rest)
		until, file := cutWord(rest)
		end, err := time.Parse(grantTimeLayout, until)
		if (use != "write" && use != "delete") || who != role || err != nil || !now.Before(end) || !filepath.IsAbs(file) {
			continue
		}
		out[grantKey{use, resolveLeaf(file)}] = true
	}
	return out
}

// cutWord splits off the first whitespace-delimited word. The rest keeps its
// inner spacing, since the last field of a grant line is a path.
func cutWord(s string) (word, rest string) {
	i := strings.IndexAny(s, " \t")
	if i < 0 {
		return s, ""
	}
	return s[:i], strings.TrimSpace(s[i:])
}

// setLaterOption reads `protect` and the grant options into g, and fails any other key.
func (g *pathsWithin) setLaterOption(key string, values []string) (err error) {
	if key == "protect" {
		g.protect, err = parseProtect(values)
		return err
	}
	if key != "grants-file" && key != "grants-role-env" {
		return fmt.Errorf("%s: unknown node %q", gatePathsWithin, key)
	}
	if len(values) != 1 || values[0] == "" {
		return fmt.Errorf("%s: %q expects exactly one value", gatePathsWithin, key)
	}
	if key == "grants-file" {
		g.grantsFile = values[0]
	} else {
		g.grantsRoleEnv = values[0]
	}
	return nil
}
