package execverb

import (
	"context"
	"strings"
	"testing"

	"github.com/coilyco/umbra/cli/verb"
	"github.com/urfave/cli/v3"
)

const protectedFind = `wrap seat find {
    exec find
    replace
    can run "*" {
        allow-metacharacters { reason "find reads {} without a shell" }
        gate paths-within {
            operands "find"
            root-env "TEST_FS_ROOTS"
            protect ".git/hooks"
            exec-allow "grep"
        }
    }
}`

// findRan runs a find through the replacement tree, returning the argv the binary got.
func findRan(t *testing.T, argv ...string) (ran []string, err error) {
	t.Helper()
	gf := parseOrFail(t, protectedFind)
	run := func(_ context.Context, _ string, args, _ []string) error {
		ran = args
		return nil
	}
	cfg := Config{Guardfile: gf, Run: run, Wrap: func(s verb.Spec) cli.ActionFunc { return verb.Wrap(s, nil) }}
	app, err := BuildReplacement(cfg)
	if err != nil {
		t.Fatalf("BuildReplacement: %v", err)
	}
	return ran, app.Run(context.Background(), append([]string{"find"}, argv...))
}

func TestProtectedFindSkipsHooksBeforeEveryDelete(t *testing.T) {
	inside, _ := shadow(t)
	skip := "-not -ipath *.git/hooks -not -ipath *.git/hooks/*"
	for name, c := range map[string]struct{ argv, want string }{
		"a plain delete":         {inside + " -name x -delete", inside + " -name x " + skip + " -delete"},
		"a delete with options":  {"-P " + inside + " -type f -delete", "-P " + inside + " -type f " + skip + " -delete"},
		"a bare delete":          {inside + " -delete", inside + " " + skip + " -delete"},
		"a name that is -delete": {inside + " -name -delete -delete", inside + " -name -delete " + skip + " -delete"},
		"-delete inside -exec":   {inside + " -exec grep -delete {} ;", inside + " -exec grep -delete {} ;"},
		"no delete":              {inside + " -name x -print", inside + " -name x -print"},
	} {
		ran, err := findRan(t, strings.Fields(c.argv)...)
		if err != nil || strings.Join(ran, " ") != c.want {
			t.Errorf("%s: argv=%q err=%v, want %q", name, strings.Join(ran, " "), err, c.want)
		}
	}
}

func TestProtectedFindLeavesAFindWithoutProtectAlone(t *testing.T) {
	g := Grant{Gates: []GateSpec{{Name: gatePathsWithin, Options: map[string][]string{"operands": {"find"}, "root-env": {"X"}}}}}
	in := []string{"/a", "-delete"}
	if got := protectedFindArgs(g, in); strings.Join(got, " ") != "/a -delete" {
		t.Errorf("got %v, want the argv unchanged", got)
	}
}
