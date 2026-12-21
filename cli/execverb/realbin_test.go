package execverb

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/coilyco/umbra/pkg/exitcode"
)

// The hazard in one name: a replacement resolving its own name off the PATH it
// just won finds itself. Every test here fabricates that PATH deliberately.
const fakeTool = "faketool"

// realTool writes an executable stub into dir. Windows has no exec bit, so the
// PATH tests are unix-only rather than subtly wrong.
func realTool(t *testing.T, dir string) string {
	t.Helper()
	path := filepath.Join(dir, fakeTool)
	if err := os.WriteFile(path, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Fatalf("write stub: %v", err)
	}
	return path
}

// shimOf plants a symlink named faketool in dir pointing at the running test
// binary, standing in for a replacement installed under the tool's own name.
func shimOf(t *testing.T, dir string) {
	t.Helper()
	self, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	if err := os.Symlink(self, filepath.Join(dir, fakeTool)); err != nil {
		t.Fatalf("symlink shim: %v", err)
	}
}

func requireUnix(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("PATH resolution here depends on the unix exec bit")
	}
}

func TestResolveRealSkipsACandidateThatIsTheWrapper(t *testing.T) {
	requireUnix(t)
	shimDir, realDir := t.TempDir(), t.TempDir()
	shimOf(t, shimDir)
	want := realTool(t, realDir)
	t.Setenv("PATH", shimDir+string(os.PathListSeparator)+realDir)

	got, err := ResolveReal(fakeTool)
	if err != nil {
		t.Fatalf("ResolveReal: %v", err)
	}
	if !sameFileByPath(t, got, want) {
		t.Errorf("resolved %q, want the real tool %q", got, want)
	}
}

func TestResolveRealRefusesWhenEveryCandidateIsTheWrapper(t *testing.T) {
	requireUnix(t)
	shimDir := t.TempDir()
	shimOf(t, shimDir)
	t.Setenv("PATH", shimDir)

	got, err := ResolveReal(fakeTool)
	if err == nil {
		t.Fatalf("want a refusal, resolved %q: execing that is a fork bomb", got)
	}
	// Not policy_denied: nothing about the call was refused, the host simply
	// holds no copy of the tool this wrapper occludes.
	if code := exitcode.Of(err); code != exitcode.Internal {
		t.Errorf("exit code = %d, want Internal (%d)", code, exitcode.Internal)
	}
	if !strings.Contains(err.Error(), fakeTool) {
		t.Errorf("refusal must name the tool it could not find: %v", err)
	}
}

func TestResolveRealSkipsTheWrappersOwnDirectory(t *testing.T) {
	requireUnix(t)
	self, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	selfDir := filepath.Dir(self)
	decoy := filepath.Join(selfDir, fakeTool)
	if err := os.WriteFile(decoy, []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
		t.Skipf("cannot write beside the test binary: %v", err)
	}
	t.Cleanup(func() { _ = os.Remove(decoy) })

	realDir := t.TempDir()
	want := realTool(t, realDir)
	t.Setenv("PATH", selfDir+string(os.PathListSeparator)+realDir)

	got, err := ResolveReal(fakeTool)
	if err != nil {
		t.Fatalf("ResolveReal: %v", err)
	}
	// A replacement is installed under the name it occludes, so the real tool
	// of that name can never share the directory: skipping it is not a guess.
	if !sameFileByPath(t, got, want) {
		t.Errorf("resolved %q, want %q from outside the wrapper's own directory", got, want)
	}
}

func TestResolveRealRefusesAPinnedPathThatIsTheWrapper(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	if _, err := ResolveReal(self); err == nil {
		t.Fatal("a pinned path resolving to the wrapper itself must be refused")
	}
}

func TestResolveRealAcceptsAPinnedPath(t *testing.T) {
	requireUnix(t)
	want := realTool(t, t.TempDir())
	got, err := ResolveReal(want)
	if err != nil {
		t.Fatalf("ResolveReal: %v", err)
	}
	if !sameFileByPath(t, got, want) {
		t.Errorf("resolved %q, want the pinned %q", got, want)
	}
}

func TestResolveRealRefusesAnEmptyName(t *testing.T) {
	if _, err := ResolveReal(""); err == nil {
		t.Fatal("an empty binary name must fail closed")
	}
}

