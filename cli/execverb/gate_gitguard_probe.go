// The git-guard questions only git can answer: the config it ends up with and
// the alias a verb names. See docs/execverb-replacement.md.

package execverb

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"time"
)

// gitProbeTimeout bounds each question put to git itself.
const gitProbeTimeout = 10 * time.Second

// gitAliasDepth is how many aliases deep an expansion is followed before refusing.
const gitAliasDepth = 4

// gitBuiltins are verbs git runs before it reads an alias, so a seat's usual
// verbs cost no probe. A verb outside the list is only asked about.
var gitBuiltins = []string{"add", "am", "bisect", "blame", "branch", "checkout", "cherry-pick", "clean",
	"clone", "commit", "config", "describe", "diff", "fetch", "grep", "init", "log", "ls-files", "ls-remote",
	"merge", "mv", "pull", "push", "rebase", "remote", "reset", "restore", "revert", "rev-parse", "rm",
	"show", "stash", "status", "submodule", "switch", "tag", "worktree"}

// gitAsk puts one question to the git this replacement fronts, with the caller's
// options (-C, -c) in front, and returns its trimmed answer ("" when it fails).
type gitAsk func(argv ...string) string

func newGitAsk(options []string) gitAsk {
	bin, env, err := Occluded("git")
	if err != nil {
		return func(...string) string { return "" }
	}
	environ := append(os.Environ(), env...)
	return func(argv ...string) string {
		ctx, cancel := context.WithTimeout(context.Background(), gitProbeTimeout)
		defer cancel()
		cmd := exec.CommandContext(ctx, bin, append(append([]string{}, options...), argv...)...) //nolint:gosec // bin is the resolved git this replacement fronts
		cmd.Env = environ
		out, err := cmd.Output()
		if err != nil {
			return ""
		}
		return strings.TrimSpace(string(out))
	}
}

// hooksPathEscape is the effective core.hooksPath when it leaves the work tree,
// else "". It asks git itself, so every config source counts (execverb-replacement.md).
func hooksPathEscape(ask gitAsk) string {
	value := ask("config", "--type=path", "--get", "core.hooksPath")
	if value == "" {
		return ""
	}
	top := ask("rev-parse", "--show-toplevel")
	if top == "" {
		return ""
	}
	top = realpathLoose(top)
	where := value
	if !filepath.IsAbs(where) {
		where = filepath.Join(top, where)
	}
	if withinAny(realpathLoose(where), []string{top}) {
		return ""
	}
	return value
}

// forcingPushConfig is the reason a `push` is refused because the effective
// remote.<name>.push forces or deletes, whichever file, include or -c set it.
func forcingPushConfig(ask gitAsk) string {
	for _, line := range strings.Split(ask("config", "--get-regexp", `^remote\..*\.push$`), "\n") {
		key, value, _ := strings.Cut(line, " ")
		if found := riskyRefspec(strings.TrimSpace(value)); found != "" {
			return fmt.Sprintf("an effective %s of '%s' (%s)", key, strings.TrimSpace(value), found)
		}
	}
	return ""
}

// aliasRefusal refuses a verb that is a shell alias or expands to a refused call.
// Git runs a builtin before it reads an alias, so a builtin is not asked about.
func aliasRefusal(ask gitAsk, options []string, sub string, args, environ []string, depth int) string {
	if slices.Contains(gitBuiltins, sub) {
		return ""
	}
	value := ask("config", "--get", "alias."+sub)
	if value == "" {
		return ""
	}
	if strings.HasPrefix(value, "!") {
		return fmt.Sprintf("the shell alias `%s`", sub)
	}
	if depth >= gitAliasDepth {
		return fmt.Sprintf("the alias `%s`, nested deeper than %d", sub, gitAliasDepth)
	}
	words := strings.Fields(strings.NewReplacer(`"`, "", "'", "").Replace(value))
	expanded := slices.Concat(options, words, args)
	if reason := judgeGit(expanded, environ, depth+1); reason != "" {
		return fmt.Sprintf("the alias `%s` (%s)", sub, reason)
	}
	return ""
}
