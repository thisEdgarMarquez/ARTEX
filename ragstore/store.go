// Package ragstore is the native knowledge base ARTEX agents search: the
// user's own vulnerability reports and techniques. Postgres pure (database/sql
// + pgx), same convention as package db. Retrieval is lexical, in two stages —
// see search.go — deliberately without embeddings/pgvector or any external
// call: the content indexed here can be sensitive client engagement data.
package ragstore

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// Item is one knowledge base entry: a vulnerability report or a technique,
// written in markdown.
type Item struct {
	ID        int64
	Type      string // "vulnerability_report" | "technique"
	Title     string
	Content   string
	Tags      []string
	Source    string
	CreatedBy string
	CreatedAt time.Time
	UpdatedAt time.Time
}

// ListFilter narrows List to a type, a tag, and/or a free-text match against
// title/content (ILIKE — this is the UI's own browse/filter box, not the
// agent-facing retrieval search in search.go).
type ListFilter struct {
	Type  string
	Tag   string
	Query string
}

// Store is the knowledge base's Postgres-backed CRUD + retrieval. db is the
// shared connection pool (the same *sql.DB package db opens); Store holds no
// state of its own, so constructing one is free.
type Store struct{ db *sql.DB }

// New wraps db. db must not be nil.
func New(db *sql.DB) *Store { return &Store{db: db} }

const validTypes = "'vulnerability_report' and 'technique'"

func validType(t string) bool { return t == "vulnerability_report" || t == "technique" }

