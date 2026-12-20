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

// sealReadBack is the seal action with a read-back spliced in over the final
// response, so a test can change the assertion.
func sealReadBack(t *testing.T, readBack string) *guardfile.Guardfile {
	t.Helper()
	gf, err := guardfile.Parse([]byte(`wrap ward ops forgejo {
		spec forgejo.swagger.v1.json
		base-url "https://forgejo.example/api/v1"
		auth header-token { header Authorization; prefix "token "; value ssm "/forgejo/api-token" }
		can create issue { op "issueCreateIssue" }
		can close issue { op "issueEditIssue"; body state="closed" }
		action seal {
			input repo { positional; required; help "owner/name" }
			call create issue { args { owner-repo $repo; title "sealed" }; as src }
			call close issue { args { owner-repo $repo; index $src.number } }
			` + readBack + `
		}
	}`))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	return gf
}

const sealed = `read-back "state == 'closed'" message="the issue did not close"`

// sealServer answers a create, then answers the close with closeAs.
func sealServer(t *testing.T, closeAs string) *httptest.Server {
	t.Helper()
	var calls int32
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.WriteHeader(http.StatusCreated)
		if atomic.AddInt32(&calls, 1) == 1 {
			_, _ = w.Write([]byte(`{"number":42}`))
			return
		}
		_, _ = w.Write([]byte(closeAs))
	}))
	t.Cleanup(srv.Close)
	return srv
}

func runSeal(t *testing.T, gf *guardfile.Guardfile, srv *httptest.Server) (string, error) {
	t.Helper()
	cfg := Config{Guardfile: gf, Spec: actionSpec(t), BaseURL: srv.URL,
		Providers: map[string]Provider{"ssm": func(context.Context, string) (string, error) { return "x", nil }}}
	return runTree(t, cfg, "forgejo", "action", "seal", "kai/demo", "--output", "json")
}

func TestReadBackHoldsWhenTheWriteLanded(t *testing.T) {
	srv := sealServer(t, `{"number":42,"state":"closed"}`)
	if _, err := runSeal(t, sealReadBack(t, sealed), srv); err != nil {
		t.Fatalf("a landed write was refused: %v", err)
	}
}

// The write answered 201 and the read shows the old state: the case fail-when
// could not catch, since it only names a bad state it has to see.
func TestReadBackRefusesWhenTheReadDoesNotShowTheWrite(t *testing.T) {
	srv := sealServer(t, `{"number":42,"state":"open"}`)
	_, err := runSeal(t, sealReadBack(t, sealed), srv)
	if err == nil || !strings.Contains(err.Error(), "the issue did not close") {
		t.Fatalf("error = %v, want the read-back message", err)
	}
	if coded := exitcode.From(err); coded == nil || coded.Code() != exitcode.Generic {
		t.Errorf("error = %v, want a coded Generic exit", err)
	}
}

func TestReadBackRefusesAnAbsentOrEmptyRead(t *testing.T) {
	for name, answer := range map[string]string{"missing field": `{"number":42}`, "empty object": `{}`, "null": `null`} {
		t.Run(name, func(t *testing.T) {
			srv := sealServer(t, answer)
			if _, err := runSeal(t, sealReadBack(t, sealed), srv); err == nil {
				t.Fatalf("an unreadable result was admitted for %s", answer)
			}
		})
	}
}

// fail-when alone passes the same absent read, which is why read-back exists.
func TestFailWhenAloneAdmitsAnAbsentRead(t *testing.T) {
	srv := sealServer(t, `{"number":42}`)
	gf := sealReadBack(t, `fail-when "state == 'open'"`)
	if _, err := runSeal(t, gf, srv); err != nil {
		t.Fatalf("fail-when refused an absent read, so read-back adds nothing: %v", err)
	}
}

