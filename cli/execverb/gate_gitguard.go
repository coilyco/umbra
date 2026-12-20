// The git-guard gate: refuse the git spellings that skip a hook or rewrite a
// remote. See docs/execverb-replacement.md.

package execverb

import (
	"fmt"
	"os"
	"slices"
	"strings"
)

const gateGitGuard = "git-guard"

func init() { gateRegistry[gateGitGuard] = buildGitGuard }

// gitGlobalValueOpts are the options before the verb whose value is the next token.
var gitGlobalValueOpts = []string{"-C", "-c", "--git-dir", "--work-tree", "--namespace", "--super-prefix", "--config-env", "--attr-source"}

// gitHookRunners are the verbs that run a repository hook, so --no-verify and a
// moved core.hooksPath both skip something on them.
var gitHookRunners = []string{"commit", "push", "merge", "rebase", "am", "cherry-pick", "revert", "pull"}

// gitPlumbing are the verbs that write a commit or move a ref with no hook run, so
// commit-tree plus update-ref is a commit that skips every hook.
var gitPlumbing = []string{"commit-tree", "update-ref", "fast-import"}

// gitLongValue and gitShortValue list the options of commit and push that take
// a value, so a value is never read as a flag.
var (
	gitLongValue = map[string][]string{
		"commit": {"--message", "--file", "--author", "--date", "--template", "--trailer",
			"--reuse-message", "--reedit-message", "--fixup", "--squash", "--cleanup", "--pathspec-from-file"},
		"push": {"--push-option", "--repo", "--receive-pack", "--exec"},
	}
	gitShortValue = map[string]string{"commit": "mFCct", "push": "o"}
)

var (
	gitConfigReads     = []string{"--get", "--get-all", "--get-regexp", "--get-urlmatch", "--list", "-l", "--unset", "--unset-all", "--show-origin", "--default"}
	gitConfigValueOpts = []string{"--file", "-f", "--blob", "--type", "--default"}
)

type gitGuard struct{ footer string }

// buildGitGuard reads the gate's one option. Every other key fails the build.
func buildGitGuard(gs GateSpec) (gateFunc, error) {
	if len(gs.Patterns) > 0 || len(gs.Allow) > 0 {
		return nil, fmt.Errorf("%s takes only `footer`, not pattern or allow", gateGitGuard)
	}
	var g gitGuard
	for key, values := range gs.Options {
		if key != "footer" || len(values) != 1 {
			return nil, fmt.Errorf("%s: unknown or repeated node %q (the one option is a single `footer`)", gateGitGuard, key)
		}
		g.footer = values[0]
	}
	return g.check, nil
}

// check refuses with "<reason> is denied (<footer>)", the wording the retired
// Python guard printed, so a caller's grep still finds it.
func (g gitGuard) check(argv []string) error {
	reason := judgeGit(argv, os.Environ(), 0)
	if reason == "" {
		return nil
	}
	if g.footer == "" {
		return fmt.Errorf("%s is denied", reason)
	}
	return fmt.Errorf("%s is denied (%s)", reason, g.footer)
}

// judgeGit is the reason a call is refused, or "": argv and environment first, then
// what only git can say (gate_gitguard_probe.go).
func judgeGit(argv, environ []string, depth int) string {
	if reason := gitRefusal(argv, environ); reason != "" {
		return reason
	}
	options, sub, args := splitGitVerb(argv)
	if sub == "" {
		return ""
	}
	ask := newGitAsk(options)
	if slices.Contains(gitHookRunners, sub) {
		if escaped := hooksPathEscape(ask); escaped != "" {
			return fmt.Sprintf("an effective core.hooksPath of '%s', outside the work tree", escaped)
		}
	}
	if sub == "push" {
		return forcingPushConfig(ask)
	}
	return aliasRefusal(ask, options, sub, args, environ, depth)
}

