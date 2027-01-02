package api

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/crewhatch/crewhatch/internal/config"
	"github.com/crewhatch/crewhatch/internal/model"
)

// Run against a disposable PostgreSQL with vector installed. The model is
// deterministic so these checks don't depend on the quality of an embedding.
func TestSemanticMemory(t *testing.T) {
	if os.Getenv("CREWHATCH_TEST_VECTOR") == "" {
		t.Skip("set CREWHATCH_TEST_VECTOR=1 for pgvector tests")
	}
	var broken atomic.Bool
	var documents atomic.Int32
	embed := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/embed" || r.Method != "POST" {
			t.Error("unexpected embedding request")
		}
		var req struct {
			Input []string
			Model string
		}
		if json.NewDecoder(r.Body).Decode(&req) != nil || len(req.Input) == 0 || req.Model != "all-minilm:22m" {
			t.Error("invalid request")
			w.WriteHeader(400)
			return
		}
		if broken.Load() {
			w.WriteHeader(503)
			return
		}
		documents.Add(int32(len(req.Input) - 1))
		var vectors [][]float32
		for _, s := range req.Input {
			if strings.Contains(s, "private canary") {
				t.Error("sent unauthorized note for embedding")
			}
			v := make([]float32, 384)
			if strings.Contains(s, "travel") || strings.Contains(s, "airfare") {
				v[0] = 1
			} else {
				v[1] = 1
			}
			vectors = append(vectors, v)
		}
		json.NewEncoder(w).Encode(obj{"embeddings": vectors})
	}))
	defer embed.Close()
	c := &cast{play: map[string]func(context.Context, model.Request) (string, error){}}
	w := start(t, c, func(cfg *config.Config) { cfg.EmbedURL = embed.URL })
	a := w.signup("Asha")
	ws, ch := a.team("marketer")
	at := "/api/workspaces/" + ws + "/notes"
	add := func(level, text string) string {
		return a.do(201, "POST", at, obj{"text": text, "level": level})["id"].(string)
	}
	old := add("team", "Our airfare allowance is 400")
	for i := range 10 {
		add("team", fmt.Sprintf("Office supply %d", i))
	}
	add("private", "private canary airfare")
	ask := func() string {
		a.run(ch, "@Marketer what is the travel budget?")
		p := c.prompts("Marketer")
		return strings.Split(p[len(p)-1], "\n===\n")[0]
	}
	if p := ask(); !strings.Contains(p, "airfare allowance") || strings.Contains(p, "private canary") || strings.Index(p, "airfare") > strings.Index(p, "Office supply") || !strings.Contains(p, "Office supply 9") {
		t.Fatalf("wrong ranking or visibility: %s", p)
	}
	// Everything fits, so every note comes along, and only once.
	listed := func(p string) string {
		_, notes, _ := strings.Cut(p, "# What was saved to remember")
		notes, _, _ = strings.Cut(notes, "\n# ")
		return notes
	}
	p := listed(ask())
	if strings.Count(p, "airfare allowance") != 1 {
		t.Errorf("expected the best match once: %s", p)
	}
	for i := range 10 {
		if n := strings.Count(p, fmt.Sprintf("Office supply %d\n", i)); n != 1 {
			t.Errorf("office supply %d is listed %d times, want once", i, n)
		}
	}
	if documents.Load() != 11 {
		t.Fatalf("expected 11 authorized embeddings and cache reuse, got %d", documents.Load())
	}
	cached := func(want int) {
		var count int
		if err := w.s.Chat.Pool.QueryRow(context.Background(), "SELECT count(*) FROM note_embeddings WHERE note_id=$1", old).Scan(&count); err != nil || count != want {
			t.Fatalf("cached=%d want %d: %v", count, want, err)
		}
	}
	cached(1)
	a.do(204, "PUT", at+"/"+old, obj{"text": "Our airfare allowance is 500"})
	cached(0)
	if p := ask(); !strings.Contains(p, "allowance is 500") || strings.Contains(p, "allowance is 400") || documents.Load() != 12 {
		t.Error("edited note was not reindexed")
	}
	cached(1)
	a.do(204, "DELETE", at+"/"+old, nil)
	cached(0)
	broken.Store(true)
	if p := ask(); !strings.Contains(p, "Office supply 0") || strings.Contains(p, "airfare allowance") || strings.Contains(p, "private canary") {
		t.Error("fallback returned wrong notes")
	}
	broken.Store(false)

	// With more notes than fit, the match still comes first and the newest
	// fill the rest. The oldest are left out.
	add("team", "Our airfare allowance is 600")
	for i := range 25 {
		add("team", fmt.Sprintf("Long note %d %s", i, strings.Repeat("x", 450)))
	}
	p = listed(ask())
	if !strings.Contains(p, "allowance is 600") || strings.Index(p, "allowance") > strings.Index(p, "Long note") {
		t.Error("the best match should come first")
	}
	if n := strings.Count(p, "Long note "); n < 15 || !strings.Contains(p, "Long note 24 ") || strings.Contains(p, "Long note 5 ") {
		t.Errorf("expected the spare space to hold the newest notes, got %d", n)
	}
	if len(p) > 8<<10+200 {
		t.Errorf("notes take %d bytes", len(p))
	}
}

// Opt in separately to test a real local Ollama instance with synthetic data.
func TestLocalSemanticRecall(t *testing.T) {
	url := os.Getenv("CREWHATCH_TEST_OLLAMA")
	if url == "" {
		t.Skip("set CREWHATCH_TEST_OLLAMA to run the local model")
	}
	c := &cast{play: map[string]func(context.Context, model.Request) (string, error){}}
	w := start(t, c, func(cfg *config.Config) { cfg.EmbedURL = url })
	a := w.signup("Asha")
	ws, ch := a.team("marketer")
	for _, fact := range []string{
		"Employees receive twenty days of paid vacation each year.",
		"The design team uses navy blue for the main button.",
		"Our printers are on the third floor.",
		"The warehouse closes at six.",
		"The mobile app uses a dark theme.",
		"The web server uses Go.",
		"Our company logo shows a sparrow.",
		"The library opens on Mondays.",
		"The release manager is Jo.",
	} {
		a.do(201, "POST", "/api/workspaces/"+ws+"/notes", obj{"text": fact, "level": "team"})
	}
	a.run(ch, "@Marketer How much annual leave can staff take?")
	p := strings.Split(c.prompts("Marketer")[0], "\n===\n")[0]
	_, notes, found := strings.Cut(p, "# What was saved to remember")
	if !found || !strings.Contains(strings.Split(notes, "\n")[2], "paid vacation") {
		t.Fatalf("expected vacation policy first: %s", notes)
	}
	t.Log(strings.Split(notes, "\n")[2])
}
