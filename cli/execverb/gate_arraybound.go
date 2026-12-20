// The array-bound gate: refuse a call whose operands, or whose repeats of one
// flag, number outside a range. The exec twin of the http dialect's min-items
// and max-items. See docs/execverb-paths-within.md.

package execverb

import (
	"fmt"
	"strconv"
	"strings"
)

const gateArrayBound = "array-bound"

func init() { gateRegistry[gateArrayBound] = buildArrayBound }

type arrayBound struct {
	subject  string // "operands" or the flag it counts
	flag     string // empty counts operands
	min, max *int
	reason   string
}

// buildArrayBound reads the gate's options. Every misconfiguration fails the
// build: a bound that can never refuse is worse than one that is absent.
func buildArrayBound(gs GateSpec) (gateFunc, error) {
	if len(gs.Patterns) > 0 || len(gs.Allow) > 0 {
		return nil, fmt.Errorf("%s takes `operands` or `flag`, `min-items`, `max-items` and `reason`, not pattern or allow", gateArrayBound)
	}
	b, err := arrayBoundOptions(gs.Options)
	if err != nil {
		return nil, err
	}
	if b.subject == "" {
		return nil, fmt.Errorf("%s needs `operands \"positional\"` or `flag \"--name\"`: it must say what it counts", gateArrayBound)
	}
	if b.min == nil && b.max == nil {
		return nil, fmt.Errorf("%s needs `min-items` or `max-items`: with neither it bounds nothing", gateArrayBound)
	}
	if b.min != nil && b.max != nil && *b.min > *b.max {
		return nil, fmt.Errorf("%s: min-items %d is greater than max-items %d", gateArrayBound, *b.min, *b.max)
	}
	return b.check, nil
}

func arrayBoundOptions(options map[string][]string) (arrayBound, error) {
	var b arrayBound
	for key, values := range options {
		if len(values) != 1 {
			return b, fmt.Errorf("%s: %q expects exactly one value, got %d", gateArrayBound, key, len(values))
		}
		if err := b.set(key, values[0]); err != nil {
			return b, err
		}
	}
	if _, both := options["operands"]; both && b.flag != "" {
		return b, fmt.Errorf("%s: count operands or one flag, not both", gateArrayBound)
	}
	return b, nil
}

// set applies one option to the gate.
func (b *arrayBound) set(key, v string) error {
	switch key {
	case "operands":
		if v != operandsPositional {
			return fmt.Errorf("%s: operands %q is not %s", gateArrayBound, v, operandsPositional)
		}
		b.subject = "operands"
	case "flag":
		if !strings.HasPrefix(v, "-") || strings.Trim(v, "-") == "" {
			return fmt.Errorf("%s: flag %q is not a flag name such as --label", gateArrayBound, v)
		}
		b.subject, b.flag = v, v
	case "min-items", "max-items":
		n, err := strconv.Atoi(v)
		if err != nil || n < 0 {
			return fmt.Errorf("%s: %s %q is not a whole number of zero or more", gateArrayBound, key, v)
		}
		if key == "min-items" {
			b.min = &n
		} else {
			b.max = &n
		}
	case "reason":
		b.reason = v
	default:
		return fmt.Errorf("%s: unknown node %q", gateArrayBound, key)
	}
	return nil
}

// check counts the items and refuses one outside the range.
func (b arrayBound) check(argv []string) error {
	n := b.count(argv)
	switch {
	case b.max != nil && n > *b.max:
		return b.refuse(fmt.Sprintf("%s has %d items, more than the maximum %d", b.subject, n, *b.max))
	case b.min != nil && n < *b.min:
		return b.refuse(fmt.Sprintf("%s has %d items, fewer than the minimum %d", b.subject, n, *b.min))
	}
	return nil
}

func (b arrayBound) refuse(msg string) error {
	if b.reason != "" {
		msg += ": " + b.reason
	}
	return fmt.Errorf("%s", msg)
}

// count is every operand, or every occurrence of the flag as `--f v` or `--f=v`.
// Words after `--` are operands, never flags.
func (b arrayBound) count(argv []string) int {
	if b.flag == "" {
		return len(positionalOperands(argv, false))
	}
	n := 0
	for _, tok := range argv {
		if tok == "--" {
			break
		}
		if tok == b.flag || (strings.HasPrefix(b.flag, "--") && strings.HasPrefix(tok, b.flag+"=")) {
			n++
		}
	}
	return n
}
