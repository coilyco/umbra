// The paths-within gate: refuse a call whose path operands leave a set of roots
// that is only known at run time. See docs/execverb-paths-within.md.

package execverb

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/coilyco/umbra/internal/homedir"
)

const gatePathsWithin = "paths-within"

func init() { gateRegistry[gatePathsWithin] = buildPathsWithin }

// Operand grammars a paths-within gate can read. Each names a tool's argv shape,
// not a tool, so `rm` and `unlink`-like wraps share one.
const (
	operandsPositional = "positional"            // every non-flag word, `--` aware
	operandsWithTarget = "positional-and-target" // positional, plus mv's -t/--target-directory value
	operandsFind       = "find"                  // start paths and output files, only when a write predicate is present
	operandsChmod      = "chmod"                 // every file word after the mode word, or all of them under --reference
)

// findWrites are the predicates that remove, rewrite or run something. A find
// without one only reads, so the gate lets it pass anywhere.
var findWrites = map[string]bool{
	"-delete": true, "-exec": true, "-execdir": true, "-ok": true, "-okdir": true,
	"-fprint": true, "-fprint0": true, "-fprintf": true, "-fls": true,
}

const operandKinds = operandsPositional + ", " + operandsWithTarget + ", " + operandsFind + " or " + operandsChmod

type pathsWithin struct {
	operands  string
	rootEnv   []string
	parentEnv []string
	fixed     []string
	reason    string
	execAllow []string   // the commands a find -exec may run; nil leaves -exec unchecked
	protect   [][]string // path component runs no operand may name or sit under

	grantsFile    string // role grants for single files outside the roots; "" grants nothing
	grantsRoleEnv string // the variable naming the role a grant is held against
}

// buildPathsWithin reads the gate's options. Every misconfiguration fails the
// build: a gate that can never fire is worse than one that is absent.
func buildPathsWithin(gs GateSpec) (gateFunc, error) {
	if len(gs.Patterns) > 0 || len(gs.Allow) > 0 {
		return nil, fmt.Errorf("%s takes `operands`, `root`, `root-env`, `root-parent-env` and `reason`, not pattern or allow", gatePathsWithin)
	}
	g, err := pathsWithinOptions(gs.Options)
	if err != nil {
		return nil, err
	}
	switch g.operands {
	case operandsPositional, operandsWithTarget, operandsFind, operandsChmod:
	case "":
		return nil, fmt.Errorf("%s needs `operands` (%s)", gatePathsWithin, operandKinds)
	default:
		return nil, fmt.Errorf("%s: operands %q is not one of %s", gatePathsWithin, g.operands, operandKinds)
	}
	if len(g.execAllow) > 0 && g.operands != operandsFind {
		return nil, fmt.Errorf("%s: exec-allow belongs to operands %q", gatePathsWithin, operandsFind)
	}
	if err := g.checkGrants(); err != nil {
		return nil, err
	}
	if len(g.rootEnv)+len(g.parentEnv) == 0 {
		return nil, fmt.Errorf("%s needs `root-env` or `root-parent-env`: with neither, nothing could switch the gate on", gatePathsWithin)
	}
	return g.check, nil
}

// checkGrants fails the build for grants that could never apply: the two options
// go together, the file is absolute or under ~, and only rm and mv readings fit.
func (g pathsWithin) checkGrants() error {
	if g.grantsFile == "" && g.grantsRoleEnv == "" {
		return nil
	}
	switch {
	case g.grantsFile == "" || g.grantsRoleEnv == "":
		return fmt.Errorf("%s: `grants-file` and `grants-role-env` go together", gatePathsWithin)
	case !filepath.IsAbs(g.grantsFile) && !strings.HasPrefix(g.grantsFile, "~/"):
		return fmt.Errorf("%s: grants-file %q must be absolute or start with ~/", gatePathsWithin, g.grantsFile)
	case g.operands != operandsPositional && g.operands != operandsWithTarget:
		return fmt.Errorf("%s: grants belong to operands %q or %q", gatePathsWithin, operandsPositional, operandsWithTarget)
	}
	return nil
}