// splitGitVerb splits one call into the options before the verb, the verb
// ("" when there is none) and the verb's arguments.
func splitGitVerb(argv []string) (options []string, sub string, args []string) {
	i := 0
	for i < len(argv) && strings.HasPrefix(argv[i], "-") {
		if slices.Contains(gitGlobalValueOpts, argv[i]) {
			i += 2
		} else {
			i++
		}
	}
	i = min(i, len(argv))
	options = argv[:i]
	if i < len(argv) {
		return options, argv[i], argv[i+1:]
	}
	return options, "", nil
}

// gitRefusal is the reason a call is refused from its argv and environment
// alone, or "". The effective-hooksPath question needs git and is asked after.
func gitRefusal(argv, environ []string) string {
	if r := gitEnvRefusal(environ); r != "" {
		return r
	}
	options, sub, args := splitGitVerb(argv)
	if r := gitOptionRefusal(options); r != "" {
		return r
	}
	if sub == "" {
		return ""
	}
	if sub == "config" {
		if written := refusedConfigWrite(args); written != "" {
			return "a write to " + written
		}
	}
	if slices.Contains(gitPlumbing, sub) {
		return fmt.Sprintf("`%s`, which writes a commit or ref without running a hook,", sub)
	}
	if found := gitHit(sub, args); found != "" {
		return fmt.Sprintf("%s on `%s`", found, sub)
	}
	return ""
}

// gitEnvRefusal reads the GIT_CONFIG_* variables git folds into its config.
func gitEnvRefusal(environ []string) string {
	for _, kv := range environ {
		key, value, _ := strings.Cut(kv, "=")
		lower := strings.ToLower(value)
		if strings.HasPrefix(key, "GIT_CONFIG_") && strings.Contains(lower, "hookspath") {
			return key + " setting core.hooksPath"
		}
		// An alias can carry --no-verify past the verb scan.
		if key == "GIT_CONFIG_PARAMETERS" && strings.Contains(lower, "'alias.") {
			return key + " defining an alias"
		}
		if strings.HasPrefix(key, "GIT_CONFIG_KEY_") && strings.HasPrefix(lower, "alias.") {
			return key + " defining an alias"
		}
		if strings.HasPrefix(key, "GIT_CONFIG_KEY_") && isMirrorKey(value) {
			return key + " setting " + value
		}
	}
	return ""
}

// gitOptionRefusal reads `-c` and `--config-env` among the options before the verb.
func gitOptionRefusal(options []string) string {
	for i, opt := range options {
		if opt != "-c" && opt != "--config-env" && !strings.HasPrefix(opt, "--config-env=") {
			continue
		}
		span := 1
		if slices.Contains(gitGlobalValueOpts, opt) {
			span = 2
		}
		setting := strings.ToLower(strings.Join(options[i:min(i+span, len(options))], " "))
		if strings.Contains(setting, "hookspath") {
			return "core.hooksPath on the command line"
		}
		if strings.Contains(setting, "alias.") {
			return "an alias defined on the command line"
		}
		value := ""
		if slices.Contains(gitGlobalValueOpts, opt) {
			if i+1 < len(options) {
				value = options[i+1]
			}
		} else {
			_, value, _ = strings.Cut(opt, "=")
		}
		if isMirrorKey(value) {
			return "a mirror remote set on the command line"
		}
	}
	return ""
}

// isMirrorKey: remote.<name>.mirror makes every push to that remote a forced mirror.
func isMirrorKey(setting string) bool {
	key, _, _ := strings.Cut(setting, "=")
	key = strings.ToLower(key)
	return strings.HasPrefix(key, "remote.") && strings.HasSuffix(key, ".mirror")
}

