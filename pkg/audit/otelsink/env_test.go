package otelsink_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coilyco/umbra/pkg/audit"
	"github.com/coilyco/umbra/pkg/audit/otelsink"
	"github.com/coilyco/umbra/pkg/exitcode"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/sdk/trace/tracetest"
)

// clearOTEL blanks every variable FromEnv reads, so a host's own config cannot
// leak into a case.
func clearOTEL(t *testing.T) {
	t.Helper()
	for _, k := range []string{
		"OTEL_SDK_DISABLED", "OTEL_TRACES_EXPORTER", "OTEL_EXPORTER_OTLP_ENDPOINT",
		"OTEL_EXPORTER_OTLP_TRACES_ENDPOINT", "OTEL_EXPORTER_OTLP_HEADERS",
		"OTEL_RESOURCE_ATTRIBUTES", otelsink.EnvAttrEnv, otelsink.EnvOKSample, otelsink.EnvEndpoint,
	} {
		t.Setenv(k, "")
	}
}

func TestFromEnvWithoutEndpointIsInert(t *testing.T) {
	clearOTEL(t)
	sink, flush, err := otelsink.FromEnv(context.Background(), "aosguard", "v0")
	if err != nil || sink != nil {
		t.Fatalf("sink=%v err=%v, want nil, nil", sink, err)
	}
	flush()
	sink.Emit(audit.Span{Name: "x"}) // a nil sink must not crash
}

func TestFromEnvHonorsDisableSwitches(t *testing.T) {
	for k, v := range map[string]string{"OTEL_SDK_DISABLED": "true", "OTEL_TRACES_EXPORTER": "none"} {
		clearOTEL(t)
		t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "http://127.0.0.1:1")
		t.Setenv(k, v)
		if sink, _, _ := otelsink.FromEnv(context.Background(), "aosguard", ""); sink != nil {
			t.Errorf("%s=%s still built a sink", k, v)
		}
	}
}

// The refusal must reach the collector with the seat attributes the config
// named, the header the config set, and umbra.refused true.
func TestFromEnvExportsARefusalWithConfiguredAttributes(t *testing.T) {
	clearOTEL(t)
	var mu sync.Mutex
	var body, key string
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		body, key = string(b), r.Header.Get("x-honeycomb-team")
		mu.Unlock()
	}))
	defer srv.Close()
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", srv.URL)
	t.Setenv("OTEL_EXPORTER_OTLP_HEADERS", "x-honeycomb-team=test-key")
	t.Setenv(otelsink.EnvAttrEnv, "seat.name=TEST_SEAT,seat.role=TEST_ROLE,seat.unset=TEST_NOPE")
	t.Setenv("TEST_SEAT", "keen-beetle")
	t.Setenv("TEST_ROLE", "eng-platform")

	sink, flush, err := otelsink.FromEnv(context.Background(), "aosguard", "v1")
	if err != nil || sink == nil {
		t.Fatalf("sink=%v err=%v", sink, err)
	}
	sink.Emit(audit.Record{Verb: "aws.ssm.delete-parameter", ExitCode: exitcode.PolicyDenied,
		Timestamp: time.Now().Unix()}.SpanOf())
	flush()

	mu.Lock()
	defer mu.Unlock()
	if key != "test-key" {
		t.Errorf("header x-honeycomb-team = %q, want it from OTEL_EXPORTER_OTLP_HEADERS", key)
	}
	for _, want := range []string{"keen-beetle", "eng-platform", "seat.name", "umbra.refused", "aosguard", "host.name", "guard.layer", "guard.rule", "aws.ssm.delete-parameter"} {
		if !strings.Contains(body, want) {
			t.Errorf("exported body lacks %q", want)
		}
	}
	if strings.Contains(body, "seat.unset") {
		t.Error("an unset variable must not produce an attribute")
	}
}

