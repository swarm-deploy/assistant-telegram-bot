package app

import (
	"context"
	"errors"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/cappuccinotm/slogx"
	"github.com/swarm-deploy/assistant-telegram-bot/internal/app/commands"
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
	selectionTTL = 24 * time.Hour
	tracerName   = "github.com/swarm-deploy/assistant-telegram-bot/internal/app"
)

// updateHandler owns the application scenarios triggered by accepted Telegram updates.
type handlerConfig struct {
	readOnly            bool
	chatTTL             time.Duration
	replyToBotUsernames map[string]struct{}
}

type updateHandler struct {
	activeMu   sync.Mutex
	active     map[model.TopicKey]*activePrompt
	config     handlerConfig
	telegram   telegramActions
	assistant  Assistant
	topics     repository.Topic
	selections repository.Selection
	sender     *messageSender
	commands   *commands.Handler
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
	sender := newMessageSender(telegramClient, logger)
	handler := &updateHandler{
		active:     make(map[model.TopicKey]*activePrompt),
		config:     cfg,
		telegram:   telegramClient,
		assistant:  assistantClient,
		topics:     topics,
		selections: selections,
		sender:     sender,
		logger:     logger,
		tracer:     otel.Tracer(tracerName),
	}
	handler.commands = commands.New(
		commands.Config{SelectionTTL: selectionTTL},
		assistantClient,
		topics,
		selections,
		telegramClient,
		sender,
		shortID,
		logger,
	)
	return handler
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
	key := model.TopicKey{ChatID: message.Chat.ID, ThreadID: message.MessageThreadID}
	if command, ok := commands.Parse(text); ok {
		if command.Target != "" && command.Target != commands.NormalizeUsername(h.bot.Username) {
			return
		}
		if command.Target == "" {
			topic, found, err := h.topics.Find(ctx, key)
			if err != nil {
				h.fail(ctx, span, key, "failed to read topic binding", err)
				return
			}
			if !found || topic.Mode != model.TopicModeConnected {
				return
			}
		}
		h.commands.Handle(
			ctx,
			key,
			command.Name,
			h.bot,
			telegramLogin(message.From, message.SenderChat, message.Chat.ID),
		)
		return
	}

	topic, found, err := h.topics.Find(ctx, key)
	if err != nil {
		h.fail(ctx, span, key, "failed to read topic binding", err)
		return
	}
	connected := found && topic.Mode == model.TopicModeConnected
	prompt, mentioned := stripBotMention(message.Text, message.Entities, h.bot, connected)
	prompt = strings.TrimSpace(prompt)
	if !connected && !mentioned && !isReplyToBot(message, h.bot) &&
		!isReplyToConfiguredBot(message, h.config.replyToBotUsernames) {
		return
	}
	if prompt == "" {
		h.sender.Send(ctx, key, "Add a question for the assistant.", nil)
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
		prompt,
		message.ReplyToMessage,
		telegramLogin(message.From, message.SenderChat, message.Chat.ID),
		message.MessageID,
	)
}

func (h *updateHandler) processPrompt(
	ctx context.Context,
	topic model.Topic,
	prompt string,
	reply *telegram.Message,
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

	title := ""
	if topic.ConversationID == "" {
		title = initialChatTitle(prompt)
	}

	message, references := withReplyContext(prompt, reply, h.bot)
	stopTyping := h.sender.startTyping(ctx, key)
	active := &activePrompt{login: login, connected: topic.Mode == model.TopicModeConnected}
	h.activeMu.Lock()
	h.active[key] = active
	h.activeMu.Unlock()
	response, err := h.assistant.Chat(ctx, swarmdeploy.Input{
		OnProgress: func(progress swarmdeploy.Response) {
			h.activeMu.Lock()
			active.progress = progress
			h.tryStop(ctx, key, active)
			h.activeMu.Unlock()
		},
		ConversationID: topic.ConversationID,
		Message:        message,
		Context:        references,
		Title:          title,
		ReadOnly:       h.config.readOnly,
		Login:          login,
	})
	h.activeMu.Lock()
	delete(h.active, key)
	h.activeMu.Unlock()
	stopTyping()
	if errors.Is(err, swarmdeploy.ErrInvalidMessageContext) {
		span.SetStatus(codes.Error, "invalid message context")
		h.sender.reply(ctx, key, "The swarm-deploy assistant could not use the attached deployment or alert link.", nil, replyToMessageID)
		return
	}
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
	if response.Status == "cancelled" {
		h.sender.reply(ctx, key, "Generation stopped.", nil, replyToMessageID)
		return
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
	if h.commands.HandleCallback(ctx, callback, key) {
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
	h.processPrompt(ctx, topic, selection.Value, nil, telegramLogin(&callback.From, nil, key.ChatID), 0)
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
	for _, item := range response.Navigation {
		label := strings.TrimSpace(item.Label)
		if label == "" || !validHTTPURL(item.URL) {
			continue
		}
		rows = append(rows, []telegram.InlineKeyboardButton{{Text: label, URL: item.URL}})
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