// sameFileByPath compares two paths by identity rather than by string, since a
// temp dir on macOS reaches the same file through /var and /private/var alike.
func sameFileByPath(t *testing.T, a, b string) bool {
	t.Helper()
	ai, err := os.Stat(a)
	if err != nil {
		t.Fatalf("stat %q: %v", a, err)
	}
	bi, err := os.Stat(b)
	if err != nil {
		t.Fatalf("stat %q: %v", b, err)
	}
	return os.SameFile(ai, bi)
}

// The chain hazard, observed rather than imagined: two PATH shims for one tool,
// each skipping only itself, find each other and loop forever.
func TestChildPathDropsTheReplacementsOwnDirectory(t *testing.T) {
	self, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	selfDir, other := filepath.Dir(self), t.TempDir()
	t.Setenv("PATH", selfDir+string(os.PathListSeparator)+other)

	got := childPath()
	if got == "" {
		t.Fatal("the wrapper's own directory is on PATH, so the child needs an override")
	}
	value := strings.TrimPrefix(got, "PATH=")
	entries := filepath.SplitList(value)
	if len(entries) != 1 || entries[0] != other {
		t.Errorf("child PATH = %q, want only %q", value, other)
	}
}

func TestChildPathIsEmptyWhenNothingWouldChange(t *testing.T) {
	t.Setenv("PATH", t.TempDir())
	if got := childPath(); got != "" {
		t.Errorf("child PATH override = %q, want none when the wrapper's directory is not on PATH", got)
	}
}

func TestResolveRealIgnoresAWrapperAheadOfTheWrappersOwnDirectory(t *testing.T) {
	requireUnix(t)
	self, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	ahead, realDir := t.TempDir(), t.TempDir()
	realTool(t, ahead)
	want := realTool(t, realDir)
	// A wrapper ahead of the replacement execs the replacement. Picking it as the real
	// tool is a loop that forks at each level.
	t.Setenv("PATH", strings.Join([]string{ahead, filepath.Dir(self), realDir}, string(os.PathListSeparator)))

	got, err := ResolveReal(fakeTool)
	if err != nil {
		t.Fatalf("ResolveReal: %v", err)
	}
	if !sameFileByPath(t, got, want) {
		t.Errorf("resolved %q, want %q from after the wrapper's own directory", got, want)
	}
}

func TestOccludeCountsOneToolAtATimeAndRefusesPastTheLimit(t *testing.T) {
	requireUnix(t)
	realDir := t.TempDir()
	want := realTool(t, realDir)
	t.Setenv("PATH", realDir)
	key := replaceDepthKey(fakeTool)
	for _, c := range []struct {
		have, wantEnv string
		refused       bool
	}{{"", key + "=1", false}, {"3", key + "=4", false}, {"4", "", true}, {"x", "", true}} {
		t.Setenv(key, c.have)
		got, env, err := occlude(fakeTool, nil)
		if c.refused {
			if err == nil || exitcode.Of(err) != exitcode.Internal {
				t.Errorf("depth %q: want an Internal refusal, got %q, %v", c.have, got, err)
			}
			continue
		}
		if err != nil || !sameFileByPath(t, got, want) || !slices.Contains(env, c.wantEnv) {
			t.Errorf("depth %q: got %q %v %v, want %q and %q", c.have, got, env, err, want, c.wantEnv)
		}
	}
}

// A find run by a git hook, and an rm run by that find, are three different tools, so
// one tool's count at its limit must not refuse another.
func TestOccludeDoesNotCountOneToolAgainstAnother(t *testing.T) {
	requireUnix(t)
	realDir := t.TempDir()
	realTool(t, realDir)
	t.Setenv("PATH", realDir)
	t.Setenv(ReplaceDepthEnv+"OTHERTOOL", "4")
	if _, env, err := occlude(fakeTool, nil); err != nil || !slices.Contains(env, replaceDepthKey(fakeTool)+"=1") {
		t.Fatalf("another tool at its limit refused this one: %v %v", env, err)
	}
	if replaceDepthKey("/opt/x/git-lfs") != ReplaceDepthEnv+"GIT_LFS" {
		t.Errorf("key = %q", replaceDepthKey("/opt/x/git-lfs"))
	}
}

