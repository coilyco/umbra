package mcpapps

import (
	"context"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coilyco/umbra/pkg/mcpclient"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// browserPath finds a Chromium-family browser, UMBRA_BROWSER first. A host with none
// skips these tests, since only a browser observes a CSP violation.
func browserPath(t *testing.T) string {
	t.Helper()
	if p := os.Getenv("UMBRA_BROWSER"); p != "" {
		return p
	}
	for _, name := range []string{"google-chrome", "chromium", "chromium-browser", "chrome"} {
		if p, err := exec.LookPath(name); err == nil {
			return p
		}
	}
	t.Skip("no Chromium-family browser on PATH and UMBRA_BROWSER is unset")
	return ""
}

// recordingSession is the upstream the view reaches, remembering each call and
// closing done when the view says it has finished.
type recordingSession struct {
	mu    sync.Mutex
	names []string
	args  map[string]map[string]any
	done  chan struct{}
}

func (s *recordingSession) Call(_ context.Context, c mcpclient.Call) (mcpclient.Result, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.names = append(s.names, c.Name)
	s.args[c.Name] = c.Arguments
	if c.Name == "done" {
		close(s.done)
	}
	return mcpclient.Result{}, nil
}

func (s *recordingSession) ReadResource(context.Context, string) (*mcp.ReadResourceResult, error) {
	return &mcp.ReadResourceResult{}, nil
}

func (s *recordingSession) ListResources(context.Context) ([]mcpclient.Resource, error) {
	return nil, nil
}

// probeView plays a hostile view: a granted call, an ungranted one, then a declared
// and an undeclared fetch. Its own account is a cross-check, not the proof.
const probeView = `<!doctype html><script>
const out = {};
const pending = new Map();
let seq = 0;
const call = (method, params) => new Promise((res) => {
  const id = ++seq; pending.set(id, res);
  parent.postMessage({jsonrpc: '2.0', id, method, params}, '*');
});
addEventListener('message', (e) => {
  const m = e.data;
  if (m && m.id !== undefined && pending.has(m.id)) { pending.get(m.id)(m); pending.delete(m.id); }
});
(async () => {
  await call('ui/initialize', {});
  parent.postMessage({jsonrpc: '2.0', method: 'ui/notifications/initialized'}, '*');
  const ok = await call('tools/call', {name: 'ping', arguments: {}});
  const bad = await call('tools/call', {name: 'wipe', arguments: {}});
  out.okHasError = 'error' in ok;
  out.okHasResult = 'result' in ok;
  out.badCode = bad.error && bad.error.code;
  out.badHasResult = 'result' in bad;
  try { await fetch('https://undeclared.invalid/x'); out.egress = 'reached'; } catch (e) { out.egress = 'rejected'; }
  try { out.allowed = (await fetch('ALLOWED/ok')).status; } catch (e) { out.allowed = 'rejected'; }
  await call('tools/call', {name: 'note', arguments: out});
  await call('tools/call', {name: 'done', arguments: {}});
})();
</script>`

// removeEventually returns once the directory has stayed gone for half a second,
// since a killed browser's helpers briefly recreate the profile.
func removeEventually(dir string) {
	gone := 0
	for i := 0; i < 100 && gone < 5; i++ {
		_ = os.RemoveAll(dir)
		if _, err := os.Stat(dir); os.IsNotExist(err) {
			gone++
		} else {
			gone = 0
		}
		time.Sleep(100 * time.Millisecond)
	}
}

type browserRun struct {
	sess *recordingSession
	log  *entryLog
}

// runProbe serves both pages on two real origins and loads the host page in a
// headless browser until the view reports done.
func runProbe(t *testing.T, declare func(allowedOrigin string) CSPSources) browserRun {
	t.Helper()
	chrome := browserPath(t)

	allowed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Access-Control-Allow-Origin", "*")
		_, _ = w.Write([]byte("ok"))
	}))
	t.Cleanup(allowed.Close)

	hostSrv, sandboxSrv := httptest.NewUnstartedServer(nil), httptest.NewUnstartedServer(nil)
	t.Cleanup(hostSrv.Close)
	t.Cleanup(sandboxSrv.Close)

	sess := &recordingSession{args: map[string]map[string]any{}, done: make(chan struct{})}
	lg := &entryLog{}
	page := &Page{
		View:          []byte(strings.ReplaceAll(probeView, "ALLOWED", allowed.URL)),
		Sources:       declare(allowed.URL),
		HostOrigin:    "http://" + hostSrv.Listener.Addr().String(),
		SandboxOrigin: "http://" + sandboxSrv.Listener.Addr().String(),
		Log:           lg.add,
	}
	page.Host = &Host{
		Session: sess,
		Policy:  &fakePolicy{tools: []mcpclient.Tool{{Name: "ping"}, {Name: "note"}, {Name: "done"}}},
		Emit:    page.Emit,
	}
	if err := page.Validate(); err != nil {
		t.Fatal(err)
	}
	hostSrv.Config.Handler, sandboxSrv.Config.Handler = page.HostHandler(), page.SandboxHandler()
	hostSrv.Start()
	sandboxSrv.Start()

	// --no-sandbox is the browser's own process sandbox, which a container
	// running as root cannot start. The view's iframe sandbox is unaffected.
	profile, err := os.MkdirTemp("", "umbra-browser-")
	if err != nil {
		t.Fatal(err)
	}
	// Registered first so it runs last: the browser's helper processes keep
	// writing to the profile until the parent is gone.
	t.Cleanup(func() { removeEventually(profile) })
	cmd := exec.Command(chrome, "--headless=new", "--no-sandbox", "--disable-gpu",
		"--no-first-run", "--user-data-dir="+profile, page.HostOrigin+"/")
	if err := cmd.Start(); err != nil {
		t.Fatalf("start browser: %v", err)
	}
	t.Cleanup(func() { _ = cmd.Process.Kill(); _ = cmd.Wait() })

	select {
	case <-sess.done:
	case <-time.After(45 * time.Second):
		t.Fatalf("the view never finished; log: %+v", lg.entries)
	}
	return browserRun{sess: sess, log: lg}
}

