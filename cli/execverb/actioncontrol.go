// Action cases: `must-refuse` and `must-admit` under an action run its assertions
// over canned final output, so a guardfile proves them with no spawn.
// See docs/negative-controls.md.

package execverb

import (
	"encoding/json"
	"fmt"

	"github.com/coilyco/umbra/http/guardfile"
	"github.com/coilyco/umbra/pkg/exitcode"
	"github.com/coilyco/umbra/pkg/negcontrol"
	"github.com/coilyco/umbra/pkg/stepflow"
)

// validateActionCases refuses a case with nothing to prove or an input the action
// does not declare, since either would pass without testing anything.
func validateActionCases(a guardfile.Action, inputNames map[string]bool) error {
	if len(a.Cases) == 0 {
		return nil
	}
	if !a.RejectEmpty && len(a.ReadBacks) == 0 && a.FailWhen == "" {
		return fmt.Errorf("execverb: action %q: a `must-refuse` or `must-admit` needs a `reject-empty`, `read-back` or `fail-when` to prove (fail-closed)", a.Name)
	}
	for _, ac := range a.Cases {
		for _, in := range ac.Inputs {
			if !inputNames[in.Name] {
				return fmt.Errorf("execverb: action %q: case %q binds input %q, which the action does not declare (fail-closed)", a.Name, ac.Label, in.Name)
			}
		}
	}
	return nil
}

// actionControls runs every action case in gf, in order.
func actionControls(gf *Guardfile) ([]negcontrol.Control, error) {
	actions, err := resolveExecActions(gf)
	if err != nil {
		return nil, err
	}
	var out []negcontrol.Control
	for i, ea := range actions {
		for _, ac := range gf.Actions[i].Cases {
			out = append(out, actionControl(gf, ea, ac))
		}
	}
	return out, nil
}

func actionControl(gf *Guardfile, ea execAction, ac guardfile.ActionCase) negcontrol.Control {
	argv := append(append([]string{}, gf.Group...), "action", ea.Name)
	which, err := actionVerdict(ea, ac)
	got := outcomeOf(err)
	if ac.Admit {
		return negcontrol.Control{Kind: "action admit", Rule: ea.Name + ": " + ac.Label, Argv: argv,
			Admits: true, Admitted: err == nil, Observed: got.String()}
	}
	_, without := actionVerdict(ea.without(which), ac)
	c := negcontrol.Control{Kind: "action refuse", Rule: ea.Name + ": " + ac.Label, Argv: argv,
		Refused: refusedByAssertion(err), LoadBearing: without == nil,
		Observed: got.String(), Without: outcomeOf(without).String()}
	if !c.Refused {
		c.Note = "no assertion refused the canned answer"
	}
	return c
}

// refusedByAssertion tells an assertion's own refusal from an expression that
// failed to evaluate, which is a broken guardfile and not a held rule.
func refusedByAssertion(err error) bool {
	coded := exitcode.From(err)
	return err != nil && coded != nil && coded.Code() == exitcode.Generic
}

func outcomeOf(err error) negcontrol.Outcome {
	if err == nil {
		return negcontrol.Outcome{}
	}
	o := negcontrol.Outcome{Code: exitcode.Generic, Text: err.Error()}
	if coded := exitcode.From(err); coded != nil {
		o.Code = coded.Code()
	}
	return o
}

// actionVerdict runs the assertions in the order a live action does and names the
// one that refused.
func actionVerdict(ea execAction, ac guardfile.ActionCase) (string, error) {
	vars := map[string]any{}
	for _, in := range ac.Inputs {
		vars[in.Name] = stepflow.CoerceScalar(in.Value)
	}
	raw, err := json.Marshal(execStepResponse([]byte(ac.Stdout), []byte(ac.Stderr), ac.Exit))
	if err != nil {
		return "", err
	}
	if err := applyRejectEmpty(ea, answerOf(raw)); err != nil {
		return "reject-empty", err
	}
	scope := stepflow.CondScope(vars, nil)
	for i := range ea.ReadBacks {
		one := ea
		one.ReadBacks = ea.ReadBacks[i : i+1]
		if err := applyReadBack(one, raw, scope); err != nil {
			return fmt.Sprintf("read-back %d", i), err
		}
	}
	if err := applyExecFailWhen(ea, raw, scope); err != nil {
		return "fail-when", err
	}
	return "", nil
}

// without is ea with the one named assertion removed.
func (ea execAction) without(which string) execAction {
	switch which {
	case "reject-empty":
		ea.RejectEmpty = false
	case "fail-when":
		ea.FailWhen = ""
	default:
		var i int
		if _, err := fmt.Sscanf(which, "read-back %d", &i); err == nil && i < len(ea.ReadBacks) {
			ea.ReadBacks = append(append([]guardfile.ReadBack{}, ea.ReadBacks[:i]...), ea.ReadBacks[i+1:]...)
		}
	}
	return ea
}
