// format_mcp: the YAML and TOML keys for the mcp dialect, `mcp-upstream` included.
// Like the other keys they only lower. See docs/guardfile-formats.md.

package guardfile

func addMCPFields() {
	documentFields["mcp_upstream"] = lowerMCPUpstream
	wrapFields["mcp"] = lowerMCPServer
	grantFields["name"] = simple("name")
	grantFields["destructive"] = lowerFlag("destructive")
	grantFields["allow"] = lowerMatches("allow", "field")
	grantFields["deny"] = lowerMatches("deny", "field")
	grantFields["post_call"] = lowerMatches("post-call", "field")
	grantFields["widget"] = lowerWidget
}

// lowerMCPServer writes `mcp <transport> { ... }`.
func lowerMCPServer(w *writer, v any, where string) error {
	return lowerHeaded(w, v, where, "mcp", "transport", map[string]fieldFn{
		"command": simple("command"),
		"argv":    names("argv"),
		"env":     lowerMCPEnv,
		"url":     lowerURL("url"),
		"auth":    lowerAuth,
	})
}

func lowerMCPUpstream(w *writer, v any, where string) error {
	return lowerHeaded(w, v, where, "mcp-upstream", "name", map[string]fieldFn{
		"url":                 simple("url"),
		"transport":           simple("transport"),
		"annotation_coverage": lowerCoverage,
		"auth":                lowerAuth,
		"can":                 lowerTools,
	})
}

// lowerHeaded writes `<node> <m[head]> { ... }`, the body from the other keys.
func lowerHeaded(w *writer, v any, where, node, head string, fields map[string]fieldFn) error {
	m, err := asMap(v, where)
	if err != nil {
		return err
	}
	arg, err := requireKey(m, head, where)
	if err != nil {
		return err
	}
	closeBlock, err := w.node(node, []any{arg}, nil, len(m.keys) > 1)
	if err != nil {
		return err
	}
	fields[head] = skip
	if err := lowerFields(w, m, where, fields); err != nil {
		return err
	}
	closeBlock()
	return nil
}

func lowerMCPEnv(w *writer, v any, where string) error {
	return each(v, where, func(m *omap, at string) error {
		if err := checkKeys(m, at, map[string]fieldFn{"name": skip, "value": skip}); err != nil {
			return err
		}
		name, err := requireKey(m, "name", at)
		if err != nil {
			return err
		}
		src, err := requireKey(m, "value", at)
		if err != nil {
			return err
		}
		closeBlock, err := w.node("env", []any{name}, nil, true)
		if err != nil {
			return err
		}
		if err := lowerValue(w, src, at+".value"); err != nil {
			return err
		}
		closeBlock()
		return nil
	})
}

func lowerCoverage(w *writer, v any, where string) error {
	m, err := asMap(v, where)
	if err != nil {
		return err
	}
	if err := checkKeys(m, where, map[string]fieldFn{"kind": skip, "annotated": skip, "silent": skip}); err != nil {
		return err
	}
	kind, err := requireKey(m, "kind", where)
	if err != nil {
		return err
	}
	var pr []kv
	for _, k := range m.keys {
		if k != "kind" {
			pr = append(pr, kv{k, m.vals[k]})
		}
	}
	return w.leaf("annotation-coverage", []any{kind}, pr)
}

// lowerTools writes one `can "<tool>"` per name.
func lowerTools(w *writer, v any, where string) error {
	tools, err := asStrings(v, where)
	if err != nil {
		return err
	}
	for _, tool := range tools {
		if err := w.leaf("can", []any{tool}, nil); err != nil {
			return err
		}
	}
	return nil
}

// lowerWidget writes the view policy. Its sentences are grants, so
// `{verb: read, resource: "^ui://"}` is `can read "^ui://"`.
func lowerWidget(w *writer, v any, where string) error {
	m, err := asMap(v, where)
	if err != nil {
		return err
	}
	closeBlock, err := w.node("widget", nil, nil, true)
	if err != nil {
		return err
	}
	if err := lowerFields(w, m, where, map[string]fieldFn{
		"can":    lowerGrants("can"),
		"cannot": lowerGrants("cannot"),
		"never":  lowerGrants("never"),
	}); err != nil {
		return err
	}
	closeBlock()
	return nil
}
