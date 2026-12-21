package execverb

import (
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/coilyco/umbra/pkg/negcontrol"
)

// rmGuardfile is a shadowed rm whose only gate is paths-within, with the cases
// a seat guardfile would carry. gate is spliced in so a test can widen it.
func rmGuardfile(gate string) string {
	return `wrap rm {
	exec rm
	replace
	can run "*" {
		` + gate + `
		must-refuse "outside the shadow" {
			env "UMBRA_TEST_SHADOW" "{tmp}/shadow/projects"
			argv "{tmp}/elsewhere/x"
		}
		must-refuse "relative escape" {
			dir "{tmp}/shadow/projects"
			env "UMBRA_TEST_SHADOW" "{tmp}/shadow/projects"
			cwd "{tmp}/shadow/projects"
			argv "../../elsewhere/x"
		}
		must-refuse "link out of the shadow" {
			dir "{tmp}/shadow/projects"
			dir "{tmp}/outside"
			symlink "{tmp}/shadow/projects/link" "{tmp}/outside"
			env "UMBRA_TEST_SHADOW" "{tmp}/shadow/projects"
			argv "{tmp}/shadow/projects/link/f"
		}
		must-admit "inside the shadow" {
			env "UMBRA_TEST_SHADOW" "{tmp}/shadow/projects"
			argv "{tmp}/shadow/projects/x"
		}
		must-admit "inert when no root is named" {
			argv "{tmp}/elsewhere/x"
		}
	}
}`
}

const narrowGate = `gate paths-within {
			operands "positional"
			root-parent-env "UMBRA_TEST_SHADOW"
			reason "work inside the shadow"
		}`

func gateControlsFor(t *testing.T, src string) []negcontrol.Control {
	t.Helper()
	return controlsFor(t, src)
}

func TestGateCasesHoldForAnEnforcingGate(t *testing.T) {
	cs := gateControlsFor(t, rmGuardfile(narrowGate))
	if len(cs) != 5 {
		t.Fatalf("got %d controls, want one per case: %+v", len(cs), cs)
	}
	for _, c := range cs {
		if !c.Holds() {
			t.Errorf("%s %q does not hold: observed %s, without it %s", c.Kind, c.Rule, c.Observed, c.Without)
		}
		if c.Admits {
			continue
		}
		if !strings.Contains(c.Observed, "is outside the directories this call may touch") {
			t.Errorf("%q: observed %q, want the gate's own refusal", c.Rule, c.Observed)
		}
		if c.Without != "reached the upstream" {
			t.Errorf("%q without the gate: %s, want the call to reach the binary", c.Rule, c.Without)
		}
	}
}

// The done condition of COI-5433: a gate widened to a root that holds the
// refused operand admits it, and the control names the case.
func TestWidenedGateFailsItsRefusalCases(t *testing.T) {
	wide := `gate paths-within {
			operands "positional"
			root-parent-env "UMBRA_TEST_SHADOW"
			root "` + filepath.ToSlash(os.TempDir()) + `"
		}`
	cs := gateControlsFor(t, rmGuardfile(wide))
	_, failed := negcontrol.Summarize(cs)
	if len(failed) != 3 {
		t.Fatalf("failures = %v, want the three refusal cases", failed)
	}
	for _, c := range cs {
		if c.Admits {
			if !c.Holds() {
				t.Errorf("admit %q should still hold under a wider gate", c.Rule)
			}
			continue
		}
		if c.Holds() || c.Observed != "reached the upstream" {
			t.Errorf("%q: observed %q, want the widened gate to let the call through and fail", c.Rule, c.Observed)
		}
	}
}

func TestInertGateFailsItsRefusalCases(t *testing.T) {
	inert := `gate paths-within {
			operands "positional"
			root-parent-env "UMBRA_TEST_NOT_THE_VARIABLE"
		}`
	_, failed := negcontrol.Summarize(gateControlsFor(t, rmGuardfile(inert)))
	if len(failed) != 3 {
		t.Fatalf("failures = %v, want the three refusal cases", failed)
	}
}

func TestMustAdmitFailsWhenTheGateRefuses(t *testing.T) {
	cs := gateControlsFor(t, `wrap rm {
	exec rm
	replace
	can run "*" {
		gate paths-within {
			operands "positional"
			root-parent-env "UMBRA_TEST_SHADOW"
		}
		must-admit "a path the shadow should allow" {
			env "UMBRA_TEST_SHADOW" "{tmp}/shadow/projects"
			argv "{tmp}/other/x"
		}
	}
}`)
	_, failed := negcontrol.Summarize(cs)
	if len(failed) != 1 || !strings.Contains(failed[0], "refused a call it must admit") {
		t.Fatalf("failures = %v, want the admit case named", failed)
	}
}

// Ambient variables must not reach a case, and the case must not leak out.
func TestGateCasesAreHermetic(t *testing.T) {
	narrow := t.TempDir()
	t.Setenv("UMBRA_TEST_ROOTS", narrow)
	t.Setenv("UMBRA_TEST_UNRELATED", "kept")
	before, _ := os.Getwd()
	cs := gateControlsFor(t, `wrap rm {
	exec rm
	replace
	can run "*" {
		gate paths-within {
			operands "positional"
			root-env "UMBRA_TEST_ROOTS"
		}
		must-admit "ambient root does not leak in" {
			argv "{tmp}/anywhere/x"
		}
	}
}`)
	if len(cs) != 1 || !cs[0].Holds() {
		t.Fatalf("controls = %+v, want the inert admit to hold with the ambient root cleared", cs)
	}
	if got := os.Getenv("UMBRA_TEST_ROOTS"); got != narrow {
		t.Errorf("UMBRA_TEST_ROOTS = %q after the run, want it restored to %q", got, narrow)
	}
	if os.Getenv("UMBRA_TEST_UNRELATED") != "kept" {
		t.Error("an unrelated variable was not restored")
	}
	if after, _ := os.Getwd(); after != before {
		t.Errorf("working directory = %q after the run, want %q", after, before)
	}
}

