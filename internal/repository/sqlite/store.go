package sqlite

import (
	"context"
	"database/sql"
	"embed"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"

	"github.com/doug-martin/goqu/v9"
	_ "github.com/doug-martin/goqu/v9/dialect/sqlite3"
	"github.com/swarm-deploy/assistant-telegram-bot/internal/model"
	"github.com/swarm-deploy/assistant-telegram-bot/internal/repository"
	"go.opentelemetry.io/otel"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
	_ "modernc.org/sqlite"
)

const tracerName = "github.com/swarm-deploy/assistant-telegram-bot/internal/repository/sqlite"

//go:embed migrations/*.sql
var migrations embed.FS

// Store implements model repositories on top of SQLite.
type Store struct {
	db      *sql.DB
	dialect goqu.DialectWrapper
	tracer  trace.Tracer
}

// Open opens SQLite, applies connection pragmas and runs schema migrations.
func Open(ctx context.Context, path string) (*Store, error) {
	if path != ":memory:" {
		if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
			return nil, fmt.Errorf("create storage directory: %w", err)
		}
	}

	db, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("open SQLite: %w", err)
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)

	store := &Store{db: db, dialect: goqu.Dialect("sqlite3"), tracer: otel.Tracer(tracerName)}
	if err = store.configure(ctx, path); err != nil {
		_ = db.Close()
		return nil, err
	}
	if err = store.migrate(ctx); err != nil {
		_ = db.Close()
		return nil, err
	}
	return store, nil
}

// Close closes the underlying database.
func (s *Store) Close() error {
	return s.db.Close()
}

func (s *Store) configure(ctx context.Context, path string) error {
	pragmas := []string{"PRAGMA foreign_keys = ON", "PRAGMA busy_timeout = 5000"}
	if path != ":memory:" {
		pragmas = append(pragmas, "PRAGMA journal_mode = WAL")
	}
	for _, statement := range pragmas {
		if _, err := s.db.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("configure SQLite: %w", err)
		}
	}
	return nil
}

func (s *Store) migrate(ctx context.Context) error {
	if _, err := s.db.ExecContext(ctx, `
		CREATE TABLE IF NOT EXISTS schema_migrations (
			name TEXT PRIMARY KEY,
			applied_at INTEGER NOT NULL
		)
	`); err != nil {
		return fmt.Errorf("create migration history: %w", err)
	}
	entries, err := fs.ReadDir(migrations, "migrations")
	if err != nil {
		return fmt.Errorf("read migrations: %w", err)
	}
	sort.Slice(entries, func(i, j int) bool { return entries[i].Name() < entries[j].Name() })
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".sql") {
			continue
		}
		var applied int
		if err = s.db.QueryRowContext(
			ctx,
			"SELECT COUNT(*) FROM schema_migrations WHERE name = ?",
			entry.Name(),
		).Scan(&applied); err != nil {
			return fmt.Errorf("check migration %s: %w", entry.Name(), err)
		}
		if applied != 0 {
			continue
		}
		contents, readErr := migrations.ReadFile("migrations/" + entry.Name())
		if readErr != nil {
			return fmt.Errorf("read migration %s: %w", entry.Name(), readErr)
		}
		tx, beginErr := s.db.BeginTx(ctx, nil)
		if beginErr != nil {
			return fmt.Errorf("begin migration %s: %w", entry.Name(), beginErr)
		}
		if _, execErr := tx.ExecContext(ctx, string(contents)); execErr != nil {
			_ = tx.Rollback()
			return fmt.Errorf("apply migration %s: %w", entry.Name(), execErr)
		}
		if _, execErr := tx.ExecContext(
			ctx,
			"INSERT INTO schema_migrations (name, applied_at) VALUES (?, ?)",
			entry.Name(), time.Now().UTC().UnixMilli(),
		); execErr != nil {
			_ = tx.Rollback()
			return fmt.Errorf("record migration %s: %w", entry.Name(), execErr)
		}
		if commitErr := tx.Commit(); commitErr != nil {
			return fmt.Errorf("commit migration %s: %w", entry.Name(), commitErr)
		}
	}
	return nil
}

// Connect creates a topic binding if needed and returns its current state.
func (s *Store) Connect(ctx context.Context, key model.TopicKey) (model.Topic, error) {
	return s.connect(ctx, key, model.TopicModeConnected)
}

// ConnectMention creates a mention-only topic binding without downgrading a connected topic.
func (s *Store) ConnectMention(ctx context.Context, key model.TopicKey) (model.Topic, error) {
	return s.connect(ctx, key, model.TopicModeMentionsOnly)
}

