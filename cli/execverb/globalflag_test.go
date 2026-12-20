package execverb

import (
	"context"
	"io"
	"reflect"
	"strings"
	"testing"
)

const globalGuardfile = `wrap example git {
    exec git {
        argv-prefix "--no-optional-locks"
    }
    replace
    global-flag "-C" takes="value"
    global-flag "--git-dir" takes="value"
    global-flag "--no-pager" takes="nothing"
    global-flag "-n" takes="nothing"
    can run status {
        deny-when "-C" matches "/etc*"
        deny-when "git-dir" matches "/etc*"
    }
    can run commit {
        deny-flag "-n" aliases="none"
    }
    can run log {
        sealed
        argv "log"
    }
    withhold push {
        reason "no remote"
    }
}
`

// runGlobal drives a replacement as the generated main does.
func runGlobal(t *testing.T, args ...string) ([]string, error) {
	t.Helper()
	gf := parseOrFail(t, globalGuardfile)
	var got []string
	app, err := BuildReplacement(Config{Guardfile: gf, Run: func(_ context.Context, _ string, argv, _ []string) error {
		got = argv
		return nil
	}})
	if err != nil {
		t.Fatalf("BuildReplacement: %v", err)
	}
	app.Writer, app.ErrWriter = io.Discard, io.Discard
	ctx, argv := TakeGlobals(context.Background(), gf, append([]string{"git"}, args...))
	err = app.Run(ctx, argv)
	return got, err
}

func TestDeclaredGlobalFlagsReachTheToolAheadOfTheVerb(t *testing.T) {
	got, err := runGlobal(t, "-C", "/repo", "--git-dir=/repo/.git", "--no-pager", "status", "--short")
	if err != nil {
		t.Fatalf("run: %v", err)
	}
	want := []string{"-C", "/repo", "--git-dir=/repo/.git", "--no-pager", "--no-optional-locks", "status", "--short"}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("argv = %q, want %q", got, want)
	}
}

func TestGlobalFlagsStayUnderTheGuards(t *testing.T) {
	for name, tc := range map[string]struct {
		args []string
		want string
	}{
		"short selector":      {[]string{"-C", "/etc/x", "status"}, "denied"},
		"long selector":       {[]string{"--git-dir", "/etc/x", "status"}, "denied"},
		"equals form":         {[]string{"--git-dir=/etc/x", "status"}, "denied"},
		"second occurrence":   {[]string{"-C", "/ok", "-C", "/etc", "status"}, "denied"},
		"deny-flag":           {[]string{"-n", "commit"}, "denied"},
		"metacharacter":       {[]string{"-C", "a;b", "status"}, "global flag"},
		"sealed grant":        {[]string{"--no-pager", "log"}, "takes no global flag"},
		"withheld verb":       {[]string{"-C", "/repo", "push"}, "withheld"},
		"undeclared":          {[]string{"-c", "a=b", "status"}, "not defined"},
		"undeclared after ok": {[]string{"--no-pager", "-c", "a=b", "status"}, "not defined"},
		"flag as a value":     {[]string{"-C", "--no-pager", "status"}, "not defined"},
	} {
		got, err := runGlobal(t, tc.args...)
		if got != nil {
			t.Errorf("%s: ran %q, want a refusal", name, got)
		}
		if err == nil || !strings.Contains(err.Error(), tc.want) {
			t.Errorf("%s: error = %v, want one containing %q", name, err, tc.want)
		}
	}
}

func TestGlobalFlagRefusesAWrapThatWouldNotSeeIt(t *testing.T) {
	const flag = `global-flag "-C" takes="value"`
	for name, body := range map[string]string{
		"no replace":     `exec git; ` + flag + `; can run status`,
		"wildcard":       `exec git; replace; ` + flag + `; can run "*"`,
		"default-allow":  "exec git; replace; default-allow {\n reason \"x\"\n }; " + flag + "; can run status",
		"gate":           `exec git; replace; ` + flag + "; can run status {\n gate git-guard\n }",
		"pinned":         `exec git; replace; global-flag "--type" takes="value"; can run status { pin "--type" "a"; }`,
		"no arity":       `exec git; replace; global-flag "-C"; can run status`,
		"unknown prop":   `exec git; replace; global-flag "-C" takes="value" x="y"; can run status`,
		"bad spelling":   `exec git; replace; global-flag "C" takes="value"; can run status`,
		"declared twice": `exec git; replace; ` + flag + `; ` + flag + `; can run status`,
	} {
		_, err := Parse([]byte("wrap example git {\n" + body + "\n}\n"))
		if err == nil || !strings.Contains(err.Error(), "global-flag") {
			t.Errorf("%s: error = %v, want a global-flag load error", name, err)
		}
	}
}
