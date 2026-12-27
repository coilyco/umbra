package mcpapps

import (
	"bufio"
	"crypto/sha256"
	"encoding/base64"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coilyco/umbra/pkg/mcpclient"
)

const (
	testHost    = "http://host.test:8080"
	testSandbox = "http://sandbox.test:8081"
)

type entryLog struct {
	mu      sync.Mutex
	entries []Entry
}

func (l *entryLog) add(e Entry) {
	l.mu.Lock()
	defer l.mu.Unlock()
	l.entries = append(l.entries, e)
}

func (l *entryLog) has(e Entry) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	for _, got := range l.entries {
		if got == e {
			return true
		}
	}
	return false
}

func newTestPage(t *testing.T, sources CSPSources) (*Page, *fakeSession, *entryLog) {
	t.Helper()
	sess := &fakeSession{}
	pol := &fakePolicy{tools: []mcpclient.Tool{{Name: "ping"}}}
	lg := &entryLog{}
	p := &Page{
		Host:          &Host{Session: sess, Policy: pol},
		View:          []byte("<p>view</p>"),
		Sources:       sources,
		HostOrigin:    testHost,
		SandboxOrigin: testSandbox,
		Log:           lg.add,
	}
	if err := p.Validate(); err != nil {
		t.Fatalf("validate: %v", err)
	}
	return p, sess, lg
}

func do(h http.Handler, method, target, contentType, origin, body string) *httptest.ResponseRecorder {
	req := httptest.NewRequest(method, target, strings.NewReader(body))
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	if origin != "" {
		req.Header.Set("Origin", origin)
	}
	rec := httptest.NewRecorder()
	h.ServeHTTP(rec, req)
	return rec
}

func TestValidate_TheTwoOriginsMustDiffer(t *testing.T) {
	host := &Host{}
	cases := []struct {
		name, hostOrigin, sandboxOrigin string
		ok                              bool
	}{
		{"distinct ports", "http://127.0.0.1:8080", "http://127.0.0.1:8081", true},
		{"distinct hosts", "https://host.example", "https://sandbox.example", true},
		{"same origin", "http://127.0.0.1:8080", "http://127.0.0.1:8080", false},
		{"same origin in another spelling", "http://Host.Example/", "http://host.example", false},
		{"no sandbox origin", "http://127.0.0.1:8080", "", false},
		{"not http", "http://127.0.0.1:8080", "file:///tmp/sandbox", false},
		{"carries a path", "http://127.0.0.1:8080", "http://127.0.0.1:8081/sandbox", false},
	}
	for _, c := range cases {
		err := (&Page{Host: host, HostOrigin: c.hostOrigin, SandboxOrigin: c.sandboxOrigin}).Validate()
		if (err == nil) != c.ok {
			t.Errorf("%s: Validate = %v, want ok=%v", c.name, err, c.ok)
		}
	}
	if err := (&Page{HostOrigin: "http://a:1", SandboxOrigin: "http://b:2"}).Validate(); err == nil {
		t.Error("a page with no Host validated")
	}
}

// The sandbox page's header is the constructor's output for the declared
// sources, plus the collector and the embedding origin the page owns.
func TestSandboxPage_CarriesTheConstructedPolicy(t *testing.T) {
	for _, src := range []CSPSources{{}, {Connect: []string{"https://api.example.com"}}} {
		p, _, _ := newTestPage(t, src)
		rec := do(p.SandboxHandler(), "GET", testSandbox+"/sandbox.html", "", "", "")
		if rec.Code != 200 {
			t.Fatalf("sandbox page: %d", rec.Code)
		}
		want := src
		want.Report, want.Ancestor = "/report", testHost
		if got := rec.Header().Get("Content-Security-Policy"); got != CSP(want) {
			t.Errorf("header drifted from the constructor:\n got %q\nwant %q", got, CSP(want))
		}
		if !strings.Contains(rec.Body.String(), `content="`+testHost+`"`) {
			t.Error("the sandbox page does not name the host origin it relays to")
		}
	}
}

func TestHostPage_FramesOnlyTheSandboxAndPinsItsOwnScript(t *testing.T) {
	p, _, _ := newTestPage(t, CSPSources{})
	rec := do(p.HostHandler(), "GET", testHost+"/", "", "", "")
	csp := rec.Header().Get("Content-Security-Policy")
	if !strings.Contains(csp, "frame-src "+testSandbox+";") {
		t.Errorf("the host page may frame more than the sandbox: %q", csp)
	}
	body := rec.Body.String()
	script := body[strings.Index(body, "<script>")+len("<script>") : strings.Index(body, "</script>")]
	sum := sha256.Sum256([]byte(script))
	if want := "script-src 'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'"; !strings.Contains(csp, want) {
		t.Errorf("script is not pinned by hash: want %q in %q", want, csp)
	}
	if strings.Contains(csp, "script-src 'unsafe-inline'") {
		t.Errorf("the host page runs any inline script: %q", csp)
	}
}

func TestHandlers_RefuseAHostnameTheyWereNotMountedFor(t *testing.T) {
	p, _, _ := newTestPage(t, CSPSources{})
	if rec := do(p.HostHandler(), "GET", "http://rebound.example/", "", "", ""); rec.Code != http.StatusMisdirectedRequest {
		t.Errorf("a rebound hostname got %d", rec.Code)
	}
	if rec := do(p.SandboxHandler(), "GET", testHost+"/sandbox.html", "", "", ""); rec.Code != http.StatusMisdirectedRequest {
		t.Errorf("the sandbox answered at the host's name: %d", rec.Code)
	}
}

