// format_action: the YAML and TOML keys for `action`, in both dialects that read
// it. Like the other keys they only lower. See docs/guardfile-formats.md.

package guardfile

import "strconv"

func addActionFields() {
	wrapFields["action"] = lowerActions
}

func lowerActions(w *writer, v any, where string) error {
	return each(v, where, func(m *omap, at string) error {
		header, err := actionArgs(m, at)
		if err != nil {
			return err
		}
		return lowerBlock(w, m, at, "action", header, map[string]fieldFn{
			"name":         skip,
			"verb":         skip,
			"resource":     skip,
			"describe":     simple("describe"),
			"input":        lowerActionInputs,
			"call":         lowerSteps("call"),
			"poll":         lowerSteps("poll"),
			"collect":      lowerSteps("collect"),
			"fail_when":    simple("fail-when"),
			"reject_empty": lowerFlag("reject-empty"),
			"read_back":    lowerReadBacks,
			"must_refuse":  lowerCases("must-refuse"),
			"must_admit":   lowerCases("must-admit"),
		})
	})
}

// actionArgs is `action <name>`, or `action <verb> <resource>` for a mounted one.
func actionArgs(m *omap, at string) ([]any, error) {
	if name, ok := m.get("name"); ok {
		return []any{name}, nil
	}
	verb, err := requireKey(m, "verb", at)
	if err != nil {
		return nil, err
	}
	resource, err := requireKey(m, "resource", at)
	if err != nil {
		return nil, err
	}
	return []any{verb, resource}, nil
}

// lowerBlock writes `<node> <args> { ... }` from the keys of m.
func lowerBlock(w *writer, m *omap, at, node string, args []any, fields map[string]fieldFn) error {
	closeBlock, err := w.node(node, args, nil, true)
	if err != nil {
		return err
	}
	if err := lowerFields(w, m, at, fields); err != nil {
		return err
	}
	closeBlock()
	return nil
}

func lowerActionInputs(w *writer, v any, where string) error {
	return each(v, where, func(m *omap, at string) error {
		name, err := requireKey(m, "name", at)
		if err != nil {
			return err
		}
		return lowerBlock(w, m, at, "input", []any{name}, map[string]fieldFn{
			"name":       skip,
			"positional": lowerFlag("positional"),
			"flag":       lowerFlag("flag"),
			"required":   lowerFlag("required"),
			"array":      lowerFlag("array"),
			"help":       simple("help"),
			"default":    textLeaf("default"),
			"matches":    lowerInputMatches,
		})
	})
}

func lowerInputMatches(w *writer, v any, where string) error {
	return each(v, where, func(m *omap, at string) error {
		if err := checkKeys(m, at, map[string]fieldFn{"globs": skip, "message": skip}); err != nil {
			return err
		}
		globs, err := requireKey(m, "globs", at)
		if err != nil {
			return err
		}
		list, err := asStrings(globs, at+".globs")
		if err != nil {
			return err
		}
		return w.leaf("matches", list, optionalProp(m, "message"))
	})
}

// lowerSteps writes `call`, `poll` or `collect`, each `<node> <verb> <resource> { ... }`.
// The loader refuses a key the step does not take.
func lowerSteps(node string) fieldFn {
	return func(w *writer, v any, where string) error {
		return each(v, where, func(m *omap, at string) error {
			verb, err := requireKey(m, "verb", at)
			if err != nil {
				return err
			}
			resource, err := requireKey(m, "resource", at)
			if err != nil {
				return err
			}
			fields := map[string]fieldFn{"verb": skip, "resource": skip, "args": lowerArgs}
			for _, k := range []string{"as", "until", "every", "timeout", "page_param", "limit_param", "limit", "default_limit", "cache"} {
				fields[k] = textLeaf(kebab(k))
			}
			return lowerBlock(w, m, at, node, []any{verb, resource}, fields)
		})
	}
}

// lowerArgs writes `args "a" "b"` from a list, or `args { name "value" }` from a mapping.
func lowerArgs(w *writer, v any, where string) error {
	m, named := v.(*omap)
	if !named {
		return names("args")(w, v, where)
	}
	closeBlock, err := w.node("args", nil, nil, true)
	if err != nil {
		return err
	}
	for _, k := range m.keys {
		if err := w.leaf(k, []any{asText(m.vals[k])}, nil); err != nil {
			return err
		}
	}
	closeBlock()
	return nil
}

func lowerReadBacks(w *writer, v any, where string) error {
	return each(v, where, func(m *omap, at string) error {
		if err := checkKeys(m, at, map[string]fieldFn{"expr": skip, "message": skip}); err != nil {
			return err
		}
		expr, err := requireKey(m, "expr", at)
		if err != nil {
			return err
		}
		return w.leaf("read-back", []any{expr}, optionalProp(m, "message"))
	})
}

// lowerCases writes `must-refuse "<label>" { input "n" "v"; stdout "..." }`.
func lowerCases(node string) fieldFn {
	return func(w *writer, v any, where string) error {
		return each(v, where, func(m *omap, at string) error {
			label, err := requireKey(m, "label", at)
			if err != nil {
				return err
			}
			return lowerBlock(w, m, at, node, []any{label}, map[string]fieldFn{
				"label":  skip,
				"input":  lowerCaseInputs,
				"stdout": simple("stdout"),
				"stderr": simple("stderr"),
				"exit":   textLeaf("exit"),
				"body":   simple("body"),
			})
		})
	}
}

func lowerCaseInputs(w *writer, v any, where string) error {
	m, err := asMap(v, where)
	if err != nil {
		return err
	}
	for _, k := range m.keys {
		if err := w.leaf("input", []any{k, asText(m.vals[k])}, nil); err != nil {
			return err
		}
	}
	return nil
}

func optionalProp(m *omap, key string) []kv {
	if v, ok := m.get(key); ok {
		return []kv{{key, v}}
	}
	return nil
}

// textLeaf is simple for a node whose value may be written as a number.
func textLeaf(name string) fieldFn {
	return func(w *writer, v any, _ string) error { return w.leaf(name, []any{asText(v)}, nil) }
}

// asText quotes a number or boolean. These loaders read every value as a string,
// and a bare KDL number reaches them as `<kdl.Int 3>`.
func asText(v any) any {
	switch t := v.(type) {
	case int64:
		return strconv.FormatInt(t, 10)
	case float64:
		return strconv.FormatFloat(t, 'f', -1, 64)
	case bool:
		return strconv.FormatBool(t)
	}
	return v
}
