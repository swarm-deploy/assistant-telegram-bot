package config

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestLoad(t *testing.T) {
	t.Parallel()
	directory := t.TempDir()
	configPath := filepath.Join(directory, "config.yaml")
	contents := []byte(`
telegram:
  tokenPath: /run/secrets/telegram-token
  socks5ProxyPath: /run/secrets/telegram-socks5-proxy
  allowedChatIds: [-100123]
  replyToBotUsernames: [alerts_bot]
  pollTimeout: 20s
swarmDeploy:
  baseUrl: http://swarm-deploy:8080
  authProxy:
    loginHeader: X-Forwarded-User
assistant:
  readOnly: true
  maxWait: 2m
  chatTTL: 30m
storage:
  path: /data/bot.db
log:
  level: debug
  format: text
tracing:
  transport: grpc
  exporter:
    endpoint: http://otel-collector:4317
`)
	if err := os.WriteFile(configPath, contents, 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load(configPath)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.Telegram.PollTimeout.Value != 20*time.Second {
		t.Fatalf("PollTimeout = %s", cfg.Telegram.PollTimeout.Value)
	}
	if cfg.Telegram.SOCKS5ProxyPath != "/run/secrets/telegram-socks5-proxy" {
		t.Fatalf("SOCKS5ProxyPath = %q", cfg.Telegram.SOCKS5ProxyPath)
	}
	if len(cfg.Telegram.ReplyToBotUsernames) != 1 || cfg.Telegram.ReplyToBotUsernames[0] != "alerts_bot" {
		t.Fatalf("ReplyToBotUsernames = %#v", cfg.Telegram.ReplyToBotUsernames)
	}
	if cfg.SwarmDeploy.RequestTimeout.Value != defaultRequestTimeout {
		t.Fatalf("RequestTimeout = %s", cfg.SwarmDeploy.RequestTimeout.Value)
	}
	if cfg.SwarmDeploy.AuthProxy.LoginHeader != "X-Forwarded-User" {
		t.Fatalf("AuthProxy.LoginHeader = %q", cfg.SwarmDeploy.AuthProxy.LoginHeader)
	}
	if cfg.Assistant.MaxWait.Value != 2*time.Minute {
		t.Fatalf("MaxWait = %s", cfg.Assistant.MaxWait.Value)
	}
	if cfg.Assistant.ChatTTL.Value != 30*time.Minute {
		t.Fatalf("ChatTTL = %s", cfg.Assistant.ChatTTL.Value)
	}
	if !cfg.Assistant.ReadOnly {
		t.Fatal("ReadOnly = false")
	}
	if cfg.Tracing == nil {
		t.Fatal("Tracing = nil")
	}
	if cfg.Tracing.Transport != TracingTransportGRPC {
		t.Fatalf("Tracing.Transport = %q", cfg.Tracing.Transport)
	}
	if cfg.Tracing.Exporter.Endpoint.Value != "http://otel-collector:4317" {
		t.Fatalf("Tracing.Exporter.Endpoint = %q", cfg.Tracing.Exporter.Endpoint.Value)
	}
}

func TestLoadDefaultsAssistantChatTTL(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "config.yaml")
	contents := []byte(`
telegram:
  tokenPath: token
  allowedChatIds: [1]
swarmDeploy:
  baseUrl: http://swarm-deploy:8080
`)
	if err := os.WriteFile(path, contents, 0o600); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.Assistant.ChatTTL.Value != time.Hour {
		t.Fatalf("ChatTTL = %s", cfg.Assistant.ChatTTL.Value)
	}
	if cfg.Tracing != nil {
		t.Fatalf("Tracing = %#v", cfg.Tracing)
	}
}

