ALTER TABLE telegram_topics
    ADD COLUMN mode TEXT NOT NULL DEFAULT 'connected'
    CHECK (mode IN ('connected', 'mentions_only'));