func TestReadBackNeedsAWriteAndALaterRead(t *testing.T) {
	gf, err := guardfile.Parse([]byte(`wrap ward ops forgejo {
		spec forgejo.swagger.v1.json
		base-url "https://forgejo.example/api/v1"
		auth header-token { header Authorization; prefix "token "; value ssm "/forgejo/api-token" }
		can create issue { op "issueCreateIssue" }
		action one {
			input repo { positional; required }
			call create issue { args { owner-repo $repo; title "t" } }
			read-back "number"
		}
	}`))
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	if _, err := Build(Config{Guardfile: gf, Spec: actionSpec(t)}); err == nil || !strings.Contains(err.Error(), "two `call` steps") {
		t.Fatalf("error = %v, want one call refused", err)
	}
}

func TestReadBackWithAnInvalidExpressionIsRefusedAtBuild(t *testing.T) {
	_, err := Build(Config{Guardfile: sealReadBack(t, `read-back "state =="`), Spec: actionSpec(t)})
	if err == nil || !strings.Contains(err.Error(), "read-back") {
		t.Fatalf("error = %v, want a build-time refusal naming read-back", err)
	}
}

func TestReadBackAppliesToAPollAction(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`[{"run_number":5,"status":"success"}]`))
	}))
	defer srv.Close()
	for want, expr := range map[string]string{"holds": "length(@) == `1`", "refuses": "length(@) == `2`"} {
		gf := ciWatchGuardfile(t)
		gf.Actions[0].ReadBacks = []guardfile.ReadBack{{Expr: expr}}
		cfg := Config{Guardfile: gf, Spec: actionSpec(t), BaseURL: srv.URL,
			Providers: map[string]Provider{"ssm": func(context.Context, string) (string, error) { return "x", nil }}}
		_, err := runTree(t, cfg, "forgejo", "action", "ci-watch", "kai/demo", "--run", "5", "--output", "json")
		if (err == nil) != (want == "holds") {
			t.Errorf("%s: err = %v", want, err)
		}
	}
}

func TestReadBackShowsInTheDryRunPlan(t *testing.T) {
	cfg := Config{Guardfile: sealReadBack(t, sealed), Spec: actionSpec(t),
		Providers: map[string]Provider{"ssm": func(context.Context, string) (string, error) { return "x", nil }}}
	out, err := runTree(t, cfg, "forgejo", "action", "seal", "kai/demo", "--dry-run", "--output", "json")
	if err != nil {
		t.Fatalf("dry run: %v", err)
	}
	if !strings.Contains(out, `"read_back"`) || !strings.Contains(out, "did not close") {
		t.Errorf("plan lacks the read-back:\n%s", out)
	}
}

// A collect ends on the accumulated read, so an empty list is the unreadable
// result a read-back refuses.
func TestReadBackAppliesToACollectAction(t *testing.T) {
	for want, answer := range map[string]string{"holds": `[{"number":1}]`, "refuses": `[]`} {
		srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			_, _ = w.Write([]byte(answer))
		}))
		gf := collectIssueGuardfile(t)
		gf.Actions[0].ReadBacks = []guardfile.ReadBack{{Expr: "length(@) > `0`", Message: "no issues came back"}}
		cfg := Config{Guardfile: gf, Spec: actionSpec(t), BaseURL: srv.URL,
			Providers: map[string]Provider{"ssm": func(context.Context, string) (string, error) { return "x", nil }}}
		_, err := runTree(t, cfg, "forgejo", "issue", "list-all", "kai", "demo", "--output", "json")
		srv.Close()
		if (err == nil) != (want == "holds") {
			t.Errorf("%s: err = %v", want, err)
		}
	}
}

// Action cases judge canned exec output, so over http they are refused rather
// than ignored. The http form is tracked separately.
func TestActionCasesAreRefusedOverHTTP(t *testing.T) {
	gf := sealReadBack(t, sealed+"\n\t\t\tmust-refuse \"stale\" { stdout \"x\" }")
	_, err := Build(Config{Guardfile: gf, Spec: actionSpec(t)})
	if err == nil || !strings.Contains(err.Error(), "exec-dialect only") {
		t.Fatalf("error = %v, want cases refused and named", err)
	}
}
