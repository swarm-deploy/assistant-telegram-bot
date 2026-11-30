package sqlite

import (
	"context"
	"errors"
	"path/filepath"
	"testing"
	"time"

	"github.com/swarm-deploy/assistant-telegram-bot/internal/model"
	"github.com/swarm-deploy/assistant-telegram-bot/internal/repository"
)

func TestTopicLifecycle(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, err := Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	key := model.TopicKey{ChatID: -1001, ThreadID: 42}

	if _, found, findErr := store.Find(ctx, key); findErr != nil || found {
		t.Fatalf("Find() = found %v, error %v", found, findErr)
	}
	topic, err := store.Connect(ctx, key)
	if err != nil {
		t.Fatal(err)
	}
	if topic.ChatID != key.ChatID || topic.ThreadID != key.ThreadID ||
		topic.Mode != model.TopicModeConnected || topic.ConversationID != "" {
		t.Fatalf("Connect() = %#v", topic)
	}
	if err = store.SetConversation(ctx, key, "conversation-1"); err != nil {
		t.Fatal(err)
	}
	topic, found, err := store.Find(ctx, key)
	if err != nil || !found || topic.ConversationID != "conversation-1" {
		t.Fatalf("Find() = %#v, found %v, error %v", topic, found, err)
	}
	if err = store.ResetConversation(ctx, key); err != nil {
		t.Fatal(err)
	}
	topic, _, err = store.Find(ctx, key)
	if err != nil || topic.ConversationID != "" {
		t.Fatalf("Find() after reset = %#v, error %v", topic, err)
	}
	if err = store.Disconnect(ctx, key); err != nil {
		t.Fatal(err)
	}
	if err = store.ResetConversation(ctx, key); !errors.Is(err, repository.ErrNotFound) {
		t.Fatalf("ResetConversation() error = %v", err)
	}
}

func TestMentionTopicCanBePromotedWithoutLosingConversation(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, err := Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	key := model.TopicKey{ChatID: -1001, ThreadID: 84}

	topic, err := store.ConnectMention(ctx, key)
	if err != nil || topic.Mode != model.TopicModeMentionsOnly {
		t.Fatalf("ConnectMention() = %#v, error %v", topic, err)
	}
	if err = store.SetConversation(ctx, key, "conversation-1"); err != nil {
		t.Fatal(err)
	}
	topic, err = store.Connect(ctx, key)
	if err != nil || topic.Mode != model.TopicModeConnected || topic.ConversationID != "conversation-1" {
		t.Fatalf("Connect() = %#v, error %v", topic, err)
	}
}

func TestMigrationsAreNotRepeated(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	path := filepath.Join(t.TempDir(), "bot.db")
	store, err := Open(ctx, path)
	if err != nil {
		t.Fatal(err)
	}
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = Open(ctx, path)
	if err != nil {
		t.Fatalf("second Open() error = %v", err)
	}
	var applied int
	if err = store.db.QueryRowContext(ctx, `
		SELECT COUNT(*)
		FROM goose_db_version
		WHERE version_id > 0 AND is_applied = 1
	`).Scan(&applied); err != nil {
		t.Fatal(err)
	}
	if applied != 1 {
		t.Fatalf("applied migrations = %d, want 1", applied)
	}
	_ = store.Close()
}

func TestSelectionConsume(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, err := Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	now := time.Now().UTC()
	selection := model.Selection{
		ID: "option-1", ChatID: -1001, ThreadID: 42, ConversationID: "conversation-1",
		Value: "yes", CreatedAt: now, ExpiresAt: now.Add(time.Hour),
	}
	if err = store.Save(ctx, selection); err != nil {
		t.Fatal(err)
	}
	consumed, found, err := store.Consume(ctx, selection.ID)
	if err != nil || !found {
		t.Fatalf("Consume() = found %v, error %v", found, err)
	}
	if consumed.Value != selection.Value || consumed.ConversationID != selection.ConversationID {
		t.Fatalf("Consume() = %#v", consumed)
	}
	if _, found, err = store.Consume(ctx, selection.ID); err != nil || found {
		t.Fatalf("second Consume() = found %v, error %v", found, err)
	}
}

func TestSelectionExpired(t *testing.T) {
	t.Parallel()
	ctx := context.Background()
	store, err := Open(ctx, ":memory:")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	now := time.Now().UTC()
	selection := model.Selection{
		ID: "expired", ChatID: -1001, ThreadID: 42, ConversationID: "conversation-1",
		Value: "no", CreatedAt: now.Add(-time.Hour), ExpiresAt: now.Add(-time.Minute),
	}
	if err = store.Save(ctx, selection); err != nil {
		t.Fatal(err)
	}
	if _, found, err := store.Consume(ctx, selection.ID); err != nil || found {
		t.Fatalf("Consume() = found %v, error %v", found, err)
	}
	if err = store.Prune(ctx); err != nil {
		t.Fatal(err)
	}
}