func pathsWithinOptions(options map[string][]string) (pathsWithin, error) {
	var g pathsWithin
	for key, values := range options {
		switch key {
		case "operands", "reason":
			if len(values) != 1 {
				return g, fmt.Errorf("%s: %q expects exactly one value, got %d", gatePathsWithin, key, len(values))
			}
			if key == "operands" {
				g.operands = values[0]
			} else {
				g.reason = values[0]
			}
		case "root-env":
			g.rootEnv = values
		case "root-parent-env":
			g.parentEnv = values
		case "root":
			g.fixed = values
		case "exec-allow":
			g.execAllow = values
		default:
			if err := g.setLaterOption(key, values); err != nil {
				return g, err
			}
		}
	}
	return g, nil
}

// check refuses the first operand outside the roots, and is inert while every
// named variable is empty (a shared PATH serves callers that never set them).
func (g pathsWithin) check(argv []string) error {
	roots, active := g.roots()
	if !active {
		return nil
	}
	if msg := g.argvRefusal(argv); msg != "" {
		if g.reason != "" {
			msg += ": " + g.reason
		}
		return fmt.Errorf("%s", msg)
	}
	followed := g.followed(argv)
	for _, operand := range g.operandsOf(argv) {
		resolved := resolveLeaf(operand)
		if followed[operand] {
			resolved = realpathLoose(operand)
		}
		if (len(roots) == 0 || !withinAny(resolved, roots)) && !g.grantAdmits(argv, operand, resolved) {
			return g.refuse(fmt.Sprintf("%q is outside the directories this call may touch", operand))
		}
		if run := g.protectedRun(resolved); run != "" {
			return g.refuse(fmt.Sprintf("%q is %s, a protected path", operand, run))
		}
		if run := g.recursiveRefusal(argv, resolved); run != "" {
			return g.refuse(fmt.Sprintf("%q holds %s, a protected path, and a recursive call reaches it", operand, run))
		}
	}
	return nil
}

// refuse is the policy refusal, with the guardfile's reason appended.
func (g pathsWithin) refuse(msg string) error {
	if g.reason != "" {
		msg += ": " + g.reason
	}
	return fmt.Errorf("%s", msg)
}

// argvRefusal names why a call cannot be checked from its words, or is "".
func (g pathsWithin) argvRefusal(argv []string) string {
	if msg := g.findRefusal(argv); msg != "" {
		return msg
	}
	return g.chmodRefusal(argv)
}

// findRefusal names why a find cannot be checked, or is "" when it can.
func (g pathsWithin) findRefusal(argv []string) string {
	if g.operands != operandsFind {
		return ""
	}
	if findHidesStartPoints(argv) {
		return "-files0-from takes the start points from a file, so they cannot be checked"
	}
	if findFollowsLinks(argv) {
		return "-L and -follow traverse links below the start points, so a writing find cannot be checked"
	}
	if cmd, bad := g.disallowedExec(argv); bad {
		return fmt.Sprintf("find -exec may not run %q, only %s", cmd, strings.Join(g.execAllow, ", "))
	}
	return ""
}

// roots resolves the allowed directories at call time. `/` and the home
// directory are dropped, so a wrongly set variable cannot mean "anywhere".
func (g pathsWithin) roots() (roots []string, active bool) {
	found, active := g.envRoots()
	if !active {
		return nil, false
	}
	uid := strconv.Itoa(os.Getuid())
	for _, r := range g.fixed {
		r = strings.ReplaceAll(r, "{uid}", uid)
		if info, err := os.Stat(r); err == nil && info.IsDir() {
			found = append(found, realpathLoose(r))
		}
	}
	home, _ := homedir.Dir()
	if home != "" {
		home = realpathLoose(home)
	}
	for _, r := range found {
		if r != string(filepath.Separator) && r != home {
			roots = append(roots, r)
		}
	}
	return roots, true
}

// envRoots reads the two environment-driven root sources.
func (g pathsWithin) envRoots() (found []string, active bool) {
	for _, name := range g.parentEnv {
		if v := os.Getenv(name); v != "" {
			active = true
			found = append(found, filepath.Dir(realpathLoose(v)))
		}
	}
	for _, name := range g.rootEnv {
		if v := os.Getenv(name); v != "" {
			active = true
			for _, r := range filepath.SplitList(v) {
				if r != "" {
					found = append(found, realpathLoose(r))
				}
			}
		}
	}
	return found, active
}