func (s *Store) connect(ctx context.Context, key model.TopicKey, mode model.TopicMode) (model.Topic, error) {
	ctx, span := s.start(ctx, "Topic.Connect", key)
	defer span.End()
	now := time.Now().UTC()
	query, args, err := s.dialect.Insert("telegram_topics").Rows(goqu.Record{
		"chat_id": key.ChatID, "thread_id": key.ThreadID, "mode": mode, "conversation_id": "",
		"created_at": now.UnixMilli(), "updated_at": now.UnixMilli(),
	}).OnConflict(goqu.DoNothing()).Prepared(true).ToSQL()
	if err != nil {
		return model.Topic{}, s.record(span, fmt.Errorf("build connect topic query: %w", err))
	}
	if _, err = s.db.ExecContext(ctx, query, args...); err != nil {
		return model.Topic{}, s.record(span, fmt.Errorf("connect topic: %w", err))
	}
	if mode == model.TopicModeConnected {
		query, args, err = s.dialect.Update("telegram_topics").Set(goqu.Record{
			"mode": model.TopicModeConnected,
		}).Where(goqu.Ex{"chat_id": key.ChatID, "thread_id": key.ThreadID}).Prepared(true).ToSQL()
		if err != nil {
			return model.Topic{}, s.record(span, fmt.Errorf("build promote topic query: %w", err))
		}
		if _, err = s.db.ExecContext(ctx, query, args...); err != nil {
			return model.Topic{}, s.record(span, fmt.Errorf("promote topic: %w", err))
		}
	}
	topic, found, err := s.find(ctx, key)
	if err != nil {
		return model.Topic{}, s.record(span, err)
	}
	if !found {
		return model.Topic{}, s.record(span, repository.ErrNotFound)
	}
	return topic, nil
}

// Find returns a topic binding by key.
func (s *Store) Find(ctx context.Context, key model.TopicKey) (model.Topic, bool, error) {
	ctx, span := s.start(ctx, "Topic.Find", key)
	defer span.End()
	topic, found, err := s.find(ctx, key)
	if err != nil {
		return model.Topic{}, false, s.record(span, err)
	}
	return topic, found, nil
}

func (s *Store) find(ctx context.Context, key model.TopicKey) (model.Topic, bool, error) {
	query, args, err := s.dialect.From("telegram_topics").
		Select("chat_id", "thread_id", "mode", "conversation_id", "created_at", "updated_at").
		Where(goqu.Ex{"chat_id": key.ChatID, "thread_id": key.ThreadID}).Prepared(true).ToSQL()
	if err != nil {
		return model.Topic{}, false, fmt.Errorf("build find topic query: %w", err)
	}
	var topic model.Topic
	var createdAt, updatedAt int64
	err = s.db.QueryRowContext(ctx, query, args...).Scan(
		&topic.ChatID, &topic.ThreadID, &topic.Mode, &topic.ConversationID, &createdAt, &updatedAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return model.Topic{}, false, nil
	}
	if err != nil {
		return model.Topic{}, false, fmt.Errorf("find topic: %w", err)
	}
	topic.CreatedAt = time.UnixMilli(createdAt).UTC()
	topic.UpdatedAt = time.UnixMilli(updatedAt).UTC()
	return topic, true, nil
}

// SetConversation changes the active assistant conversation of a connected topic.
func (s *Store) SetConversation(ctx context.Context, key model.TopicKey, conversationID string) error {
	ctx, span := s.start(ctx, "Topic.SetConversation", key)
	defer span.End()
	query, args, err := s.dialect.Update("telegram_topics").Set(goqu.Record{
		"conversation_id": conversationID, "updated_at": time.Now().UTC().UnixMilli(),
	}).Where(goqu.Ex{"chat_id": key.ChatID, "thread_id": key.ThreadID}).Prepared(true).ToSQL()
	if err != nil {
		return s.record(span, fmt.Errorf("build set conversation query: %w", err))
	}
	result, err := s.db.ExecContext(ctx, query, args...)
	if err != nil {
		return s.record(span, fmt.Errorf("set conversation: %w", err))
	}
	if err = requireChanged(result); err != nil {
		return s.record(span, err)
	}
	return nil
}

// ResetConversation clears the active assistant conversation of a connected topic.
func (s *Store) ResetConversation(ctx context.Context, key model.TopicKey) error {
	return s.SetConversation(ctx, key, "")
}

// Disconnect deletes a topic binding.
func (s *Store) Disconnect(ctx context.Context, key model.TopicKey) error {
	ctx, span := s.start(ctx, "Topic.Disconnect", key)
	defer span.End()
	query, args, err := s.dialect.Delete("telegram_topics").
		Where(goqu.Ex{"chat_id": key.ChatID, "thread_id": key.ThreadID}).Prepared(true).ToSQL()
	if err != nil {
		return s.record(span, fmt.Errorf("build disconnect topic query: %w", err))
	}
	result, err := s.db.ExecContext(ctx, query, args...)
	if err != nil {
		return s.record(span, fmt.Errorf("disconnect topic: %w", err))
	}
	if err = requireChanged(result); err != nil {
		return s.record(span, err)
	}
	return nil
}

