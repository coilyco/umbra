// Exec-dialect `read-back`: an action asserts what must be true of its final
// step, an independent read, so a write that reported success and did not land
// is a refusal. See docs/execverb-occlusion.md.

package execverb

import (
	"encoding/json"
	"fmt"

	"github.com/coilyco/umbra/http/guardfile"
	"github.com/coilyco/umbra/http/respfmt"
	"github.com/coilyco/umbra/pkg/exitcode"
)

// validateReadBacks fails the build on an assertion that could not mean one.
// One call has no independent read, only the write's own answer.
func validateReadBacks(a guardfile.Action) error {
	if len(a.ReadBacks) == 0 {
		return nil
	}
	if len(a.Calls) < 2 {
		return fmt.Errorf("execverb: action %q: `read-back` needs a write and a later read, so two `call` steps at least (fail-closed)", a.Name)
	}
	for _, rb := range a.ReadBacks {
		if err := respfmt.Validate(rb.Expr); err != nil {
			return fmt.Errorf("execverb: action %q: read-back: %w", a.Name, err)
		}
	}
	return nil
}

// applyReadBack refuses the first assertion not holding over the final response,
// before fail-when. Absent or empty reads are falsy. A refusal prints no response.
func applyReadBack(ea execAction, lastRaw []byte, vars map[string]any) error {
	if len(ea.ReadBacks) == 0 {
		return nil
	}
	var data any
	if len(lastRaw) > 0 {
		if err := json.Unmarshal(lastRaw, &data); err != nil {
			return exitcode.New(exitcode.Internal, "internal", err, "the step response was not valid JSON")
		}
	}
	for _, rb := range ea.ReadBacks {
		held, err := respfmt.EvalBool(data, rb.Expr, vars)
		if err != nil {
			return exitcode.New(exitcode.UserError, "user_error", err, "check the `read-back` JMESPath against the step response shape")
		}
		if held {
			continue
		}
		why := rb.Message
		if why == "" {
			why = rb.Expr
		}
		return exitcode.New(exitcode.Generic, "readback_failed",
			fmt.Errorf("action %q: the read-back did not hold: %s", ea.Name, why),
			"the write reported success but the independent read does not show it; treat the write as not landed")
	}
	return nil
}