func (g pathsWithin) operandsOf(argv []string) []string {
	switch g.operands {
	case operandsFind:
		return findOperands(argv)
	case operandsWithTarget:
		return positionalOperands(argv, true)
	case operandsChmod:
		return scanChmod(argv).files
	}
	return positionalOperands(argv, false)
}

// positionalOperands is every word that is not a flag, plus mv's target value
// when target is set. Spellings are in docs/execverb-paths-within.md.
func positionalOperands(argv []string, target bool) []string {
	paths, _ := scanOperands(argv, target)
	return paths
}

// scanOperands also names mv's destination: the -t value when there is one, else
// the last word after at least one source. It is empty when target is unset.
func scanOperands(argv []string, target bool) (paths []string, dest string) {
	var words []string
	flagsDone := false
	for i := 0; i < len(argv); i++ {
		arg := argv[i]
		switch {
		case flagsDone || arg == "-" || !strings.HasPrefix(arg, "-"):
			paths = append(paths, arg)
			words = append(words, arg)
		case arg == "--":
			flagsDone = true
		case target:
			var path string
			path, i = mvFlagValue(argv, i)
			if path != "" {
				paths = append(paths, path)
				dest = path
			}
		}
	}
	if target && dest == "" && len(words) > 1 {
		dest = words[len(words)-1]
	}
	return paths, dest
}

// mvFlagValue reads the flag at argv[i] and returns the path it carries, if
// any, with the index of the last word it consumed.
func mvFlagValue(argv []string, i int) (path string, last int) {
	if strings.HasPrefix(argv[i], "--") {
		return mvLongFlag(argv, i)
	}
	return mvShortFlags(argv, i)
}

func mvLongFlag(argv []string, i int) (path string, last int) {
	name, value, hasValue := strings.Cut(argv[i][2:], "=")
	isTarget := name != "" && isPrefixOf(name, "target-directory")
	isSuffix := len(name) >= 2 && isPrefixOf(name, "suffix")
	if !isTarget && !isSuffix {
		return "", i
	}
	if !hasValue && i+1 < len(argv) {
		i++
		value = argv[i]
	}
	if isTarget {
		return value, i
	}
	return "", i
}

// mvShortFlags walks a cluster such as -vtDIR: the first t or S takes the
// rest of the word, or the next word, as its value.
func mvShortFlags(argv []string, i int) (path string, last int) {
	arg := argv[i]
	for j := 1; j < len(arg); j++ {
		if arg[j] != 't' && arg[j] != 'S' {
			continue
		}
		value := arg[j+1:]
		if value == "" && i+1 < len(argv) {
			i++
			value = argv[i]
		}
		if arg[j] == 't' {
			return value, i
		}
		return "", i
	}
	return "", i
}

func isPrefixOf(prefix, word string) bool { return strings.HasPrefix(word, prefix) }

// findOperands is empty for a find that only reads, else its start paths and
// the files an -fprint predicate names.
func findOperands(argv []string) []string {
	if !slices.ContainsFunc(argv, func(a string) bool { return findWrites[a] }) {
		return nil
	}
	i := skipFindOptions(argv)
	var paths []string
	for ; i < len(argv); i++ {
		a := argv[i]
		if strings.HasPrefix(a, "-") || a == "(" || a == "!" || a == ")" || a == "," {
			break
		}
		paths = append(paths, a)
	}
	if len(paths) == 0 {
		paths = []string{"."}
	}
	for j := 0; j < len(argv)-1; j++ {
		switch argv[j] {
		case "-fprint", "-fprint0", "-fprintf", "-fls":
			paths = append(paths, argv[j+1])
		}
	}
	return paths
}

// execPredicates run a command named by the word after them.
var execPredicates = map[string]bool{"-exec": true, "-execdir": true, "-ok": true, "-okdir": true}

