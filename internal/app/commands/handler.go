package commands

import (
	"context"

	"github.com/swarm-deploy/assistant-telegram-bot/internal/model"
	"github.com/swarm-deploy/assistant-telegram-bot/internal/telegram"
)

type request struct {
	key   model.TopicKey
	bot   telegram.User
	login string
}

type component interface {
	names() []string
	handle(ctx context.Context, request request)
}

type callbackComponent interface {
	handleCallback(ctx context.Context, callback telegram.CallbackQuery, key model.TopicKey) bool
}

// Handler routes Telegram commands to their components.
type Handler struct {
	components         map[string]component
	callbackComponents []callbackComponent
}

func newHandler(components ...component) *Handler {
	handler := &Handler{components: make(map[string]component, len(components))}
	for _, command := range components {
		for _, name := range command.names() {
			handler.components[name] = command
		}
		if callbackHandler, ok := command.(callbackComponent); ok {
			handler.callbackComponents = append(handler.callbackComponents, callbackHandler)
		}
	}
	return handler
}

// Handle routes a parsed command to its component.
func (h *Handler) Handle(
	ctx context.Context,
	key model.TopicKey,
	command string,
	bot telegram.User,
	login string,
) {
	commandHandler, ok := h.components[command]
	if !ok {
		return
	}
	commandHandler.handle(ctx, request{key: key, bot: bot, login: login})
}

// HandleCallback routes command-owned callback data and reports whether a component handled it.
func (h *Handler) HandleCallback(ctx context.Context, callback telegram.CallbackQuery, key model.TopicKey) bool {
	for _, command := range h.callbackComponents {
		if command.handleCallback(ctx, callback, key) {
			return true
		}
	}
	return false
}
