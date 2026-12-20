package execverb

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
)

func TestScanChmodReadsTheFilesNotTheMode(t *testing.T) {
	for _, tc := range []struct {
		name string
		argv []string
		want []string
		rec  bool
	}{
		{"a numeric mode", []string{"755", "a", "b"}, []string{"a", "b"}, false},
		{"a symbolic mode", []string{"u+x", "a"}, []string{"a"}, false},
		{"a mode that starts with a dash", []string{"-x", "a"}, []string{"a"}, false},
		{"flags before the mode", []string{"-v", "-R", "go-w", "a"}, []string{"a"}, true},
		{"a bundle of flags", []string{"-vR", "go-w", "a"}, []string{"a"}, true},
		{"a flag after the files", []string{"+x", "a", "-f"}, []string{"a"}, false},
		{"a long recursive spelling", []string{"--rec", "+x", "a"}, []string{"a"}, true},
		{"a dash mode after a double dash", []string{"--", "-x", "a"}, []string{"a"}, false},
		{"a file named like a flag after a double dash", []string{"+x", "--", "-R"}, []string{"-R"}, false},
		{"a reference stands in for the mode", []string{"--reference=r", "a", "b"}, []string{"a", "b"}, false},
		{"a reference with its value apart", []string{"--ref", "r", "a"}, []string{"a"}, false},
		{"a reference after a would-be mode", []string{"a", "--reference=r", "b"}, []string{"a", "b"}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got := scanChmod(tc.argv)
			if !reflect.DeepEqual(got.files, tc.want) || got.recursive != tc.rec {
				t.Fatalf("files %q recursive %v, want %q %v", got.files, got.recursive, tc.want, tc.rec)
			}
		})
	}
}

func TestPathsWithinChmodProtectsAHookAndTheShadow(t *testing.T) {
	inside, outside := shadow(t)
	repo := filepath.Join(inside, "repo")
	hooks := filepath.Join(repo, ".git", "hooks")
	for _, d := range []string{hooks, filepath.Join(repo, "docs"), filepath.Join(inside, "tree", "deep")} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(hooks, "pre-commit"), nil, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, link := range [][2]string{{hooks, "h"}, {filepath.Join(hooks, "pre-commit"), "hl"}, {outside, "out"}} {
		if err := os.Symlink(link[0], filepath.Join(inside, link[1])); err != nil {
			t.Fatal(err)
		}
	}
	gate := gateFor(t, `operands "chmod"; root-env "TEST_FS_ROOTS"; protect ".git/hooks"`)
	hook := filepath.Join(hooks, "pre-commit")
	for _, tc := range []struct {
		name string
		argv []string
		want string
	}{
		{"a hook made unrunnable", []string{"-x", hook}, "a protected path"},
		{"a hook made runnable", []string{"+x", hook}, "a protected path"},
		{"the hooks directory", []string{"-x", hooks}, "a protected path"},
		{"the git directory, which holds them", []string{"u-x", filepath.Join(repo, ".git")}, "a protected path"},
		{"a link to the hooks directory", []string{"-x", filepath.Join(inside, "h")}, "a protected path"},
		{"a link to a hook", []string{"-x", filepath.Join(inside, "hl")}, "a protected path"},
		{"a link out of the shadow", []string{"-x", filepath.Join(inside, "out")}, "outside"},
		{"a reference file leaves the files only", []string{"--reference=" + filepath.Join(outside, "r"), hook}, "a protected path"},
		{"a recursive call above a repository", []string{"-R", "go-w", inside}, "a recursive call reaches it"},
		{"a recursive call following links", []string{"-RL", "go-w", filepath.Join(inside, "tree")}, "cannot be checked"},
		{"an ordinary file", []string{"+x", filepath.Join(repo, "docs", "run.sh")}, ""},
		{"a numeric mode", []string{"755", filepath.Join(repo, "docs", "run.sh")}, ""},
		{"a dash mode", []string{"-x", filepath.Join(repo, "docs", "run.sh")}, ""},
		{"a recursive call over a tree with no repository", []string{"-R", "go-w", filepath.Join(inside, "tree")}, ""},
		{"a reference outside is only read", []string{"--reference=" + filepath.Join(outside, "r"), filepath.Join(repo, "docs", "x")}, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			err := gate(tc.argv)
			if tc.want == "" && err != nil {
				t.Fatalf("want pass, got %v", err)
			}
			if tc.want != "" && (err == nil || !strings.Contains(err.Error(), tc.want)) {
				t.Fatalf("want a refusal naming %q, got %v", tc.want, err)
			}
		})
	}
}

func TestPathsWithinChmodRefusesATreeTooLargeToSearch(t *testing.T) {
	inside, _ := shadow(t)
	tree := filepath.Join(inside, "tree")
	if err := os.MkdirAll(filepath.Join(tree, "a", "b", "c"), 0o755); err != nil {
		t.Fatal(err)
	}
	g := pathsWithin{operands: operandsChmod, protect: [][]string{{".git", "hooks"}}}
	argv := []string{"-R", "+x", tree}
	if got := g.recursiveRefusal(argv, tree); got != "" {
		t.Fatalf("a small tree should search clean, got %q", got)
	}
	defer func(old int) { chmodWalkLimit = old }(chmodWalkLimit)
	chmodWalkLimit = 2
	if got := g.recursiveRefusal(argv, tree); !strings.Contains(got, "a tree of over 2") {
		t.Fatalf("want the tree refused as too large, got %q", got)
	}
}
