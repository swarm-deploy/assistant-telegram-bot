package model

import "time"

// TopicMode controls which messages in a Telegram topic are handled by the bot.
type TopicMode string

const (
	// TopicModeConnected handles every text message in the topic.
	TopicModeConnected TopicMode = "connected"
	// TopicModeMentionsOnly handles only messages that mention the bot.
	TopicModeMentionsOnly TopicMode = "mentions_only"
)

// Topic identifies one Telegram forum topic connected to an assistant chat.
type Topic struct {
	ChatID         int64
	ThreadID       int64
	Mode           TopicMode
	ConversationID string
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

// TopicKey uniquely identifies a Telegram forum topic.
type TopicKey struct {
	ChatID   int64
	ThreadID int64
}
