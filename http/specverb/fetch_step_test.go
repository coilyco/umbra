package specverb

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/coilyco/umbra/http/guardfile"
	"github.com/coilyco/umbra/pkg/exitcode"
)

// fetchSealGuardfile writes through a granted leaf, then reads the result back over
// a route the Swagger spec does not cover, declared as a json fetch.
func fetchSealGuardfile(t *testing.T, fetchOutput, guard, tail string) *guardfile.Guardfile {
	t.Helper()
	gf, err := guardfile.Parse([]byte(`wrap ward ops forgejo {
		spec forgejo.swagger.v1.json
		base-url "https://forgejo.example/api/v1"
		auth header-token { header Authorization; prefix "token "; value ssm "/forgejo/api-token" }
		can create issue { op "issueCreateIssue" }
		fetch "issue status" {
			method "GET"
			path "/internal/issues/{index}/status"
			output "` + fetchOutput + `"
			header "X-Probe" "readback"
			` + guard + `
		}
		action seal {
			input repo { positional; required; help "owner/name" }
			call create issue { args { owner-repo $repo; title "sealed" }; as src }
			` + tail + `
		}
	}`))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	return gf
}

const fetchRead = `call fetch "issue status" { args { index $src.number } }
			read-back "state == 'closed'" message="the issue did not close"`

// fetchSealServer answers the create, then answers the fetch-only route with status.
func fetchSealServer(t *testing.T, status string, probe *atomic.Value) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost {
			w.WriteHeader(http.StatusCreated)
			_, _ = w.Write([]byte(`{"number":42}`))
			return
		}
		if probe != nil {
			probe.Store(r.URL.Path + "|" + r.Header.Get("X-Probe"))
		}
		_, _ = w.Write([]byte(status))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func runFetchSeal(t *testing.T, gf *guardfile.Guardfile, srv *httptest.Server) (string, error) {
	t.Helper()
	cfg := Config{Guardfile: gf, Spec: actionSpec(t), BaseURL: srv.URL,
		Providers: map[string]Provider{"ssm": func(context.Context, string) (string, error) { return "x", nil }}}
	return runTree(t, cfg, "forgejo", "action", "seal", "kai/demo", "--output", "json")
}

func TestReadBackOverAFetchOnlyRouteHolds(t *testing.T) {
	var probe atomic.Value
	srv := fetchSealServer(t, `{"state":"closed"}`, &probe)
	if _, err := runFetchSeal(t, fetchSealGuardfile(t, "json", "", fetchRead), srv); err != nil {
		t.Fatalf("a landed write was refused: %v", err)
	}
	if got := probe.Load(); got != "/internal/issues/42/status|readback" {
		t.Errorf("the fetch route saw %v, want the bound path and the declared header", got)
	}
}

func TestReadBackOverAFetchOnlyRouteRefusesWhenTheReadDoesNotShowTheWrite(t *testing.T) {
	srv := fetchSealServer(t, `{"state":"open"}`, nil)
	_, err := runFetchSeal(t, fetchSealGuardfile(t, "json", "", fetchRead), srv)
	if err == nil || !strings.Contains(err.Error(), "the issue did not close") {
		t.Fatalf("error = %v, want the read-back message", err)
	}
	if coded := exitcode.From(err); coded == nil || coded.Code() != exitcode.Generic {
		t.Errorf("error = %v, want a coded Generic exit", err)
	}
}

func TestFailWhenReadsAFetchOnlyRoute(t *testing.T) {
	srv := fetchSealServer(t, `{"state":"open"}`, nil)
	tail := `call fetch "issue status" { args { index $src.number } }
			fail-when "state == 'open'"`
	if _, err := runFetchSeal(t, fetchSealGuardfile(t, "json", "", tail), srv); err == nil {
		t.Fatal("fail-when admitted a response its expression names")
	}
}

func TestAFetchStepKeepsItsWhenGuard(t *testing.T) {
	srv := fetchSealServer(t, `{"state":"closed"}`, nil)
	gf := fetchSealGuardfile(t, "json", "when first input matches z*", fetchRead)
	_, err := runFetchSeal(t, gf, srv)
	if coded := exitcode.From(err); coded == nil || coded.Code() != exitcode.PolicyDenied {
		t.Fatalf("error = %v, want a policy denial from the fetch guard", err)
	}
}

func TestAFetchStepMustDeclareJSONOutput(t *testing.T) {
	_, err := Build(Config{Guardfile: fetchSealGuardfile(t, "raw", "", fetchRead), Spec: actionSpec(t), BaseURL: "https://x.example"})
	if err == nil || !strings.Contains(err.Error(), `declares output "raw"`) {
		t.Fatalf("Build error = %v, want the json output requirement", err)
	}
}

func TestACallToAnUndeclaredFetchIsRefused(t *testing.T) {
	tail := `call fetch "other" { args { index $src.number } }
			read-back "state == 'closed'"`
	_, err := Build(Config{Guardfile: fetchSealGuardfile(t, "json", "", tail), Spec: actionSpec(t), BaseURL: "https://x.example"})
	if err == nil || !strings.Contains(err.Error(), "names no declared fetch") {
		t.Fatalf("Build error = %v, want the undeclared fetch refusal", err)
	}
}

func TestAFetchStepNeedsEveryPathParamBound(t *testing.T) {
	tail := `call fetch "issue status" { args { } }
			read-back "state == 'closed'"`
	_, err := Build(Config{Guardfile: fetchSealGuardfile(t, "json", "", tail), Spec: actionSpec(t), BaseURL: "https://x.example"})
	if err == nil || !strings.Contains(err.Error(), `needs path param "index" bound`) {
		t.Fatalf("Build error = %v, want the unbound path param refusal", err)
	}
}

func TestAFetchStepDryRunFiresNothing(t *testing.T) {
	gf := fetchSealGuardfile(t, "json", "", fetchRead)
	cfg := Config{Guardfile: gf, Spec: actionSpec(t), BaseURL: "https://forgejo.example/api/v1",
		HTTPClient: &http.Client{Transport: failingTransport{t}},
		Providers:  map[string]Provider{"ssm": func(context.Context, string) (string, error) { return "x", nil }}}
	out, err := runTree(t, cfg, "forgejo", "action", "seal", "kai/demo", "--dry-run", "--output", "json")
	if err != nil {
		t.Fatalf("dry-run: %v", err)
	}
	if !strings.Contains(out, "/internal/issues/") || !strings.Contains(out, "issue-status") {
		t.Errorf("plan missing the fetch step:\n%s", out)
	}
}
