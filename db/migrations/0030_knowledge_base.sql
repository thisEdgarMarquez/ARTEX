-- Native knowledge base: the user's own vulnerability reports and techniques,
-- retrievable by agents via a BM25-reranked tsvector recall (see ragstore/).
-- 'simple' text search config deliberately (no stemming): report content is
-- full of CVE ids, tool names and payload fragments that stemming would distort.
--
-- pg_trgm backs the UI's own free-text browse filter (Store.List, ILIKE on
-- title/content — a different, simpler query than the agent-facing recall
-- above): unindexed ILIKE measured ~140-165ms at 1800 items and degrades
-- further with volume; a trigram GIN index keeps it index-backed.
CREATE EXTENSION IF NOT EXISTS pg_trgm;

CREATE TABLE IF NOT EXISTS knowledge_items (
    id         BIGSERIAL PRIMARY KEY,
    type       TEXT NOT NULL CHECK (type IN ('vulnerability_report', 'technique')),
    title      TEXT NOT NULL,
    content    TEXT NOT NULL,
    tags       TEXT[] NOT NULL DEFAULT '{}',
    source     TEXT,
    created_by TEXT NOT NULL DEFAULT '',
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX IF NOT EXISTS idx_knowledge_items_type ON knowledge_items (type);
CREATE INDEX IF NOT EXISTS idx_knowledge_items_tags ON knowledge_items USING GIN (tags);
CREATE INDEX IF NOT EXISTS idx_knowledge_items_title_trgm ON knowledge_items USING GIN (title gin_trgm_ops);
CREATE INDEX IF NOT EXISTS idx_knowledge_items_content_trgm ON knowledge_items USING GIN (content gin_trgm_ops);

-- index_text carries the parent item's title + tags + this chunk's section
-- heading and content — everything the recall stage should match on. content
-- stays the clean chunk text handed back to the agent/UI; index_text only
-- backs tsv, so a query that only matches the report's title (never repeated
-- in the body) still recalls the right chunk instead of 0 results.
CREATE TABLE IF NOT EXISTS knowledge_chunks (
    id                BIGSERIAL PRIMARY KEY,
    knowledge_item_id BIGINT NOT NULL REFERENCES knowledge_items(id) ON DELETE CASCADE,
    chunk_index       INTEGER NOT NULL,
    section_heading   TEXT NOT NULL DEFAULT '',
    content           TEXT NOT NULL,
    index_text        TEXT NOT NULL DEFAULT '',
    token_count       INTEGER NOT NULL DEFAULT 0,
    tsv               TSVECTOR GENERATED ALWAYS AS (to_tsvector('simple', index_text)) STORED
);

CREATE INDEX IF NOT EXISTS idx_knowledge_chunks_item ON knowledge_chunks (knowledge_item_id);
CREATE INDEX IF NOT EXISTS idx_knowledge_chunks_tsv ON knowledge_chunks USING GIN (tsv);
