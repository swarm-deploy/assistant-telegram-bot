package app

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
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
)

const (
	selectionTTL     = 24 * time.Hour
	resumeChatLimit  = 10
	resumeTitleLimit = 56
	tracerName       = "github.com/swarm-deploy/assistant-telegram-bot/internal/app"
)

// updateHandler owns the application scenarios triggered by accepted Telegram updates.
type handlerConfig struct {
	readOnly            bool
	chatTTL             time.Duration
	replyToBotUsernames map[string]struct{}
}

type updateHandler struct {
	config     handlerConfig
	telegram   telegramActions
	assistant  Assistant
	topics     repository.Topic
	selections repository.Selection
	sender     *messageSender
	logger     *slog.Logger
	tracer     trace.Tracer
	bot        telegram.User
}

func newUpdateHandler(
	cfg handlerConfig,
	telegramClient telegramActions,
	assistantClient Assistant,
	topics repository.Topic,
	selections repository.Selection,
	logger *slog.Logger,
) *updateHandler {
	return &updateHandler{
		config:     cfg,
		telegram:   telegramClient,
		assistant:  assistantClient,
		topics:     topics,
		selections: selections,
		sender:     newMessageSender(telegramClient, logger),
		logger:     logger,
		tracer:     otel.Tracer(tracerName),
	}
}

func (h *updateHandler) initialize(ctx context.Context, bot telegram.User) error {
	h.bot = bot
	return h.selections.Prune(ctx)
}

func (h *updateHandler) handleMessage(ctx context.Context, message telegram.Message) {
	ctx, span := h.tracer.Start(ctx, "Bot.HandleMessage", trace.WithAttributes(
		attribute.Int64("telegram.chat.id", message.Chat.ID),
		attribute.Int64("telegram.message_thread.id", message.MessageThreadID),
		attribute.Int64("telegram.message.id", message.MessageID),
	))
	defer span.End()

	text := strings.TrimSpace(message.Text)
	if text == "" {
		return
	}
	if command, ok := parseCommand(text); ok {
		if command.target != "" && command.target != normalizeBotUsername(h.bot.Username) {
			return
		}
		if command.target == "" {
			key := model.TopicKey{ChatID: message.Chat.ID, ThreadID: message.MessageThreadID}
			topic, found, err := h.topics.Find(ctx, key)
			if err != nil {
				h.fail(ctx, span, key, "failed to read topic binding", err)
				return
			}
			if !found || topic.Mode != model.TopicModeConnected {
				return
			}
		}
		h.handleCommand(ctx, message, command.name)
		return
	}

	key := model.TopicKey{ChatID: message.Chat.ID, ThreadID: message.MessageThreadID}
	topic, found, err := h.topics.Find(ctx, key)
	if err != nil {
		h.fail(ctx, span, key, "failed to read topic binding", err)
		return
	}
	if found && topic.Mode == model.TopicModeConnected {
		h.processPrompt(
			ctx,
			topic,
			withReplyContext(text, message.ReplyToMessage, h.bot),
			telegramLogin(message.From, message.SenderChat, message.Chat.ID),
			message.MessageID,
		)
		return
	}

	prompt, mentioned := stripBotMention(text, message.Entities, h.bot)
	if !mentioned && !isReplyToBot(message, h.bot) &&
		!isReplyToConfiguredBot(message, h.config.replyToBotUsernames) {
		return
	}
	if prompt == "" {
		h.sender.send(ctx, key, "Add a question for the assistant.", nil)
		return
	}
	if !found {
		topic, err = h.topics.ConnectMention(ctx, key)
		if err != nil {
			h.fail(ctx, span, key, "failed to connect mention-only topic", err)
			return
		}
	}
	h.processPrompt(
		ctx,
		topic,
		withReplyContext(prompt, message.ReplyToMessage, h.bot),
		telegramLogin(message.From, message.SenderChat, message.Chat.ID),
		message.MessageID,
	)
}

func (h *updateHandler) handleCommand(ctx context.Context, message telegram.Message, command string) {
	key := model.TopicKey{ChatID: message.Chat.ID, ThreadID: message.MessageThreadID}
	switch command {
	case "connect":
		if _, err := h.topics.Connect(ctx, key); err != nil {
			h.sendError(ctx, key, "Failed to connect this topic.", err)
			return
		}
		h.sender.send(ctx, key, "This topic is connected to the swarm-deploy assistant.", nil)
	case "new":
		if err := h.topics.ResetConversation(ctx, key); err != nil {
			if errors.Is(err, repository.ErrNotFound) {
				h.sender.send(ctx, key, "Connect this topic first with "+h.addressedCommand("connect")+".", nil)
				return
			}
			h.sendError(ctx, key, "Failed to start a new assistant chat.", err)
			return
		}
		h.sender.send(ctx, key, "The next message will start a new assistant chat.", nil)
	case "resume":
		h.offerChats(ctx, message, key)
	case "disconnect":
		if err := h.topics.Disconnect(ctx, key); err != nil && !errors.Is(err, repository.ErrNotFound) {
			h.sendError(ctx, key, "Failed to disconnect this topic.", err)
			return
		}
		h.sender.send(ctx, key, "This topic is disconnected from the swarm-deploy assistant.", nil)
	case "help", "start":
		h.sender.send(ctx, key, strings.Join([]string{
			h.addressedCommand("connect") + " — handle every message in this topic",
			"/new — start a new assistant chat",
			"/resume — resume a previous assistant chat",
			"/disconnect — disconnect this topic",
			"/help — show available commands",
		}, "\n"), nil)
	}
}

