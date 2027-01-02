package api

import (
	"context"
	"errors"
	"io/fs"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/crewhatch/crewhatch/internal/bots"
	"github.com/crewhatch/crewhatch/internal/chat"
	"github.com/crewhatch/crewhatch/internal/config"
	"github.com/crewhatch/crewhatch/internal/db"
	"github.com/crewhatch/crewhatch/internal/hub"
	"github.com/crewhatch/crewhatch/internal/jobs"
	"github.com/crewhatch/crewhatch/internal/model"
	"github.com/crewhatch/crewhatch/internal/providers"
	"github.com/crewhatch/crewhatch/internal/roles"
	"github.com/crewhatch/crewhatch/internal/tools"
)

// New puts the server together. Call stop when it is done. Tests pass a model
// that answers for every team. Otherwise each team uses the one it connected.
func New(ctx context.Context, cfg *config.Config, roleFiles, web fs.FS, m model.Model) (s *Server, stop func(), err error) {
	box, err := tools.NewBox(cfg.Secret)
	if err != nil {
		return nil, nil, err
	}
	cat, err := roles.Load(roleFiles)
	if err != nil {
		return nil, nil, err
	}
	pool, err := pgxpool.New(ctx, cfg.DatabaseURL)
	if err != nil {
		return nil, nil, err
	}
	if err := db.Migrate(ctx, pool); err != nil {
		pool.Close()
		return nil, nil, err
	}
	h := hub.New()
	c := chat.New(pool, h)
	j := jobs.New(c)
	t := tools.New(c, cat, box, cfg.LocalTools)
	p := providers.New(c.Pool, t)
	modelFor := p.ModelFor
	if m != nil {
		modelFor = func(context.Context, uuid.UUID) (model.Model, error) { return m, nil }
	}
	e, err := bots.New(c, j, t, cat, modelFor)
	if err == nil && cfg.EmbedURL != "" {
		e.EnableSemanticMemory(ctx, cfg.EmbedURL)
	}
	if err == nil {
		err = t.CloseInterrupted(ctx)
	}
	if err == nil {
		err = e.Run(ctx)
	}
	if err != nil {
		pool.Close()
		return nil, nil, err
	}
	tidy, cancel := context.WithCancel(ctx)
	go func() {
		t := time.NewTicker(time.Hour)
		defer t.Stop()
		for {
			if err := errors.Join(c.Q.DeleteExpired(tidy), c.Q.DeleteUnsentFiles(tidy)); err != nil && tidy.Err() == nil {
				slog.Warn("couldn't clear old sessions and files", "error", err)
			}
			select {
			case <-tidy.Done():
				return
			case <-t.C:
			}
		}
	}()
	s = &Server{Config: cfg, Q: c.Q, Chat: c, Hub: h, Bots: e, Jobs: j, Tools: t, Catalog: cat, Providers: p, Web: web}
	return s, func() {
		cancel()
		wait, done := context.WithTimeout(context.Background(), 10*time.Second)
		defer done()
		e.Stop(wait)
		pool.Close()
	}, nil
}
