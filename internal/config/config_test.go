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
  allowedChatIds: [-100123]
  pollTimeout: 20s
swarmDeploy:
  baseUrl: http://swarm-deploy:8080
  authProxy:
    loginHeader: X-Forwarded-User
assistant:
  readOnly: true
  maxWait: 2m
storage:
  path: /data/bot.db
log:
  level: debug
  format: text
tracing:
  enabled: true
  endpoint: otel-collector:4317
  insecure: true
`)
	if err := os.WriteFile(configPath, contents, 0o600); err != nil {
		t.Fatal(err)
	}

	cfg, err := Load(configPath)
	if err != nil {
		t.Fatalf("Load() error = %v", err)
	}
	if cfg.Telegram.PollTimeout != 20*time.Second {
		t.Fatalf("PollTimeout = %s", cfg.Telegram.PollTimeout)
	}
	if cfg.SwarmDeploy.RequestTimeout != defaultRequestTimeout {
		t.Fatalf("RequestTimeout = %s", cfg.SwarmDeploy.RequestTimeout)
	}
	if cfg.SwarmDeploy.AuthProxy.LoginHeader != "X-Forwarded-User" {
		t.Fatalf("AuthProxy.LoginHeader = %q", cfg.SwarmDeploy.AuthProxy.LoginHeader)
	}
	if cfg.Assistant.MaxWait != 2*time.Minute {
		t.Fatalf("MaxWait = %s", cfg.Assistant.MaxWait)
	}
	if !cfg.Assistant.ReadOnly {
		t.Fatal("ReadOnly = false")
	}
	if cfg.Tracing.ServiceName != defaultServiceName {
		t.Fatalf("ServiceName = %q", cfg.Tracing.ServiceName)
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
