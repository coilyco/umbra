package execverb

import (
	"context"
	"io"
	"reflect"
	"strings"
	"testing"
)

const contextGuardfile = `wrap example kubectl {
    exec kubectl
    replace
    only pass when context is kai-server ser8
    can run get {
        value-flag "--selector"
    }
    can run exec
    can run apply {
        pin "--context" "ser8"
    }
}
`

func runContext(t *testing.T, src string, args ...string) ([]string, error) {
	t.Helper()
	gf := parseOrFail(t, src)
	var got []string
	app, err := BuildReplacement(Config{Guardfile: gf, Run: func(_ context.Context, _ string, argv, _ []string) error {
		got = argv
		return nil
	}})
	if err != nil {
		t.Fatalf("BuildReplacement: %v", err)
	}
	app.Writer, app.ErrWriter = io.Discard, io.Discard
	err = app.Run(context.Background(), append([]string{"kubectl"}, args...))
	return got, err
}

// COI-5581: kubectl stops reading its own flags at `--`, so a `--context` after
// it names no cluster and must not satisfy a guard that requires one.
func TestOnlyPassNeedsTheFlagBeforeTheTerminator(t *testing.T) {
	for name, tc := range map[string]struct {
		args  []string
		admit bool
	}{
		"before":                      {[]string{"exec", "p", "--context", "ser8", "--", "ls"}, true},
		"before, equals":              {[]string{"exec", "p", "--context=ser8", "--", "ls"}, true},
		"no terminator":               {[]string{"get", "pods", "--context=ser8"}, true},
		"after":                       {[]string{"exec", "p", "--", "ls", "--context", "ser8"}, false},
		"after, equals":               {[]string{"exec", "p", "--", "ls", "--context=ser8"}, false},
		"after names another cluster": {[]string{"exec", "p", "--context", "ser8", "--", "x", "--context", "prod"}, false},
		"taken as another's value":    {[]string{"get", "--selector", "--context=ser8"}, false},
	} {
		got, err := runContext(t, contextGuardfile, tc.args...)
		if tc.admit != (got != nil) {
			t.Errorf("%s: ran %q (error %v), want admitted=%v", name, got, err, tc.admit)
		}
	}
}

func TestPinIsSuppliedBeforeTheTerminator(t *testing.T) {
	const src = "wrap example kubectl {\n exec kubectl\n replace\n can run apply {\n pin \"--context\" \"ser8\"\n }\n}\n"
	for name, tc := range map[string]struct{ args, want []string }{
		"after the terminator": {
			[]string{"apply", "--", "--context", "ser8"},
			[]string{"apply", "--context", "ser8", "--", "--context", "ser8"},
		},
		"no terminator":  {[]string{"apply", "-f", "a"}, []string{"apply", "-f", "a", "--context", "ser8"}},
		"already before": {[]string{"apply", "--context=ser8", "--", "x"}, []string{"apply", "--context=ser8", "--", "x"}},
	} {
		got, err := runContext(t, src, tc.args...)
		if err != nil || !reflect.DeepEqual(got, tc.want) {
			t.Errorf("%s: argv = %q (error %v), want %q", name, got, err, tc.want)
		}
	}
	if _, err := runContext(t, src, "apply", "--", "--context", "prod"); err == nil || !strings.Contains(err.Error(), "pins") {
		t.Errorf("a conflicting value after the terminator: error = %v, want the pin refusal kept", err)
	}
}
