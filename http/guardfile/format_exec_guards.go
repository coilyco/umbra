// format_exec_guards: the YAML and TOML keys for the exec guard nodes. Like the
// rest of the exec keys they only lower. See docs/guardfile-formats.md.

package guardfile

import "fmt"

func addExecGuardFields() {
	wrapFields["default_allow"] = lowerDefaultAllow
	wrapFields["passthrough"] = lowerPassthrough
	wrapFields["inherit_exit_status"] = lowerFlag("inherit-exit-status")
	wrapFields["global_flag"] = lowerGlobalFlags
	grantFields["when"] = lowerMatches("when", "selector")
	grantFields["deny_when"] = lowerMatches("deny-when", "selector")
	grantFields["gate"] = lowerGates
	grantFields["embed"] = simple("embed")
}

// lowerMatches writes `<node> <subject> matches <pattern...>`, one per entry.
func lowerMatches(node, subjectKey string) fieldFn {
	return func(w *writer, v any, where string) error {
		return each(v, where, func(m *omap, at string) error {
			if err := checkKeys(m, at, map[string]fieldFn{subjectKey: skip, "matches": skip}); err != nil {
				return err
			}
			subject, err := requireKey(m, subjectKey, at)
			if err != nil {
				return err
			}
			globs, err := requireKey(m, "matches", at)
			if err != nil {
				return err
			}
			list, err := asStrings(globs, at+".matches")
			if err != nil {
				return err
			}
			return w.leaf(node, append([]any{subject, "matches"}, list...), nil)
		})
	}
}

func lowerDefaultAllow(w *writer, v any, where string) error {
	m, err := asMap(v, where)
	if err != nil {
		return err
	}
	closeBlock, err := w.node("default-allow", nil, nil, true)
	if err != nil {
		return err
	}
	if err := lowerFields(w, m, where, map[string]fieldFn{"reason": simple("reason")}); err != nil {
		return err
	}
	closeBlock()
	return nil
}

// lowerPassthrough writes `passthrough <argv...>`, from a string, a list, or {argv, env}.
func lowerPassthrough(w *writer, v any, where string) error {
	m, ok := v.(*omap)
	if !ok {
		return names("passthrough")(w, v, where)
	}
	if err := checkKeys(m, where, map[string]fieldFn{"argv": skip, "env": skip}); err != nil {
		return err
	}
	argv, err := requireKey(m, "argv", where)
	if err != nil {
		return err
	}
	words, err := asStrings(argv, where+".argv")
	if err != nil {
		return err
	}
	env, hasEnv := m.get("env")
	closeBlock, err := w.node("passthrough", words, nil, hasEnv)
	if err != nil {
		return err
	}
	if hasEnv {
		if err := lowerEnv(w, env, where+".env"); err != nil {
			return err
		}
	}
	closeBlock()
	return nil
}

func lowerGlobalFlags(w *writer, v any, where string) error {
	return each(v, where, func(m *omap, at string) error {
		if err := checkKeys(m, at, map[string]fieldFn{"flag": skip, "takes": skip}); err != nil {
			return err
		}
		flag, err := requireKey(m, "flag", at)
		if err != nil {
			return err
		}
		var pr []kv
		if takes, ok := m.get("takes"); ok {
			pr = []kv{{"takes", takes}}
		}
		return w.leaf("global-flag", []any{flag}, pr)
	})
}

// lowerGates writes `gate <name> { ... }`. Every other key is one of the gate's
// own nodes, a list repeating it, so the gate's loader still judges each.
func lowerGates(w *writer, v any, where string) error {
	return each(v, where, func(m *omap, at string) error {
		name, err := requireKey(m, "name", at)
		if err != nil {
			return err
		}
		closeBlock, err := w.node("gate", []any{name}, nil, len(m.keys) > 1)
		if err != nil {
			return err
		}
		for _, k := range m.keys {
			if k == "name" {
				continue
			}
			if err := lowerGateOption(w, k, m.vals[k]); err != nil {
				return fmt.Errorf("%s.%s: %w", at, k, err)
			}
		}
		closeBlock()
		return nil
	})
}

func lowerGateOption(w *writer, key string, v any) error {
	list, ok := v.([]any)
	if !ok {
		list = []any{v}
	}
	for _, item := range list {
		if err := w.leaf(kebab(key), []any{asText(item)}, nil); err != nil {
			return err
		}
	}
	return nil
}
