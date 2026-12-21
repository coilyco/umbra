package execverb

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const (
	grantFar  = "2099-12-31T23:59Z"
	grantGone = "2000-01-01T00:00Z"
)

// grantFixture builds a shadow, a file and a directory outside it, and a grants
// file naming role "ops" on lines the caller supplies with %s for the outside dir.
func grantFixture(t *testing.T, lines ...string) (outside string, gate func(args ...string) error) {
	t.Helper()
	_, outside = shadow(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("TEST_ROLE", "ops")
	cfg := filepath.Join(home, ".config", "tools")
	if err := os.MkdirAll(cfg, 0o755); err != nil {
		t.Fatal(err)
	}
	body := strings.ReplaceAll(strings.Join(lines, "\n"), "%s", outside)
	if err := os.WriteFile(filepath.Join(cfg, "grants.txt"), []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"token", "other"} {
		if err := os.WriteFile(filepath.Join(outside, name), []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(outside, "dir"), 0o755); err != nil {
		t.Fatal(err)
	}
	rm := gateFor(t, `operands "positional"; root-env "TEST_FS_ROOTS"; grants-file "~/.config/tools/grants.txt"; grants-role-env "TEST_ROLE"`)
	return outside, func(args ...string) error { return rm(args) }
}

func TestPathsWithinGrantAdmitsOneFileForARole(t *testing.T) {
	outside, rm := grantFixture(t, "delete ops "+grantFar+" %s/token", "delete ops "+grantFar+" %s/dir")
	cases := []struct {
		name string
		argv []string
		ok   bool
	}{
		{"the granted file", []string{filepath.Join(outside, "token")}, true},
		{"with -f and -v", []string{"-f", "-v", filepath.Join(outside, "token")}, true},
		{"after double dash", []string{"--", filepath.Join(outside, "token")}, true},
		{"an ungranted file beside it", []string{filepath.Join(outside, "other")}, false},
		{"the granted file and an ungranted one", []string{filepath.Join(outside, "token"), filepath.Join(outside, "other")}, false},
		{"recursive", []string{"-r", filepath.Join(outside, "token")}, false},
		{"recursive and forced", []string{"-rf", filepath.Join(outside, "token")}, false},
		{"a granted directory", []string{filepath.Join(outside, "dir")}, false},
		{"a path through the granted file", []string{filepath.Join(outside, "token", "x")}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			err := rm(tc.argv...)
			if tc.ok && err != nil {
				t.Fatalf("want pass, got %v", err)
			}
			if !tc.ok && err == nil {
				t.Fatalf("want refusal for %v", tc.argv)
			}
		})
	}
}

func TestPathsWithinGrantNeedsTheRoleTheUseAndTime(t *testing.T) {
	outside, rm := grantFixture(t,
		"delete ops "+grantGone+" %s/token",
		"delete other "+grantFar+" %s/other",
		"write ops "+grantFar+" %s/dir",
		"delete ops not-a-time %s/dir",
		"delete ops "+grantFar+" relative/token",
	)
	for _, name := range []string{"token", "other", "dir"} {
		if err := rm(filepath.Join(outside, name)); err == nil {
			t.Fatalf("%s: an ended, foreign, wrong-use or malformed grant must not admit", name)
		}
	}
	t.Setenv("TEST_ROLE", "")
	if err := rm(filepath.Join(outside, "other")); err == nil {
		t.Fatal("no role in the environment must admit nothing")
	}
}

func TestPathsWithinGrantStopsAtALinkToADirectory(t *testing.T) {
	outside, rm := grantFixture(t, "delete ops "+grantFar+" %s/link")
	if err := os.Symlink(filepath.Join(outside, "dir"), filepath.Join(outside, "link")); err != nil {
		t.Fatal(err)
	}
	if err := rm(filepath.Join(outside, "link")); err == nil {
		t.Fatal("a granted name that is a link to a directory must be refused")
	}
}

func TestPathsWithinGrantOnMv(t *testing.T) {
	_, outside := shadow(t)
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("TEST_ROLE", "ops")
	src, dst := filepath.Join(outside, "new"), filepath.Join(outside, "live")
	for _, f := range []string{src, dst} {
		if err := os.WriteFile(f, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(src, filepath.Join(outside, "alias")); err != nil {
		t.Fatal(err)
	}
	grant := func(lines ...string) {
		t.Helper()
		body := strings.Join(lines, "\n")
		if err := os.WriteFile(filepath.Join(home, "grants.txt"), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	mv := gateFor(t, `operands "positional-and-target"; root-env "TEST_FS_ROOTS"; grants-file "`+filepath.Join(home, "grants.txt")+`"; grants-role-env "TEST_ROLE"`)
	both := []string{"delete ops " + grantFar + " " + src, "write ops " + grantFar + " " + dst}

	grant(both...)
	if err := mv([]string{src, dst}); err != nil {
		t.Fatalf("source deleted and destination written must pass: %v", err)
	}
	for name, argv := range map[string][]string{
		"backup":         {"--backup", src, dst},
		"target flag":    {"-t", filepath.Dir(dst), src},
		"three operands": {src, dst, dst},
		"a link source":  {filepath.Join(outside, "alias"), dst},
		"the other way":  {dst, src},
	} {
		if err := mv(argv); err == nil {
			t.Fatalf("%s: want refusal", name)
		}
	}
	grant(both[0])
	if err := mv([]string{src, dst}); err == nil {
		t.Fatal("a grant to delete the source alone must not admit the destination")
	}
	grant(both[1])
	if err := mv([]string{src, dst}); err == nil {
		t.Fatal("a grant to write the destination alone must not admit the source")
	}
}

func TestPathsWithinGrantsMisconfigurationFailsTheBuild(t *testing.T) {
	cases := map[string]string{
		"file without role":  `operands "positional"; root-env "X"; grants-file "~/g"`,
		"role without file":  `operands "positional"; root-env "X"; grants-role-env "R"`,
		"relative file":      `operands "positional"; root-env "X"; grants-file "g"; grants-role-env "R"`,
		"empty file":         `operands "positional"; root-env "X"; grants-file ""; grants-role-env "R"`,
		"find has no grants": `operands "find"; root-env "X"; grants-file "~/g"; grants-role-env "R"`,
		"chmod has none":     `operands "chmod"; root-env "X"; grants-file "~/g"; grants-role-env "R"`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			gf, err := Parse([]byte(`wrap ward fs tool { exec tool; can run "*" { gate paths-within { ` + body + ` } } }`))
			if err != nil {
				return
			}
			if _, err := buildGates(gf.Grants[0]); err == nil {
				t.Fatal("expected the build to fail closed")
			}
		})
	}
}
