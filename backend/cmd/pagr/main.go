// SPDX-License-Identifier: AGPL-3.0-only

// Command pagr is the single Pagr binary with serve, worker, and migrate
// modes. Phase 0 implements `serve` (with GET /healthz); `worker` and
// `migrate` are stubs that log a TODO and exit.
package main

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/Aboyisalive/Pagr/backend/internal/httpapi"
)

func main() {
	args := os.Args[1:]
	if len(args) == 0 {
		usage(os.Stderr)
		os.Exit(2)
	}

	logger := newLogger()

	switch args[0] {
	case "serve":
		if len(args) != 1 {
			usage(os.Stderr)
			os.Exit(2)
		}
		if err := serve(logger); err != nil {
			logger.Error("serve failed", "error", err)
			os.Exit(1)
		}
	case "worker":
		if len(args) != 1 {
			usage(os.Stderr)
			os.Exit(2)
		}
		// TODO(phase-1): run River workers (ingestion, generation) here.
		logger.Info("worker mode is not implemented yet (Phase 1): TODO run River workers")
	case "migrate":
		if len(args) != 1 {
			usage(os.Stderr)
			os.Exit(2)
		}
		// TODO(phase-1): apply goose migrations (and River migrations) here.
		logger.Info("migrate mode is not implemented yet (Phase 1): TODO run goose migrations")
	case "help", "-h", "--help":
		usage(os.Stdout)
	default:
		fmt.Fprintf(os.Stderr, "pagr: unknown mode %q\n", args[0])
		usage(os.Stderr)
		os.Exit(2)
	}
}

func usage(w io.Writer) {
	_, _ = fmt.Fprintln(w, "Usage: pagr <serve|worker|migrate>")
}

func serve(logger *slog.Logger) error {
	addr := os.Getenv("PAGR_HTTP_ADDR")
	if addr == "" {
		addr = ":8080"
	}

	srv := &http.Server{
		Addr:              addr,
		Handler:           httpapi.NewRouter(httpapi.Options{Logger: logger}),
		ReadHeaderTimeout: 5 * time.Second,
	}

	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	errCh := make(chan error, 1)
	go func() {
		logger.Info("serving", "addr", addr)
		errCh <- srv.ListenAndServe()
	}()

	select {
	case <-ctx.Done():
		shutdownCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		if err := srv.Shutdown(shutdownCtx); err != nil {
			return fmt.Errorf("shutdown: %w", err)
		}
		return nil
	case err := <-errCh:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return fmt.Errorf("serve: %w", err)
	}
}

func newLogger() *slog.Logger {
	var level slog.Level
	switch strings.ToLower(os.Getenv("PAGR_LOG_LEVEL")) {
	case "debug":
		level = slog.LevelDebug
	case "warn", "warning":
		level = slog.LevelWarn
	case "error":
		level = slog.LevelError
	default:
		level = slog.LevelInfo
	}
	return slog.New(slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: level}))
}
