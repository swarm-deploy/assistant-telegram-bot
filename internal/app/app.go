package app

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/cappuccinotm/slogx"
	"github.com/swarm-deploy/assistant-telegram-bot/internal/app/commands"
	"github.com/swarm-deploy/assistant-telegram-bot/internal/model"
	"github.com/swarm-deploy/assistant-telegram-bot/internal/repository"
	"github.com/swarm-deploy/assistant-telegram-bot/internal/swarmdeploy"
	"github.com/swarm-deploy/assistant-telegram-bot/internal/telegram"
)

const pollRetryDelay = time.Second

type telegramUpdateSource interface {
	GetMe(ctx context.Context) (telegram.User, error)
	GetUpdates(ctx context.Context, offset int64, timeoutSeconds int) ([]telegram.Update, error)
}

type telegramActions interface {
	SendMessage(ctx context.Context, chatID, threadID, replyToMessageID int64, text string, parseMode telegram.ParseMode, markup *telegram.InlineKeyboardMarkup) (telegram.Message, error)
	SendTyping(ctx context.Context, chatID, threadID int64) error
	AnswerCallbackQuery(ctx context.Context, id, text string) error
}

// Telegram describes the Bot API operations used by the application.
type Telegram interface {
	telegramUpdateSource
	telegramActions
}

// Assistant describes the swarm-deploy Assistant API operation used by the application.
type Assistant interface {
	// Cancel requests cancellation of one active assistant reply.
	Cancel(ctx context.Context, conversationID, requestID, login string) error
	Chat(ctx context.Context, input swarmdeploy.Input) (swarmdeploy.Response, error)
	ListChats(ctx context.Context, login string) ([]swarmdeploy.ChatSummary, error)
}

// Config contains application behavior that has already been parsed and validated.
type Config struct {
	AllowedChatIDs      []int64
	ReplyToBotUsernames []string
	PollTimeout         time.Duration
	ReadOnly            bool
	ChatTTL             time.Duration
}

// App owns the Telegram polling lifecycle and dispatches accepted updates by topic.
type App struct {
	config     Config
	telegram   telegramUpdateSource
	handler    *updateHandler
	allowed    map[int64]struct{}
	dispatcher *dispatcher
	logger     *slog.Logger
}

// New constructs the bot application.
func New(
	cfg Config,
	telegramClient Telegram,
	assistantClient Assistant,
	topics repository.Topic,
	selections repository.Selection,
	logger *slog.Logger,
) *App {
	allowed := make(map[int64]struct{}, len(cfg.AllowedChatIDs))
	for _, chatID := range cfg.AllowedChatIDs {
		allowed[chatID] = struct{}{}
	}
	return &App{
		config:   cfg,
		telegram: telegramClient,
		handler: newUpdateHandler(handlerConfig{
			readOnly:            cfg.ReadOnly,
			chatTTL:             cfg.ChatTTL,
			replyToBotUsernames: replyBotUsernameSet(cfg.ReplyToBotUsernames),
		}, telegramClient, assistantClient, topics, selections, logger),
		allowed:    allowed,
		dispatcher: newDispatcher(),
		logger:     logger,
	}
}

// Run polls Telegram until the context is canceled.
func (a *App) Run(ctx context.Context) error {
	bot, err := a.telegram.GetMe(ctx)
	if err != nil {
		return fmt.Errorf("read Telegram bot identity: %w", err)
	}
	if bot.ID == 0 || strings.TrimSpace(bot.Username) == "" {
		return errors.New("Telegram bot identity has no ID or username")
	}
	if err = a.handler.initialize(ctx, bot); err != nil {
		a.logger.WarnContext(ctx, "failed to prune expired selections", slogx.Error(err))
	}

	var offset int64
	for {
		updates, pollErr := a.telegram.GetUpdates(ctx, offset, int(a.config.PollTimeout/time.Second))
		if pollErr != nil {
			if ctx.Err() != nil {
				return nil
			}
			a.logger.ErrorContext(ctx, "failed to poll Telegram", slogx.Error(pollErr))
			if waitErr := wait(ctx, pollRetryDelay); waitErr != nil {
				return nil
			}
			continue
		}
		for _, update := range updates {
			if update.UpdateID >= offset {
				offset = update.UpdateID + 1
			}
			a.dispatch(ctx, update)
		}
	}
}

func (a *App) dispatch(ctx context.Context, update telegram.Update) {
	switch {
	case update.Message != nil:
		message := *update.Message
		if !a.isAllowed(message.Chat.ID) {
			if command, ok := commands.Parse(strings.TrimSpace(message.Text)); ok &&
				command.Name == "connect" &&
				(command.Target == "" || command.Target == commands.NormalizeUsername(a.handler.bot.Username)) {
				a.logger.WarnContext(ctx, "rejected /connect from a Telegram chat outside the allowlist",
					slog.Int64("telegram.chat.id", message.Chat.ID))
			}
			return
		}
		if message.From != nil && message.From.IsBot {
			return
		}
		key, ok := messageTopicKey(message)
		if !ok {
			return
		}
		// A stop must reach the current request while the topic worker is busy polling it.
		if command, ok := commands.Parse(message.Text); ok && command.Name == "stop" {
			if command.Target == "" || command.Target == commands.NormalizeUsername(a.handler.bot.Username) {
				a.handler.stopPrompt(ctx, key, message, command.Target != "")
			}
			return
		}
		if !a.dispatcher.enqueue(ctx, key, func(jobCtx context.Context) { a.handler.handleMessage(jobCtx, message) }) {
			a.logger.WarnContext(ctx, "failed to enqueue Telegram message",
				slog.Int64("telegram.chat.id", key.ChatID), slog.Int64("telegram.message_thread.id", key.ThreadID))
		}
	case update.CallbackQuery != nil && update.CallbackQuery.Message != nil:
		callback := *update.CallbackQuery
		message := *callback.Message
		if !a.isAllowed(message.Chat.ID) {
			return
		}
		key := model.TopicKey{ChatID: message.Chat.ID, ThreadID: message.MessageThreadID}
		if !a.dispatcher.enqueue(ctx, key, func(jobCtx context.Context) { a.handler.handleCallback(jobCtx, callback) }) {
			a.logger.WarnContext(ctx, "failed to enqueue Telegram callback",
				slog.Int64("telegram.chat.id", key.ChatID), slog.Int64("telegram.message_thread.id", key.ThreadID))
		}
	}
}

func messageTopicKey(message telegram.Message) (model.TopicKey, bool) {
	if !message.Chat.IsForum {
		return model.TopicKey{}, false
	}
	return model.TopicKey{ChatID: message.Chat.ID, ThreadID: message.MessageThreadID}, true
}

func (a *App) isAllowed(chatID int64) bool {
	_, ok := a.allowed[chatID]
	return ok
}

func wait(ctx context.Context, delay time.Duration) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}
