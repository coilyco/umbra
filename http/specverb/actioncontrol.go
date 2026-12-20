// Action cases: `must-refuse` and `must-admit` under an action run its read-back
// and fail-when over a canned final response, so a guardfile proves them with
// nothing sent. See docs/negative-controls.md.

package specverb

import (
	"encoding/json"
	"fmt"

	"github.com/coilyco/umbra/http/guardfile"
	"github.com/coilyco/umbra/pkg/negcontrol"
	"github.com/coilyco/umbra/pkg/stepflow"
)

// validateActionCases refuses a case that would pass without testing anything:
// nothing to prove, an undeclared input, an exec answer, or a body not JSON.
func validateActionCases(a guardfile.Action) error {
	if len(a.Cases) == 0 {
		return nil
	}
	if len(a.ReadBacks) == 0 && a.FailWhen == "" {
		return fmt.Errorf("specverb: action %q: a `must-refuse` or `must-admit` needs a `read-back` or `fail-when` to prove (fail-closed)", a.Name)
	}
	declared := map[string]bool{}
	for _, in := range a.Inputs {
		declared[in.Name] = true
	}
	for _, ac := range a.Cases {
		if err := validateActionCase(a.Name, ac, declared); err != nil {
			return err
		}
		if a.Collect != nil {
			if err := validateCollectCase(a.Name, ac); err != nil {
				return err
			}
		}
	}
	return nil
}

func validateActionCase(action string, ac guardfile.ActionCase, declared map[string]bool) error {
	for _, in := range ac.Inputs {
		if !declared[in.Name] {
			return fmt.Errorf("specverb: action %q: case %q binds input %q, which the action does not declare (fail-closed)", action, ac.Label, in.Name)
		}
	}
	if ac.Stdout != "" || ac.Stderr != "" || ac.Exit != 0 {
		return fmt.Errorf("specverb: action %q: case %q sets `stdout`, `stderr` or `exit`, which are exec answers, and an http case sets `body` (fail-closed)", action, ac.Label)
	}
	if ac.Body != "" && !json.Valid([]byte(ac.Body)) {
		return fmt.Errorf("specverb: action %q: case %q: `body` is not valid JSON (fail-closed)", action, ac.Label)
	}
	return nil
}

// validateCollectCase holds a collect case to what a live collect emits: the
// accumulated list, so its `body` is that JSON array and never absent.
func validateCollectCase(action string, ac guardfile.ActionCase) error {
	var list []any
	if err := json.Unmarshal([]byte(ac.Body), &list); err != nil {
		return fmt.Errorf("specverb: action %q: case %q: a `collect` action's `body` is the accumulated list, so it must be a JSON array (fail-closed)", action, ac.Label)
	}
	return nil
}

// actionControls runs every action case in gf over the spec, in order. A
// guardfile with no case never parses the spec here.
func actionControls(gf *guardfile.Guardfile, specBytes []byte) ([]negcontrol.Control, error) {
	cased := false
	for _, a := range gf.Actions {
		cased = cased || len(a.Cases) > 0
	}
	if !cased {
		return nil, nil
	}
	sp, err := parseSwagger(specBytes)
	if err != nil {
		return nil, err
	}
	gf, err = expandWildcards(sp, gf)
	if err != nil {
		return nil, err
	}
	actions, err := resolveActions(sp, gf, grantedGrants(gf))
	if err != nil {
		return nil, err
	}
	var out []negcontrol.Control
	for _, ad := range actions {
		argv := append(append([]string{}, gf.Group...), "action", ad.Name)
		if ad.isMount() {
			argv = append(append([]string{}, gf.Group...), ad.MountVerb, ad.MountResource)
		}
		for _, ac := range ad.Cases {
			out = append(out, negcontrol.JudgeAction(argv, ad.Name+": "+ac.Label, ac.Admit, func(skip string) (string, error) {
				return actionVerdict(ad.without(skip), ac)
			}))
		}
	}
	return out, nil
}

// actionVerdict runs the assertions in a live action's order and names the one
// that refused. The body binds under the final name, as a live last response does.
func actionVerdict(ad actionDescriptor, ac guardfile.ActionCase) (string, error) {
	vars := map[string]any{}
	for _, in := range ac.Inputs {
		vars[in.Name] = stepflow.CoerceScalar(in.Value)
	}
	raw := []byte(ac.Body)
	if name := ad.finalBinding(); name != "" {
		var decoded any
		if len(raw) > 0 {
			if err := json.Unmarshal(raw, &decoded); err != nil {
				return "", err
			}
		}
		vars[name] = decoded
	}
	scope := stepflow.CondScope(vars, nil)
	for i := range ad.ReadBacks {
		if err := stepflow.CheckReadBacks(ad.Name, ad.ReadBacks[i:i+1], raw, scope); err != nil {
			return fmt.Sprintf("read-back %d", i), err
		}
	}
	if err := applyFailWhen(ad, raw, scope); err != nil {
		return "fail-when", err
	}
	return "", nil
}

// finalBinding is the name a live run binds the last response to, if any.
func (ad actionDescriptor) finalBinding() string {
	if ad.isCollect() {
		return ad.Collect.As
	}
	if ad.isCall() {
		return ad.Calls[len(ad.Calls)-1].As
	}
	return ad.As
}

// without is ad with the one named assertion removed.
func (ad actionDescriptor) without(which string) actionDescriptor {
	if which == "fail-when" {
		ad.FailWhen = ""
		return ad
	}
	var i int
	if _, err := fmt.Sscanf(which, "read-back %d", &i); err == nil && i < len(ad.ReadBacks) {
		ad.ReadBacks = append(append([]guardfile.ReadBack{}, ad.ReadBacks[:i]...), ad.ReadBacks[i+1:]...)
	}
	return ad
}
