package negcontrol

import "github.com/coilyco/umbra/pkg/exitcode"

// ActionRun runs an action's assertions over one canned answer with the named
// assertion removed ("" removes none), and names the assertion that refused.
type ActionRun func(skip string) (which string, err error)

// JudgeAction judges one `must-refuse` or `must-admit` case. A refusal holds only
// if removing the one refusing assertion lets the answer through.
func JudgeAction(argv []string, rule string, admit bool, run ActionRun) Control {
	which, err := run("")
	got := OutcomeOf(err)
	if admit {
		return Control{Kind: "action admit", Rule: rule, Argv: argv,
			Admits: true, Admitted: err == nil, Observed: got.String()}
	}
	_, without := run(which)
	c := Control{Kind: "action refuse", Rule: rule, Argv: argv,
		Refused: RefusedByAssertion(err), LoadBearing: without == nil,
		Observed: got.String(), Without: OutcomeOf(without).String()}
	if !c.Refused {
		c.Note = "no assertion refused the canned answer"
	}
	return c
}

// RefusedByAssertion tells an assertion's own refusal from an expression that
// failed to evaluate, which is a broken guardfile and not a held rule.
func RefusedByAssertion(err error) bool {
	coded := exitcode.From(err)
	return err != nil && coded != nil && coded.Code() == exitcode.Generic
}

// OutcomeOf reads an assertion's error as the outcome a live call would show.
func OutcomeOf(err error) Outcome {
	if err == nil {
		return Outcome{}
	}
	o := Outcome{Code: exitcode.Generic, Text: err.Error()}
	if coded := exitcode.From(err); coded != nil {
		o.Code = coded.Code()
	}
	return o
}