// marshalStringArray builds a Postgres text[] literal (same convention as
// db.marshalStringArray — unexported there, so duplicated rather than
// depending on package db for one helper).
func marshalStringArray(items []string) string {
	if len(items) == 0 {
		return "{}"
	}
	escaped := make([]string, len(items))
	for i, s := range items {
		s = strings.ReplaceAll(s, `\`, `\\`)
		s = strings.ReplaceAll(s, `"`, `\"`)
		escaped[i] = `"` + s + `"`
	}
	return "{" + strings.Join(escaped, ",") + "}"
}

// unmarshalTags parses the array_to_json(tags)::text column convention this
// package reads tags with.
func unmarshalTags(raw string) []string {
	var out []string
	_ = json.Unmarshal([]byte(raw), &out)
	return out
}

// Create inserts an item and its chunks (see chunk.go) in one transaction.
func (s *Store) Create(ctx context.Context, it Item) (*Item, error) {
	if !validType(it.Type) {
		return nil, fmt.Errorf("knowledge item type must be one of %s, got %q", validTypes, it.Type)
	}
	title := strings.TrimSpace(it.Title)
	if title == "" {
		return nil, fmt.Errorf("title is required")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback() //nolint:errcheck // no-op after Commit
	out := it
	out.Title = title
	err = tx.QueryRowContext(ctx, `
INSERT INTO knowledge_items (type, title, content, tags, source, created_by)
VALUES ($1, $2, $3, $4::text[], $5, $6)
RETURNING id, created_at, updated_at`,
		it.Type, title, it.Content, marshalStringArray(it.Tags), it.Source, it.CreatedBy,
	).Scan(&out.ID, &out.CreatedAt, &out.UpdatedAt)
	if err != nil {
		return nil, fmt.Errorf("insert knowledge item: %w", err)
	}
	if err := insertChunks(ctx, tx, out.ID, title, it.Tags, out.Content); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &out, nil
}

// Update replaces an item's fields and re-chunks its content, in one
// transaction. Reports sql.ErrNoRows when id does not exist.
func (s *Store) Update(ctx context.Context, id int64, it Item) (*Item, error) {
	if !validType(it.Type) {
		return nil, fmt.Errorf("knowledge item type must be one of %s, got %q", validTypes, it.Type)
	}
	title := strings.TrimSpace(it.Title)
	if title == "" {
		return nil, fmt.Errorf("title is required")
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback() //nolint:errcheck // no-op after Commit
	out := it
	out.ID, out.Title = id, title
	err = tx.QueryRowContext(ctx, `
UPDATE knowledge_items
SET type = $1, title = $2, content = $3, tags = $4::text[], source = $5, updated_at = now()
WHERE id = $6
RETURNING created_at, updated_at`,
		it.Type, title, it.Content, marshalStringArray(it.Tags), it.Source, id,
	).Scan(&out.CreatedAt, &out.UpdatedAt)
	if err != nil {
		return nil, err // sql.ErrNoRows passes through for the caller to map to 404
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM knowledge_chunks WHERE knowledge_item_id = $1`, id); err != nil {
		return nil, fmt.Errorf("clear old chunks: %w", err)
	}
	if err := insertChunks(ctx, tx, id, title, it.Tags, out.Content); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return &out, nil
}

// insertChunks chunkMarkdown(content)s and inserts the result for itemID.
// index_text (title + tags + heading + content) is what tsv is generated
// from — a query that only matches the report's title or a tag, never
// repeated in the body, still recalls the chunk; content itself stays clean
// for display. token_count is a word-count proxy (chunkMarkdown's own unit),
// good enough for display — it is never used for ranking (BM25 tokenizes
// the content itself at search time).
func insertChunks(ctx context.Context, tx *sql.Tx, itemID int64, title string, tags []string, content string) error {
	prefix := title
	if len(tags) > 0 {
		prefix += " " + strings.Join(tags, " ")
	}
	for _, c := range chunkMarkdown(content) {
		words := len(strings.Fields(c.content))
		indexText := prefix + " " + c.heading + " " + c.content
		if _, err := tx.ExecContext(ctx, `
INSERT INTO knowledge_chunks (knowledge_item_id, chunk_index, section_heading, content, index_text, token_count)
VALUES ($1, $2, $3, $4, $5, $6)`,
			itemID, c.index, c.heading, c.content, indexText, words,
		); err != nil {
			return fmt.Errorf("insert chunk %d: %w", c.index, err)
		}
	}
	return nil
}

// Get returns one item by id. Reports sql.ErrNoRows when it does not exist.
func (s *Store) Get(ctx context.Context, id int64) (*Item, error) {
	var it Item
	var tagsJSON string
	err := s.db.QueryRowContext(ctx, `
SELECT id, type, title, content, array_to_json(tags)::text, COALESCE(source, ''), created_by, created_at, updated_at
FROM knowledge_items WHERE id = $1`, id,
	).Scan(&it.ID, &it.Type, &it.Title, &it.Content, &tagsJSON, &it.Source, &it.CreatedBy, &it.CreatedAt, &it.UpdatedAt)
	if err != nil {
		return nil, err
	}
	it.Tags = unmarshalTags(tagsJSON)
	return &it, nil
}

// Delete removes an item (its chunks cascade). Reports whether a row existed.
func (s *Store) Delete(ctx context.Context, id int64) (bool, error) {
	res, err := s.db.ExecContext(ctx, `DELETE FROM knowledge_items WHERE id = $1`, id)
	if err != nil {
		return false, err
	}
	n, err := res.RowsAffected()
	return n > 0, err
}

// List paginates items newest-first, optionally filtered by type, a single
// tag, and/or a free-text ILIKE match against title/content.
func (s *Store) List(ctx context.Context, filter ListFilter, limit, offset int) ([]Item, int, error) {
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	var where []string
	var args []any
	arg := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}
	if t := strings.TrimSpace(filter.Type); t != "" {
		where = append(where, "type = "+arg(t))
	}
	if tag := strings.TrimSpace(filter.Tag); tag != "" {
		where = append(where, "tags @> "+arg(marshalStringArray([]string{tag}))+"::text[]")
	}
	if q := strings.TrimSpace(filter.Query); q != "" {
		where = append(where, "(title ILIKE "+arg("%"+q+"%")+" OR content ILIKE "+arg("%"+q+"%")+")")
	}
	whereSQL := ""
	if len(where) > 0 {
		whereSQL = "WHERE " + strings.Join(where, " AND ")
	}
	var total int
	if err := s.db.QueryRowContext(ctx, `SELECT count(*) FROM knowledge_items `+whereSQL, args...).Scan(&total); err != nil {
		return nil, 0, fmt.Errorf("count knowledge items: %w", err)
	}
	limitArg, offsetArg := arg(limit), arg(offset)
	rows, err := s.db.QueryContext(ctx, `
SELECT id, type, title, content, array_to_json(tags)::text, COALESCE(source, ''), created_by, created_at, updated_at
FROM knowledge_items `+whereSQL+`
ORDER BY created_at DESC
LIMIT `+limitArg+` OFFSET `+offsetArg, args...)
	if err != nil {
		return nil, 0, fmt.Errorf("list knowledge items: %w", err)
	}
	defer rows.Close()
	var out []Item
	for rows.Next() {
		var it Item
		var tagsJSON string
		if err := rows.Scan(&it.ID, &it.Type, &it.Title, &it.Content, &tagsJSON, &it.Source, &it.CreatedBy, &it.CreatedAt, &it.UpdatedAt); err != nil {
			return nil, 0, fmt.Errorf("scan knowledge item: %w", err)
		}
		it.Tags = unmarshalTags(tagsJSON)
		out = append(out, it)
	}
	return out, total, rows.Err()
}
