// Spec-lock pruning for OpenAPI 3.x: reduce a full document (JSON or YAML) to
// the operations a Guardfile grants + their reachable components. Emits JSON.

package specverb

import (
	"encoding/json"
	"fmt"
	"math"
	"sort"
	"strings"
	"time"

	"gopkg.in/yaml.v3"

	"github.com/coilyco/umbra/http/guardfile"
)

// componentRefPrefix is the JSON-pointer root every OpenAPI 3.x component $ref
// shares, e.g. #/components/schemas/Card or #/components/parameters/idBoard.
const componentRefPrefix = "#/components/"

// pruneOpenAPI3 keeps only the granted paths/methods and the transitive closure
// of components they reach, re-emitting canonical JSON regardless of input format.
func pruneOpenAPI3(spec []byte, gf *guardfile.Guardfile) ([]byte, error) {
	typed, err := parseOpenAPI3(spec)
	if err != nil {
		return nil, err
	}
	keep, err := grantedPathMethods(typed, gf)
	if err != nil {
		return nil, err
	}
	// The authored document, not kin's resolved model: from v0.143 kin applies a
	// $ref's sibling overrides onto the shared target, crossing text between ops.
	root, err := decodeAuthored(spec)
	if err != nil {
		return nil, fmt.Errorf("specverb: prune: %w", err)
	}
	lockForm(root)
	rawPaths, _ := root["paths"].(map[string]any)

	newPaths := map[string]any{}
	seedRefs := map[string]bool{}
	for path, methods := range keep {
		pathObj, ok := rawPaths[path].(map[string]any)
		if !ok {
			return nil, fmt.Errorf("specverb: prune: path %q absent from spec paths", path)
		}
		kept := map[string]any{}
		for m := range methods {
			opObj, ok := pathObj[m]
			if !ok {
				return nil, fmt.Errorf("specverb: prune: %s %s absent from spec", strings.ToUpper(m), path)
			}
			kept[m] = opObj
			collectComponentRefs(opObj, seedRefs)
		}
		if params, ok := pathObj["parameters"]; ok {
			kept["parameters"] = params
			collectComponentRefs(params, seedRefs)
		}
		newPaths[path] = kept
	}
	root["paths"] = newPaths
	root["components"] = closeComponents(root["components"], seedRefs)

	out, err := json.MarshalIndent(root, "", "  ")
	if err != nil {
		return nil, fmt.Errorf("specverb: prune: marshal pruned spec: %w", err)
	}
	return append(out, '\n'), nil
}

// decodeAuthored reads a JSON or YAML document as written into plain JSON values,
// numbers as float64 either way, so both formats prune to the same bytes.
func decodeAuthored(spec []byte) (map[string]any, error) {
	var root map[string]any
	if json.Valid(spec) {
		if err := json.Unmarshal(spec, &root); err != nil {
			return nil, fmt.Errorf("decode json: %w", err)
		}
		return root, nil
	}
	var node any
	if err := yaml.Unmarshal(spec, &node); err != nil {
		return nil, fmt.Errorf("decode yaml: %w", err)
	}
	plain, err := jsonValue(node)
	if err != nil {
		return nil, err
	}
	encoded, err := json.Marshal(plain)
	if err != nil {
		return nil, fmt.Errorf("encode yaml as json: %w", err)
	}
	if err := json.Unmarshal(encoded, &root); err != nil {
		return nil, fmt.Errorf("document root is not an object: %w", err)
	}
	return root, nil
}

// jsonValue converts a decoded YAML value to one encoding/json accepts, refusing
// what JSON cannot carry rather than guessing at it.
func jsonValue(v any) (any, error) {
	switch t := v.(type) {
	case map[string]any:
		return jsonMap(t)
	case map[any]any:
		keyed := make(map[string]any, len(t))
		for k, val := range t {
			keyed[fmt.Sprint(k)] = val
		}
		return jsonMap(keyed)
	case []any:
		return jsonList(t)
	case time.Time:
		return t.Format(time.RFC3339Nano), nil
	case float64:
		if math.IsNaN(t) || math.IsInf(t, 0) {
			return nil, fmt.Errorf("yaml value %v has no JSON form", t)
		}
		return t, nil
	default:
		return t, nil
	}
}

