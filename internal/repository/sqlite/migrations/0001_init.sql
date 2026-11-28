CREATE TABLE IF NOT EXISTS telegram_topics (
    chat_id INTEGER NOT NULL,
    thread_id INTEGER NOT NULL,
    conversation_id TEXT NOT NULL DEFAULT '',
    created_at INTEGER NOT NULL,
    updated_at INTEGER NOT NULL,
    PRIMARY KEY (chat_id, thread_id)
);

CREATE TABLE IF NOT EXISTS assistant_selections (
    id TEXT PRIMARY KEY,
    chat_id INTEGER NOT NULL,
    thread_id INTEGER NOT NULL,
    conversation_id TEXT NOT NULL,
    value TEXT NOT NULL,
    expires_at INTEGER NOT NULL,
    created_at INTEGER NOT NULL
);

CREATE INDEX IF NOT EXISTS assistant_selections_expires_at_idx
    ON assistant_selections (expires_at);
