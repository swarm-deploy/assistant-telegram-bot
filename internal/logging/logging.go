package logging

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"strings"

	"github.com/cappuccinotm/slogx"
	"github.com/cappuccinotm/slogx/slogm"
	"github.com/swarm-deploy/assistant-telegram-bot/internal/config"
	"go.opentelemetry.io/otel/trace"
)

// New constructs the application logger using slog and slogx middleware.
func New(cfg config.LogConfig, output io.Writer) (*slog.Logger, error) {
	level, err := parseLevel(cfg.Level)
	if err != nil {
		return nil, err
	}
	options := &slog.HandlerOptions{Level: level}
	var base slog.Handler
	switch strings.ToLower(strings.TrimSpace(cfg.Format)) {
	case "json":
		base = slog.NewJSONHandler(output, options)
	case "text":
		base = slog.NewTextHandler(output, options)
	default:
		return nil, fmt.Errorf("unsupported log format %q", cfg.Format)
	}

	handler := slogx.Accumulator(slogx.NewChain(
		base,
		traceContext(),
		slogm.StacktraceOnError(),
		slogm.TrimAttrs(16*1024),
	))
	return slog.New(handler), nil
}

func parseLevel(value string) (slog.Level, error) {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "debug":
		return slog.LevelDebug, nil
	case "info", "":
		return slog.LevelInfo, nil
	case "warn", "warning":
		return slog.LevelWarn, nil
	case "error":
		return slog.LevelError, nil
	default:
		return 0, fmt.Errorf("unsupported log level %q", value)
	}
}

func traceContext() slogx.Middleware {
	return func(next slogx.HandleFunc) slogx.HandleFunc {
		return func(ctx context.Context, record slog.Record) error {
			spanContext := trace.SpanContextFromContext(ctx)
			if spanContext.IsValid() {
				record.AddAttrs(
					slog.String("trace_id", spanContext.TraceID().String()),
					slog.String("span_id", spanContext.SpanID().String()),
				)
			}
			return next(ctx, record)
		}
	}
}
