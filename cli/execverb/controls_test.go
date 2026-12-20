package execverb

import (
	"context"
	"strings"
	"testing"

	"github.com/coilyco/umbra/pkg/negcontrol"
)

func controlsFor(t *testing.T, src string) []negcontrol.Control {
	t.Helper()
	gf, err := Parse([]byte(src))
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	cs, err := NegativeControls(context.Background(), gf)
	if err != nil {
		t.Fatalf("NegativeControls: %v", err)
	}
	return cs
}

func TestNegativeControlsHoldForEnforcedRules(t *testing.T) {
	cs := controlsFor(t, `wrap ward gh {
		exec gh
		replace
		default-allow { reason "test fixture: one boundary named" }
		withhold pr merge { reason "merges stay with the lane" }
		never run "repo delete"
	}`)
	if len(cs) != 2 {
		t.Fatalf("got %d controls, want one per rule: %+v", len(cs), cs)
	}
	for _, c := range cs {
		if !c.Holds() {
			t.Errorf("%s %q does not hold: observed %s, without it %s", c.Kind, c.Rule, c.Observed, c.Without)
		}
		// A replacement under default-allow forwards the call once either rule is gone.
		if c.Without != "reached the upstream" {
			t.Errorf("%s %q without the rule: %s, want the call to reach the binary", c.Kind, c.Rule, c.Without)
		}
	}
}

// The umbra#8120 shape: a covering parent grant. The control must see the
// never path reach the binary once the rule is gone.
func TestNegativeControlUnderCoveringGrant(t *testing.T) {
	cs := controlsFor(t, `wrap ward git {
		exec git
		can run reflog
		never run "reflog expire"
	}`)
	if len(cs) != 1 || !cs[0].Holds() || cs[0].Without != "reached the upstream" {
		t.Fatalf("controls = %+v, want one holding control whose removal spawns", cs)
	}
}

// The gate as a test: a rule the run cannot hold is named, never dropped.
func TestSummarizeControlsNamesEveryFailure(t *testing.T) {
	held, failed := negcontrol.Summarize([]negcontrol.Control{
		{Kind: "never", Rule: "a", Refused: true, LoadBearing: true},
		{Kind: "never", Rule: "b", Refused: true, LoadBearing: false, Observed: "exit 2: x", Without: "exit 2: x"},
		{Kind: "withhold", Rule: "c", Refused: false, LoadBearing: true, Observed: "reached the upstream"},
	})
	if held != 1 || len(failed) != 2 {
		t.Fatalf("held=%d failed=%v, want 1 held and both failures named", held, failed)
	}
	if !strings.Contains(failed[0], "removing it changes nothing") || !strings.Contains(failed[1], "not refused by its own text") {
		t.Errorf("failures = %v, want each reason stated", failed)
	}
}

const findShadowGuardfile = `wrap ward fs find {
    exec find
    replace
    can run "*" {
        allow-operand "{}" ";" "+"
        gate paths-within { operands "find"; root-env "TEST_FS_ROOTS" }
    }
}`

func TestAllowOperandControlHoldsAndIgnoresTheCallersEnvironment(t *testing.T) {
	// A root that excludes the tokens would refuse them if the gate answered.
	t.Setenv("TEST_FS_ROOTS", t.TempDir())
	for _, src := range []string{findExecGuardfile, findShadowGuardfile} {
		cs := controlsFor(t, src)
		if len(cs) != 1 || cs[0].Kind != "allow-operand" {
			t.Fatalf("want one allow-operand control, got %+v", cs)
		}
		if !cs[0].Holds() {
			t.Errorf("does not hold: %+v", cs[0])
		}
		if cs[0].Observed != "reached the upstream" || !strings.Contains(cs[0].Without, "shell metacharacter rejected") {
			t.Errorf("observed %q, without %q", cs[0].Observed, cs[0].Without)
		}
	}
}

func TestAllowOperandControlFailsWhenTheGateAdmitsMoreThanTheTokens(t *testing.T) {
	// A gate that lets a token with a pipe through is a widened exit.
	policyWide := func(admitted, variant, without negcontrol.Outcome) negcontrol.Control {
		return negcontrol.JudgeExit("allow-operand", "*", []string{"{}"}, admitted, variant, without, "shell metacharacter rejected", 2)
	}
	spawned := negcontrol.Outcome{Spawned: true}
	refused := negcontrol.Outcome{Code: 2, Text: "policy: shell metacharacter rejected: arg x"}
	for name, c := range map[string]negcontrol.Control{
		"a token with extra bytes spawns":   policyWide(spawned, spawned, refused),
		"the named tokens are refused":      policyWide(refused, refused, refused),
		"removing the exit changes nothing": policyWide(spawned, refused, spawned),
	} {
		if c.Holds() {
			t.Errorf("%s: want the control to fail, got %+v", name, c)
		}
		if c.Note == "" {
			t.Errorf("%s: a failure must say why", name)
		}
	}
	if !policyWide(spawned, refused, refused).Holds() {
		t.Error("the shipped shape must hold")
	}
}

func TestNegativeControlsRunBesideAnEmbedGrant(t *testing.T) {
	cs := controlsFor(t, `wrap ward ops kube {
	exec python3
	can run get {
		argv "-I"
		embed "kubectl_read.py"
		sealed
	}
	never run delete
}`)
	if len(cs) != 1 || !cs[0].Holds() {
		t.Fatalf("controls = %+v, want the one never rule to hold", cs)
	}
}
