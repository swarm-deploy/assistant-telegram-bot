package commands

import (
	"context"
	"strings"
	"time"

	"github.com/cappuccinotm/slogx"
	"github.com/swarm-deploy/assistant-telegram-bot/internal/model"
	"github.com/swarm-deploy/assistant-telegram-bot/internal/repository"
	"github.com/swarm-deploy/assistant-telegram-bot/internal/swarmdeploy"
	"github.com/swarm-deploy/assistant-telegram-bot/internal/telegram"
)

const (
	resumeChatLimit  = 10
	resumeTitleLimit = 56
)

type resumeCommand struct {
	baseComponent
	selectionTTL time.Duration
	assistant    assistant
	topics       repository.Topic
	selections   repository.Selection
	telegram     callbackAnswerer
	newID        idGenerator
}

func (resumeCommand) names() []string {
	return []string{"resume"}
}

func (c resumeCommand) handle(ctx context.Context, request request) {
	topic, found, err := c.topics.Find(ctx, request.key)
	if err != nil {
		c.sendError(ctx, request.key, "Failed to read this topic.", err)
		return
	}
	if !found {
		c.sender.Send(
			ctx,
			request.key,
			"Connect this topic first with "+addressed(request.bot, "connect")+".",
			nil,
		)
		return
	}

	chats, err := c.assistant.ListChats(ctx, request.login)
	if err != nil {
		c.sendError(ctx, request.key, "Failed to load assistant chats.", err)
		return
	}

	rows := make([][]telegram.InlineKeyboardButton, 0, min(len(chats), resumeChatLimit))
	for _, chat := range chats {
		if chat.ID == "" || chat.ID == topic.ConversationID {
			continue
		}
		id, idErr := c.newID()
		if idErr != nil {
			c.logger.ErrorContext(ctx, "failed to create resume selection ID", slogx.Error(idErr))
			continue
		}
		now := time.Now().UTC()
		selection := model.Selection{
			ID:             id,
			ChatID:         request.key.ChatID,
			ThreadID:       request.key.ThreadID,
			ConversationID: topic.ConversationID,
			Value:          chat.ID,
			CreatedAt:      now,
			ExpiresAt:      now.Add(c.selectionTTL),
		}
		if err = c.selections.Save(ctx, selection); err != nil {
			c.logger.ErrorContext(ctx, "failed to save resume selection", slogx.Error(err))
			continue
		}
		rows = append(rows, []telegram.InlineKeyboardButton{{Text: chatTitle(chat), CallbackData: "r:" + id}})
		if len(rows) == resumeChatLimit {
			break
		}
	}
	if len(rows) == 0 {
		c.sender.Send(ctx, request.key, "No previous assistant chats are available to resume.", nil)
		return
	}
	c.sender.Send(
		ctx,
		request.key,
		"Choose an assistant chat to resume:",
		&telegram.InlineKeyboardMarkup{InlineKeyboard: rows},
	)
}

func (c resumeCommand) handleCallback(
	ctx context.Context,
	callback telegram.CallbackQuery,
	key model.TopicKey,
) bool {
	if !strings.HasPrefix(callback.Data, "r:") {
		return false
	}

	selection, found, err := c.selections.Consume(ctx, strings.TrimPrefix(callback.Data, "r:"))
	if err != nil {
		c.logger.ErrorContext(ctx, "failed to consume resume selection", slogx.Error(err))
		_ = c.telegram.AnswerCallbackQuery(ctx, callback.ID, "Selection failed")
		return true
	}
	if !found || selection.ChatID != key.ChatID || selection.ThreadID != key.ThreadID {
		_ = c.telegram.AnswerCallbackQuery(ctx, callback.ID, "This chat selection has expired")
		return true
	}
	topic, topicFound, err := c.topics.Find(ctx, key)
	if err != nil || !topicFound || topic.ConversationID != selection.ConversationID {
		_ = c.telegram.AnswerCallbackQuery(ctx, callback.ID, "The active chat has already changed")
		return true
	}
	if err = c.topics.SetConversation(ctx, key, selection.Value); err != nil {
		c.logger.ErrorContext(ctx, "failed to resume assistant chat", slogx.Error(err))
		_ = c.telegram.AnswerCallbackQuery(ctx, callback.ID, "Failed to resume chat")
		return true
	}
	if err = c.telegram.AnswerCallbackQuery(ctx, callback.ID, "Chat resumed"); err != nil {
		c.logger.WarnContext(ctx, "failed to acknowledge Telegram callback", slogx.Error(err))
	}
	c.sender.Send(ctx, key, "The selected assistant chat is now active.", nil)
	return true
}

func chatTitle(chat swarmdeploy.ChatSummary) string {
	title := strings.TrimSpace(chat.Title)
	if title == "" {
		title = "Chat " + chat.ID
	}
	runes := []rune(title)
	if len(runes) <= resumeTitleLimit {
		return title
	}
	return strings.TrimSpace(string(runes[:resumeTitleLimit-1])) + "…"
}
