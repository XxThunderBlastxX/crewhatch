// Command crewhatch runs the Crewhatch server.
package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/crewhatch/crewhatch/internal/api"
	"github.com/crewhatch/crewhatch/internal/config"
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
	if len(os.Args) > 1 {
		if len(os.Args) != 3 || os.Args[1] != "reset-link" {
			return errors.New("use: crewhatch reset-link person@example.com")
		}
		link, err := api.ResetLink(ctx, cfg, os.Args[2])
		if err != nil {
			return err
		}
		fmt.Printf("Send this link only to %s. It works once, for 24 hours.\n%s\n", os.Args[2], link)
		return nil
	}
	// Not tied to ctx: bots get time to finish after Ctrl+C.
	s, done, err := api.New(context.Background(), cfg, rolefiles.FS, web.Files(), nil)
	if err != nil {
		return err
	}
	defer done()
	srv := &http.Server{Addr: cfg.Addr, Handler: s.Handler(), ReadHeaderTimeout: 10 * time.Second, IdleTimeout: 2 * time.Minute}
	failed := make(chan error, 1)
	go func() { failed <- srv.ListenAndServe() }()
	slog.Info("crewhatch is running", "open", cfg.PublicURL, "listening", cfg.Addr)
	if old := config.Retired(); len(old) > 0 {
		slog.Warn("these settings do nothing any more. Each team connects its AI provider in the app, under Settings", "settings", strings.Join(old, ", "))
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
