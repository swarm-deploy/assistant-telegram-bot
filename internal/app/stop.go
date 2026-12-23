package app

import (
	"context"
	"errors"

	"github.com/cappuccinotm/slogx"
	"github.com/swarm-deploy/assistant-telegram-bot/internal/model"
	"github.com/swarm-deploy/assistant-telegram-bot/internal/swarmdeploy"
	"github.com/swarm-deploy/assistant-telegram-bot/internal/telegram"
)

// activePrompt lives only for the duration of one Chat call. A stop can arrive
// before the first response supplies the new conversation ID.
type activePrompt struct {
	login     string
	connected bool
	progress  swarmdeploy.Response
	requested bool
	stopping  bool
}

func (h *updateHandler) stopPrompt(ctx context.Context, key model.TopicKey, message telegram.Message, addressed bool) {
	// Anonymous admins share a sender identity, so authorship cannot be verified.
	if message.From == nil || message.From.ID == 0 || message.SenderChat != nil {
		return
	}
	h.activeMu.Lock()
	defer h.activeMu.Unlock()
	active := h.active[key]
	if active == nil || active.stopping || (!addressed && !active.connected) || active.login != telegramLogin(message.From, nil, key.ChatID) {
		return
	}
	active.requested = true
	h.tryStop(ctx, key, active)
}

// tryStop is called with activeMu held. Snapshot both IDs before releasing
// the lock so a delayed stop can never target the next question.
func (h *updateHandler) tryStop(ctx context.Context, key model.TopicKey, active *activePrompt) {
	p := active.progress
	if !active.requested || active.stopping || p.RequestID == "" || p.ConversationID == "" {
		return
	}
	active.requested = false
	active.stopping = true
	go h.cancelReply(ctx, key, active, p)
}

func (h *updateHandler) cancelReply(ctx context.Context, key model.TopicKey, active *activePrompt, p swarmdeploy.Response) {
	err := swarmdeploy.ErrNotCancellable
	if p.Cancellable {
		err = h.assistant.Cancel(ctx, p.ConversationID, p.RequestID, active.login)
	}
	if err == nil {
		return
	}

	h.activeMu.Lock()
	current := h.active[key] == active
	active.stopping = false
	h.activeMu.Unlock()
	if !current {
		return
	}
	if errors.Is(err, swarmdeploy.ErrNotCancellable) {
		h.sender.Send(ctx, key, "This reply can no longer be stopped.", nil)
		return
	}
	h.logger.WarnContext(ctx, "failed to stop assistant generation", slogx.Error(err))
	h.sender.Send(ctx, key, "Could not stop generation. You can try /stop again.", nil)
}
