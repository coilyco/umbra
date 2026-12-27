// A fetch overlay bound as an action call step, so a read-back or fail-when can
// read a route no Swagger operation covers. See docs/specverb-fetch.md.

package specverb

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/coilyco/umbra/cli/verb"
	"github.com/coilyco/umbra/http/guardfile"
	"github.com/coilyco/umbra/pkg/exitcode"
	"github.com/coilyco/umbra/pkg/stepflow"
	"github.com/urfave/cli/v3"
)

// fetchLeaf is a declared `fetch` resolved as a call step. Its guards and header
// templates apply as they do when the fetch runs on its own.
type fetchLeaf struct{ fetchDescriptor }

func (f fetchLeaf) Label() string { return f.Leaf }

// op is the opDescriptor view the describe and arg-marking paths read.
func (f fetchLeaf) op() opDescriptor {
	return opDescriptor{Leaf: f.Leaf, VerbName: f.VerbName, Method: f.Method, Path: f.Path, PathParams: f.PathParams, Grant: "fetch " + f.Name}
}

// resolveFetchStep binds `call fetch <name>` to a declared fetch. A step reads the
// response as JSON, so the fetch must declare `output "json"` (fail-closed).
func resolveFetchStep(gf *guardfile.Guardfile, action, label string, call guardfile.Call, inputNames, bound map[string]bool) (stepflow.Step, error) {
	descs, err := resolveFetchDescriptors(gf)
	if err != nil {
		return stepflow.Step{}, err
	}
	for _, d := range descs {
		if d.Name != call.Resource && d.Leaf != call.Resource {
			continue
		}
		if d.Output != "json" {
			return stepflow.Step{}, fmt.Errorf("specverb: action %q %s: fetch %q declares output %q, and a call step reads JSON, so declare `output \"json\"` on it (fail-closed)", action, label, d.Name, d.Output)
		}
		if err := validateFetchArgs(action, label, call.Args, d, inputNames, bound); err != nil {
			return stepflow.Step{}, err
		}
		return stepflow.Step{Leaf: fetchLeaf{d}, Args: call.Args, As: call.As}, nil
	}
	return stepflow.Step{}, fmt.Errorf("specverb: action %q %s: `call fetch %s` names no declared fetch (deny-by-default; declare `fetch %q { ... }`)", action, label, call.Resource, call.Resource)
}

// validateFetchArgs requires every path param bound once, and no arg to name another.
func validateFetchArgs(action, label string, args []guardfile.ArgBind, d fetchDescriptor, inputNames, bound map[string]bool) error {
	params := map[string]bool{}
	for _, p := range d.PathParams {
		params[p] = true
	}
	seen := map[string]bool{}
	for _, arg := range args {
		if err := validateCallArgRef(action, label, arg, inputNames, bound); err != nil {
			return err
		}
		if !params[arg.Name] {
			return fmt.Errorf("specverb: action %q %s: arg %q targets nothing on fetch %q (a fetch takes its path params %v only; fail-closed)", action, label, arg.Name, d.Name, d.PathParams)
		}
		seen[arg.Name] = true
	}
	for _, p := range d.PathParams {
		if !seen[p] {
			return fmt.Errorf("specverb: action %q %s: fetch %q needs path param %q bound (fail-closed)", action, label, d.Name, p)
		}
	}
	return nil
}

// fetchStepPositional resolves the step's bound values into the fetch's positional order.
func fetchStepPositional(f fetchLeaf, args []guardfile.ArgBind, resolve stepflow.Resolve, sliceOf stepflow.SliceOf) ([]string, error) {
	byName := map[string]string{}
	for _, arg := range args {
		if _, isList := sliceOf(arg.Value); isList {
			return nil, exitcode.New(exitcode.UserError, "user_error",
				fmt.Errorf("fetch %q: arg %q is a list input, and a fetch path param takes one value", f.Name, arg.Name),
				"bind a scalar input")
		}
		v, err := resolve(arg.Value)
		if err != nil {
			return nil, err
		}
		byName[arg.Name] = v
	}
	out := make([]string, 0, len(f.PathParams))
	for _, p := range f.PathParams {
		out = append(out, byName[p])
	}
	return out, nil
}

// fireFetchStep fires the fetch through the audited verb pipeline and decodes the
// JSON body for the next step's data-flow, read-back, and fail-when.
func (rt *runtime) fireFetchStep(ctx context.Context, c *cli.Command, f fetchLeaf, args []guardfile.ArgBind, resolve stepflow.Resolve, sliceOf stepflow.SliceOf) (any, []byte, error) {
	positional, err := fetchStepPositional(f, args, resolve, sliceOf)
	if err != nil {
		return nil, nil, err
	}
	var raw []byte
	inner := verb.Spec{
		Name:       f.VerbName,
		SkipPolicy: true, // the action envelope already gated the operator's argv
		Action: func(ictx context.Context, _ *cli.Command) error {
			if err := rt.CheckRestrictions(f.PathParams, positional); err != nil {
				return err
			}
			if err := rt.applyFetchWhens(f.fetchDescriptor, positional); err != nil {
				return err
			}
			url, err := fetchURL(ictx, rt.Runtime, f.Path, positional, false)
			if err != nil {
				return err
			}
			headers, err := rt.resolveFetchHeaders(ictx, f.fetchDescriptor, false)
			if err != nil {
				return err
			}
			raw, err = rt.doFetch(ictx, f.fetchDescriptor, url, headers)
			return err
		},
	}
	if err := rt.wrap(inner)(ctx, c); err != nil {
		return nil, nil, err
	}
	var decoded any
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &decoded); err != nil {
			return nil, nil, exitcode.New(exitcode.UpstreamFailed, "upstream_failed",
				fmt.Errorf("fetch %q declares output json but the response was not JSON: %w", f.Name, err),
				"the route answered something other than the declared shape")
		}
	}
	return decoded, raw, nil
}

// planFetchStep renders the fetch for a dry run: header values redacted, nothing fired.
func (rt *runtime) planFetchStep(ctx context.Context, f fetchLeaf, args []guardfile.ArgBind, resolve stepflow.Resolve, sliceOf stepflow.SliceOf) (map[string]any, error) {
	positional, err := fetchStepPositional(f, args, resolve, sliceOf)
	if err != nil {
		return nil, err
	}
	if err := rt.applyFetchWhens(f.fetchDescriptor, positional); err != nil {
		return nil, err
	}
	url, err := fetchURL(ctx, rt.Runtime, f.Path, positional, true)
	if err != nil {
		return nil, err
	}
	headers, err := rt.resolveFetchHeaders(ctx, f.fetchDescriptor, true)
	if err != nil {
		return nil, err
	}
	return map[string]any{"leaf": f.Leaf, "method": f.Method, "url": rt.previewURL(url), "headers": headers}, nil
}
