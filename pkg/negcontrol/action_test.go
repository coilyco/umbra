package negcontrol

import (
	"errors"
	"testing"

	"github.com/coilyco/umbra/pkg/exitcode"
)

// refusers builds a run where each named assertion refuses unless it is skipped.
func refusers(names ...string) ActionRun {
	return func(skip string) (string, error) {
		for _, n := range names {
			if n != skip {
				return n, exitcode.New(exitcode.Generic, "action_failed", errors.New(n+" refused"), "")
			}
		}
		return "", nil
	}
}

func TestJudgeActionHoldsForOneRefusingAssertion(t *testing.T) {
	c := JudgeAction([]string{"x"}, "r", false, refusers("read-back 0"))
	if !c.Holds() || !c.LoadBearing || !c.Refused {
		t.Fatalf("one refusing assertion did not hold: %+v", c)
	}
}

func TestJudgeActionNamesARedundantAssertion(t *testing.T) {
	c := JudgeAction([]string{"x"}, "r", false, refusers("read-back 0", "fail-when"))
	if c.Holds() || c.LoadBearing {
		t.Fatalf("two refusing assertions counted as proved: %+v", c)
	}
}

func TestJudgeActionDoesNotCountABrokenExpressionAsARefusal(t *testing.T) {
	broken := func(string) (string, error) {
		return "read-back 0", exitcode.New(exitcode.UserError, "user_error", errors.New("bad expression"), "")
	}
	c := JudgeAction([]string{"x"}, "r", false, broken)
	if c.Refused || c.Holds() || c.Note == "" {
		t.Fatalf("an evaluation error counted as a refusal: %+v", c)
	}
}

func TestJudgeActionAdmitHoldsOnlyWhenEveryAssertionPasses(t *testing.T) {
	if c := JudgeAction(nil, "r", true, refusers()); !c.Holds() || c.Kind != "action admit" {
		t.Errorf("a passing answer was not admitted: %+v", c)
	}
	if c := JudgeAction(nil, "r", true, refusers("fail-when")); c.Holds() {
		t.Errorf("a refused answer held its must-admit: %+v", c)
	}
}
