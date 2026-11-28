package model

import "time"

// Selection stores an assistant option behind a short Telegram callback token.
type Selection struct {
	ID             string
	ChatID         int64
	ThreadID       int64
	ConversationID string
	Value          string
	ExpiresAt      time.Time
	CreatedAt      time.Time
}