func TestGateCaseFixtureCannotLeaveItsDirectory(t *testing.T) {
	gf, err := Parse([]byte(`wrap rm {
	exec rm
	replace
	can run "*" {
		gate paths-within {
			operands "positional"
			root-env "UMBRA_TEST_ROOTS"
		}
		must-refuse "escape" {
			dir "{tmp}/../escaped"
			env "UMBRA_TEST_ROOTS" "{tmp}/a"
			argv "x"
		}
	}
}`))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if _, err := NegativeControls(t.Context(), gf); err == nil || !strings.Contains(err.Error(), "leaves the case directory") {
		t.Fatalf("err = %v, want the fixture refused", err)
	}
}

func TestGateCaseParseRefusals(t *testing.T) {
	gate := `gate paths-within { operands "positional"
			root-env "X" }`
	cases := map[string]string{
		"no gate on the grant":  `can run "*" { must-refuse "a" { argv "x" } }`,
		"two gates, none named": `can run "*" { ` + gate + ` ` + gate + ` must-refuse "a" { argv "x" } }`,
		"unknown gate name":     `can run "*" { ` + gate + ` must-refuse "a" gate="nope" { argv "x" } }`,
		"missing argv":          `can run "*" { ` + gate + ` must-refuse "a" { env "X" "1" } }`,
		"bad env":               `can run "*" { ` + gate + ` must-refuse "a" { env "X=1" "1"  argv "x" } }`,
		"env twice":             `can run "*" { ` + gate + ` must-refuse "a" { env "X" "1"  env "X" "2" argv "x" } }`,
		"fixture off tmp":       `can run "*" { ` + gate + ` must-refuse "a" { dir "/etc/x" argv "x" } }`,
		"unknown child":         `can run "*" { ` + gate + ` must-refuse "a" { nope "x" argv "x" } }`,
		"unknown property":      `can run "*" { ` + gate + ` must-refuse "a" colour="red" { argv "x" } }`,
		"no label":              `can run "*" { ` + gate + ` must-refuse { argv "x" } }`,
	}
	for name, grant := range cases {
		t.Run(name, func(t *testing.T) {
			if _, err := Parse([]byte("wrap rm {\n exec rm\n replace\n " + grant + "\n}")); err == nil {
				t.Fatal("Parse accepted it, want a fail-closed error")
			}
		})
	}
}

// A grant case carries its own grants file as a fixture with content, and a HOME
// that points at the case, so the proof never reads the host's real grants.
func TestGateCasesProveARoleGrantOutsideTheRoots(t *testing.T) {
	src := `wrap rm {
	exec rm
	replace
	can run "*" {
		gate paths-within {
			operands "positional"
			root-parent-env "UMBRA_TEST_SHADOW"
			grants-file "~/grants.txt"
			grants-role-env "UMBRA_TEST_ROLE"
		}
		must-admit "a granted file outside the shadow" {
			env "UMBRA_TEST_SHADOW" "{tmp}/shadow/projects"
			env "UMBRA_TEST_ROLE" "ops"
			env "HOME" "{tmp}/home"
			file "{tmp}/home/grants.txt" "delete ops 2099-12-31T23:59Z {tmp}/outside/token"
			file "{tmp}/outside/token"
			argv "{tmp}/outside/token"
		}
		must-refuse "an ended grant" {
			env "UMBRA_TEST_SHADOW" "{tmp}/shadow/projects"
			env "UMBRA_TEST_ROLE" "ops"
			env "HOME" "{tmp}/home"
			file "{tmp}/home/grants.txt" "delete ops 2000-01-01T00:00Z {tmp}/outside/token"
			file "{tmp}/outside/token"
			argv "{tmp}/outside/token"
		}
		must-refuse "another role" {
			env "UMBRA_TEST_SHADOW" "{tmp}/shadow/projects"
			env "UMBRA_TEST_ROLE" "other"
			env "HOME" "{tmp}/home"
			file "{tmp}/home/grants.txt" "delete ops 2099-12-31T23:59Z {tmp}/outside/token"
			file "{tmp}/outside/token"
			argv "{tmp}/outside/token"
		}
		must-refuse "recursive over a granted file" {
			env "UMBRA_TEST_SHADOW" "{tmp}/shadow/projects"
			env "UMBRA_TEST_ROLE" "ops"
			env "HOME" "{tmp}/home"
			file "{tmp}/home/grants.txt" "delete ops 2099-12-31T23:59Z {tmp}/outside/token"
			file "{tmp}/outside/token"
			argv "-r" "{tmp}/outside/token"
		}
	}
}`
	cs := gateControlsFor(t, src)
	if len(cs) != 4 {
		t.Fatalf("got %d controls, want one per case: %+v", len(cs), cs)
	}
	for _, c := range cs {
		if !c.Holds() {
			t.Errorf("%s %q does not hold: observed %s, without it %s", c.Kind, c.Rule, c.Observed, c.Without)
		}
	}
}
