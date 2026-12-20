// Form-encoded request bodies. The body is assembled as JSON by the usual modes
// and re-encoded here, so pins and mappings behave the same. See docs/opcore-body.md.

package opcore

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"

	kdl "github.com/calico32/kdl-go"
)

const contentTypeForm = "application/x-www-form-urlencoded"

// FormEncoding declares a body sent as a form instead of JSON.
type FormEncoding struct {
	Indexed bool // arrays go as `key[0]=`, not a repeated `key=`
}

// EncodeBody turns an assembled JSON body into the bytes and content type the
// descriptor declares. A caller assembling by hand runs it after AssembleBody.
func EncodeBody(d Descriptor, body []byte) ([]byte, string, error) {
	if d.Form == nil {
		return body, contentTypeJSON, nil
	}
	if len(body) == 0 {
		return nil, contentTypeForm, nil
	}
	dec := json.NewDecoder(bytes.NewReader(body))
	dec.UseNumber() // a number keeps its written digits
	var fields map[string]any
	if err := dec.Decode(&fields); err != nil {
		return nil, "", fmt.Errorf("a form body must be a JSON object: %w", err)
	}
	form := url.Values{}
	for name, value := range fields {
		if err := addFormField(form, name, value, d.Form.Indexed); err != nil {
			return nil, "", err
		}
	}
	return []byte(form.Encode()), contentTypeForm, nil
}

// addFormField adds a scalar or a list of scalars. A nested shape has no single
// form spelling, so it is refused rather than guessed.
func addFormField(form url.Values, name string, value any, indexed bool) error {
	items, isList := value.([]any)
	if !isList {
		s, ok := formScalar(value)
		if !ok {
			return fmt.Errorf("field %q has no form encoding: want a string, number, boolean, or a list of them", name)
		}
		form.Add(name, s)
		return nil
	}
	for i, item := range items {
		s, ok := formScalar(item)
		if !ok {
			return fmt.Errorf("field %q item %d has no form encoding", name, i)
		}
		key := name
		if indexed {
			key = name + "[" + strconv.Itoa(i) + "]"
		}
		form.Add(key, s)
	}
	return nil
}

func formScalar(value any) (string, bool) {
	switch v := value.(type) {
	case string:
		return v, true
	case json.Number:
		return v.String(), true
	case bool:
		return strconv.FormatBool(v), true
	}
	return "", false
}

// applyInlineFormEncoded reads `form-encoded [arrays="indexed|repeated"]`.
func applyInlineFormEncoded(d *Descriptor, c *kdl.Node) error {
	if len(c.Arguments()) != 0 || len(c.Children().Nodes) != 0 {
		return fmt.Errorf("`form-encoded` takes no arguments and no block (fail-closed)")
	}
	form := &FormEncoding{}
	for k, v := range c.Properties() {
		arrays := v.String()
		if k != "arrays" || (arrays != "indexed" && arrays != "repeated") {
			return fmt.Errorf(`form-encoded takes only arrays="indexed" or arrays="repeated" (fail-closed)`)
		}
		form.Indexed = arrays == "indexed"
	}
	d.Form = form
	return nil
}

// validateFormEncoded refuses a declaration that could encode nothing.
func validateFormEncoded(d Descriptor) error {
	if d.Form == nil {
		return nil
	}
	if d.GraphQL != nil || d.SQL != nil || d.MCP != nil || d.Proxy != nil {
		return fmt.Errorf("`form-encoded` applies only to a plain HTTP grant (fail-closed)")
	}
	if len(d.BodyFlags) == 0 && len(d.BodyMappings) == 0 && len(d.FixedBody) == 0 {
		return fmt.Errorf("`form-encoded` needs a `body` or `set` to encode (fail-closed)")
	}
	return nil
}
