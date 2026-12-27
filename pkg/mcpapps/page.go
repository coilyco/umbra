package mcpapps

import (
	"bytes"
	"crypto/sha256"
	"embed"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"mime"
	"net/http"
	"net/url"
	"strings"
	"sync"
)

//go:embed page/host.html page/sandbox.html
var pageFiles embed.FS

const (
	maxFrameBody  = 1 << 20
	maxReportBody = 8 << 10
	reportPath    = "/report"
)

// Entry is one line of a Page's log. Kind is "frame" for what a view sent, "reply"
// for what the host answered, and "violation" for a report the browser sent.
type Entry struct {
	Kind   string
	Method string
	Detail string
}

// Page serves the two frames an MCP App needs, a host page and a sandbox page on a
// second origin. umbra binds no listener: the consumer mounts each. docs/mcpapps.md.
type Page struct {
	// Host answers every frame the view sends, so the page adds no policy of
	// its own: a frame the host refuses is refused here.
	Host *Host

	// View is the HTML of the resource the view renders.
	View []byte

	// Sources are the domains the view declared. Report and Ancestor are set
	// by the page, since the collector and the embedding origin are its own.
	Sources CSPSources

	// HostOrigin and SandboxOrigin are the two origins the handlers are
	// mounted on, as scheme://host[:port]. Validate refuses equal ones.
	HostOrigin    string
	SandboxOrigin string

	// Log receives every frame, reply, and violation report. nil drops them.
	Log func(Entry)

	mu   sync.Mutex
	subs map[chan []byte]struct{}
}

// Validate refuses a Page whose origins are missing, malformed, or equal, since
// with one origin the view would hold the host's own.
func (p *Page) Validate() error {
	host, err := normalizeOrigin(p.HostOrigin)
	if err != nil {
		return fmt.Errorf("mcpapps: HostOrigin: %w", err)
	}
	sandbox, err := normalizeOrigin(p.SandboxOrigin)
	if err != nil {
		return fmt.Errorf("mcpapps: SandboxOrigin: %w", err)
	}
	if host == sandbox {
		return fmt.Errorf("mcpapps: the host and sandbox pages share the origin %s; the view would hold the host's origin", host)
	}
	if p.Host == nil {
		return errors.New("mcpapps: Page has no Host")
	}
	return nil
}

func normalizeOrigin(raw string) (string, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return "", fmt.Errorf("%q is not an http(s) origin", raw)
	}
	if u.User != nil || (u.Path != "" && u.Path != "/") || u.RawQuery != "" || u.Fragment != "" {
		return "", fmt.Errorf("%q carries more than scheme, host, and port", raw)
	}
	return u.Scheme + "://" + strings.ToLower(u.Host), nil
}

func (p *Page) log(e Entry) {
	if p.Log != nil {
		p.Log(e)
	}
}

// Emit delivers an unsolicited frame to the view and is wired as Host.Emit. A
// subscriber that stopped reading loses the frame, and the loss is logged.
func (p *Page) Emit(r Reply) {
	raw, err := json.Marshal(r)
	if err != nil {
		return
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	for ch := range p.subs {
		select {
		case ch <- raw:
		default:
			p.log(Entry{Kind: "reply", Method: r.Method(), Detail: "dropped: subscriber is not reading"})
		}
	}
}

func (p *Page) subscribe() (chan []byte, func()) {
	ch := make(chan []byte, 16)
	p.mu.Lock()
	if p.subs == nil {
		p.subs = map[chan []byte]struct{}{}
	}
	p.subs[ch] = struct{}{}
	p.mu.Unlock()
	return ch, func() {
		p.mu.Lock()
		delete(p.subs, ch)
		p.mu.Unlock()
	}
}

// HostHandler serves the host page and the endpoints it talks to. Mount it at
// HostOrigin.
func (p *Page) HostHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /{$}", p.serveHostPage)
	mux.HandleFunc("GET /view", func(w http.ResponseWriter, _ *http.Request) {
		setCommon(w, "text/html; charset=utf-8")
		_, _ = w.Write(p.View)
	})
	mux.HandleFunc("POST /frame", p.serveFrame)
	mux.HandleFunc("GET /events", p.serveEvents)
	return p.onlyAt(p.HostOrigin, mux)
}

// SandboxHandler serves the sandbox page and the violation collector, mounted at
// SandboxOrigin. The page's CSP header is inherited by the inner view frame.
func (p *Page) SandboxHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /sandbox.html", p.serveSandboxPage)
	mux.HandleFunc("POST "+reportPath, p.serveReport)
	return p.onlyAt(p.SandboxOrigin, mux)
}

// onlyAt answers only requests addressed to the origin the handler was mounted
// for, so a rebinding hostname cannot reach it through the user's browser.
func (p *Page) onlyAt(origin string, next http.Handler) http.Handler {
	want := ""
	if u, err := url.Parse(origin); err == nil {
		want = strings.ToLower(u.Host)
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if want == "" || strings.ToLower(r.Host) != want {
			http.Error(w, "wrong host", http.StatusMisdirectedRequest)
			return
		}
		next.ServeHTTP(w, r)
	})
}

func setCommon(w http.ResponseWriter, contentType string) {
	h := w.Header()
	h.Set("Content-Type", contentType)
	h.Set("X-Content-Type-Options", "nosniff")
	h.Set("Referrer-Policy", "no-referrer")
	h.Set("Cache-Control", "no-store")
}

