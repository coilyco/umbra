package otelsink

import (
	"context"
	"os"
	"strconv"
	"strings"
	"time"

	"go.opentelemetry.io/otel"
)

// Environment names FromEnv reads, beside the standard OTEL_* set.
const (
	// EnvAttrEnv maps span attribute keys to the environment variables that
	// hold their values: "seat.name=SEAT_VAR,seat.role=ROLE_VAR". The names are
	// config so the library stays free of any one consumer's variables, and the
	// values are read at call time because they differ per session.
	EnvAttrEnv = "UMBRA_OTEL_ATTR_ENV"
	// EnvOKSample is the fraction of allowed calls exported, 0 to 1.
	EnvOKSample = "UMBRA_OTEL_OK_SAMPLE"
)

const (
	// DefaultOKSample keeps one allowed call in ten as a denominator.
	DefaultOKSample = 0.1
	// ExportTimeout bounds one export attempt, with retry off.
	ExportTimeout = 1500 * time.Millisecond
	// FlushBudget is the most a process exit waits for the exporter.
	FlushBudget = 750 * time.Millisecond
)

// FromEnv wires a Sink from the standard OTEL_EXPORTER_OTLP_* environment, so
// the endpoint and headers are config and never literals. With no endpoint set,
// or OTEL_SDK_DISABLED=true, or OTEL_TRACES_EXPORTER=none, it returns a nil
// Sink and a no-op flush: an unconfigured host is not a failure.
//
// Export is batched off the calling path. flush runs once at process exit and
// waits at most FlushBudget, so an unreachable collector costs that bound and
// no more, and nothing an export hits is printed. FromEnv installs a global
// OTel error handler that discards, since a guard's stderr belongs to its caller.
func FromEnv(ctx context.Context, serviceName, version string) (*Sink, func(), error) {
	if !configured() {
		return nil, func() {}, nil
	}
	otel.SetErrorHandler(otel.ErrorHandlerFunc(func(error) {}))
	cfg := ProviderConfig{
		ServiceName:    serviceName,
		ServiceVersion: version,
		ExportTimeout:  ExportTimeout,
		ResourceAttrs:  attrsFromEnv(os.Getenv(EnvAttrEnv)),
	}
	if _, ok := cfg.ResourceAttrs["host.name"]; !ok {
		if h, err := os.Hostname(); err == nil && h != "" {
			cfg.ResourceAttrs["host.name"] = h
		}
	}
	tp, err := NewProvider(ctx, cfg)
	if err != nil {
		return nil, func() {}, err
	}
	sink := New(tp.Tracer(ScopeName))
	sink.OKSample = sampleFromEnv(os.Getenv(EnvOKSample))
	flush := func() {
		c, cancel := context.WithTimeout(context.Background(), FlushBudget)
		defer cancel()
		_ = tp.Shutdown(c)
	}
	return sink, flush, nil
}

func configured() bool {
	if strings.EqualFold(strings.TrimSpace(os.Getenv("OTEL_SDK_DISABLED")), "true") {
		return false
	}
	if strings.EqualFold(strings.TrimSpace(os.Getenv("OTEL_TRACES_EXPORTER")), "none") {
		return false
	}
	return strings.TrimSpace(os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT")) != "" ||
		strings.TrimSpace(os.Getenv("OTEL_EXPORTER_OTLP_TRACES_ENDPOINT")) != ""
}

// attrsFromEnv resolves "key=VAR,key=VAR" against the live environment. A
// variable that is unset or empty contributes nothing, so a column is never a
// column of blanks.
func attrsFromEnv(spec string) map[string]string {
	out := map[string]string{}
	for _, pair := range strings.Split(spec, ",") {
		key, name, ok := strings.Cut(strings.TrimSpace(pair), "=")
		key, name = strings.TrimSpace(key), strings.TrimSpace(name)
		if !ok || key == "" || name == "" {
			continue
		}
		if v := strings.TrimSpace(os.Getenv(name)); v != "" {
			out[key] = v
		}
	}
	return out
}

func sampleFromEnv(raw string) float64 {
	f, err := strconv.ParseFloat(strings.TrimSpace(raw), 64)
	if err != nil || f < 0 || f > 1 {
		return DefaultOKSample
	}
	if f == 0 {
		return -1
	}
	return f
}