// refusedConfigWrite names what a `git config` write would set that no seat may.
// A read or an unset passes, and so does a mirror set to a false value.
func refusedConfigWrite(args []string) string {
	for _, a := range args {
		if slices.Contains(gitConfigReads, a) {
			return ""
		}
	}
	positional := configPositionals(args)
	if len(positional) > 0 && positional[0] == "set" {
		positional = positional[1:]
	}
	if len(positional) < 2 {
		return ""
	}
	if strings.Contains(strings.ToLower(positional[0]), "hookspath") {
		return "core.hooksPath"
	}
	if isMirrorKey(positional[0]) && !slices.Contains([]string{"false", "no", "off", "0"}, strings.ToLower(positional[1])) {
		return positional[0]
	}
	if strings.HasPrefix(strings.ToLower(positional[0]), "alias.") {
		return positional[0]
	}
	if isPushKey(positional[0]) && riskyRefspec(positional[1]) != "" {
		return positional[0] + " as " + riskyRefspec(positional[1])
	}
	return ""
}

// isPushKey: remote.<name>.push is the refspec a bare `git push` sends.
func isPushKey(key string) bool {
	key = strings.ToLower(key)
	return strings.HasPrefix(key, "remote.") && strings.HasSuffix(key, ".push")
}

// configPositionals are a config call's operands, skipping the options that take a value.
func configPositionals(args []string) []string {
	var positional []string
	skip := false
	for _, a := range args {
		switch {
		case skip:
			skip = false
		case slices.Contains(gitConfigValueOpts, a):
			skip = true
		case !strings.HasPrefix(a, "-"):
			positional = append(positional, a)
		}
	}
	return positional
}

// abbreviates: git accepts any unambiguous prefix of a long option.
func abbreviates(name, full string, shortest int) bool {
	return len(name) >= shortest && strings.HasPrefix(full, name)
}

// gitHit is the first refused spelling among one verb's arguments, or "".
func gitHit(sub string, args []string) string {
	var operands []string
	done := false
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if done || arg == "-" || !strings.HasPrefix(arg, "-") {
			operands = append(operands, arg)
			continue
		}
		if arg == "--" {
			done = true
			continue
		}
		judge := gitBundleHit
		if strings.HasPrefix(arg, "--") {
			judge = gitLongHit
		}
		found, takesNext := judge(sub, arg)
		if found != "" {
			return found
		}
		if takesNext {
			i++
		}
	}
	if sub == "push" {
		return firstRiskyRefspec(operands)
	}
	return ""
}

// riskyRefspec names a refspec that forces a push (+) or deletes a remote ref (a
// leading colon), or "".
func riskyRefspec(refspec string) string {
	switch {
	case strings.HasPrefix(refspec, "+"):
		return "the forcing refspec " + refspec
	case strings.HasPrefix(refspec, ":"):
		return "the deleting refspec " + refspec
	}
	return ""
}

// firstRiskyRefspec is the first operand that forces or deletes.
func firstRiskyRefspec(operands []string) string {
	for _, o := range operands {
		if found := riskyRefspec(o); found != "" {
			return found
		}
	}
	return ""
}

// gitLongHit judges one long option, and says whether its value is the next token.
func gitLongHit(sub, arg string) (found string, takesNext bool) {
	name, _, hasValue := strings.Cut(arg, "=")
	switch {
	case slices.Contains(gitHookRunners, sub) && abbreviates(name, "--no-verify", len("--no-v")):
		return "--no-verify", false
	case sub == "push" && strings.HasPrefix(name, "--forc"):
		return name, false
	case sub == "push" && abbreviates(name, "--mirror", len("--m")):
		return "--mirror", false
	case sub == "push" && abbreviates(name, "--delete", len("--de")):
		return "--delete", false
	case sub == "push" && abbreviates(name, "--prune", len("--pru")):
		return "--prune", false
	}
	return "", !hasValue && slices.Contains(gitLongValue[sub], name)
}

// gitBundleHit judges one short-option bundle. A value-taking letter ends the
// scan, and is the bundle's last letter when its value is the next token.
func gitBundleHit(sub, arg string) (found string, takesNext bool) {
	for pos, char := range arg[1:] {
		switch {
		case sub == "commit" && char == 'n':
			return "-n", false
		case sub == "push" && char == 'f':
			return "-f", false
		case sub == "push" && char == 'd':
			return "-d", false
		case strings.ContainsRune(gitShortValue[sub], char):
			return "", pos == len(arg)-2
		}
	}
	return "", false
}
