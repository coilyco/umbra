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
	// EnvAttrEnv maps span attribute keys to the variables holding their values,
	// "seat.name=SEAT_VAR", read at call time because they differ per session.
	EnvAttrEnv = "UMBRA_OTEL_ATTR_ENV"
	// EnvOKSample is the fraction of allowed calls exported, 0 to 1.
	EnvOKSample = "UMBRA_OTEL_OK_SAMPLE"
	// EnvEndpoint is an OTLP/HTTP base URL for a launcher that strips OTEL_EXPORTER_*
	// from the seat. The standard variables win when set.
	EnvEndpoint = "UMBRA_OTEL_ENDPOINT"
)

const (
	// DefaultOKSample keeps one allowed call in ten as a denominator.
	DefaultOKSample = 0.1
	// ExportTimeout bounds one export attempt, with retry off.
	ExportTimeout = 1500 * time.Millisecond
	// FlushBudget is the most a process exit waits for the exporter.
	FlushBudget = 750 * time.Millisecond
)

// FromEnv wires a Sink from the standard OTEL_EXPORTER_OTLP_* environment, or
// returns a nil Sink and a no-op flush when unset. See docs/audit-spans.md.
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
	if !standardEndpoint() {
		cfg.Endpoint = strings.TrimRight(strings.TrimSpace(os.Getenv(EnvEndpoint)), "/") + "/v1/traces"
	}
	if _, ok := cfg.ResourceAttrs["host.name"]; !ok {
		if h, err := os.Hostname(); err == nil && h != "" {
			cfg.ResourceAttrs["host.name"] = h
		}
	}
	// One host is one row on a board, whichever source spelled its name (COI-5471).
	if h, ok := cfg.ResourceAttrs["host.name"]; ok {
		cfg.ResourceAttrs["host.name"] = strings.ToLower(h)
	}
	tp, err := NewProvider(ctx, cfg)
	if err != nil {
		return nil, func() {}, err
	}
	sink := New(tp.Tracer(ScopeName))
	sink.OKSample = sampleFromEnv(os.Getenv(EnvOKSample))
	sink.Layer = serviceName
	flush := func() {
		c, cancel := context.WithTimeout(context.Background(), FlushBudget)
		defer cancel()
		_ = tp.Shutdown(c)
	}
	return sink, flush, nil
}

func standardEndpoint() bool {
	return strings.TrimSpace(os.Getenv("OTEL_EXPORTER_OTLP_ENDPOINT")) != "" ||
		strings.TrimSpace(os.Getenv("OTEL_EXPORTER_OTLP_TRACES_ENDPOINT")) != ""
}

// configured is false when disabled. OTEL_TRACES_EXPORTER=none ends the standard
// path only, since a launcher sets it for its own telemetry, not for this one.
func configured() bool {
	if strings.EqualFold(strings.TrimSpace(os.Getenv("OTEL_SDK_DISABLED")), "true") {
		return false
	}
	if strings.TrimSpace(os.Getenv(EnvEndpoint)) != "" {
		return true
	}
	if strings.EqualFold(strings.TrimSpace(os.Getenv("OTEL_TRACES_EXPORTER")), "none") {
		return false
	}
	return standardEndpoint()
}

// attrsFromEnv resolves "key=VAR,key=VAR" against the live environment. An unset
// or empty variable contributes nothing.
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
