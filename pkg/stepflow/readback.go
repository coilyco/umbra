// Read-back, shared by the exec and http dialects: an action asserts what must be
// true of its final step, an independent read, so a write that reported success and
// did not land is a refusal. See docs/execverb.md and docs/specverb-actions.md.

package stepflow

import (
	"encoding/json"
	"fmt"

	"github.com/coilyco/umbra/http/guardfile"
	"github.com/coilyco/umbra/http/respfmt"
	"github.com/coilyco/umbra/pkg/exitcode"
)

// CheckReadBacks refuses the first assertion not holding over the final response,
// before fail-when. Absent or empty reads are falsy. A refusal prints no response.
func CheckReadBacks(action string, rbs []guardfile.ReadBack, lastRaw []byte, vars map[string]any) error {
	if len(rbs) == 0 {
		return nil
	}
	var data any
	if len(lastRaw) > 0 {
		if err := json.Unmarshal(lastRaw, &data); err != nil {
			return exitcode.New(exitcode.Internal, "internal", err, "the step response was not valid JSON")
		}
	}
	for _, rb := range rbs {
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
			fmt.Errorf("action %q: the read-back did not hold: %s", action, why),
			"the write reported success but the independent read does not show it; treat the write as not landed")
	}
	return nil
}