func (h *updateHandler) addressedCommand(name string) string {
	return "/" + name + "@" + h.bot.Username
}

func (h *updateHandler) processPrompt(
	ctx context.Context,
	topic model.Topic,
	prompt string,
	login string,
	replyToMessageID int64,
) {
	ctx, span := h.tracer.Start(ctx, "Bot.ProcessPrompt", trace.WithAttributes(
		attribute.Int64("telegram.chat.id", topic.ChatID),
		attribute.Int64("telegram.message_thread.id", topic.ThreadID),
	))
	defer span.End()

	key := model.TopicKey{ChatID: topic.ChatID, ThreadID: topic.ThreadID}
	if topic.ConversationID != "" && time.Since(topic.UpdatedAt) >= h.config.chatTTL {
		if err := h.topics.ResetConversation(ctx, key); err != nil {
			h.fail(ctx, span, key, "failed to expire assistant conversation", err)
			h.sender.reply(ctx, key, "The expired assistant chat could not be reset.", nil, replyToMessageID)
			return
		}
		topic.ConversationID = ""
	}

	stopTyping := h.sender.startTyping(ctx, key)
	response, err := h.assistant.Chat(ctx, swarmdeploy.Input{
		ConversationID: topic.ConversationID,
		Message:        prompt,
		ReadOnly:       h.config.readOnly,
		Login:          login,
	})
	stopTyping()
	if err != nil {
		h.fail(ctx, span, key, "assistant request failed", err)
		h.sender.reply(ctx, key, "The swarm-deploy assistant is temporarily unavailable.", nil, replyToMessageID)
		return
	}
	if response.ConversationID != "" {
		if err = h.topics.SetConversation(ctx, key, response.ConversationID); err != nil {
			h.fail(ctx, span, key, "failed to persist assistant conversation", err)
			h.sender.reply(ctx, key, "The assistant answered, but its chat could not be saved. Start a new chat with /new.", nil, replyToMessageID)
			return
		}
		topic.ConversationID = response.ConversationID
	}
	if response.Status != "completed" {
		message := strings.TrimSpace(response.ErrorMessage)
		if message == "" {
			message = "The swarm-deploy assistant could not complete the request."
		}
		h.sender.reply(ctx, key, message, nil, replyToMessageID)
		return
	}

	markup := h.buildMarkup(ctx, topic, response)
	answer := strings.TrimSpace(response.Answer)
	if answer == "" {
		answer = "Choose an option:"
	}
	if err = h.sender.sendMarkdown(ctx, key, answer, markup, replyToMessageID); err != nil {
		h.fail(ctx, span, key, "failed to send assistant answer", err)
	}
}

func (h *updateHandler) handleCallback(ctx context.Context, callback telegram.CallbackQuery) {
	if callback.Message == nil {
		return
	}
	key := model.TopicKey{ChatID: callback.Message.Chat.ID, ThreadID: callback.Message.MessageThreadID}
	if strings.HasPrefix(callback.Data, "r:") {
		h.handleResumeCallback(ctx, callback, key)
		return
	}
	if !strings.HasPrefix(callback.Data, "s:") {
		_ = h.telegram.AnswerCallbackQuery(ctx, callback.ID, "Unknown action")
		return
	}

	selection, found, err := h.selections.Consume(ctx, strings.TrimPrefix(callback.Data, "s:"))
	if err != nil {
		h.logger.ErrorContext(ctx, "failed to consume assistant selection", slogx.Error(err))
		_ = h.telegram.AnswerCallbackQuery(ctx, callback.ID, "Selection failed")
		return
	}
	if !found || selection.ChatID != key.ChatID || selection.ThreadID != key.ThreadID {
		_ = h.telegram.AnswerCallbackQuery(ctx, callback.ID, "This option has expired")
		return
	}
	topic, topicFound, err := h.topics.Find(ctx, key)
	if err != nil || !topicFound || topic.ConversationID != selection.ConversationID {
		_ = h.telegram.AnswerCallbackQuery(ctx, callback.ID, "This option belongs to an older chat")
		return
	}
	if err = h.telegram.AnswerCallbackQuery(ctx, callback.ID, "Selected"); err != nil {
		h.logger.WarnContext(ctx, "failed to acknowledge Telegram callback", slogx.Error(err))
	}
	h.processPrompt(ctx, topic, selection.Value, telegramLogin(&callback.From, nil, key.ChatID), 0)
}

