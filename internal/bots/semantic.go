package bots

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"math"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/crewhatch/crewhatch/internal/db"
)

const embeddingModel = "all-minilm:22m"
const dimensions = 384

type semanticMemory struct {
	pool *pgxpool.Pool
	url  string
}

// EnableSemanticMemory is optional. Ordinary databases don't need the vector
// extension. This cache is derived data, never the source of a note or its ACL.
func (e *Engine) EnableSemanticMemory(ctx context.Context, url string) {
	_, err := e.Chat.Pool.Exec(ctx, `
CREATE EXTENSION IF NOT EXISTS vector;
CREATE TABLE IF NOT EXISTS note_embeddings (
    note_id uuid PRIMARY KEY REFERENCES notes(id) ON DELETE CASCADE,
    model text NOT NULL,
    embedding vector(384) NOT NULL
);
CREATE OR REPLACE FUNCTION invalidate_note_embedding() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
    DELETE FROM note_embeddings WHERE note_id = OLD.id;
    RETURN NEW;
END $$;
CREATE OR REPLACE TRIGGER note_embedding_changed AFTER UPDATE ON notes
FOR EACH ROW EXECUTE FUNCTION invalidate_note_embedding();`)
	if err != nil {
		slog.Warn("pgvector setup failed, using recent notes", "error", err)
		return
	}
	e.semantic = &semanticMemory{pool: e.Chat.Pool, url: url}
	slog.Info("semantic memory enabled", "model", embeddingModel)
}

// Only the administrator-configured local service receives text. Do not
// forward it through HTTP proxies or redirects.
var embedClient = &http.Client{
	Transport:     &http.Transport{MaxIdleConnsPerHost: 2, IdleConnTimeout: time.Minute},
	CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
}

func (m *semanticMemory) embed(ctx context.Context, input []string) ([]string, error) {
	// MiniLM is small. Using every visible CPU inside a VM can make a
	// short batch slower than the whole retrieval deadline.
	data, err := json.Marshal(map[string]any{
		"model": embeddingModel, "input": input,
		"options": map[string]int{"num_thread": 2},
	})
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, m.url+"/api/embed", bytes.NewReader(data))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	resp, err := embedClient.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("embedding server returned %d", resp.StatusCode)
	}
	var out struct{ Embeddings [][]float32 }
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&out); err != nil || len(out.Embeddings) != len(input) {
		return nil, errors.New("invalid embedding response")
	}
	vectors := make([]string, len(input))
	for i, v := range out.Embeddings {
		var norm float64
		for _, x := range v {
			norm += float64(x) * float64(x)
		}
		if len(v) != dimensions || norm == 0 || math.IsInf(norm, 0) {
			return nil, errors.New("invalid embedding dimensions or magnitude")
		}
		// pgvector accepts the JSON array syntax as its text format.
		b, err := json.Marshal(v)
		if err != nil {
			return nil, err
		}
		vectors[i] = string(b)
	}
	return vectors, nil
}

// rank receives only the notes already authorized by ListNotesForTurn. Both
// queries are restricted to those IDs, even on a warm cache. No query is saved.
func (m *semanticMemory) rank(parent context.Context, query string, notes []db.Note) ([]db.Note, error) {
	ctx, cancel := context.WithTimeout(parent, 5*time.Second)
	defer cancel()
	ids := make([]uuid.UUID, len(notes))
	byID := make(map[uuid.UUID]db.Note, len(notes))
	for i, n := range notes {
		ids[i] = n.ID
		byID[n.ID] = n
	}
	// Fill a bounded batch on each turn. Use the original order so the
	// newest and recently edited notes get indexed first.
	rows, err := m.pool.Query(ctx, `SELECT id FROM unnest($1::uuid[]) WITH ORDINALITY AS u(id,pos)
		WHERE NOT EXISTS (SELECT 1 FROM note_embeddings WHERE note_id=id AND model=$2)
		ORDER BY pos LIMIT 32`, ids, embeddingModel)
	if err != nil {
		return nil, err
	}
	missing, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return nil, err
	}
	text := []string{strings.TrimSpace(query)}
	for _, id := range missing {
		text = append(text, byID[id].Text)
	}
	vectors, err := m.embed(ctx, text)
	if err != nil {
		return nil, err
	}
	if len(missing) > 0 {
		// Recheck and lock the source version after slow model I/O. A racing
		// edit either excludes this vector or invalidates it via the trigger.
		batch := &pgx.Batch{}
		for i, id := range missing {
			batch.Queue(`INSERT INTO note_embeddings(note_id,model,embedding)
				SELECT id,$2,$3::text::vector FROM notes WHERE id=$1 AND updated_at=$4 FOR SHARE
				ON CONFLICT(note_id) DO UPDATE SET model=excluded.model, embedding=excluded.embedding`,
				id, embeddingModel, vectors[i+1], byID[id].UpdatedAt)
		}
		if err := m.pool.SendBatch(ctx, batch).Close(); err != nil {
			return nil, err
		}
	}
	rows, err = m.pool.Query(ctx, `SELECT note_id FROM note_embeddings
		WHERE note_id=ANY($1::uuid[]) AND model=$2
		ORDER BY embedding <=> $3::text::vector, note_id LIMIT 5`, ids, embeddingModel, vectors[0])
	if err != nil {
		return nil, err
	}
	best, err := pgx.CollectRows(rows, pgx.RowTo[uuid.UUID])
	if err != nil {
		return nil, err
	}
	// The closest matches come first, then everything else from newest to
	// oldest. told cuts the list where the prompt's space for notes ends.
	result := make([]db.Note, 0, len(notes))
	for _, id := range best {
		result = append(result, byID[id])
		delete(byID, id)
	}
	for _, n := range notes {
		if _, ok := byID[n.ID]; ok {
			result = append(result, n)
		}
	}
	return result, nil
}
