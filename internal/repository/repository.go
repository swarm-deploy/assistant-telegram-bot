package repository

import (
	"context"
	"errors"

	"github.com/swarm-deploy/assistant-telegram-bot/internal/model"
)

// ErrNotFound indicates that an update targeted a missing model.
var ErrNotFound = errors.New("model not found")

// Topic persists Telegram topic bindings and their active assistant chat.
type Topic interface {
	Connect(ctx context.Context, key model.TopicKey) (model.Topic, error)
	ConnectMention(ctx context.Context, key model.TopicKey) (model.Topic, error)
	Find(ctx context.Context, key model.TopicKey) (model.Topic, bool, error)
	SetConversation(ctx context.Context, key model.TopicKey, conversationID string) error
	ResetConversation(ctx context.Context, key model.TopicKey) error
	Disconnect(ctx context.Context, key model.TopicKey) error
}

// Selection persists Telegram callback tokens for assistant choices.
type Selection interface {
	Save(ctx context.Context, selection model.Selection) error
	Consume(ctx context.Context, id string) (model.Selection, bool, error)
	Prune(ctx context.Context) error
}
