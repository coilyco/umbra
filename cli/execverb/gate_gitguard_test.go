package execverb

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/coilyco/umbra/cli/verb"
	"github.com/coilyco/umbra/pkg/exitcode"
	"github.com/urfave/cli/v3"
)

const gitGuardFile = `wrap seat git {
    exec git
    replace
    can run "*" {
        allow-metacharacters {
            reason "git reads its argv without a shell"
        }
        gate git-guard {
            footer "umbra git guard, COI-2724"
        }
    }
}`

// gitCall runs the replacement tree the generated binary builds, with the exec
// recorded rather than fired, and reports the refusal text and exit code.
func gitCall(t *testing.T, src string, argv ...string) (ran [][]string, text string, code int) {
	t.Helper()
	gf := parseOrFail(t, src)
	run := func(_ context.Context, _ string, args, _ []string) error {
		ran = append(ran, args)
		return nil
	}
	cfg := Config{Guardfile: gf, Run: run, Wrap: func(s verb.Spec) cli.ActionFunc { return verb.Wrap(s, nil) }}
	app, err := BuildReplacement(cfg)
	if err != nil {
		t.Fatalf("BuildReplacement: %v", err)
	}
	if err := app.Run(context.Background(), append([]string{"git"}, argv...)); err != nil {
		return ran, err.Error(), exitcode.Of(err)
	}
	return ran, "", 0
}

func TestGitGuardRefusesWithThePythonGuardsWording(t *testing.T) {
	cases := []struct {
		argv []string
		want string
	}{
		{[]string{"commit", "-n"}, "-n on `commit`"},
		{[]string{"commit", "-an"}, "-n on `commit`"},
		{[]string{"commit", "--no-verify"}, "--no-verify on `commit`"},
		{[]string{"commit", "--no-v"}, "--no-verify on `commit`"},
		{[]string{"merge", "--no-verify"}, "--no-verify on `merge`"},
		{[]string{"pull", "--no-verify"}, "--no-verify on `pull`"},
		{[]string{"push", "--force"}, "--force on `push`"},
		{[]string{"push", "-f"}, "-f on `push`"},
		{[]string{"push", "-uf"}, "-f on `push`"},
		{[]string{"push", "--forc"}, "--forc on `push`"},
		{[]string{"push", "--force-with-lease=main"}, "--force-with-lease on `push`"},
		{[]string{"push", "--mirror"}, "--mirror on `push`"},
		{[]string{"push", "--mir"}, "--mirror on `push`"},
		{[]string{"push", "origin", "+main"}, "the forcing refspec +main on `push`"},
		{[]string{"-C", "/elsewhere", "commit", "--no-verify"}, "--no-verify on `commit`"},
		{[]string{"config", "core.hooksPath", "/x"}, "a write to core.hooksPath"},
		{[]string{"config", "set", "core.hookspath", "/x"}, "a write to core.hooksPath"},
		{[]string{"config", "remote.o.mirror", "true"}, "a write to remote.o.mirror"},
		{[]string{"-c", "core.hooksPath=/x", "status"}, "core.hooksPath on the command line"},
		{[]string{"-c", "alias.x=commit", "status"}, "an alias defined on the command line"},
		{[]string{"-c", "remote.o.mirror=true", "status"}, "a mirror remote set on the command line"},
		{[]string{"--config-env=alias.x=VAR", "status"}, "an alias defined on the command line"},
		{[]string{"--config-env", "remote.o.mirror=VAR", "status"}, "a mirror remote set on the command line"},
	}
	for _, c := range cases {
		ran, text, code := gitCall(t, gitGuardFile, c.argv...)
		want := "git: " + c.want + " is denied (umbra git guard, COI-2724)"
		if len(ran) > 0 || code != int(exitcode.PolicyDenied) || !strings.Contains(text, c.want+" is denied (umbra git guard, COI-2724)") {
			t.Errorf("git %v: ran=%v code=%d text=%q, want a refusal reading %q", c.argv, ran, code, text, want)
		}
	}
}

func TestGitGuardReadsTheEnvironment(t *testing.T) {
	cases := []struct{ key, value, want string }{
		{"GIT_CONFIG_COUNT", "core.hooksPath", "GIT_CONFIG_COUNT setting core.hooksPath"},
		{"GIT_CONFIG_KEY_0", "core.hooksPath", "GIT_CONFIG_KEY_0 setting core.hooksPath"},
		{"GIT_CONFIG_KEY_0", "alias.ci", "GIT_CONFIG_KEY_0 defining an alias"},
		{"GIT_CONFIG_KEY_1", "remote.o.mirror", "GIT_CONFIG_KEY_1 setting remote.o.mirror"},
		{"GIT_CONFIG_PARAMETERS", "'alias.ci=commit -n'", "GIT_CONFIG_PARAMETERS defining an alias"},
	}
	for _, c := range cases {
		t.Setenv(c.key, c.value)
		ran, text, code := gitCall(t, gitGuardFile, "status")
		if len(ran) > 0 || code != int(exitcode.PolicyDenied) || !strings.Contains(text, c.want+" is denied (umbra git guard, COI-2724)") {
			t.Errorf("%s=%s: ran=%v code=%d text=%q, want %q", c.key, c.value, ran, code, text, c.want)
		}
		t.Setenv(c.key, "")
	}
}