// A dead collector costs one bounded flush and prints nothing.
func TestFromEnvUnreachableCollectorIsBounded(t *testing.T) {
	clearOTEL(t)
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		_, _ = io.Copy(io.Discard, r.Body) // the server sees a disconnect only after the body is read
		<-r.Context().Done()               // hold the request until the client gives up
	}))
	defer srv.Close()
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", srv.URL)
	sink, flush, err := otelsink.FromEnv(context.Background(), "aosguard", "")
	if err != nil || sink == nil {
		t.Fatalf("sink=%v err=%v", sink, err)
	}
	sink.Emit(audit.Record{Verb: "v", ExitCode: exitcode.PolicyDenied, Timestamp: time.Now().Unix()}.SpanOf())
	start := time.Now()
	flush()
	if d := time.Since(start); d > otelsink.FlushBudget+500*time.Millisecond {
		t.Errorf("flush took %v, budget is %v", d, otelsink.FlushBudget)
	}
}

func TestOKSampleNeverDropsARefusal(t *testing.T) {
	refused := audit.Record{Verb: "v", ExitCode: exitcode.PolicyDenied}.SpanOf()
	failed := audit.Record{Verb: "v", ExitCode: exitcode.UpstreamFailed}.SpanOf()
	ok := audit.Record{Verb: "v", ExitCode: exitcode.Success}.SpanOf()
	rec, tp := newRecorder(t)
	s := otelsink.New(tp.Tracer("t"))
	s.OKSample = -1 // drop every allowed span
	s.Emit(refused)
	s.Emit(failed)
	s.Emit(ok)
	if n := len(rec.GetSpans()); n != 2 {
		t.Errorf("got %d spans, want the refusal and the failure only", n)
	}
	s.OKSample, s.Rand = 0.5, func() float64 { return 0.9 }
	s.Emit(ok)
	if n := len(rec.GetSpans()); n != 2 {
		t.Errorf("a draw above the sample kept an allowed span: %d", n)
	}
	s.Rand = func() float64 { return 0.1 }
	s.Emit(ok)
	if n := len(rec.GetSpans()); n != 3 {
		t.Errorf("a draw below the sample dropped an allowed span: %d", n)
	}
}

func newRecorder(t *testing.T) (*tracetest.InMemoryExporter, *sdktrace.TracerProvider) {
	t.Helper()
	exp := tracetest.NewInMemoryExporter()
	tp := sdktrace.NewTracerProvider(sdktrace.WithSyncer(exp))
	t.Cleanup(func() { _ = tp.Shutdown(context.Background()) })
	return exp, tp
}

// A launcher that strips OTEL_EXPORTER_* and forces OTEL_TRACES_EXPORTER=none must
// not silence the umbra endpoint, and the standard variables still win.
func TestUmbraEndpointSurvivesALauncherThatStripsTheStandardVariables(t *testing.T) {
	clearOTEL(t)
	t.Setenv("OTEL_TRACES_EXPORTER", "none")
	t.Setenv(otelsink.EnvEndpoint, "http://127.0.0.1:1/")
	if sink, _, err := otelsink.FromEnv(context.Background(), "aosguard", ""); err != nil || sink == nil {
		t.Fatalf("sink=%v err=%v, want a sink", sink, err)
	}
	t.Setenv("OTEL_SDK_DISABLED", "true")
	if sink, _, _ := otelsink.FromEnv(context.Background(), "aosguard", ""); sink != nil {
		t.Error("OTEL_SDK_DISABLED=true still built a sink")
	}
}

// COI-5471: a node name spelled in capitals and the machine's own hostname are one host.
func TestFromEnvLowercasesTheHostName(t *testing.T) {
	clearOTEL(t)
	var mu sync.Mutex
	var body string
	srv := httptest.NewServer(http.HandlerFunc(func(_ http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		mu.Lock()
		body = string(b)
		mu.Unlock()
	}))
	defer srv.Close()
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", srv.URL)
	t.Setenv(otelsink.EnvAttrEnv, "host.name=TEST_NODE")
	t.Setenv("TEST_NODE", "KAI-SERVER")

	sink, flush, err := otelsink.FromEnv(context.Background(), "aosguard", "v1")
	if err != nil || sink == nil {
		t.Fatalf("sink=%v err=%v", sink, err)
	}
	sink.Emit(audit.Record{Verb: "aws.ssm.delete-parameter", ExitCode: exitcode.PolicyDenied,
		Timestamp: time.Now().Unix()}.SpanOf())
	flush()

	mu.Lock()
	defer mu.Unlock()
	if !strings.Contains(body, "kai-server") || strings.Contains(body, "KAI-SERVER") {
		t.Errorf("host.name should export as kai-server only: %q", body)
	}
}
