package specverb

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/coilyco/umbra/http/guardfile"
	"github.com/coilyco/umbra/pkg/negcontrol"
)

const closedBody = `{\"number\":42,\"state\":\"closed\"}`
const openBody = `{\"number\":42,\"state\":\"open\"}`

func httpCases(t *testing.T, assertions, cases string) []negcontrol.Control {
	t.Helper()
	cs, err := NegativeControls(context.Background(), sealReadBack(t, assertions+"\n"+cases), actionSpec(t))
	if err != nil {
		t.Fatalf("NegativeControls: %v", err)
	}
	return cs
}

const sealCases = `
	must-refuse "the read shows it open" { input "repo" "kai/demo"; body "` + openBody + `" }
	must-refuse "nothing came back" { input "repo" "kai/demo" }
	must-admit "the read shows it closed" { input "repo" "kai/demo"; body "` + closedBody + `" }`

func TestHTTPActionCasesHoldForAnEnforcedReadBack(t *testing.T) {
	cs := httpCases(t, sealed, sealCases)
	if len(cs) != 3 {
		t.Fatalf("got %d controls, want 3: %+v", len(cs), cs)
	}
	for _, c := range cs {
		if !c.Holds() {
			t.Errorf("%s %q does not hold: observed %s, without it %s (%s)", c.Kind, c.Rule, c.Observed, c.Without, c.Note)
		}
	}
}

// A read-back weakened to "any state" admits the open read, so the case that said
// it must refuse fails.
func TestHTTPActionCaseFailsWhenTheReadBackWasWeakened(t *testing.T) {
	cs := httpCases(t, `read-back "state"`, sealCases)
	held := map[string]bool{}
	for _, c := range cs {
		held[c.Rule] = c.Holds()
	}
	if held["seal: the read shows it open"] {
		t.Errorf("a weakened read-back still held its must-refuse: %+v", cs)
	}
	if !held["seal: the read shows it closed"] {
		t.Errorf("the weakened read-back refused a closed issue: %+v", cs)
	}
}

// Two assertions that both refuse make each redundant, so neither is proved.
func TestHTTPActionCaseNamesARedundantAssertion(t *testing.T) {
	two := sealed + "\n\t\t\tfail-when \"state == 'open'\""
	cs := httpCases(t, two, `must-refuse "open" { input "repo" "kai/demo"; body "`+openBody+`" }`)
	if len(cs) != 1 || cs[0].Holds() {
		t.Fatalf("a read-back and a fail-when that both refuse were each counted as proved: %+v", cs)
	}
}

func TestHTTPActionCaseProvesFailWhen(t *testing.T) {
	cs := httpCases(t, `fail-when "state == 'open'"`, `
		must-refuse "open" { input "repo" "kai/demo"; body "`+openBody+`" }
		must-admit "closed" { input "repo" "kai/demo"; body "`+closedBody+`" }`)
	for _, c := range cs {
		if !c.Holds() {
			t.Errorf("%s %q does not hold: %s (%s)", c.Kind, c.Rule, c.Observed, c.Note)
		}
	}
}

// The last call's `as` name reads the body, the way a live run binds its answer.
func TestHTTPActionCaseBindsTheFinalCallName(t *testing.T) {
	gf := sealReadBack(t, `read-back "$closed.state == 'closed'"`)
	gf.Actions[0].Calls[1].As = "closed"
	cs, err := NegativeControls(context.Background(), gf, actionSpec(t))
	if err != nil || len(cs) != 0 {
		t.Fatalf("controls = %+v, %v, want none without a case", cs, err)
	}
	gf = sealReadBack(t, `read-back "$closed.state == 'closed'"`+"\n"+sealCases)
	gf.Actions[0].Calls[1].As = "closed"
	cs, err = NegativeControls(context.Background(), gf, actionSpec(t))
	if err != nil {
		t.Fatalf("NegativeControls: %v", err)
	}
	for _, c := range cs {
		if !c.Holds() {
			t.Errorf("%s %q does not hold: %s (%s)", c.Kind, c.Rule, c.Observed, c.Note)
		}
	}
	srv := sealServer(t, `{"number":42,"state":"closed"}`)
	if _, err := runSeal(t, gf, srv); err != nil {
		t.Fatalf("the same read-back refused a live closed answer: %v", err)
	}
}

func TestHTTPActionCaseFailsWhenNothingRefusesTheAnswer(t *testing.T) {
	cs := httpCases(t, sealed, `must-refuse "closed" { input "repo" "kai/demo"; body "`+closedBody+`" }`)
	if len(cs) != 1 || cs[0].Holds() || cs[0].Refused || cs[0].Note == "" {
		t.Fatalf("an answer nothing refused still held its must-refuse: %+v", cs)
	}
}

// An expression that cannot evaluate is a broken guardfile, not a held rule.
func TestHTTPActionCaseDoesNotCountAnEvaluationErrorAsARefusal(t *testing.T) {
	cs := httpCases(t, `read-back "state == $missing"`, `must-refuse "x" { input "repo" "kai/demo"; body "`+openBody+`" }`)
	if len(cs) != 1 || cs[0].Holds() {
		t.Fatalf("an unbound variable counted as a refusal: %+v", cs)
	}
}