func TestGitGuardLetsOrdinaryCallsThrough(t *testing.T) {
	for _, argv := range [][]string{
		{"status"},
		{"-C", "/elsewhere", "status"},
		{"commit", "-m", "Name <a@b.c> (d); $x `y`"},
		{"commit", "-m", "-n"},
		{"commit", "-mnothing"},
		{"commit", "-am", "msg"},
		{"commit", "--message", "--no-verify"},
		{"commit", "--", "-n"},
		{"push", "origin", "main"},
		{"push", "-u", "origin", "HEAD"},
		{"push", "-o", "-f", "origin"},
		{"push", "--tags"},
		{"log", "-n", "3", "--no-verify-nothing"},
		{"config", "--get", "core.hooksPath"},
		{"config", "--unset", "core.hooksPath"},
		{"config", "remote.o.mirror", "false"},
		{"config", "user.name", "Kai"},
		{"-c", "user.name=Kai", "status"},
	} {
		ran, text, code := gitCall(t, gitGuardFile, argv...)
		if len(ran) != 1 || code != 0 {
			t.Errorf("git %v: ran=%v code=%d text=%q, want it forwarded", argv, ran, code, text)
		}
	}
}

func TestGitGuardForwardsTheCallersArgvWhole(t *testing.T) {
	ran, _, _ := gitCall(t, gitGuardFile, "-C", "/elsewhere", "commit", "-m", "a <b>")
	want := []string{"-C", "/elsewhere", "commit", "-m", "a <b>"}
	if len(ran) != 1 || strings.Join(ran[0], "\x00") != strings.Join(want, "\x00") {
		t.Errorf("exec argv = %v, want %v", ran, want)
	}
}

// Without the opt-out the same attributed commit dies on the screen, which is
// why the retired guard was a script.
func TestAttributedCommitNeedsAllowMetacharacters(t *testing.T) {
	closed := strings.Replace(gitGuardFile, "allow-metacharacters {\n            reason \"git reads its argv without a shell\"\n        }\n", "", 1)
	ran, text, code := gitCall(t, closed, "commit", "-m", "by <a@b.c>")
	if len(ran) > 0 || code != int(exitcode.PolicyDenied) || !strings.Contains(text, "shell metacharacter") {
		t.Errorf("ran=%v code=%d text=%q, want the metacharacter screen to refuse", ran, code, text)
	}
}

func TestAllowMetacharactersNeedsAReason(t *testing.T) {
	for name, body := range map[string]string{
		"bare":            `allow-metacharacters`,
		"empty block":     `allow-metacharacters {}`,
		"empty reason":    `allow-metacharacters { reason "" }`,
		"argument":        `allow-metacharacters "x" { reason "y" }`,
		"unknown child":   `allow-metacharacters { reason "y"; paths "z" }`,
		"duplicate":       `allow-metacharacters { reason "y" }; allow-metacharacters { reason "y" }`,
		"duplicate child": `allow-metacharacters { reason "y"; reason "z" }`,
	} {
		if _, err := Parse([]byte(`wrap seat git { exec git; can run "*" { ` + body + ` } }`)); err == nil {
			t.Errorf("%s must fail closed", name)
		}
	}
}

func TestGitGuardRefusesAnUnknownOption(t *testing.T) {
	for _, body := range []string{`footer "a"; footer "b"`, `nope "x"`, `pattern "x"`} {
		gf := parseOrFail(t, `wrap seat git { exec git; can run "*" { gate git-guard { `+body+` } } }`)
		if _, err := buildGates(gf.Grants[0]); err == nil {
			t.Errorf("gate options %q must fail the build", body)
		}
	}
}

// newRepo makes a work tree whose .git/config sets core.hooksPath. It writes the
// file because a seat's own git guard refuses `git config core.hooksPath`.
func newRepo(t *testing.T, hooksPath func(repo string) string) string {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git on PATH")
	}
	repo, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("GIT_CONFIG_GLOBAL", "/dev/null")
	t.Setenv("GIT_CONFIG_SYSTEM", "/dev/null")
	if out, err := exec.Command("git", "init", "-q", repo).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v: %s", err, out)
	}
	f, err := os.OpenFile(filepath.Join(repo, ".git", "config"), os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = f.Close() }()
	if _, err := f.WriteString("[core]\n\thooksPath = " + hooksPath(repo) + "\n"); err != nil {
		t.Fatal(err)
	}
	return repo
}

func TestGitGuardAsksGitForTheEffectiveHooksPath(t *testing.T) {
	outside := t.TempDir()
	for name, c := range map[string]struct {
		hooksPath func(repo string) string
		verb      string
		refused   bool
	}{
		"absolute path outside the tree": {func(string) string { return outside }, "commit", true},
		"parent of the tree":             {func(string) string { return "../elsewhere" }, "push", true},
		"relative inside the tree":       {func(string) string { return ".husky/_" }, "commit", false},
		"absolute inside the tree":       {func(repo string) string { return filepath.Join(repo, "hooks") }, "commit", false},
		"a verb that runs no hook":       {func(string) string { return outside }, "status", false},
	} {
		repo := newRepo(t, c.hooksPath)
		ran, text, code := gitCall(t, gitGuardFile, "-C", repo, c.verb)
		switch {
		case c.refused && (len(ran) > 0 || code != int(exitcode.PolicyDenied) || !strings.Contains(text, "an effective core.hooksPath of '")):
			t.Errorf("%s: ran=%v code=%d text=%q, want a refusal", name, ran, code, text)
		case !c.refused && (len(ran) != 1 || code != 0):
			t.Errorf("%s: ran=%v code=%d text=%q, want it forwarded", name, ran, code, text)
		}
	}
}
