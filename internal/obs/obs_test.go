package obs

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"

	"go.opentelemetry.io/otel"
)

func noEnv(string) string { return "" }

func TestLoggerStampsTraceID(t *testing.T) {
	shutdown, err := SetupTracing(context.Background(), "test", noEnv)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = shutdown(context.Background()) }()

	for _, format := range []string{"json", "text"} {
		var buf bytes.Buffer
		logger := NewLogger(&buf, slog.LevelInfo, format).With("component", "t").WithGroup("g")

		ctx, span := otel.Tracer("test").Start(context.Background(), "op")
		logger.InfoContext(ctx, "inside span", "k", "v")
		span.End()
		id := span.SpanContext().TraceID().String()
		if !strings.Contains(buf.String(), id) {
			t.Errorf("%s: trace id %s missing from %q", format, id, buf.String())
		}

		buf.Reset()
		logger.Info("outside span")
		if strings.Contains(buf.String(), "trace_id") {
			t.Errorf("%s: trace_id present without a span: %q", format, buf.String())
		}
		logger.Debug("below level")
		if strings.Contains(buf.String(), "below level") {
			t.Errorf("%s: level filter ignored", format)
		}
	}
}

func TestSetupTracingWithExporter(t *testing.T) {
	env := func(k string) string {
		if k == "OTEL_EXPORTER_OTLP_ENDPOINT" {
			return "http://127.0.0.1:1" // nothing listens; export is async and best-effort
		}
		return ""
	}
	shutdown, err := SetupTracing(context.Background(), "test", env)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	_ = shutdown(ctx)
}

func TestRegistryHasRuntimeAndHTTPMetrics(t *testing.T) {
	reg := NewRegistry()
	m := NewHTTPMetrics(reg)
	m.Duration.WithLabelValues("GET", "/x", "200").Observe(0.01)
	mfs, err := reg.Gather()
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]bool{}
	for _, mf := range mfs {
		names[mf.GetName()] = true
	}
	for _, want := range []string{"go_goroutines", "mailsail_http_request_duration_seconds"} {
		if !names[want] {
			t.Errorf("registry lacks %s", want)
		}
	}
}