// render executes one embedded page against the page's origins.
func (p *Page) render(name string) ([]byte, error) {
	t, err := template.ParseFS(pageFiles, "page/"+name)
	if err != nil {
		return nil, err
	}
	var buf bytes.Buffer
	data := map[string]string{"HostOrigin": p.HostOrigin, "SandboxOrigin": p.SandboxOrigin}
	if err := t.ExecuteTemplate(&buf, name, data); err != nil {
		return nil, err
	}
	return buf.Bytes(), nil
}

func (p *Page) serveHostPage(w http.ResponseWriter, _ *http.Request) {
	body, err := p.render("host.html")
	if err != nil {
		http.Error(w, "host page", http.StatusInternalServerError)
		return
	}
	// The one script is pinned by hash, so the host page runs nothing a
	// response could have injected.
	start := bytes.Index(body, []byte("<script>")) + len("<script>")
	end := bytes.Index(body, []byte("</script>"))
	sum := sha256.Sum256(body[start:end])
	setCommon(w, "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", strings.Join([]string{
		"default-src 'none'",
		"script-src 'sha256-" + base64.StdEncoding.EncodeToString(sum[:]) + "'",
		"style-src 'unsafe-inline'",
		"connect-src 'self'",
		"frame-src " + p.SandboxOrigin,
		"base-uri 'none'",
		"form-action 'none'",
	}, "; ")+";")
	_, _ = w.Write(body)
}

func (p *Page) serveSandboxPage(w http.ResponseWriter, _ *http.Request) {
	body, err := p.render("sandbox.html")
	if err != nil {
		http.Error(w, "sandbox page", http.StatusInternalServerError)
		return
	}
	src := p.Sources
	src.Report, src.Ancestor = reportPath, p.HostOrigin
	setCommon(w, "text/html; charset=utf-8")
	w.Header().Set("Content-Security-Policy", CSP(src))
	_, _ = w.Write(body)
}

// frameProbe reads only what the log names. Arguments stay out of it, since a
// log line is not the place for a value a tool was handed.
type frameProbe struct {
	Method string `json:"method"`
	Params struct {
		Name string `json:"name"`
		URI  string `json:"uri"`
		URL  string `json:"url"`
	} `json:"params"`
}

func (f frameProbe) target() string {
	return firstNonEmpty(f.Params.Name, f.Params.URI, f.Params.URL)
}

func firstNonEmpty(ss ...string) string {
	for _, s := range ss {
		if s != "" {
			return s
		}
	}
	return ""
}

func (p *Page) serveFrame(w http.ResponseWriter, r *http.Request) {
	// A page on another origin can send this POST through the user's browser, so
	// the origin is checked exactly and the type forces a preflight it fails.
	if r.Header.Get("Origin") != p.HostOrigin {
		http.Error(w, "frame from a foreign origin", http.StatusForbidden)
		return
	}
	if mt, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type")); mt != "application/json" {
		http.Error(w, "frames are application/json", http.StatusUnsupportedMediaType)
		return
	}
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxFrameBody))
	if err != nil {
		http.Error(w, "frame too large", http.StatusRequestEntityTooLarge)
		return
	}
	var probe frameProbe
	_ = json.Unmarshal(raw, &probe)
	p.log(Entry{Kind: "frame", Method: probe.Method, Detail: probe.target()})

	replies := p.Host.Handle(r.Context(), raw)
	if replies == nil {
		replies = []Reply{}
	}
	for _, rep := range replies {
		method := firstNonEmpty(rep.Method(), probe.Method)
		detail := "result"
		if rep.IsError() {
			detail = fmt.Sprintf("error %d", rep.err.Code)
		}
		p.log(Entry{Kind: "reply", Method: method, Detail: detail + " " + probe.target()})
	}
	out, err := json.Marshal(replies)
	if err != nil {
		http.Error(w, "reply", http.StatusInternalServerError)
		return
	}
	setCommon(w, "application/json")
	_, _ = w.Write(out)
}

func (p *Page) serveEvents(w http.ResponseWriter, r *http.Request) {
	fl, ok := w.(http.Flusher)
	if !ok {
		http.Error(w, "streaming unsupported", http.StatusInternalServerError)
		return
	}
	ch, done := p.subscribe()
	defer done()
	setCommon(w, "text/event-stream")
	w.WriteHeader(http.StatusOK)
	fl.Flush()
	for {
		select {
		case <-r.Context().Done():
			return
		case raw := <-ch:
			_, _ = fmt.Fprintf(w, "data: %s\n\n", raw)
			fl.Flush()
		}
	}
}

// violationReport is the one shape a browser sends to a report-uri.
type violationReport struct {
	Report struct {
		Effective string `json:"effective-directive"`
		Violated  string `json:"violated-directive"`
		Blocked   string `json:"blocked-uri"`
	} `json:"csp-report"`
}

// serveReport logs a violation the browser reported, which a hostile view cannot
// suppress. A view allowed its own origin can post here too: evidence, not authority.
func (p *Page) serveReport(w http.ResponseWriter, r *http.Request) {
	raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, maxReportBody))
	if err != nil {
		http.Error(w, "report too large", http.StatusRequestEntityTooLarge)
		return
	}
	var rep violationReport
	e := Entry{Kind: "violation", Method: "unparsed", Detail: "the report was not a csp-report"}
	if json.Unmarshal(raw, &rep) == nil && (rep.Report.Violated != "" || rep.Report.Effective != "") {
		e = Entry{
			Kind:   "violation",
			Method: firstNonEmpty(rep.Report.Effective, rep.Report.Violated),
			Detail: rep.Report.Blocked,
		}
	}
	p.log(e)
	w.WriteHeader(http.StatusNoContent)
}
