package commands

import (
	"context"
	"log/slog"
	"time"

	"github.com/cappuccinotm/slogx"
	"github.com/swarm-deploy/assistant-telegram-bot/internal/model"
	"github.com/swarm-deploy/assistant-telegram-bot/internal/repository"
	"github.com/swarm-deploy/assistant-telegram-bot/internal/swarmdeploy"
	"github.com/swarm-deploy/assistant-telegram-bot/internal/telegram"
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

type baseComponent struct {
	sender sender
	logger *slog.Logger
}

func (c baseComponent) sendError(ctx context.Context, key model.TopicKey, message string, err error) {
	c.logger.ErrorContext(ctx, message, slogx.Error(err))
	c.sender.Send(ctx, key, message, nil)
}

// New constructs the command components and their router.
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
	base := baseComponent{sender: messageSender, logger: logger}
	return newHandler(
		connectCommand{baseComponent: base, topics: topics},
		newChatCommand{baseComponent: base, topics: topics},
		resumeCommand{
			baseComponent: base,
			selectionTTL:  cfg.SelectionTTL,
			assistant:     assistantClient,
			topics:        topics,
			selections:    selections,
			telegram:      telegramClient,
			newID:         newID,
		},
		disconnectCommand{baseComponent: base, topics: topics},
		helpCommand{sender: messageSender},
	)
}

func addressed(bot telegram.User, name string) string {
	return "/" + name + "@" + bot.Username
}
