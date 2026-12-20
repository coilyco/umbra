// Declared pre-verb global flags: a replacement strips them off the front of its
// argv, the grant's guards read them, and the wrapped tool gets them back ahead
// of the subcommand. See docs/execverb-replacement.md.

package execverb

import (
	"context"
	"fmt"
	"strings"

	kdl "github.com/calico32/kdl-go"

	"github.com/coilyco/umbra/pkg/policy"
)

// GlobalFlag is one flag the wrapped tool accepts ahead of its subcommand.
type GlobalFlag struct {
	Name       string
	TakesValue bool
}

// parseGlobalFlag reads `global-flag "<spelling>" takes="value|nothing"`. Arity
// is stated rather than guessed, since a wrong guess hides the verb.
func (gf *Guardfile) parseGlobalFlag(n *kdl.Node) error {
	args := stringArgs(n)
	if len(args) != 1 || len(n.Children().Nodes) > 0 {
		return fmt.Errorf("execverb: `global-flag` takes one flag spelling and no body (fail-closed)")
	}
	name := args[0]
	if err := checkSpelling(name); err != nil {
		return fmt.Errorf("execverb: global-flag %q: %w", name, err)
	}
	takes := ""
	for k, v := range n.Properties() {
		if k != "takes" {
			return fmt.Errorf("execverb: global-flag %q: unknown property %q (want takes; fail-closed)", name, k)
		}
		takes = v.String()
	}
	if takes != "value" && takes != "nothing" {
		return fmt.Errorf(`execverb: global-flag %q needs takes="value" or takes="nothing" (fail-closed)`, name)
	}
	for _, f := range gf.GlobalFlags {
		if f.Name == name {
			return fmt.Errorf("execverb: global-flag %q is declared twice (fail-closed)", name)
		}
	}
	gf.GlobalFlags = append(gf.GlobalFlags, GlobalFlag{Name: name, TakesValue: takes == "value"})
	return nil
}

// validateGlobalFlags refuses every shape in which something that judges a call
// would not see the declared flags.
func (gf *Guardfile) validateGlobalFlags() error {
	if len(gf.GlobalFlags) == 0 {
		return nil
	}
	refuse := func(why string) error {
		return fmt.Errorf("execverb: `global-flag` %s (fail-closed)", why)
	}
	switch {
	case !gf.Replace:
		return refuse("applies only to a `replace` wrap")
	case len(gf.Allow) > 0 || gf.DefaultAllow.Declared:
		return refuse("cannot sit beside `allow` or `default-allow`, which forward pre-verb flags on their own terms")
	case len(gf.Actions) > 0:
		return refuse("cannot sit beside an `action`, which would drop it")
	}
	for _, g := range gf.Grants {
		if why := gf.globalFlagClash(g); why != "" {
			return refuse(why)
		}
	}
	return nil
}

// globalFlagClash says why a grant cannot sit beside the declared flags, or "".
func (gf *Guardfile) globalFlagClash(g Grant) string {
	if g.Wildcard {
		return "is redundant beside `can run *`, which already sees every flag"
	}
	if len(g.Gates) > 0 {
		return fmt.Sprintf("cannot sit beside a `gate` (grant %q), which reads only the arguments after the verb", g.subcommandLabel())
	}
	taken := map[string]bool{}
	for _, p := range g.Pins {
		taken[p.Flag] = true
	}
	for _, r := range g.ResolveFlags {
		taken[r] = true
	}
	for _, f := range gf.GlobalFlags {
		if taken[f.Name] {
			return fmt.Sprintf("%q is also pinned or a `resolve-flag` on grant %q", f.Name, g.subcommandLabel())
		}
	}
	return ""
}

type globalsKey struct{}

// TakeGlobals moves the declared flags after the program name onto the context.
// What it does not take stays put, so the root refuses it as before.
func TakeGlobals(ctx context.Context, gf *Guardfile, argv []string) (context.Context, []string) {
	if len(gf.GlobalFlags) == 0 || len(argv) < 2 {
		return ctx, argv
	}
	i := 1
	for i < len(argv) {
		n := gf.globalAt(argv[i:])
		if n == 0 {
			break
		}
		i += n
	}
	taken := append([]string{}, argv[1:i]...)
	rest := append(append([]string{}, argv[0]), argv[i:]...)
	return context.WithValue(ctx, globalsKey{}, taken), rest
}

// globalAt is how many leading tokens one declared global flag occupies, or 0.
// A value starting with a dash is not taken, so a flag cannot pass as a value.
func (gf *Guardfile) globalAt(argv []string) int {
	for _, f := range gf.GlobalFlags {
		switch {
		case argv[0] == f.Name && !f.TakesValue:
			return 1
		case argv[0] == f.Name && len(argv) > 1 && !strings.HasPrefix(argv[1], "-"):
			return 2
		case f.TakesValue && strings.HasPrefix(f.Name, "--") && strings.HasPrefix(argv[0], f.Name+"="):
			return 1
		}
	}
	return 0
}

func globalsFrom(ctx context.Context) []string {
	taken, _ := ctx.Value(globalsKey{}).([]string)
	return taken
}

// globalValues reads what the globals supply to a guard selector: `dir` names
// `--dir`, and a selector spelled with its dash (`-C`) names that flag.
func globalValues(globals []string, selector string) []string {
	if strings.HasPrefix(selector, "-") {
		return flagValues(globals, selector)
	}
	return flagValues(globals, "--"+selector)
}

// checkGlobals applies to the global flags what a grant's flag rules and the
// metacharacter screen would have applied after the verb.
func checkGlobals(globals []string, g Grant) error {
	if len(globals) == 0 {
		return nil
	}
	if g.Sealed || g.Bin != "" {
		return fmt.Errorf("`%s` takes no global flag: it is sealed or runs another binary", g.subcommandLabel())
	}
	for _, a := range globals {
		if !strings.HasPrefix(a, "-") {
			continue
		}
		name, _, _ := strings.Cut(a, "=")
		if _, ok := deniedBy(name, g.DenyFlags); ok {
			return fmt.Errorf("flag %q is denied for `%s`", name, g.subcommandLabel())
		}
	}
	if g.AllowMeta {
		return nil
	}
	return policy.ValidateArgSlice("global flag", globals)
}
