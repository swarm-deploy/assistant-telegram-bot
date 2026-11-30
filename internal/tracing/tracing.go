package tracing

import (
	"context"
	"fmt"
	"strings"

	"github.com/swarm-deploy/assistant-telegram-bot/internal/config"
	downwardotel "github.com/swarm-deploy/downward-otel/go"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracegrpc"
	"go.opentelemetry.io/otel/exporters/otlp/otlptrace/otlptracehttp"
	"go.opentelemetry.io/otel/propagation"
	"go.opentelemetry.io/otel/sdk/resource"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
)

const serviceName = "assistant-telegram-bot"

// Setup installs the global tracer provider and returns its shutdown function.
func Setup(ctx context.Context, cfg *config.TracingConfig) (func(context.Context) error, error) {
	if cfg == nil {
		return func(context.Context) error { return nil }, nil
	}

	exporter, err := buildExporter(ctx, cfg)
	if err != nil {
		return nil, err
	}
	res, err := newResource(ctx)
	if err != nil {
		return nil, fmt.Errorf("create OpenTelemetry resource: %w", err)
	}

	providerOptions := []sdktrace.TracerProviderOption{
		sdktrace.WithBatcher(exporter),
		sdktrace.WithResource(res),
	}
	if sampler := buildSampler(cfg.Sampler); sampler != nil {
		providerOptions = append(providerOptions, sdktrace.WithSampler(sampler))
	}
	provider := sdktrace.NewTracerProvider(providerOptions...)

	otel.SetTracerProvider(provider)
	otel.SetTextMapPropagator(propagation.NewCompositeTextMapPropagator(
		propagation.TraceContext{}, propagation.Baggage{},
	))
	return provider.Shutdown, nil
}

func buildSampler(cfg config.TracingSamplerConfig) sdktrace.Sampler {
	switch strings.TrimSpace(cfg.Strategy.Value) {
	case "":
		return nil
	case config.TracingSamplerAlwaysOn:
		return sdktrace.AlwaysSample()
	case config.TracingSamplerAlwaysOff:
		return sdktrace.NeverSample()
	case config.TracingSamplerParentBasedAlwaysOn:
		return sdktrace.ParentBased(sdktrace.AlwaysSample())
	case config.TracingSamplerParentBasedAlwaysOff:
		return sdktrace.ParentBased(sdktrace.NeverSample())
	case config.TracingSamplerTraceIDRatio:
		return sdktrace.TraceIDRatioBased(cfg.Ratio.Value)
	case config.TracingSamplerParentBasedTraceIDRatio:
		return sdktrace.ParentBased(sdktrace.TraceIDRatioBased(cfg.Ratio.Value))
	default:
		return nil
	}
}

func buildExporter(ctx context.Context, cfg *config.TracingConfig) (sdktrace.SpanExporter, error) {
	headers := make(map[string]string, len(cfg.Exporter.Headers)+2) //nolint:mnd // two authentication headers
	for key, value := range cfg.Exporter.Headers {
		headers[key] = value.Value
	}

	auth := cfg.Exporter.Authentication
	if bearer := strings.TrimSpace(string(auth.Bearer.Content)); bearer != "" {
		headers["Authorization"] = "Bearer " + bearer
	}
	if apiKey := strings.TrimSpace(string(auth.APIKey.Content)); apiKey != "" {
		headers["Authorization"] = "Api-Key " + apiKey
	}
	if xAPIKey := strings.TrimSpace(string(auth.XAPIKey.Content)); xAPIKey != "" {
		headers["x-api-key"] = xAPIKey
	}

	endpoint := strings.TrimSpace(cfg.Exporter.Endpoint.Value)
	switch cfg.Transport {
	case config.TracingTransportHTTP:
		exporter, err := otlptracehttp.New(
			ctx,
			otlptracehttp.WithEndpointURL(endpoint),
			otlptracehttp.WithHeaders(headers),
		)
		if err != nil {
			return nil, fmt.Errorf("build OTLP/HTTP trace exporter: %w", err)
		}
		return exporter, nil
	case config.TracingTransportGRPC:
		exporter, err := otlptracegrpc.New(
			ctx,
			otlptracegrpc.WithEndpointURL(endpoint),
			otlptracegrpc.WithHeaders(headers),
		)
		if err != nil {
			return nil, fmt.Errorf("build OTLP/gRPC trace exporter: %w", err)
		}
		return exporter, nil
	default:
		return nil, fmt.Errorf("unsupported tracing transport %q", cfg.Transport)
	}
}

func newResource(ctx context.Context) (*resource.Resource, error) {
	return resource.New(
		ctx,
		resource.WithDetectors(downwardotel.NewDetector()),
		resource.WithAttributes(attribute.String("service.name", serviceName)),
	)
}
