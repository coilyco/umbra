package execverb

import (
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"
)

type fakeProc struct {
	ppid int
	env  map[string]string
	comm string
}

type fakeProcs map[int]fakeProc

func (f fakeProcs) parent(pid int) (int, bool) {
	p, ok := f[pid]
	return p.ppid, ok
}

func (f fakeProcs) envValue(pid int, name string) (string, bool) {
	v, ok := f[pid].env[name]
	return v, ok
}

func (f fakeProcs) comm(pid int) string { return f[pid].comm }

func scopeFor(t *testing.T, sessionEnv string, table procTable, matches ...int) processScope {
	t.Helper()
	return processScope{style: "pkill", sessionEnv: sessionEnv, table: table,
		list: func([]string) ([]int, error) { return matches, nil }}
}

func realScope(t *testing.T, style string) processScope {
	t.Helper()
	if _, err := exec.LookPath("pgrep"); err != nil {
		t.Skip("no pgrep on this host")
	}
	if _, err := os.Stat("/proc/self/stat"); err != nil {
		t.Skip("no /proc on this host")
	}
	return processScope{style: style, table: hostProcs{}, list: pgrepList}
}

// helperCopy copies the test binary under a unique name for pgrep to select on.
// /usr/bin/sleep is a multicall link that dispatches on argv[0], so it cannot.
func helperCopy(t *testing.T, name string) string {
	t.Helper()
	raw, err := os.ReadFile(os.Args[0])
	if err != nil {
		t.Fatal(err)
	}
	bin := filepath.Join(t.TempDir(), name)
	if err := os.WriteFile(bin, raw, 0o700); err != nil {
		t.Fatal(err)
	}
	return bin
}

// TestHelperSleep is the body of the helper process, not a test.
func TestHelperSleep(t *testing.T) {
	if os.Getenv("UMBRA_SCOPE_HELPER") == "" {
		t.Skip("helper process body")
	}
	time.Sleep(5 * time.Minute)
}

// startOwn runs a uniquely named helper as a child of the test process, the way a
// seat's own background job is a child of its shell.
func startOwn(t *testing.T, name string) {
	t.Helper()
	cmd := exec.Command(helperCopy(t, name), "-test.run=^TestHelperSleep$")
	cmd.Env = append(os.Environ(), "UMBRA_SCOPE_HELPER=1")
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })
	waitFor(t, func() bool { return exec.Command("pgrep", "-x", name).Run() == nil })
}

// startOrphan runs the helper reparented away from the test process, which stands
// in for another seat's process on the same host.
func startOrphan(t *testing.T, name string) {
	t.Helper()
	bin := helperCopy(t, name)
	cmd := exec.Command("sh", "-c", `("$1" -test.run='^TestHelperSleep$' >/dev/null 2>&1 &)`, "sh", bin)
	cmd.Env = append(os.Environ(), "UMBRA_SCOPE_HELPER=1")
	if err := cmd.Run(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = exec.Command("pkill", "-x", name).Run() })
	waitFor(t, func() bool { return exec.Command("pgrep", "-x", name).Run() == nil })
}

