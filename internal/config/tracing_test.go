package config

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoadRejectsTracingWithoutEndpoint(t *testing.T) {
	t.Parallel()
	path := writeTracingConfig(t, `tracing:
  transport: grpc
`)

	_, err := Load(path)
	if err == nil || !strings.Contains(err.Error(), "tracing.exporter.endpoint is required") {
		t.Fatalf("Load() error = %v", err)
	}
}

func TestLoadRejectsLegacyTracingFields(t *testing.T) {
	t.Parallel()
	path := writeTracingConfig(t, `tracing:
  enabled: true
  endpoint: otel-collector:4317
  insecure: true
`)

	_, err := Load(path)
	if err == nil || !strings.Contains(err.Error(), "field enabled not found") {
		t.Fatalf("Load() error = %v", err)
	}
}

func TestLoadResolvesTracingSamplerFromEnvironment(t *testing.T) {
	t.Setenv("OTEL_TRACES_SAMPLER", TracingSamplerParentBasedTraceIDRatio)
	t.Setenv("OTEL_TRACES_SAMPLER_ARG", "0.25")
	path := writeTracingConfig(t, `tracing:
  transport: http
  exporter:
    endpoint: http://otel-collector:4318/v1/traces
`)

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.Tracing.Sampler.Strategy.Value != TracingSamplerParentBasedTraceIDRatio {
		t.Fatalf("Tracing.Sampler.Strategy = %q", cfg.Tracing.Sampler.Strategy.Value)
	}
	if cfg.Tracing.Sampler.Ratio.Value != 0.25 {
		t.Fatalf("Tracing.Sampler.Ratio = %v", cfg.Tracing.Sampler.Ratio.Value)
	}
}

func writeTracingConfig(t *testing.T, tracing string) string {
	t.Helper()
	path := filepath.Join(t.TempDir(), "config.yaml")
	contents := `telegram:
  tokenPath: token
  allowedChatIds: [1]
swarmDeploy:
  baseUrl: http://swarm-deploy:8080
` + tracing
	if err := os.WriteFile(path, []byte(contents), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}