func TestHTTPActionCasesFailClosedAtBuild(t *testing.T) {
	cases := map[string]struct{ assertions, cases, want string }{
		"nothing to prove": {"", `must-refuse "x" { input "repo" "kai/demo" }`, "needs a `read-back` or `fail-when`"},
		"undeclared input": {sealed, `must-refuse "x" { input "nope" "v" }`, "does not declare"},
		"exec answer":      {sealed, `must-refuse "x" { stdout "{}" }`, "exec answers"},
		"exec exit":        {sealed, `must-refuse "x" { exit "3" }`, "exec answers"},
		"body not json":    {sealed, `must-refuse "x" { body "not json" }`, "not valid JSON"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			_, err := Build(Config{Guardfile: sealReadBack(t, tc.assertions+"\n"+tc.cases), Spec: actionSpec(t)})
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want it to contain %q", err, tc.want)
			}
		})
	}
}

func collectCases(t *testing.T, assertions, cases string) (*guardfile.Guardfile, []negcontrol.Control, error) {
	t.Helper()
	gf, err := guardfile.Parse([]byte(`wrap ward ops forgejo {
		spec forgejo.swagger.v1.json
		base-url "https://forgejo.example/api/v1"
		auth header-token { header Authorization; prefix "token "; value ssm "/forgejo/api-token" }
		can list issue { op "issueListIssues" }
		action list-all issue {
			input owner { positional; required; help "repo owner" }
			input repo { positional; required; help "repo name" }
			collect list issue {
				args { owner $owner; repo $repo }
				page-param page
				limit-param limit
				default-limit "2"
				as issues
			}
			` + assertions + "\n" + cases + `
		}
	}`))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	cs, err := NegativeControls(context.Background(), gf, actionSpec(t))
	return gf, cs, err
}

const (
	twoOpen   = `[{\"number\":1,\"state\":\"open\"},{\"number\":2,\"state\":\"open\"}]`
	oneClosed = `[{\"number\":1,\"state\":\"closed\"}]`
)

const collectReadBack = `read-back "length($issues) > ` + "`0`" + `" message="no issue came back"`
const collectFailWhen = `fail-when "length(@[?state == 'open']) > ` + "`0`" + `"`
const collectCaseSet = `
	must-refuse "nothing came back" { input "owner" "kai"; input "repo" "demo"; body "[]" }
	must-admit "a page of closed issues" { input "owner" "kai"; input "repo" "demo"; body "` + oneClosed + `" }`

func TestHTTPActionCasesHoldForACollectReadBack(t *testing.T) {
	_, cs, err := collectCases(t, collectReadBack, collectCaseSet)
	if err != nil || len(cs) != 2 {
		t.Fatalf("controls = %+v, %v, want 2", cs, err)
	}
	for _, c := range cs {
		if !c.Holds() {
			t.Errorf("%s %q does not hold: observed %s, without it %s (%s)", c.Kind, c.Rule, c.Observed, c.Without, c.Note)
		}
	}
}

// The read-back a case proves refuses a live accumulation the same way, so the case
// and the run agree on what $issues holds.
func TestHTTPActionCollectReadBackRefusesALiveEmptyList(t *testing.T) {
	gf, _, err := collectCases(t, collectReadBack, collectCaseSet)
	if err != nil {
		t.Fatal(err)
	}
	for body, wantErr := range map[string]bool{`[]`: true, oneClosed: false} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(strings.ReplaceAll(body, `\"`, `"`)))
		}))
		cfg := Config{Guardfile: gf, Spec: actionSpec(t), BaseURL: srv.URL,
			Providers: map[string]Provider{"ssm": func(context.Context, string) (string, error) { return "x", nil }}}
		_, err := runTree(t, cfg, "forgejo", "issue", "list-all", "kai", "demo", "--output", "json")
		srv.Close()
		if (err != nil) != wantErr {
			t.Errorf("body %s: error = %v, want error %v", body, err, wantErr)
		}
	}
}

func TestHTTPActionCasesHoldForACollectFailWhen(t *testing.T) {
	_, cs, err := collectCases(t, collectFailWhen, `
		must-refuse "open issues in the list" { input "owner" "kai"; input "repo" "demo"; body "`+twoOpen+`" }
		must-admit "only closed issues" { input "owner" "kai"; input "repo" "demo"; body "`+oneClosed+`" }`)
	if err != nil || len(cs) != 2 {
		t.Fatalf("controls = %+v, %v, want 2", cs, err)
	}
	for _, c := range cs {
		if !c.Holds() {
			t.Errorf("%s %q does not hold: %s (%s)", c.Kind, c.Rule, c.Observed, c.Note)
		}
	}
}

// A read-back weakened to admit any list lets the empty list through, so the case that
// said it must refuse fails.
func TestHTTPActionCaseFailsWhenACollectReadBackWasWeakened(t *testing.T) {
	_, cs, err := collectCases(t, `read-back "@"`, collectCaseSet)
	if err != nil {
		t.Fatal(err)
	}
	for _, c := range cs {
		if c.Rule == "list-all: nothing came back" && c.Holds() {
			t.Errorf("a weakened read-back still held its must-refuse: %+v", c)
		}
	}
}

func TestHTTPActionCasesFailClosedOnACollectBody(t *testing.T) {
	for name, tc := range map[string]struct{ body, want string }{
		"an object":  {`body "{}"`, "accumulated list"},
		"no body":    {``, "accumulated list"},
		"a scalar":   {`body "3"`, "accumulated list"},
		"not a JSON": {`body "x"`, "not valid JSON"},
	} {
		t.Run(name, func(t *testing.T) {
			cases := `must-refuse "x" { input "owner" "kai"; input "repo" "demo"; ` + tc.body + ` }`
			_, _, err := collectCases(t, collectReadBack, cases)
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("error = %v, want it to contain %q", err, tc.want)
			}
		})
	}
}
