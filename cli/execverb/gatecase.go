// Gate cases: a grant states a call its gate must refuse or admit, with the
// environment, working directory and files that call depends on. `umbra controls`
// runs them. See docs/negative-controls.md.

package execverb

import (
	"fmt"
	"strings"

	kdl "github.com/calico32/kdl-go"
)

// GateCase is one `must-refuse` or `must-admit` child of a grant.
type GateCase struct {
	Admit    bool // must-admit: the call has to reach the binary
	Label    string
	Gate     string // the gate it proves, empty only when the grant has exactly one
	Env      []CaseEnv
	Cwd      string
	Argv     []string
	Fixtures []CaseFixture
}

// CaseEnv is one variable a case sets. Every other variable is cleared.
type CaseEnv struct{ Name, Value string }

// CaseFixture is a file the case needs on disk, always under {tmp}.
type CaseFixture struct {
	Kind    string // "dir", "file" or "symlink"
	Path    string
	Target  string // symlink only
	Content string // file only, may name {tmp}
}

// casePlaceholder is replaced by the case's own temporary directory.
const casePlaceholder = "{tmp}"

func (g *Grant) addGateCase(c *kdl.Node) error {
	gc, err := parseGateCase(c)
	if err != nil {
		return err
	}
	g.GateCases = append(g.GateCases, gc)
	return nil
}

func parseGateCase(c *kdl.Node) (GateCase, error) {
	name := c.Name()
	args := c.Arguments()
	if len(args) != 1 {
		return GateCase{}, fmt.Errorf("execverb: `%s` takes one label, got %d (fail-closed)", name, len(args))
	}
	gc := GateCase{Admit: name == "must-admit", Label: args[0].String()}
	for k, v := range c.Properties() {
		if k != "gate" {
			return GateCase{}, fmt.Errorf("execverb: %s %q: unknown property %q (want gate; fail-closed)", name, gc.Label, k)
		}
		gc.Gate = v.String()
	}
	sawArgv := false
	for _, n := range c.Children().Nodes {
		if err := gc.applyChild(n, &sawArgv); err != nil {
			return GateCase{}, fmt.Errorf("execverb: %s %q: %w", name, gc.Label, err)
		}
	}
	if !sawArgv {
		return GateCase{}, fmt.Errorf("execverb: %s %q has no `argv`: say what the caller types, even if nothing (fail-closed)", name, gc.Label)
	}
	return gc, nil
}

func (gc *GateCase) applyChild(n *kdl.Node, sawArgv *bool) error {
	args := n.Arguments()
	switch n.Name() {
	case "argv":
		if *sawArgv {
			return fmt.Errorf("`argv` appears twice")
		}
		*sawArgv = true
		for _, a := range args {
			gc.Argv = append(gc.Argv, a.String())
		}
	case "env":
		return gc.applyEnv(args)
	case "cwd":
		if len(args) != 1 || gc.Cwd != "" {
			return fmt.Errorf("`cwd` takes one directory, once")
		}
		gc.Cwd = args[0].String()
	case "dir", "file", "symlink":
		return gc.applyFixture(n.Name(), args)
	default:
		return fmt.Errorf("unknown node %q (fail-closed)", n.Name())
	}
	return nil
}

func (gc *GateCase) applyEnv(args []kdl.Value) error {
	if len(args) != 2 || args[0].String() == "" || strings.Contains(args[0].String(), "=") {
		return fmt.Errorf("`env` reads `env \"NAME\" \"value\"`")
	}
	for _, e := range gc.Env {
		if e.Name == args[0].String() {
			return fmt.Errorf("env %q is set twice", e.Name)
		}
	}
	gc.Env = append(gc.Env, CaseEnv{Name: args[0].String(), Value: args[1].String()})
	return nil
}

func (gc *GateCase) applyFixture(kind string, args []kdl.Value) error {
	want := 1
	if kind == "symlink" {
		want = 2
	}
	if kind == "file" && len(args) == 2 {
		want = 2
	}
	if len(args) != want {
		return fmt.Errorf("`%s` takes %d path(s), got %d (a file may also take its content)", kind, want, len(args))
	}
	f := CaseFixture{Kind: kind, Path: args[0].String()}
	switch kind {
	case "symlink":
		f.Target = args[1].String()
	case "file":
		if len(args) == 2 {
			f.Content = args[1].String()
		}
	}
	if !strings.HasPrefix(f.Path, casePlaceholder+"/") {
		return fmt.Errorf("%s %q must sit under %s, the case's own directory (fail-closed)", kind, f.Path, casePlaceholder)
	}
	gc.Fixtures = append(gc.Fixtures, f)
	return nil
}

// validateGateCases refuses a case no gate on the grant could judge.
func (g Grant) validateGateCases() error {
	for _, gc := range g.GateCases {
		if _, err := g.gateFor(gc); err != nil {
			return err
		}
	}
	return nil
}

// gateFor returns the index of the gate a case proves.
func (g Grant) gateFor(gc GateCase) (int, error) {
	kind := "must-refuse"
	if gc.Admit {
		kind = "must-admit"
	}
	if len(g.Gates) == 0 {
		return 0, fmt.Errorf("execverb: grant %q: %s %q has no gate to prove (fail-closed)", g.subcommandLabel(), kind, gc.Label)
	}
	if gc.Gate == "" {
		if len(g.Gates) != 1 {
			return 0, fmt.Errorf("execverb: grant %q: %s %q does not say which of %d gates it proves; add gate=\"<name>\" (fail-closed)", g.subcommandLabel(), kind, gc.Label, len(g.Gates))
		}
		return 0, nil
	}
	for i, gs := range g.Gates {
		if gs.Name == gc.Gate {
			return i, nil
		}
	}
	return 0, fmt.Errorf("execverb: grant %q: %s %q names gate %q, which this grant does not carry (fail-closed)", g.subcommandLabel(), kind, gc.Label, gc.Gate)
}