func TestFrame_ForeignOrTypelessPostsNeverReachTheSession(t *testing.T) {
	p, sess, _ := newTestPage(t, CSPSources{})
	call := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"ping"}}`
	for _, c := range []struct {
		name, contentType, origin string
		want                      int
	}{
		{"another site", "application/json", "https://evil.example", http.StatusForbidden},
		{"no origin", "application/json", "", http.StatusForbidden},
		{"the sandbox origin", "application/json", testSandbox, http.StatusForbidden},
		{"a simple request type", "text/plain", testHost, http.StatusUnsupportedMediaType},
	} {
		if rec := do(p.HostHandler(), "POST", testHost+"/frame", c.contentType, c.origin, call); rec.Code != c.want {
			t.Errorf("%s: got %d, want %d", c.name, rec.Code, c.want)
		}
	}
	if len(sess.calls) != 0 {
		t.Fatalf("a refused POST reached the upstream: %v", sess.calls)
	}
}

// Condition 1 and 2 together: one run holds a permitted call and a refused one,
// the permitted one reaches the session, and the log shows both.
func TestFrame_PermittedAndRefusedCallsShareOneRunAndOneLog(t *testing.T) {
	p, sess, lg := newTestPage(t, CSPSources{})
	post := func(name string) string {
		body := `{"jsonrpc":"2.0","id":7,"method":"tools/call","params":{"name":"` + name + `","arguments":{}}}`
		rec := do(p.HostHandler(), "POST", testHost+"/frame", "application/json", testHost, body)
		if rec.Code != 200 {
			t.Fatalf("%s: %d", name, rec.Code)
		}
		return rec.Body.String()
	}
	permitted, refused := post("ping"), post("wipe")

	if len(sess.calls) != 1 || sess.calls[0] != "ping" {
		t.Fatalf("session saw %v, want only ping", sess.calls)
	}
	for _, e := range []Entry{
		{Kind: "frame", Method: "tools/call", Detail: "ping"},
		{Kind: "reply", Method: "tools/call", Detail: "result ping"},
		{Kind: "frame", Method: "tools/call", Detail: "wipe"},
		{Kind: "reply", Method: "tools/call", Detail: "error -32001 wipe"},
	} {
		if !lg.has(e) {
			t.Errorf("frame log is missing %+v", e)
		}
	}
	// The wire shape a view's SDK reads: one of the two keys, never both.
	if !strings.Contains(permitted, `"result"`) || strings.Contains(permitted, `"error"`) {
		t.Errorf("a permitted reply is not result-only: %s", permitted)
	}
	if !strings.Contains(refused, `"error"`) || strings.Contains(refused, `"result"`) {
		t.Errorf("a refused reply is not error-only: %s", refused)
	}
}

// The bridge relays what the host built and constructs no answer, so one reply
// cannot carry both result and error. A result literal here would collapse them.
func TestHostPageScript_BuildsNoResultOfItsOwn(t *testing.T) {
	raw, err := pageFiles.ReadFile("page/host.html")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(raw), "result") {
		t.Fatal("host.html names a result: replies must come from Host, which holds the two apart")
	}
}

func TestReport_IsLoggedAsAViolationTheHostSaw(t *testing.T) {
	p, _, lg := newTestPage(t, CSPSources{})
	h := p.SandboxHandler()
	report := `{"csp-report":{"effective-directive":"connect-src","violated-directive":"connect-src","blocked-uri":"https://undeclared.invalid"}}`
	if rec := do(h, "POST", testSandbox+"/report", "application/csp-report", "", report); rec.Code != http.StatusNoContent {
		t.Fatalf("report: %d", rec.Code)
	}
	if !lg.has(Entry{Kind: "violation", Method: "connect-src", Detail: "https://undeclared.invalid"}) {
		t.Errorf("violation not logged: %+v", lg.entries)
	}
	do(h, "POST", testSandbox+"/report", "application/csp-report", "", "not json")
	if !lg.has(Entry{Kind: "violation", Method: "unparsed", Detail: "the report was not a csp-report"}) {
		t.Error("a report that does not parse vanished instead of being logged")
	}
	if rec := do(h, "POST", testSandbox+"/report", "application/csp-report", "", strings.Repeat("x", maxReportBody+1)); rec.Code != http.StatusRequestEntityTooLarge {
		t.Errorf("an oversized report got %d", rec.Code)
	}
	if rec := do(h, "GET", testSandbox+"/report", "", "", ""); rec.Code != http.StatusMethodNotAllowed {
		t.Errorf("GET /report got %d", rec.Code)
	}
}

// openEvents opens the stream under the name the handler was mounted for.
func openEvents(t *testing.T, base string) io.ReadCloser {
	t.Helper()
	req, _ := http.NewRequest("GET", base+"/events", nil)
	req.Host = "host.test:8080"
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = resp.Body.Close() })
	return resp.Body
}

func TestEvents_DeliverAnEmittedFrameToTheView(t *testing.T) {
	p, _, _ := newTestPage(t, CSPSources{})
	srv := httptest.NewServer(p.HostHandler())
	t.Cleanup(srv.Close) // registered before the stream's, so the stream closes first
	body := openEvents(t, srv.URL)

	deadline := time.Now().Add(2 * time.Second)
	for {
		p.mu.Lock()
		n := len(p.subs)
		p.mu.Unlock()
		if n == 1 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the events stream never subscribed")
		}
		time.Sleep(5 * time.Millisecond)
	}
	p.Emit(Notify("notifications/progress", map[string]any{"progress": 1}))

	got := make(chan string, 1)
	go func() {
		line, _ := bufio.NewReader(body).ReadString('\n')
		got <- line
	}()
	select {
	case line := <-got:
		if !strings.HasPrefix(line, "data: ") || !strings.Contains(line, `"notifications/progress"`) {
			t.Errorf("event line: %q", line)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("no event arrived")
	}
}
