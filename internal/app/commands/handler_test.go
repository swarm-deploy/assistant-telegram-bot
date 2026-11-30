package commands

import (
	"context"
	"testing"

	"github.com/swarm-deploy/assistant-telegram-bot/internal/model"
	"github.com/swarm-deploy/assistant-telegram-bot/internal/telegram"
)

func TestHandlerRoutesCommandToComponent(t *testing.T) {
	t.Parallel()
	command := &fakeComponent{commandNames: []string{"help", "start"}}
	handler := newHandler(command)
	key := model.TopicKey{ChatID: -1001, ThreadID: 42}
	bot := telegram.User{ID: 99, Username: "assistant_bot"}

	handler.Handle(context.Background(), key, "start", bot, "telegram:123")
	handler.Handle(context.Background(), key, "unknown", bot, "telegram:123")

	if len(command.requests) != 1 {
		t.Fatalf("handled requests = %d", len(command.requests))
	}
	if command.requests[0].key != key || command.requests[0].bot != bot ||
		command.requests[0].login != "telegram:123" {
		t.Fatalf("request = %#v", command.requests[0])
	}
}

func TestHandlerRoutesCallbackToOwningComponent(t *testing.T) {
	t.Parallel()
	first := &fakeCallbackComponent{fakeComponent: fakeComponent{commandNames: []string{"first"}}}
	second := &fakeCallbackComponent{
		fakeComponent: fakeComponent{commandNames: []string{"second"}},
		handled:       true,
	}
	handler := newHandler(first, second)

	handled := handler.HandleCallback(
		context.Background(),
		telegram.CallbackQuery{Data: "callback"},
		model.TopicKey{ChatID: -1001, ThreadID: 42},
	)

	if !handled || first.callbackCalls != 1 || second.callbackCalls != 1 {
		t.Fatalf("handled = %v, callback calls = %d, %d", handled, first.callbackCalls, second.callbackCalls)
	}
}

type fakeComponent struct {
	commandNames []string
	requests     []request
}

func (c *fakeComponent) names() []string {
	return c.commandNames
}

func (c *fakeComponent) handle(_ context.Context, request request) {
	c.requests = append(c.requests, request)
}

type fakeCallbackComponent struct {
	fakeComponent
	handled       bool
	callbackCalls int
}

func (c *fakeCallbackComponent) handleCallback(
	context.Context,
	telegram.CallbackQuery,
	model.TopicKey,
) bool {
	c.callbackCalls++
	return c.handled
}
