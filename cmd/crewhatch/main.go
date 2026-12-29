// Command crewhatch runs the Crewhatch server.
package main

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"syscall"
	"time"

	"github.com/crewhatch/crewhatch/internal/api"
	"github.com/crewhatch/crewhatch/internal/config"
	"github.com/crewhatch/crewhatch/internal/model"
	rolefiles "github.com/crewhatch/crewhatch/roles"
	"github.com/crewhatch/crewhatch/web"
)

func main() {
	if err := run(); err != nil {
		slog.Error("crewhatch stopped", "error", err)
		os.Exit(1)
	}
}

func run() error {
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	cfg, err := config.Load()
	if err != nil {
		return err
	}
	m := model.New(cfg)
	// Not tied to ctx: bots get time to finish after Ctrl+C.
	s, done, err := api.New(context.Background(), cfg, rolefiles.FS, web.Files(), m)
	if err != nil {
		return err
	}
	defer done()
	srv := &http.Server{Addr: cfg.Addr, Handler: s.Handler(), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute}
	failed := make(chan error, 1)
	go func() { failed <- srv.ListenAndServe() }()
	slog.Info("crewhatch is running", "open", cfg.PublicURL, "listening", cfg.Addr, "model", m.Name())
	if !m.Real() {
		slog.Warn("no model is set, so bots give a fixed reply. See README.md to add one")
	}
	select {
	case err := <-failed:
		if !errors.Is(err, http.ErrServerClosed) {
			return err
		}
	case <-ctx.Done():
		wait, cancel := context.WithTimeout(context.Background(), 5*time.Second)
		defer cancel()
		srv.Shutdown(wait)
	}
	return nil
}