// disallowedExec returns the first -exec family command that is not a bare word on
// the allow list. A path is refused, since only a bare word is the tool named.
func (g pathsWithin) disallowedExec(argv []string) (string, bool) {
	if g.operands != operandsFind || len(g.execAllow) == 0 {
		return "", false
	}
	for i, a := range argv {
		if !execPredicates[a] {
			continue
		}
		cmd := ""
		if i+1 < len(argv) {
			cmd = argv[i+1]
		}
		if !slices.Contains(g.execAllow, cmd) {
			return cmd, true
		}
	}
	return "", false
}

// followed names the operands reached through a final symlink: mv's directory
// destination, find's -H start points and -fprint files. The rest keep their leaf.
func (g pathsWithin) followed(argv []string) map[string]bool {
	out := map[string]bool{}
	switch g.operands {
	case operandsWithTarget:
		if _, dest := scanOperands(argv, true); dest != "" {
			if info, err := os.Stat(absUncleaned(dest)); err == nil && info.IsDir() { //nolint:gosec // tests the type only
				out[dest] = true
			}
		}
	case operandsChmod:
		for _, p := range scanChmod(argv).files {
			out[p] = true
		}
	case operandsFind:
		end := skipFindOptions(argv)
		if slices.Contains(argv[:end], "-H") {
			for _, p := range findOperands(argv) {
				out[p] = true
			}
		}
		for j := 0; j < len(argv)-1; j++ {
			switch argv[j] {
			case "-fprint", "-fprint0", "-fprintf", "-fls":
				out[argv[j+1]] = true
			}
		}
	}
	return out
}

// findFollowsLinks is true for a writing find that traverses links below its start
// points, which a check of the start points cannot cover.
func findFollowsLinks(argv []string) bool {
	if !slices.ContainsFunc(argv, func(a string) bool { return findWrites[a] }) {
		return false
	}
	return slices.Contains(argv[:skipFindOptions(argv)], "-L") || slices.Contains(argv, "-follow")
}

// findHidesStartPoints is true for a find that writes and reads its start
// points from a file, which argv cannot show.
func findHidesStartPoints(argv []string) bool {
	return slices.Contains(argv, "-files0-from") &&
		slices.ContainsFunc(argv, func(a string) bool { return findWrites[a] })
}

// skipFindOptions returns the index of the first word after find's leading
// -H, -L, -P, -D <debug> and -O<level> options.
func skipFindOptions(argv []string) int {
	i := 0
	for i < len(argv) {
		switch a := argv[i]; {
		case a == "-D":
			i += 2
		case a == "-H" || a == "-L" || a == "-P" || strings.HasPrefix(a, "-O"):
			i++
		default:
			return i
		}
	}
	return i
}

// resolveLeaf follows the parent's symlinks and leaves the leaf alone, since
// rm and mv act on a link, not its target.
func resolveLeaf(path string) string {
	full := absUncleaned(path)
	slash := strings.LastIndexAny(full, "/"+string(filepath.Separator))
	leaf := full[slash+1:]
	if leaf == "" || leaf == "." || leaf == ".." {
		return realpathLoose(full)
	}
	return filepath.Join(realpathLoose(full[:slash+1]), leaf)
}

// absUncleaned makes a path absolute without filepath.Abs, which collapses
// `link/..` as text and so names a different file than the kernel would reach.
func absUncleaned(path string) string {
	if filepath.IsAbs(path) {
		return path
	}
	wd, err := os.Getwd()
	if err != nil {
		return path
	}
	return wd + string(filepath.Separator) + path
}

// realpathLoose follows each symlink before any `..` after it, and appends the
// parts that do not exist yet, since a call may be about to create them.
func realpathLoose(path string) string {
	full := absUncleaned(path)
	volume := filepath.VolumeName(full)
	resolved := volume + string(filepath.Separator)
	for _, part := range strings.Split(filepath.ToSlash(full[len(volume):]), "/") {
		switch part {
		case "", ".":
		case "..":
			// resolved holds no symlink, so its textual parent is its real one.
			resolved = filepath.Dir(resolved)
		default:
			resolved = filepath.Join(resolved, part)
			if target, err := filepath.EvalSymlinks(resolved); err == nil {
				resolved = target
			}
		}
	}
	return resolved
}

func withinAny(path string, roots []string) bool {
	for _, root := range roots {
		if path == root || strings.HasPrefix(path, root+string(filepath.Separator)) {
			return true
		}
	}
	return false
}
