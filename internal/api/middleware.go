package api

import (
	"log/slog"
	"net/http"
	"runtime/debug"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/trace"

	"github.com/mailsail-app/mailsail/internal/obs"
)

// observe starts a trace span per request (continuing an incoming W3C
// traceparent), returns the trace ID in X-Trace-Id, and records the access
// log and latency metric. Query strings are never logged: they may carry
// tokens.
func observe(logger *slog.Logger, metrics *obs.HTTPMetrics) func(http.Handler) http.Handler {
	tracer := otel.Tracer("mailsail/http")
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			start := time.Now()
			ctx := otel.GetTextMapPropagator().Extract(req.Context(), propagation.HeaderCarrier(req.Header))
			ctx, span := tracer.Start(ctx, req.Method, trace.WithSpanKind(trace.SpanKindServer))
			defer span.End()
			if sc := span.SpanContext(); sc.HasTraceID() {
				w.Header().Set("X-Trace-Id", sc.TraceID().String())
			}

			ww := middleware.NewWrapResponseWriter(w, req.ProtoMajor)
			req = req.WithContext(ctx)
			next.ServeHTTP(ww, req)

			status := ww.Status()
			if status == 0 {
				status = http.StatusOK
			}
			route := chi.RouteContext(ctx).RoutePattern()
			if route == "" {
				route = "unmatched"
			}
			elapsed := time.Since(start)
			span.SetName(req.Method + " " + route)
			span.SetAttributes(attribute.Int("http.response.status_code", status))
			metrics.Duration.WithLabelValues(req.Method, route, strconv.Itoa(status)).Observe(elapsed.Seconds())

			level := slog.LevelInfo
			if route == "/healthz" || route == "/readyz" || route == "/metrics" {
				level = slog.LevelDebug // probes would drown the log
			}
			logger.Log(ctx, level, "http request",
				"method", req.Method, "path", req.URL.Path, "route", route,
				"status", status, "bytes", ww.BytesWritten(), "duration_ms", elapsed.Milliseconds())
		})
	}
}

// recoverer turns a handler panic into a 500 and logs the stack.
func recoverer(logger *slog.Logger) func(http.Handler) http.Handler {
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
			defer func() {
				if rec := recover(); rec != nil {
					if rec == http.ErrAbortHandler {
						panic(rec)
					}
					logger.ErrorContext(req.Context(), "panic in handler", "panic", rec, "stack", string(debug.Stack()))
					writeJSON(w, http.StatusInternalServerError, map[string]string{"error": "internal_error"})
				}
			}()
			next.ServeHTTP(w, req)
		})
	}
}