func jsonMap(m map[string]any) (any, error) {
	out := make(map[string]any, len(m))
	for k, val := range m {
		conv, err := jsonValue(val)
		if err != nil {
			return nil, err
		}
		out[k] = conv
	}
	return out, nil
}

func jsonList(list []any) (any, error) {
	out := make([]any, len(list))
	for i, val := range list {
		conv, err := jsonValue(val)
		if err != nil {
			return nil, err
		}
		out[i] = conv
	}
	return out, nil
}

// lockDefaultZero lists keywords whose zero value is OpenAPI's own default, so
// dropping one changes no meaning. See docs/specverb.md, "Spec locks".
var lockDefaultZero = map[string]any{
	"description": "", "summary": "", "minLength": float64(0),
	"required": false, "deprecated": false, "example": nil, "default": nil,
}

// lockForm rewrites a decoded document in place to the form every existing lock
// holds: a $ref object keeps only its $ref, and default-valued keywords go.
func lockForm(v any) {
	switch t := v.(type) {
	case map[string]any:
		if ref, ok := t["$ref"]; ok {
			clear(t)
			t["$ref"] = ref
			return
		}
		for k, val := range t {
			if zero, ok := lockDefaultZero[k]; ok && val == zero {
				delete(t, k)
				continue
			}
			// Only tags: an empty `security` list means "no auth", so it stays.
			if list, ok := val.([]any); ok && k == "tags" && len(list) == 0 {
				delete(t, k)
				continue
			}
			lockForm(val)
		}
	case []any:
		for _, e := range t {
			lockForm(e)
		}
	}
}

// closeComponents returns the transitive closure of seed component refs over the
// document's components, regrouped by bucket (schemas, parameters, ...).
func closeComponents(rawComponents any, seed map[string]bool) map[string]any {
	components, _ := rawComponents.(map[string]any)
	closed := map[string]map[string]any{} // bucket -> name -> object
	queue := make([]string, 0, len(seed))
	for ref := range seed {
		queue = append(queue, ref)
	}
	sort.Strings(queue)
	for len(queue) > 0 {
		ref := queue[0]
		queue = queue[1:]
		bucket, name, ok := splitComponentRef(ref)
		if !ok {
			continue
		}
		if closed[bucket] != nil {
			if _, done := closed[bucket][name]; done {
				continue
			}
		}
		obj := lookupComponent(components, bucket, name)
		if obj == nil {
			continue // a $ref to a missing component: the engine fails closed later
		}
		if closed[bucket] == nil {
			closed[bucket] = map[string]any{}
		}
		closed[bucket][name] = obj
		more := map[string]bool{}
		collectComponentRefs(obj, more)
		for r := range more {
			queue = append(queue, r)
		}
	}
	out := map[string]any{}
	for bucket, names := range closed {
		out[bucket] = names
	}
	return out
}

// collectComponentRefs walks a decoded JSON value, adding every
// `#/components/<bucket>/<name>` pointer it finds to set.
func collectComponentRefs(v any, set map[string]bool) {
	switch t := v.(type) {
	case map[string]any:
		for k, val := range t {
			if k == "$ref" {
				if s, ok := val.(string); ok && strings.HasPrefix(s, componentRefPrefix) {
					set[s] = true
				}
			}
			collectComponentRefs(val, set)
		}
	case []any:
		for _, e := range t {
			collectComponentRefs(e, set)
		}
	}
}

// splitComponentRef breaks `#/components/schemas/Card` into ("schemas", "Card").
func splitComponentRef(ref string) (bucket, name string, ok bool) {
	rest := strings.TrimPrefix(ref, componentRefPrefix)
	if rest == ref {
		return "", "", false
	}
	parts := strings.SplitN(rest, "/", 2)
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		return "", "", false
	}
	return parts[0], parts[1], true
}

// lookupComponent resolves components[bucket][name] from the decoded doc.
func lookupComponent(components map[string]any, bucket, name string) any {
	b, ok := components[bucket].(map[string]any)
	if !ok {
		return nil
	}
	return b[name]
}
