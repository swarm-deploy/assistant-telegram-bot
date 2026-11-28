package model

import "time"

// Topic identifies one Telegram forum topic connected to an assistant chat.
type Topic struct {
	ChatID         int64
	ThreadID       int64
	ConversationID string
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

// TopicKey uniquely identifies a Telegram forum topic.
type TopicKey struct {
	ChatID   int64
	ThreadID int64
}