func TestLoadResolvesTracingEnvironment(t *testing.T) {
	t.Setenv("OTEL_EXPORTER_OTLP_ENDPOINT", "http://otel-collector:4318/v1/traces")
	t.Setenv("OTEL_TENANT", "platform")

	path := filepath.Join(t.TempDir(), "config.yaml")
	contents := []byte(`
telegram:
  tokenPath: token
  allowedChatIds: [1]
swarmDeploy:
  baseUrl: http://swarm-deploy:8080
tracing:
  transport: http
  exporter:
    endpoint: $OTEL_EXPORTER_OTLP_ENDPOINT
    headers:
      x-tenant: ${OTEL_TENANT}
`)
	if err := os.WriteFile(path, contents, 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load(path)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.Tracing == nil {
		t.Fatal("Tracing = nil")
	}
	if cfg.Tracing.Exporter.Endpoint.Value != "http://otel-collector:4318/v1/traces" {
		t.Fatalf("Tracing.Exporter.Endpoint = %q", cfg.Tracing.Exporter.Endpoint.Value)
	}
	if cfg.Tracing.Exporter.Headers["x-tenant"].Value != "platform" {
		t.Fatalf("Tracing.Exporter.Headers[x-tenant] = %q", cfg.Tracing.Exporter.Headers["x-tenant"].Value)
	}
}

func TestLoadRejectsMultipleAuthenticationStrategies(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "config.yaml")
	contents := []byte(`
telegram:
  tokenPath: token
  allowedChatIds: [1]
swarmDeploy:
  baseUrl: http://swarm-deploy:8080
  basicAuth:
    username: bot
    passwordPath: password
  authProxy:
    loginHeader: X-Forwarded-User
`)
	if err := os.WriteFile(path, contents, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil {
		t.Fatal("Load() error = nil")
	}
}

func TestLoadRejectsUnknownFields(t *testing.T) {
	t.Parallel()
	path := filepath.Join(t.TempDir(), "config.yaml")
	contents := []byte(`
telegram:
  tokenPath: token
  allowedChatIds: [1]
swarmDeploy:
  baseUrl: http://swarm-deploy:8080
unexpected: true
`)
	if err := os.WriteFile(path, contents, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Load(path); err == nil {
		t.Fatal("Load() error = nil")
	}
}

func TestReadTelegramSOCKS5Proxy(t *testing.T) {
	t.Parallel()
	directory := t.TempDir()
	proxyPath := filepath.Join(directory, "telegram-socks5-proxy")
	if err := os.WriteFile(proxyPath, []byte("  socks5://user:password@proxy.example:1080\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg := Config{Telegram: TelegramConfig{SOCKS5ProxyPath: proxyPath}}
	proxyURL, err := cfg.ReadTelegramSOCKS5Proxy()
	if err != nil {
		t.Fatalf("ReadTelegramSOCKS5Proxy() error = %v", err)
	}
	if proxyURL != "socks5://user:password@proxy.example:1080" {
		t.Fatalf("ReadTelegramSOCKS5Proxy() = %q", proxyURL)
	}
}

func TestReadTelegramSOCKS5ProxyIsOptional(t *testing.T) {
	t.Parallel()
	proxyURL, err := (Config{}).ReadTelegramSOCKS5Proxy()
	if err != nil {
		t.Fatalf("ReadTelegramSOCKS5Proxy() error = %v", err)
	}
	if proxyURL != "" {
		t.Fatalf("ReadTelegramSOCKS5Proxy() = %q", proxyURL)
	}
}

func TestReadTelegramSOCKS5ProxyRejectsEmptySecret(t *testing.T) {
	t.Parallel()
	proxyPath := filepath.Join(t.TempDir(), "telegram-socks5-proxy")
	if err := os.WriteFile(proxyPath, []byte(" \n"), 0o600); err != nil {
		t.Fatal(err)
	}

	cfg := Config{Telegram: TelegramConfig{SOCKS5ProxyPath: proxyPath}}
	if _, err := cfg.ReadTelegramSOCKS5Proxy(); err == nil {
		t.Fatal("ReadTelegramSOCKS5Proxy() error = nil")
	}
}
