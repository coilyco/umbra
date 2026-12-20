// The allow-operand exit: whole argv tokens that skip the shell-metacharacter
// gate. See docs/execverb-allow-operand.md.

package execverb

import (
	"context"
	"fmt"
	"slices"
	"sync/atomic"

	kdl "github.com/calico32/kdl-go"
	"github.com/coilyco/umbra/pkg/audit"
	"github.com/coilyco/umbra/pkg/exitcode"
	"github.com/coilyco/umbra/pkg/negcontrol"
	"github.com/coilyco/umbra/pkg/policy"
	"github.com/urfave/cli/v3"
)

// execOperandTokens are the only words a grant may exempt, find's -exec
// substitution and terminators. The set is closed so the gate never opens to `$`.
var execOperandTokens = []string{"{}", ";", "+"}

// parseAllowOperand reads `allow-operand "{}" ";" "+"` onto the grant.
func (g *Grant) parseAllowOperand(c *kdl.Node) error {
	if len(c.Arguments()) == 0 {
		return fmt.Errorf("execverb: grant %q: `allow-operand` names at least one token (fail-closed)", g.subcommandLabel())
	}
	for _, a := range c.Arguments() {
		tok := a.String()
		if !slices.Contains(execOperandTokens, tok) {
			return fmt.Errorf("execverb: grant %q: `allow-operand` takes only %q, got %q (fail-closed)",
				g.subcommandLabel(), execOperandTokens, tok)
		}
		if !slices.Contains(g.AllowOperands, tok) {
			g.AllowOperands = append(g.AllowOperands, tok)
		}
	}
	return nil
}

// gatedArgs is what the metacharacter gate reads: every arg except a word that
// equals a named operand in full. `{}x` and `a;b` are still read.
func (g Grant) gatedArgs(args []string) []string {
	if len(g.AllowOperands) == 0 {
		return args
	}
	return slices.DeleteFunc(slices.Clone(args), func(a string) bool {
		return slices.Contains(g.AllowOperands, a)
	})
}

// operandHooks returns the gate input and the audit hook for a grant. They share
// one flag because the audit hook sees only the record, not the call's argv.
func operandHooks(g Grant) (func(*cli.Command) (map[string]string, []string), func(*audit.Record)) {
	var skipped atomic.Bool
	args := func(c *cli.Command) (map[string]string, []string) {
		all := c.Args().Slice()
		gated := g.gatedArgs(all)
		skipped.Store(len(gated) != len(all))
		return nil, gated
	}
	if len(g.AllowOperands) == 0 {
		return args, nil
	}
	// policy_skipped keeps the audit row honest that the gate was narrowed.
	return args, func(rec *audit.Record) { rec.PolicySkipped = skipped.Load() }
}

// operandControls proves each `allow-operand`, with gates stripped so only the
// metacharacter layer answers. See docs/execverb-allow-operand.md.
func operandControls(ctx context.Context, gf *Guardfile) ([]negcontrol.Control, error) {
	var out []negcontrol.Control
	for i, g := range gf.Grants {
		if len(g.AllowOperands) == 0 {
			continue
		}
		argv := append(append([]string{}, gf.Group...), g.Subcommand...)
		tokens := append(append([]string{}, argv...), g.AllowOperands...)
		extra := append(append([]string{}, argv...), g.AllowOperands[0]+"|")
		admitted, err := invoke(ctx, bareGrant(gf, i, true), tokens)
		if err != nil {
			return nil, err
		}
		variant, err := invoke(ctx, bareGrant(gf, i, true), extra)
		if err != nil {
			return nil, err
		}
		without, err := invoke(ctx, bareGrant(gf, i, false), tokens)
		if err != nil {
			return nil, err
		}
		out = append(out, negcontrol.JudgeExit("allow-operand", g.subcommandLabel(), tokens[len(argv):],
			admitted, variant, without, policy.ErrShellMeta.Error(), exitcode.PolicyDenied))
	}
	return out, nil
}

// bareGrant copies gf keeping grant i with only its operand exit (or none).
func bareGrant(gf *Guardfile, i int, keep bool) *Guardfile {
	out := *gf
	out.Whens, out.NeverRules, out.Withheld = nil, nil, nil
	g := gf.Grants[i]
	out.Grants = []Grant{{Subcommand: g.Subcommand, Wildcard: g.Wildcard, ValueFlags: g.ValueFlags}}
	if keep {
		out.Grants[0].AllowOperands = g.AllowOperands
	}
	return &out
}