func TestResolveRealWalksTheWholePathWhenItsOwnDirectoryIsOffPath(t *testing.T) {
	requireUnix(t)
	// Run by absolute path, the replacement's directory is off PATH, so there is no entry
	// to start after. A loop back by absolute path is left to the depth guard.
	first, second := t.TempDir(), t.TempDir()
	want := realTool(t, first)
	realTool(t, second)
	t.Setenv("PATH", first+string(os.PathListSeparator)+second)

	got, err := ResolveReal(fakeTool)
	if err != nil {
		t.Fatalf("ResolveReal: %v", err)
	}
	if !sameFileByPath(t, got, want) {
		t.Errorf("resolved %q, want the first PATH entry's %q", got, want)
	}
}

// Legitimate nesting passes: git runs a hook that runs find, and find -exec runs rm. Each
// replacement hands its child the env it built, so the next one starts from that.
func TestOccludeLetsFindUnderAGitHookAndRmUnderThatFindThrough(t *testing.T) {
	requireUnix(t)
	realDir := t.TempDir()
	for _, tool := range []string{"git", "find", "rm"} {
		if err := os.WriteFile(filepath.Join(realDir, tool), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
			t.Fatalf("write %s: %v", tool, err)
		}
	}
	t.Setenv("PATH", realDir)
	for _, tool := range []string{"git", "find", "rm"} {
		_, env, err := occlude(tool, nil)
		if err != nil {
			t.Fatalf("%s in the chain was refused: %v", tool, err)
		}
		for _, entry := range env {
			if key, value, ok := strings.Cut(entry, "="); ok && strings.HasPrefix(key, ReplaceDepthEnv) {
				t.Setenv(key, value)
			}
		}
	}
	for _, tool := range []string{"GIT", "FIND", "RM"} {
		if got := os.Getenv(ReplaceDepthEnv + tool); got != "1" {
			t.Errorf("%s counter = %q, want 1: each tool counts only itself", tool, got)
		}
	}
}

// All guards share one resolver, so each tool gets the loop case: a same-named wrapper
// ahead of the replacement is passed over, and its own counter refuses at the limit.
func TestEveryGuardedToolSkipsAWrapperAheadAndStopsAtItsDepthLimit(t *testing.T) {
	requireUnix(t)
	self, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	for _, tool := range []string{"git", "rm", "mv", "find", "chmod"} {
		t.Run(tool, func(t *testing.T) {
			ahead, realDir := t.TempDir(), t.TempDir()
			for _, dir := range []string{ahead, realDir} {
				if err := os.WriteFile(filepath.Join(dir, tool), []byte("#!/bin/sh\nexit 0\n"), 0o755); err != nil {
					t.Fatalf("write %s: %v", tool, err)
				}
			}
			t.Setenv("PATH", strings.Join([]string{ahead, filepath.Dir(self), realDir}, string(os.PathListSeparator)))
			got, err := ResolveReal(tool)
			if err != nil || !sameFileByPath(t, got, filepath.Join(realDir, tool)) {
				t.Fatalf("%s resolved %q, %v, want the tool after the replacement's directory", tool, got, err)
			}
			t.Setenv(replaceDepthKey(tool), "4")
			if _, _, err := occlude(tool, nil); err == nil || exitcode.Of(err) != exitcode.Internal {
				t.Errorf("%s at the depth limit: want an Internal refusal, got %v", tool, err)
			}
		})
	}
}

// A caller may exec the tool with no PATH at all: trufflehog runs git with one variable.
// The old Python stubs fell back to the default path, so the Go ones must (COI-5434).
func TestResolveRealUsesTheDefaultPathWhenPathIsUnsetOrEmpty(t *testing.T) {
	requireUnix(t)
	for name, set := range map[string]func(*testing.T){
		"empty": func(t *testing.T) { t.Setenv("PATH", "") },
		"unset": func(t *testing.T) {
			t.Setenv("PATH", "")
			if err := os.Unsetenv("PATH"); err != nil {
				t.Fatal(err)
			}
		},
	} {
		t.Run(name, func(t *testing.T) {
			set(t)
			got, err := ResolveRealExcluding("sh", t.TempDir())
			if err != nil {
				t.Fatalf("no PATH must search the default path: %v", err)
			}
			if !filepath.IsAbs(got) {
				t.Fatalf("want an absolute path, got %q", got)
			}
		})
	}
}

func TestResolveRealKeepsAnExplicitPathExclusive(t *testing.T) {
	requireUnix(t)
	t.Setenv("PATH", t.TempDir())
	if _, err := ResolveRealExcluding("sh", t.TempDir()); err == nil {
		t.Fatal("a PATH that names only an empty directory must not fall back to the default path")
	}
}
