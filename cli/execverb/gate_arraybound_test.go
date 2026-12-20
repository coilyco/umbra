package execverb

import (
	"strings"
	"testing"

	"github.com/coilyco/umbra/pkg/negcontrol"
)

// batchGuardfile is a shadowed rm that takes at most three operands, and a tag
// verb that takes one to two --label flags. bound is spliced in for the rm gate.
func batchGuardfile(bound string) string {
	return `wrap rm {
	exec rm
	replace
	can run "*" {
		` + bound + `
		must-refuse "four operands" { argv "a" "b" "c" "d" }
		must-refuse "four operands behind a flag" { argv "-f" "a" "b" "c" "d" }
		must-admit "three operands" { argv "a" "b" "c" }
		must-admit "a flag is not an operand" { argv "-rf" "a" "b" "c" }
	}
}`
}

const threeOperands = `gate array-bound { operands "positional"; max-items "3"; reason "delete in batches of three" }`

func TestArrayBoundCasesHoldForAnEnforcingGate(t *testing.T) {
	cs := controlsFor(t, batchGuardfile(threeOperands))
	if len(cs) != 4 {
		t.Fatalf("got %d controls, want one per case: %+v", len(cs), cs)
	}
	for _, c := range cs {
		if !c.Holds() {
			t.Errorf("%s %q does not hold: observed %s, without it %s", c.Kind, c.Rule, c.Observed, c.Without)
		}
		if !c.Admits && !strings.Contains(c.Observed, "operands has 4 items, more than the maximum 3: delete in batches of three") {
			t.Errorf("%q: observed %q, want the gate's own refusal with its reason", c.Rule, c.Observed)
		}
	}
}

// A bound widened past the refused call admits it, and the control names the case.
func TestWidenedArrayBoundFailsItsRefusalCases(t *testing.T) {
	cs := controlsFor(t, batchGuardfile(`gate array-bound { operands "positional"; max-items "9" }`))
	_, failed := negcontrol.Summarize(cs)
	if len(failed) != 2 {
		t.Fatalf("failures = %v, want the two refusal cases", failed)
	}
}

// A bound narrowed below a call it has to admit fails the admit cases.
func TestNarrowedArrayBoundFailsItsAdmitCases(t *testing.T) {
	cs := controlsFor(t, batchGuardfile(`gate array-bound { operands "positional"; max-items "2" }`))
	_, failed := negcontrol.Summarize(cs)
	if len(failed) != 2 {
		t.Fatalf("failures = %v, want the two admit cases", failed)
	}
}

func TestFlagCountsAreBoundedPerOccurrence(t *testing.T) {
	gf := `wrap rm {
	exec rm
	replace
	can run "*" {
		gate array-bound { flag "--label"; min-items "1"; max-items "2" }
		must-refuse "no label" { argv "x" }
		must-refuse "three labels" { argv "--label" "a" "--label=b" "--label" "c" }
		must-admit "two labels" { argv "--label" "a" "--label=b" }
		must-admit "words after -- are not flags" { argv "--label" "a" "--" "--label" "--label" }
	}
}`
	for _, c := range controlsFor(t, gf) {
		if !c.Holds() {
			t.Errorf("%s %q does not hold: observed %s", c.Kind, c.Rule, c.Observed)
		}
	}
}

func TestArrayBoundCountsOnlyTheNamedFlag(t *testing.T) {
	b := arrayBound{subject: "--label", flag: "--label"}
	if got := b.count([]string{"--labels", "a", "--label-x=1", "-l", "a", "--label", "z"}); got != 1 {
		t.Fatalf("count = %d, want 1: only the exact flag counts", got)
	}
}

func TestArrayBoundMisconfigurationFailsTheBuild(t *testing.T) {
	for name, opts := range map[string]string{
		"counts nothing":      `max-items "3"`,
		"bounds nothing":      `operands "positional"`,
		"min above max":       `operands "positional"; min-items "4"; max-items "3"`,
		"negative":            `operands "positional"; max-items "-1"`,
		"not a number":        `operands "positional"; max-items "many"`,
		"unknown grammar":     `operands "find"; max-items "3"`,
		"flag without dashes": `flag "label"; max-items "3"`,
		"both subjects":       `operands "positional"; flag "--label"; max-items "3"`,
		"unknown option":      `operands "positional"; max-items "3"; per-call "yes"`,
	} {
		t.Run(name, func(t *testing.T) {
			gf, err := Parse([]byte(batchGuardfile("gate array-bound { " + opts + " }")))
			if err == nil {
				_, err = buildGates(gf.Grants[0])
			}
			if err == nil {
				t.Fatal("a gate that could not bound anything built")
			}
		})
	}
}

func TestZeroIsALegitimateMaximum(t *testing.T) {
	b := arrayBound{subject: "operands", max: ptr(0)}
	if err := b.check(nil); err != nil {
		t.Fatalf("no operands refused by a zero maximum: %v", err)
	}
	if err := b.check([]string{"a"}); err == nil {
		t.Fatal("one operand admitted by a zero maximum")
	}
}

func ptr(n int) *int { return &n }
