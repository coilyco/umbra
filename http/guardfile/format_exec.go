// format_exec: the YAML and TOML keys for the exec dialect. They only lower, so
// cli/execverb still decides what is valid. See docs/guardfile-formats.md.

package guardfile

import "strings"

// The exec keys join the shared tables. The spec and inline loaders refuse the
// nodes they lower to, the same as for any node they do not own.
func addExecWrapFields() {
	wrapFields["exec"] = lowerExec
	wrapFields["replace"] = lowerFlag("replace")
	wrapFields["withhold"] = lowerWithhold
}

func addExecGrantFields() {
	grantFields["deny_flag"] = lowerDenyFlags
	grantFields["allow_flag"] = repeated("allow-flag")
	grantFields["value_flag"] = repeated("value-flag")
	grantFields["resolve_flag"] = repeated("resolve-flag")
	grantFields["pin"] = lowerPins
	grantFields["argv"] = names("argv")
	grantFields["sealed"] = lowerFlag("sealed")
	grantFields["bin"] = simple("bin")
}

// repeated writes one node per string, for directives that take exactly one.
func repeated(name string) fieldFn {
	return func(w *writer, v any, where string) error {
		list, err := asStrings(v, where)
		if err != nil {
			return err
		}
		for _, s := range list {
			if err := w.leaf(name, []any{s}, nil); err != nil {
				return err
			}
		}
		return nil
	}
}

var execFields = map[string]fieldFn{"bin": skip, "argv_prefix": names("argv-prefix"), "env": lowerEnv}

// lowerExec writes `exec <bin>`, from a string or from {bin, argv_prefix, env}.
func lowerExec(w *writer, v any, where string) error {
	m, ok := v.(*omap)
	if !ok {
		return simple("exec")(w, v, where)
	}
	bin, err := requireKey(m, "bin", where)
	if err != nil {
		return err
	}
	name, err := asString(bin, where+".bin")
	if err != nil {
		return err
	}
	closeBlock, err := w.node("exec", []any{name}, nil, len(m.keys) > 1)
	if err != nil {
		return err
	}
	if err := lowerFields(w, m, where, execFields); err != nil {
		return err
	}
	closeBlock()
	return nil
}

// lowerEnv writes each variable as a literal string, or as a value source.
func lowerEnv(w *writer, v any, where string) error {
	return each(v, where, func(m *omap, at string) error {
		if err := checkKeys(m, at, map[string]fieldFn{"name": skip, "value": skip}); err != nil {
			return err
		}
		name, err := requireKey(m, "name", at)
		if err != nil {
			return err
		}
		value, err := requireKey(m, "value", at)
		if err != nil {
			return err
		}
		if literal, ok := value.(string); ok {
			return w.leaf("env", []any{name, literal}, nil)
		}
		closeBlock, err := w.node("env", []any{name}, nil, true)
		if err != nil {
			return err
		}
		if err := lowerValue(w, value, at+".value"); err != nil {
			return err
		}
		closeBlock()
		return nil
	})
}

// lowerDenyFlags writes `deny-flag`. An omitted `aliases` is left off, so the
// loader refuses it as it would in KDL.
func lowerDenyFlags(w *writer, v any, where string) error {
	return each(v, where, func(m *omap, at string) error {
		if err := checkKeys(m, at, map[string]fieldFn{"flag": skip, "aliases": skip}); err != nil {
			return err
		}
		flag, err := requireKey(m, "flag", at)
		if err != nil {
			return err
		}
		var pr []kv
		if aliases, ok := m.get("aliases"); ok {
			list, err := asStrings(aliases, at+".aliases")
			if err != nil {
				return err
			}
			spellings := make([]string, len(list))
			for i, s := range list {
				spellings[i] = s.(string)
			}
			pr = []kv{{"aliases", strings.Join(spellings, ",")}}
		}
		return w.leaf("deny-flag", []any{flag}, pr)
	})
}

func lowerPins(w *writer, v any, where string) error {
	return each(v, where, func(m *omap, at string) error {
		if err := checkKeys(m, at, map[string]fieldFn{"flag": skip, "value": skip}); err != nil {
			return err
		}
		flag, err := requireKey(m, "flag", at)
		if err != nil {
			return err
		}
		value, err := requireKey(m, "value", at)
		if err != nil {
			return err
		}
		return w.leaf("pin", []any{flag, value}, nil)
	})
}