func (h *updateHandler) offerChats(ctx context.Context, message telegram.Message, key model.TopicKey) {
	topic, found, err := h.topics.Find(ctx, key)
	if err != nil {
		h.sendError(ctx, key, "Failed to read this topic.", err)
		return
	}
	if !found {
		h.sender.send(ctx, key, "Connect this topic first with "+h.addressedCommand("connect")+".", nil)
		return
	}

	login := telegramLogin(message.From, message.SenderChat, message.Chat.ID)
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
		id, idErr := shortID()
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
			ExpiresAt:      now.Add(selectionTTL),
		}
		if err = h.selections.Save(ctx, selection); err != nil {
			h.logger.ErrorContext(ctx, "failed to save resume selection", slogx.Error(err))
			continue
		}
		rows = append(rows, []telegram.InlineKeyboardButton{{
			Text: chatTitle(chat), CallbackData: "r:" + id,
		}})
		if len(rows) == resumeChatLimit {
			break
		}
	}
	if len(rows) == 0 {
		h.sender.send(ctx, key, "No previous assistant chats are available to resume.", nil)
		return
	}
	h.sender.send(ctx, key, "Choose an assistant chat to resume:", &telegram.InlineKeyboardMarkup{InlineKeyboard: rows})
}

func (h *updateHandler) handleResumeCallback(
	ctx context.Context,
	callback telegram.CallbackQuery,
	key model.TopicKey,
) {
	selection, found, err := h.selections.Consume(ctx, strings.TrimPrefix(callback.Data, "r:"))
	if err != nil {
		h.logger.ErrorContext(ctx, "failed to consume resume selection", slogx.Error(err))
		_ = h.telegram.AnswerCallbackQuery(ctx, callback.ID, "Selection failed")
		return
	}
	if !found || selection.ChatID != key.ChatID || selection.ThreadID != key.ThreadID {
		_ = h.telegram.AnswerCallbackQuery(ctx, callback.ID, "This chat selection has expired")
		return
	}
	topic, topicFound, err := h.topics.Find(ctx, key)
	if err != nil || !topicFound || topic.ConversationID != selection.ConversationID {
		_ = h.telegram.AnswerCallbackQuery(ctx, callback.ID, "The active chat has already changed")
		return
	}
	if err = h.topics.SetConversation(ctx, key, selection.Value); err != nil {
		h.logger.ErrorContext(ctx, "failed to resume assistant chat", slogx.Error(err))
		_ = h.telegram.AnswerCallbackQuery(ctx, callback.ID, "Failed to resume chat")
		return
	}
	if err = h.telegram.AnswerCallbackQuery(ctx, callback.ID, "Chat resumed"); err != nil {
		h.logger.WarnContext(ctx, "failed to acknowledge Telegram callback", slogx.Error(err))
	}
	h.sender.send(ctx, key, "The selected assistant chat is now active.", nil)
}

func (h *updateHandler) buildMarkup(
	ctx context.Context,
	topic model.Topic,
	response swarmdeploy.Response,
) *telegram.InlineKeyboardMarkup {
	rows := make([][]telegram.InlineKeyboardButton, 0)
	if response.Selection != nil {
		for _, option := range response.Selection.Options {
			id, err := shortID()
			if err != nil {
				h.logger.ErrorContext(ctx, "failed to create selection ID", slogx.Error(err))
				continue
			}
			now := time.Now().UTC()
			selection := model.Selection{
				ID:             id,
				ChatID:         topic.ChatID,
				ThreadID:       topic.ThreadID,
				ConversationID: topic.ConversationID,
				Value:          option.Value,
				CreatedAt:      now,
				ExpiresAt:      now.Add(selectionTTL),
			}
			if err = h.selections.Save(ctx, selection); err != nil {
				h.logger.ErrorContext(ctx, "failed to save assistant selection", slogx.Error(err))
				continue
			}
			rows = append(rows, []telegram.InlineKeyboardButton{{Text: option.Label, CallbackData: "s:" + id}})
		}
	}
	for _, artifact := range response.Artifacts {
		if !validHTTPURL(artifact.URL) {
			continue
		}
		label := strings.TrimSpace(artifact.Label)
		if label == "" {
			label = artifact.Type
		}
		rows = append(rows, []telegram.InlineKeyboardButton{{Text: label, URL: artifact.URL}})
	}
	if len(rows) == 0 {
		return nil
	}
	return &telegram.InlineKeyboardMarkup{InlineKeyboard: rows}
}

func (h *updateHandler) sendError(ctx context.Context, key model.TopicKey, message string, err error) {
	h.logger.ErrorContext(ctx, message, slogx.Error(err))
	h.sender.send(ctx, key, message, nil)
}

func (h *updateHandler) fail(
	ctx context.Context,
	span trace.Span,
	key model.TopicKey,
	message string,
	err error,
) {
	span.RecordError(err)
	span.SetStatus(codes.Error, err.Error())
	h.logger.ErrorContext(ctx, message,
		slog.Int64("telegram.chat.id", key.ChatID),
		slog.Int64("telegram.message_thread.id", key.ThreadID),
		slogx.Error(err),
	)
}
