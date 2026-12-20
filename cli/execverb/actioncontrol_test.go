package execverb

import (
	"strings"
	"testing"

	"github.com/coilyco/umbra/pkg/negcontrol"
)

// casedAction is the kv set action with assertions and cases spliced in.
func casedAction(assertions, cases string) string {
	return `wrap ward server {
	exec kvtool
	can run put { argv put }
	can run get { argv get }
	action set {
		input key { positional; required }
		input value { positional; required }
		call run put { args "$key" "$value" }
		call run get { args "$key" }
		` + assertions + `
		` + cases + `
	}
}`
}

const staleAndLanded = `
		must-refuse "the read shows the old value" {
			input "value" "v1"
			stdout "{\"value\": \"old\"}"
		}
		must-refuse "the read is empty" {
			input "value" "v1"
		}
		must-admit "the read shows the write" {
			input "value" "v1"
			stdout "{\"value\": \"v1\"}"
		}`

func actionControlsFor(t *testing.T, src string) []negcontrol.Control {
	t.Helper()
	var out []negcontrol.Control
	for _, c := range controlsFor(t, src) {
		if strings.HasPrefix(c.Kind, "action ") {
			out = append(out, c)
		}
	}
	return out
}

func TestActionCasesHoldForAnEnforcedReadBack(t *testing.T) {
	cs := actionControlsFor(t, casedAction(landed, staleAndLanded))
	if len(cs) != 3 {
		t.Fatalf("got %d action controls, want 3: %+v", len(cs), cs)
	}
	for _, c := range cs {
		if !c.Holds() {
			t.Errorf("%s %q does not hold: observed %s, without it %s (%s)", c.Kind, c.Rule, c.Observed, c.Without, c.Note)
		}
	}
}

// A read-back that was weakened to "any non-empty value" admits the stale read,
// so the case that said it must refuse fails.
func TestActionCaseFailsWhenTheReadBackWasWeakened(t *testing.T) {
	cs := actionControlsFor(t, casedAction(`read-back "json.value"`, staleAndLanded))
	held := map[string]bool{}
	for _, c := range cs {
		held[c.Rule] = c.Holds()
	}
	if held["set: the read shows the old value"] {
		t.Errorf("a weakened read-back still held its must-refuse: %+v", cs)
	}
	if !held["set: the read shows the write"] {
		t.Errorf("the weakened read-back refused a landed write: %+v", cs)
	}
}

func TestActionCaseFailsWhenTheReadBackIsTooStrict(t *testing.T) {
	cs := actionControlsFor(t, casedAction(`read-back "json.value == 'never'"`, staleAndLanded))
	for _, c := range cs {
		if c.Admits && c.Holds() {
			t.Errorf("a read-back that refuses everything admitted %q", c.Rule)
		}
	}
}

// Two assertions that both refuse make each redundant, so neither is proved.
func TestActionCaseNamesARedundantAssertion(t *testing.T) {
	two := landed + `
		read-back "json.value == $value" message="again"`
	cs := actionControlsFor(t, casedAction(two, `must-refuse "stale" { input "value" "v1"; stdout "{\"value\": \"old\"}" }`))
	if len(cs) != 1 || cs[0].Holds() {
		t.Fatalf("two identical assertions were each counted as proved: %+v", cs)
	}
}

func TestActionCaseProvesRejectEmptyAndFailWhen(t *testing.T) {
	src := casedAction(`reject-empty
		fail-when "json.state == 'error'"`, `
		must-refuse "nothing came back" { input "value" "v" }
		must-refuse "the tool said error" { input "value" "v"; stdout "{\"state\": \"error\"}" }
		must-admit "a real answer" { input "value" "v"; stdout "{\"state\": \"ok\"}" }`)
	for _, c := range actionControlsFor(t, src) {
		if !c.Holds() {
			t.Errorf("%s %q does not hold: %s", c.Kind, c.Rule, c.Observed)
		}
	}
}

// An expression that cannot evaluate is a broken guardfile, not a held rule.
func TestActionCaseDoesNotCountAnEvaluationErrorAsARefusal(t *testing.T) {
	cs := actionControlsFor(t, casedAction(`read-back "json.value == $missing"`,
		`must-refuse "stale" { input "value" "v1"; stdout "{\"value\": \"old\"}" }`))
	if len(cs) != 1 {
		t.Fatalf("got %d controls", len(cs))
	}
	if cs[0].Refused && cs[0].Holds() {
		t.Errorf("an unbound variable counted as a refusal: %+v", cs[0])
	}
}

func TestActionCasesFailClosedAtParseAndBuild(t *testing.T) {
	cases := map[string]struct{ assertions, cases, want string }{
		"nothing to prove": {"", `must-refuse "x" { input "value" "v" }`, "needs a `reject-empty`"},
		"undeclared input": {landed, `must-refuse "x" { input "nope" "v" }`, `does not declare`},
		"unknown node":     {landed, `must-refuse "x" { argv "a" }`, "unknown node"},
		"no label":         {landed, `must-refuse { input "value" "v" }`, "takes one label"},
		"bad exit":         {landed, `must-refuse "x" { exit "abc" }`, "takes a number"},
		"stdout twice":     {landed, `must-refuse "x" { stdout "a"; stdout "b" }`, "appears twice"},
		"http answer":      {landed, `must-refuse "x" { input "value" "v"; body "{}" }`, "an http answer"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			gf, err := Parse([]byte(casedAction(tc.assertions, tc.cases)))
			if err == nil {
				_, err = resolveExecActions(gf)
			}
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want it to contain %q", err, tc.want)
			}
		})
	}
}