// Save stores one assistant selection callback.
func (s *Store) Save(ctx context.Context, selection model.Selection) error {
	ctx, span := s.start(ctx, "Selection.Save", model.TopicKey{ChatID: selection.ChatID, ThreadID: selection.ThreadID})
	defer span.End()
	query, args, err := s.dialect.Insert("assistant_selections").Rows(goqu.Record{
		"id": selection.ID, "chat_id": selection.ChatID, "thread_id": selection.ThreadID,
		"conversation_id": selection.ConversationID, "value": selection.Value,
		"expires_at": selection.ExpiresAt.UTC().UnixMilli(), "created_at": selection.CreatedAt.UTC().UnixMilli(),
	}).Prepared(true).ToSQL()
	if err != nil {
		return s.record(span, fmt.Errorf("build save selection query: %w", err))
	}
	if _, err = s.db.ExecContext(ctx, query, args...); err != nil {
		return s.record(span, fmt.Errorf("save selection: %w", err))
	}
	return nil
}

// Consume atomically reads and deletes a non-expired selection callback.
func (s *Store) Consume(ctx context.Context, id string) (model.Selection, bool, error) {
	ctx, span := s.tracer.Start(ctx, "Selection.Consume", trace.WithAttributes(attribute.String("selection.id", id)))
	defer span.End()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return model.Selection{}, false, s.record(span, fmt.Errorf("begin consume selection: %w", err))
	}
	defer func() { _ = tx.Rollback() }()

	query, args, err := s.dialect.From("assistant_selections").
		Select("id", "chat_id", "thread_id", "conversation_id", "value", "expires_at", "created_at").
		Where(goqu.Ex{"id": id}, goqu.C("expires_at").Gt(time.Now().UTC().UnixMilli())).Prepared(true).ToSQL()
	if err != nil {
		return model.Selection{}, false, s.record(span, fmt.Errorf("build consume selection query: %w", err))
	}
	var selection model.Selection
	var expiresAt, createdAt int64
	err = tx.QueryRowContext(ctx, query, args...).Scan(
		&selection.ID, &selection.ChatID, &selection.ThreadID, &selection.ConversationID,
		&selection.Value, &expiresAt, &createdAt,
	)
	if errors.Is(err, sql.ErrNoRows) {
		return model.Selection{}, false, nil
	}
	if err != nil {
		return model.Selection{}, false, s.record(span, fmt.Errorf("read selection: %w", err))
	}
	selection.ExpiresAt = time.UnixMilli(expiresAt).UTC()
	selection.CreatedAt = time.UnixMilli(createdAt).UTC()

	deleteQuery, deleteArgs, err := s.dialect.Delete("assistant_selections").Where(goqu.Ex{"id": id}).Prepared(true).ToSQL()
	if err != nil {
		return model.Selection{}, false, s.record(span, fmt.Errorf("build delete selection query: %w", err))
	}
	if _, err = tx.ExecContext(ctx, deleteQuery, deleteArgs...); err != nil {
		return model.Selection{}, false, s.record(span, fmt.Errorf("delete selection: %w", err))
	}
	if err = tx.Commit(); err != nil {
		return model.Selection{}, false, s.record(span, fmt.Errorf("commit consume selection: %w", err))
	}
	return selection, true, nil
}

// Prune removes expired assistant selection callbacks.
func (s *Store) Prune(ctx context.Context) error {
	ctx, span := s.tracer.Start(ctx, "Selection.Prune")
	defer span.End()
	query, args, err := s.dialect.Delete("assistant_selections").
		Where(goqu.C("expires_at").Lte(time.Now().UTC().UnixMilli())).Prepared(true).ToSQL()
	if err != nil {
		return s.record(span, fmt.Errorf("build prune selections query: %w", err))
	}
	if _, err = s.db.ExecContext(ctx, query, args...); err != nil {
		return s.record(span, fmt.Errorf("prune selections: %w", err))
	}
	return nil
}

func (s *Store) start(ctx context.Context, name string, key model.TopicKey) (context.Context, trace.Span) {
	return s.tracer.Start(ctx, name, trace.WithAttributes(
		attribute.Int64("telegram.chat.id", key.ChatID),
		attribute.Int64("telegram.message_thread.id", key.ThreadID),
	))
}

func (s *Store) record(span trace.Span, err error) error {
	if err != nil {
		span.RecordError(err)
		span.SetStatus(codes.Error, err.Error())
	}
	return err
}

func requireChanged(result sql.Result) error {
	rows, err := result.RowsAffected()
	if err != nil {
		return fmt.Errorf("read affected rows: %w", err)
	}
	if rows == 0 {
		return repository.ErrNotFound
	}
	return nil
}