func waitFor(t *testing.T, ok func() bool) {
	t.Helper()
	for i := 0; i < 100; i++ {
		if ok() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("process did not appear")
}

// A host-wide pattern names every process on the host, so the gate refuses it.
func TestProcessScopeRefusesHostWidePkill(t *testing.T) {
	p := realScope(t, "pkill")
	for _, argv := range [][]string{{"-f", "."}, {"-9", "-f", "."}, {"-u", "root"}} {
		if err := p.check(argv); err == nil {
			t.Fatalf("pkill %v was admitted", argv)
		}
	}
}

// A seat's own child is signalled freely, and the same pattern naming a process
// of another seat is refused.
func TestProcessScopeAdmitsOwnChildOnly(t *testing.T) {
	p := realScope(t, "pkill")
	startOwn(t, "umbra-own-5883")
	if err := p.check([]string{"-9", "-x", "umbra-own-5883"}); err != nil {
		t.Fatalf("own child refused: %v", err)
	}
	startOrphan(t, "umbra-oth-5883")
	err := p.check([]string{"-x", "umbra-oth-5883"})
	if err == nil || !strings.Contains(err.Error(), "not a descendant of this seat") {
		t.Fatalf("a process outside the seat was admitted or explained wrongly: %v", err)
	}
}

func TestProcessScopeKillallStyle(t *testing.T) {
	p := realScope(t, "killall")
	startOwn(t, "umbra-kall-5883")
	if err := p.check([]string{"-9", "umbra-kall-5883"}); err != nil {
		t.Fatalf("own child refused: %v", err)
	}
	startOrphan(t, "umbra-koth-5883")
	if err := p.check([]string{"umbra-koth-5883"}); err == nil {
		t.Fatal("killall of a process outside the seat was admitted")
	}
	if err := p.check([]string{"-r", "."}); err == nil {
		t.Fatal("killall -r . was admitted")
	}
}

// A pattern matching nothing signals nothing.
func TestProcessScopeAdmitsNoMatch(t *testing.T) {
	p := realScope(t, "pkill")
	if err := p.check([]string{"-f", "^no-such-process-5883$"}); err != nil {
		t.Fatalf("an empty match was refused: %v", err)
	}
}

func TestProcessScopeRefusesCallingShellAndSeat(t *testing.T) {
	self, parent := os.Getpid(), os.Getppid()
	table := fakeProcs{self: {ppid: parent}, parent: {ppid: 500}, 500: {ppid: 1}}
	for _, match := range []int{parent, 500} {
		err := scopeFor(t, "", table, match).check([]string{"-f", "x"})
		if err == nil || !strings.Contains(err.Error(), "calling shell or seat") {
			t.Fatalf("match %d: want the calling-shell refusal, got %v", match, err)
		}
	}
}

// With a session variable the seat reaches up through every ancestor sharing its
// value, so a job started by a sibling shell of the same seat is the seat's own.
func TestProcessScopeSessionEnvWidensToTheSeat(t *testing.T) {
	t.Setenv("SEAT_SESSION_TEST", "db78")
	self, parent := os.Getpid(), os.Getppid()
	env := map[string]string{"SEAT_SESSION_TEST": "db78"}
	table := fakeProcs{
		self: {ppid: parent}, parent: {ppid: 500, env: env},
		500: {ppid: 400, env: env}, 400: {ppid: 300, env: map[string]string{"SEAT_SESSION_TEST": "aq55"}},
		300: {ppid: 1}, 600: {ppid: 500, comm: "sleep"}, 700: {ppid: 400, comm: "sleep"},
	}
	p := scopeFor(t, "SEAT_SESSION_TEST", table, 600)
	if err := p.check([]string{"sleep"}); err != nil {
		t.Fatalf("a sibling shell's job in the same seat was refused: %v", err)
	}
	p = scopeFor(t, "SEAT_SESSION_TEST", table, 700)
	if err := p.check([]string{"sleep"}); err == nil {
		t.Fatal("a process under another seat's root was admitted")
	}
	noEnv := scopeFor(t, "", table, 600)
	if err := noEnv.check([]string{"sleep"}); err == nil {
		t.Fatal("without session-env a sibling shell's job should fall outside the calling shell")
	}
}

func TestProcessScopeRefusesWhatItCannotBound(t *testing.T) {
	p := processScope{style: "pkill", table: fakeProcs{}, list: func([]string) ([]int, error) {
		return nil, os.ErrNotExist
	}}
	if err := p.check([]string{"-f", "x"}); err == nil {
		t.Fatal("an unlistable match was admitted")
	}
	for _, argv := range [][]string{{}, {"-9"}} {
		if err := (processScope{style: "pkill", table: fakeProcs{}}).check(argv); err == nil {
			t.Fatalf("pkill %v was admitted", argv)
		}
	}
	if err := (processScope{style: "killall", table: fakeProcs{}}).check([]string{"-g", "x"}); err == nil {
		t.Fatal("an unread killall flag was admitted")
	}
	if err := (processScope{style: "pkill", table: fakeProcs{}}).check([]string{"--help"}); err != nil {
		t.Fatalf("help selects nothing and should pass: %v", err)
	}
}

func TestPkillSelectors(t *testing.T) {
	for _, tc := range []struct {
		argv []string
		want []string
	}{
		{[]string{"-9", "-f", "git commit"}, []string{"-f", "git commit"}},
		{[]string{"-SIGTERM", "foo"}, []string{"foo"}},
		{[]string{"-USR1", "foo"}, []string{"foo"}},
		{[]string{"--signal", "KILL", "-x", "foo"}, []string{"-x", "foo"}},
		{[]string{"--signal=9", "foo"}, []string{"foo"}},
		{[]string{"-P", "123", "foo"}, []string{"-P", "123", "foo"}},
		{[]string{"-P123", "foo"}, []string{"-P123", "foo"}},
		{[]string{"-U", "1000", "-e", "foo"}, []string{"-U", "1000", "foo"}},
	} {
		got, err := pkillSelectors(tc.argv)
		if err != nil || !reflect.DeepEqual(got, [][]string{tc.want}) {
			t.Errorf("pkill %v: got %v, %v want %v", tc.argv, got, err, tc.want)
		}
	}
}

func TestKillallSelectors(t *testing.T) {
	got, err := killallSelectors([]string{"-9", "-q", "-u", "kai", "-I", "a", "b"})
	want := [][]string{{"-u", "kai", "-x", "-i", "--", "a"}, {"-u", "kai", "-x", "-i", "--", "b"}}
	if err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("got %v, %v want %v", got, err, want)
	}
	got, _ = killallSelectors([]string{"-r", "-s", "TERM", "py.*"})
	if want := [][]string{{"--", "py.*"}}; !reflect.DeepEqual(got, want) {
		t.Fatalf("regex: got %v want %v", got, want)
	}
}

func TestBuildProcessScopeFailsClosed(t *testing.T) {
	for _, gs := range []GateSpec{
		{Name: gateProcessScope},
		{Name: gateProcessScope, Options: map[string][]string{"style": {"kill"}}},
		{Name: gateProcessScope, Options: map[string][]string{"style": {"pkill"}, "nope": {"x"}}},
		{Name: gateProcessScope, Options: map[string][]string{"style": {"pkill", "killall"}}},
		{Name: gateProcessScope, Patterns: []string{"x"}, Options: map[string][]string{"style": {"pkill"}}},
	} {
		if _, err := buildProcessScope(gs); err == nil {
			t.Errorf("%+v built", gs)
		}
	}
	gate, err := buildProcessScope(GateSpec{Name: gateProcessScope, Options: map[string][]string{
		"style": {"pkill"}, "session-env": {"AOS_NATIVE_SESSION"}, "reason": {"r"}}})
	if err != nil {
		t.Fatal(err)
	}
	if err := gate([]string{"--help"}); err != nil {
		t.Fatalf("the built gate refused help: %v", err)
	}
}
