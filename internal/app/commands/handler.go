package commands

import (
	"context"
	"errors"
	"log/slog"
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

type assistant interface {
	ListChats(ctx context.Context, login string) ([]swarmdeploy.ChatSummary, error)
}

type callbackAnswerer interface {
	AnswerCallbackQuery(ctx context.Context, id, text string) error
}

type sender interface {
	Send(ctx context.Context, key model.TopicKey, text string, markup *telegram.InlineKeyboardMarkup)
}

type idGenerator func() (string, error)

// Config contains command behavior settings.
type Config struct {
	SelectionTTL time.Duration
}

// Handler executes Telegram commands and their callbacks.
type Handler struct {
	config     Config
	assistant  assistant
	topics     repository.Topic
	selections repository.Selection
	telegram   callbackAnswerer
	sender     sender
	newID      idGenerator
	logger     *slog.Logger
}

// New constructs a command handler.
func New(
	cfg Config,
	assistantClient assistant,
	topics repository.Topic,
	selections repository.Selection,
	telegramClient callbackAnswerer,
	messageSender sender,
	newID idGenerator,
	logger *slog.Logger,
) *Handler {
	return &Handler{
		config:     cfg,
		assistant:  assistantClient,
		topics:     topics,
		selections: selections,
		telegram:   telegramClient,
		sender:     messageSender,
		newID:      newID,
		logger:     logger,
	}
}

// Handle executes a parsed command.
func (h *Handler) Handle(
	ctx context.Context,
	key model.TopicKey,
	command string,
	bot telegram.User,
	login string,
) {
	switch command {
	case "connect":
		if _, err := h.topics.Connect(ctx, key); err != nil {
			h.sendError(ctx, key, "Failed to connect this topic.", err)
			return
		}
		h.sender.Send(ctx, key, "This topic is connected to the swarm-deploy assistant.", nil)
	case "new":
		if err := h.topics.ResetConversation(ctx, key); err != nil {
			if errors.Is(err, repository.ErrNotFound) {
				h.sender.Send(ctx, key, "Connect this topic first with "+addressed(bot, "connect")+".", nil)
				return
			}
			h.sendError(ctx, key, "Failed to start a new assistant chat.", err)
			return
		}
		h.sender.Send(ctx, key, "The next message will start a new assistant chat.", nil)
	case "resume":
		h.offerChats(ctx, bot, login, key)
	case "disconnect":
		if err := h.topics.Disconnect(ctx, key); err != nil && !errors.Is(err, repository.ErrNotFound) {
			h.sendError(ctx, key, "Failed to disconnect this topic.", err)
			return
		}
		h.sender.Send(ctx, key, "This topic is disconnected from the swarm-deploy assistant.", nil)
	case "help", "start":
		h.sender.Send(ctx, key, strings.Join([]string{
			addressed(bot, "connect") + " — handle every message in this topic",
			"/new — start a new assistant chat",
			"/resume — resume a previous assistant chat",
			"/disconnect — disconnect this topic",
			"/help — show available commands",
		}, "\n"), nil)
	}
}

// HandleCallback handles command-owned callback data and reports whether it matched.
func (h *Handler) HandleCallback(ctx context.Context, callback telegram.CallbackQuery, key model.TopicKey) bool {
	if !strings.HasPrefix(callback.Data, "r:") {
		return false
	}

	selection, found, err := h.selections.Consume(ctx, strings.TrimPrefix(callback.Data, "r:"))
	if err != nil {
		h.logger.ErrorContext(ctx, "failed to consume resume selection", slogx.Error(err))
		_ = h.telegram.AnswerCallbackQuery(ctx, callback.ID, "Selection failed")
		return true
	}
	if !found || selection.ChatID != key.ChatID || selection.ThreadID != key.ThreadID {
		_ = h.telegram.AnswerCallbackQuery(ctx, callback.ID, "This chat selection has expired")
		return true
	}
	topic, topicFound, err := h.topics.Find(ctx, key)
	if err != nil || !topicFound || topic.ConversationID != selection.ConversationID {
		_ = h.telegram.AnswerCallbackQuery(ctx, callback.ID, "The active chat has already changed")
		return true
	}
	if err = h.topics.SetConversation(ctx, key, selection.Value); err != nil {
		h.logger.ErrorContext(ctx, "failed to resume assistant chat", slogx.Error(err))
		_ = h.telegram.AnswerCallbackQuery(ctx, callback.ID, "Failed to resume chat")
		return true
	}
	if err = h.telegram.AnswerCallbackQuery(ctx, callback.ID, "Chat resumed"); err != nil {
		h.logger.WarnContext(ctx, "failed to acknowledge Telegram callback", slogx.Error(err))
	}
	h.sender.Send(ctx, key, "The selected assistant chat is now active.", nil)
	return true
}

func (h *Handler) offerChats(
	ctx context.Context,
	bot telegram.User,
	login string,
	key model.TopicKey,
) {
	topic, found, err := h.topics.Find(ctx, key)
	if err != nil {
		h.sendError(ctx, key, "Failed to read this topic.", err)
		return
	}
	if !found {
		h.sender.Send(ctx, key, "Connect this topic first with "+addressed(bot, "connect")+".", nil)
		return
	}

	chats, err := h.assistant.ListChats(ctx, login)
	if err != nil {
		h.sendError(ctx, key, "Failed to load assistant chats.", err)
		return
	}

	rows := make([][]telegram.InlineKeyboardButton, 0, min(len(chats), resumeChatLimit))
	for _, chat := range chats {
		if chat.ID == "" || chat.ID == topic.ConversationID {
			continue
		}
		id, idErr := h.newID()
		if idErr != nil {
			h.logger.ErrorContext(ctx, "failed to create resume selection ID", slogx.Error(idErr))
			continue
		}
		now := time.Now().UTC()
		selection := model.Selection{
			ID:             id,
			ChatID:         key.ChatID,
			ThreadID:       key.ThreadID,
			ConversationID: topic.ConversationID,
			Value:          chat.ID,
			CreatedAt:      now,
			ExpiresAt:      now.Add(h.config.SelectionTTL),
		}
		if err = h.selections.Save(ctx, selection); err != nil {
			h.logger.ErrorContext(ctx, "failed to save resume selection", slogx.Error(err))
			continue
		}
		rows = append(rows, []telegram.InlineKeyboardButton{{Text: chatTitle(chat), CallbackData: "r:" + id}})
		if len(rows) == resumeChatLimit {
			break
		}
	}
	if len(rows) == 0 {
		h.sender.Send(ctx, key, "No previous assistant chats are available to resume.", nil)
		return
	}
	h.sender.Send(ctx, key, "Choose an assistant chat to resume:", &telegram.InlineKeyboardMarkup{InlineKeyboard: rows})
}

func addressed(bot telegram.User, name string) string {
	return "/" + name + "@" + bot.Username
}

func (h *Handler) sendError(ctx context.Context, key model.TopicKey, message string, err error) {
	h.logger.ErrorContext(ctx, message, slogx.Error(err))
	h.sender.Send(ctx, key, message, nil)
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
