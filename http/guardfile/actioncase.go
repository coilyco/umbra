// Action cases: an action states canned final output its assertions must refuse
// or admit, so `umbra controls` proves them without spawning anything.
// See docs/negative-controls.md.

package guardfile

import (
	"fmt"
	"strconv"

	kdl "github.com/calico32/kdl-go"
)

// ActionCase is one `must-refuse` or `must-admit` child of an action.
type ActionCase struct {
	Admit  bool
	Label  string
	Inputs []CaseInput
	Stdout string
	Stderr string
	Exit   int
	Body   string // the http dialect's final response, as JSON
}

// CaseInput is one input value a case binds.
type CaseInput struct{ Name, Value string }

func applyActionCase(act *Action, c *kdl.Node) error {
	ac := ActionCase{Admit: c.Name() == "must-admit"}
	args := c.Arguments()
	if len(args) != 1 || len(c.Properties()) != 0 {
		return fmt.Errorf("guardfile: action %q: `%s` takes one label (fail-closed)", act.Name, c.Name())
	}
	ac.Label = args[0].String()
	seen := map[string]bool{}
	for _, n := range c.Children().Nodes {
		name := n.Name()
		if name != "input" && seen[name] {
			return fmt.Errorf("guardfile: action %q: %s %q: `%s` appears twice", act.Name, c.Name(), ac.Label, name)
		}
		seen[name] = true
		if err := ac.applyChild(n); err != nil {
			return fmt.Errorf("guardfile: action %q: %s %q: %w", act.Name, c.Name(), ac.Label, err)
		}
	}
	act.Cases = append(act.Cases, ac)
	return nil
}

func (ac *ActionCase) applyChild(n *kdl.Node) error {
	args := n.Arguments()
	switch n.Name() {
	case "input":
		if len(args) != 2 || args[0].String() == "" {
			return fmt.Errorf("`input` reads `input \"name\" \"value\"`")
		}
		for _, in := range ac.Inputs {
			if in.Name == args[0].String() {
				return fmt.Errorf("input %q is set twice", in.Name)
			}
		}
		ac.Inputs = append(ac.Inputs, CaseInput{Name: args[0].String(), Value: args[1].String()})
	case "stdout", "stderr", "exit", "body":
		return ac.applyAnswer(n.Name(), args)
	default:
		return fmt.Errorf("unknown node %q (want input | stdout | stderr | exit | body; fail-closed)", n.Name())
	}
	return nil
}

func (ac *ActionCase) applyAnswer(name string, args []kdl.Value) error {
	if len(args) != 1 {
		return fmt.Errorf("`%s` takes one value", name)
	}
	switch name {
	case "stdout":
		ac.Stdout = args[0].String()
	case "stderr":
		ac.Stderr = args[0].String()
	case "body":
		ac.Body = args[0].String()
	default:
		code, err := strconv.Atoi(args[0].String())
		if err != nil {
			return fmt.Errorf("`exit` takes a number, got %q", args[0].String())
		}
		ac.Exit = code
	}
	return nil
}
