// Exec-dialect `read-back`: an action asserts what must be true of its final
// step, an independent read, so a write that reported success and did not land
// is a refusal. See docs/execverb-occlusion.md.

package execverb

import (
	"fmt"

	"github.com/coilyco/umbra/http/guardfile"
	"github.com/coilyco/umbra/http/respfmt"
	"github.com/coilyco/umbra/pkg/stepflow"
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

// applyReadBack refuses the first assertion not holding over the final response.
func applyReadBack(ea execAction, lastRaw []byte, vars map[string]any) error {
	return stepflow.CheckReadBacks(ea.Name, ea.ReadBacks, lastRaw, vars)
}