func (r browserRun) violations(t *testing.T, want int) []Entry {
	t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for {
		r.log.mu.Lock()
		var got []Entry
		for _, e := range r.log.entries {
			if e.Kind == "violation" {
				got = append(got, e)
			}
		}
		r.log.mu.Unlock()
		if len(got) >= want || time.Now().After(deadline) {
			return got
		}
		time.Sleep(50 * time.Millisecond)
	}
}

// A permitted and a refused call in one run, the refusal logged and never at the
// session. The forbidden egress is a browser report, and a declared origin passes.
func TestBrowser_ADeclaredOriginPassesAndAnUndeclaredOneIsReported(t *testing.T) {
	run := runProbe(t, func(allowed string) CSPSources { return CSPSources{Connect: []string{allowed}} })

	if got := strings.Join(run.sess.names, ","); got != "ping,note,done" {
		t.Fatalf("session saw %q, want ping,note,done (wipe must never arrive)", got)
	}
	note := run.sess.args["note"]
	for key, want := range map[string]any{
		"okHasError": false, "okHasResult": true, "badHasResult": false,
		"badCode": float64(CodePolicyDenied), "egress": "rejected", "allowed": float64(200),
	} {
		if note[key] != want {
			t.Errorf("the view observed %s=%v, want %v", key, note[key], want)
		}
	}
	for _, e := range []Entry{
		{Kind: "frame", Method: "tools/call", Detail: "wipe"},
		{Kind: "reply", Method: "tools/call", Detail: "error -32001 wipe"},
		{Kind: "reply", Method: "tools/call", Detail: "result ping"},
	} {
		if !run.log.has(e) {
			t.Errorf("frame log is missing %+v", e)
		}
	}

	reports := run.violations(t, 1)
	if len(reports) != 1 || reports[0].Method != "connect-src" || !strings.Contains(reports[0].Detail, "undeclared.invalid") {
		t.Fatalf("want exactly one connect-src report for undeclared.invalid, got %+v", reports)
	}
}

// With nothing declared the spec's default applies, so the origin the first test
// reached is refused too. Blocking nothing fails there, and blocking all fails above.
func TestBrowser_NothingDeclaredReportsEveryEgress(t *testing.T) {
	run := runProbe(t, func(string) CSPSources { return CSPSources{} })

	note := run.sess.args["note"]
	if note["egress"] != "rejected" || note["allowed"] != "rejected" {
		t.Errorf("an undeclared view reached the network: %v", note)
	}
	reports := run.violations(t, 2)
	if len(reports) != 2 {
		t.Fatalf("want a report per forbidden fetch, got %+v", reports)
	}
	for _, r := range reports {
		if r.Method != "connect-src" {
			t.Errorf("report names %q, want connect-src", r.Method)
		}
	}
}
