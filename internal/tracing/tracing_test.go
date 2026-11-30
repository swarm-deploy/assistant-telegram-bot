package tracing

import (
	"context"
	"testing"

	"github.com/swarm-deploy/assistant-telegram-bot/internal/config"
	"go.opentelemetry.io/otel/attribute"
)

func TestNewResourceIncludesSwarmMetadata(t *testing.T) {
	t.Setenv("SWARM_STACK_NAME", "assistant")
	t.Setenv("SWARM_SERVICE_ID", "service-id")
	t.Setenv("SWARM_SERVICE_NAME", "assistant_bot")
	t.Setenv("SWARM_TASK_ID", "task-id")
	t.Setenv("SWARM_TASK_NAME", "assistant_bot.1.task-id")
	t.Setenv("SWARM_TASK_SLOT", "1")
	t.Setenv("SWARM_NODE_ID", "node-id")
	t.Setenv("SWARM_NODE_NAME", "worker-01")

	res, err := newResource(context.Background(), config.TracingConfig{
		ServiceName: "assistant-telegram-bot",
	})
	if err != nil {
		t.Fatalf("newResource() error = %v", err)
	}

	assertResourceAttribute(t, res.Set(), "service.name", "assistant-telegram-bot")
	assertResourceAttribute(t, res.Set(), "service.namespace", "assistant")
	assertResourceAttribute(t, res.Set(), "service.instance.id", "task-id")
	assertResourceAttribute(t, res.Set(), "host.id", "node-id")
	assertResourceAttribute(t, res.Set(), "host.name", "worker-01")
	assertResourceAttribute(t, res.Set(), "docker.swarm.stack.name", "assistant")
	assertResourceAttribute(t, res.Set(), "docker.swarm.service.id", "service-id")
	assertResourceAttribute(t, res.Set(), "docker.swarm.service.name", "assistant_bot")
	assertResourceAttribute(t, res.Set(), "docker.swarm.task.id", "task-id")
	assertResourceAttribute(t, res.Set(), "docker.swarm.task.name", "assistant_bot.1.task-id")
	assertResourceAttribute(t, res.Set(), "docker.swarm.task.slot", int64(1))
	assertResourceAttribute(t, res.Set(), "docker.swarm.node.id", "node-id")
	assertResourceAttribute(t, res.Set(), "docker.swarm.node.name", "worker-01")
}

func assertResourceAttribute(t *testing.T, attrs *attribute.Set, key string, expected any) {
	t.Helper()

	value, ok := attrs.Value(attribute.Key(key))
	if !ok {
		t.Fatalf("resource attribute %q is missing", key)
	}
	if actual := value.AsInterface(); actual != expected {
		t.Fatalf("resource attribute %q = %v, want %v", key, actual, expected)
	}
}
