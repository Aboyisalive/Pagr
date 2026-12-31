// SPDX-License-Identifier: AGPL-3.0-only

// Command pagr is the single Pagr binary with serve, worker, migrate,
// and migrate-blobs modes: config loading, goose + River migrations,
// the httpapi server (health/readyz, auth, notebooks, sources,
// provider connections), and the River worker (ingest + summarize +
// generation jobs).
package main

import (
	"context"
	"encoding/base64"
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

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/Aboyisalive/Pagr/backend/internal/auth"
	"github.com/Aboyisalive/Pagr/backend/internal/blobstore"
	"github.com/Aboyisalive/Pagr/backend/internal/config"
	"github.com/Aboyisalive/Pagr/backend/internal/db"
	"github.com/Aboyisalive/Pagr/backend/internal/httpapi"
	"github.com/Aboyisalive/Pagr/backend/internal/ingest"
	"github.com/Aboyisalive/Pagr/backend/internal/migrations"
	"github.com/Aboyisalive/Pagr/backend/internal/outputs"
	"github.com/Aboyisalive/Pagr/backend/internal/providers"
	"github.com/Aboyisalive/Pagr/backend/internal/retrieval"
)

func main() {
	args := os.Args[1:]
	if len(args) == 0 {
		usage(os.Stderr)
		os.Exit(2)
	}

	dryRun := false
	switch args[0] {
	case "serve", "worker", "migrate":
		if len(args) != 1 {
			usage(os.Stderr)
			os.Exit(2)
		}
	case "migrate-blobs":
		if len(args) == 2 && args[1] == "--dry-run" {
			dryRun = true
		} else if len(args) != 1 {
			usage(os.Stderr)
			os.Exit(2)
		}
	default:
		if args[0] == "help" || args[0] == "-h" || args[0] == "--help" {
			usage(os.Stdout)
			return
		}
		fmt.Fprintf(os.Stderr, "pagr: unknown mode %q\n", args[0])
		usage(os.Stderr)
		os.Exit(2)
	}

	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintf(os.Stderr, "pagr %s: invalid configuration: %v\n", args[0], err)
		os.Exit(1)
	}
	// Scrubbing logger (Phase 3): registered secrets can never reach
	// log output through this logger.
	var loggerSecrets []string
	if len(cfg.MasterKey) > 0 {
		loggerSecrets = append(loggerSecrets, base64.StdEncoding.EncodeToString(cfg.MasterKey))
	}
	if cfg.SidecarSecret != "" {
		loggerSecrets = append(loggerSecrets, cfg.SidecarSecret)
	}
	if cfg.SupabaseServiceKey != "" {
		loggerSecrets = append(loggerSecrets, cfg.SupabaseServiceKey)
	}
	logger := providers.NewScrubbingLogger(
		slog.NewJSONHandler(os.Stdout, &slog.HandlerOptions{Level: cfg.LogSlogLevel()}),
		loggerSecrets...,
	)
	logger.Info("configuration loaded", "config", cfg.String())

	var runErr error
	switch args[0] {
	case "serve":
		runErr = serve(cfg, logger)
	case "worker":
		runErr = worker(cfg, logger)
	case "migrate":
		runErr = migrate(cfg, logger)
	case "migrate-blobs":
		runErr = migrateBlobs(cfg, dryRun)
	}
	if runErr != nil {
		logger.Error("command failed", "mode", args[0], "error", runErr)
		os.Exit(1)
	}
}

func usage(w io.Writer) {
	_, _ = fmt.Fprintln(w, "Usage: pagr <serve|worker|migrate|migrate-blobs [--dry-run]>")
}

// openBlobStore builds the configured blob store. Unknown drivers
// (config validation already rejects them) are rejected here too.
func openBlobStore(cfg *config.Config) (blobstore.BlobStore, error) {
	switch cfg.BlobDriver {
	case config.BlobDriverLocal:
		return blobstore.NewLocal(cfg.BlobPath)
	case config.BlobDriverSupabase:
		return blobstore.NewSupabase(cfg.SupabaseURL, cfg.SupabaseServiceKey, cfg.SupabaseBucket)
	default:
		return nil, fmt.Errorf("blobstore: driver %q not implemented", cfg.BlobDriver)
	}
}

func serve(cfg *config.Config, logger *slog.Logger) error {
	ctx := context.Background()

	var pool *pgxpool.Pool
	if cfg.DatabaseURL != "" {
		dbPool, err := db.NewPool(ctx, cfg.DatabaseURL)
		if err != nil {
			return fmt.Errorf("create database pool: %w", err)
		}
		defer dbPool.Close()
		pool = dbPool

		pingCtx, cancel := context.WithTimeout(ctx, 5*time.Second)
		if err := dbPool.Ping(pingCtx); err != nil {
			// Keep serving: /healthz stays up and /readyz reports
			// not-ready until the database (and migrations) are in place.
			logger.Warn("database ping failed at startup; readyz will report not-ready", "error", err)
		} else {
			logger.Info("database connected")
		}
		cancel()
	}

	var blobs blobstore.BlobStore
	if store, err := openBlobStore(cfg); err != nil {
		logger.Warn("blob store unavailable", "driver", cfg.BlobDriver, "path", cfg.BlobPath, "error", err)
	} else {
		blobs = store
	}
	var enqueuer *ingest.Client
	if pool != nil {
		client, err := ingest.NewInsertClient(pool)
		if err != nil {
			logger.Warn("ingestion enqueue unavailable", "error", err)
		} else {
			enqueuer = client
		}
	}

	var pinger httpapi.DBPinger
	if pool != nil {
		pinger = pool
	}
	// Phase 5A retrieval embeds queries through the same sidecar the
	// worker uses; without a sidecar URL the endpoint answers 503.
	var embedder retrieval.Embedder
	var sidecarPinger httpapi.Pinger
	var captureOCR httpapi.CaptureOCRExtractor
	if cfg.SidecarURL != "" {
		sidecarClient := ingest.NewSidecarClient(cfg.SidecarURL, cfg.SidecarSecret)
		embedder = sidecarClient
		sidecarPinger = sidecarClient
		captureOCR = sidecarClient
	}
	// The converter is a separate service with an unauthenticated
	// /healthz, so a plain HTTP health pinger suffices (no secret,
	// unlike the sidecar client). Only wired when configured, so a
	// deployment without one reports not_configured in /readyz.
	var converterPinger httpapi.Pinger
	if cfg.ConverterURL != "" {
		converterPinger = httpHealthPinger{baseURL: cfg.ConverterURL}
	}
	// Worker backlog for /readyz: age of the oldest River job still
	// waiting to run. Query errors (e.g. river_job missing before
	// migrations) are returned, not fatal — /readyz degrades the
	// worker check instead of failing readiness.
	var workerBacklog func(ctx context.Context) (oldestSeconds float64, hasBacklog bool, err error)
	if pool != nil {
		workerBacklog = func(ctx context.Context) (float64, bool, error) {
			var oldest *float64
			// ::double precision pins EXTRACT's numeric result to a
			// float8 so it scans reliably into *float64.
			err := pool.QueryRow(ctx, `SELECT EXTRACT(EPOCH FROM now() - min(created_at))::double precision FROM river_job WHERE state IN ('available', 'retryable')`).Scan(&oldest)
			if err != nil {
				return 0, false, err
			}
			if oldest == nil {
				return 0, false, nil // no waiting jobs: NULL aggregate
			}
			return *oldest, true, nil
		}
	}
	srv := &http.Server{
		Addr: cfg.HTTPAddr,
		Handler: httpapi.NewRouter(httpapi.Options{
			Logger:        logger,
			DB:            pinger,
			Dev:           cfg.IsDev(),
			CORSOrigin:    cfg.CORSOrigin(),
			Pool:          pool,
			CookieName:    cfg.SessionCookieName,
			SecureCookies: cfg.IsProd(),
			AllowedOrigin: cfg.CORSOrigin(),
			PasswordParams: auth.PasswordParams{
				MemoryKiB:   cfg.Argon2MemoryKiB,
				Iterations:  cfg.Argon2Iterations,
				Parallelism: uint8(cfg.Argon2Parallelism),
			},
			SessionTTL:  cfg.SessionTTL,
			MasterKey:   cfg.MasterKey,
			MetaBaseURL: cfg.MetaBaseURL,
			BaseURL:     cfg.BaseURL,
			// Phase 3B OAuth (sign-in flows); callback URLs default to
			// the frontend settings routes unless overridden.
			OpenRouterCallbackURL: cfg.OpenRouterCallbackURL,
			ChatGPTCallbackURL:    cfg.ChatGPTCallbackURL,
			ChatGPTEnabled:        cfg.ChatGPTSIWCEnabled,
			ChatGPTHostID:         cfg.ChatGPTHostID,
			VoiceEnabled:          cfg.FeatureVoiceEnabled,
			CaptureEnabled:        cfg.FeatureCaptureEnabled,
			OCREnabled:            cfg.FeatureOCREnabled,
			CaptureQuotaBytes:     cfg.CaptureQuotaBytes,
			CaptureOCR:            captureOCR,
			StudyEnabled:          cfg.FeatureStudyEnabled,
			Blobs:                 blobs,
			Enqueuer:              enqueuer,
			MaxPDFBytes:           cfg.MaxPDFBytes(),
			Embedder:              embedder,
			RetrievalMinScore:     cfg.RetrievalMinScore,
			WebCrossReference:     cfg.WebCrossReference,
			Sidecar:               sidecarPinger,
			Converter:             converterPinger,
			WorkerBacklog:         workerBacklog,
			TrustedProxies:        cfg.TrustedProxies,
		}),
		ReadHeaderTimeout: 5 * time.Second,
	}

	signalCtx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	errCh := make(chan error, 1)
	go func() {
		logger.Info("serving", "addr", cfg.HTTPAddr)
		errCh <- srv.ListenAndServe()
	}()

	select {
	case <-signalCtx.Done():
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

// httpHealthPinger is the /readyz probe for a service whose only
// required surface is an unauthenticated GET /healthz (currently the
// document converter). It is deliberately not the sidecar client:
// the converter takes no shared secret and does no extraction work.
type httpHealthPinger struct {
	baseURL string
	// Client optionally overrides the HTTP client; nil means a fresh
	// short-timeout client per ping, like SidecarClient.Ping.
	Client *http.Client
}

func (p httpHealthPinger) Ping(ctx context.Context) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, strings.TrimSuffix(p.baseURL, "/")+"/healthz", nil)
	if err != nil {
		return err
	}
	client := p.Client
	if client == nil {
		client = &http.Client{Timeout: 2 * time.Second}
	}
	resp, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("health ping: %w", err)
	}
	defer func() { _ = resp.Body.Close() }()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("health ping: http %d", resp.StatusCode)
	}
	return nil
}

func worker(cfg *config.Config, logger *slog.Logger) error {
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	if cfg.DatabaseURL == "" {
		return fmt.Errorf("PAGR_DATABASE_URL is required for worker")
	}
	pool, err := db.NewPool(ctx, cfg.DatabaseURL)
	if err != nil {
		return fmt.Errorf("create database pool: %w", err)
	}
	defer pool.Close()
	queries := db.New(pool)
	blobs, err := openBlobStore(cfg)
	if err != nil {
		return fmt.Errorf("blob store: %w", err)
	}
	var resolver ingest.ProviderResolver
	var genConnections outputs.Connections
	if len(cfg.MasterKey) == providers.KeySize {
		if ring, err := providers.NewSingleKeyCipher(cfg.MasterKey); err == nil {
			connSvc := providers.NewConnectionService(queries, ring, providers.ConnectionOptions{
				MetaBaseURL:           cfg.MetaBaseURL,
				Logger:                logger,
				OpenRouterCallbackURL: cfg.OpenRouterCallbackURL,
				ChatGPTEnabled:        cfg.ChatGPTSIWCEnabled,
				ChatGPTCallbackURL:    cfg.ChatGPTCallbackURL,
				ChatGPTHostID:         cfg.ChatGPTHostID,
			})
			resolver = ingest.ConnectionResolver{Svc: connSvc}
			genConnections = connSvc
		}
	}
	// Phase 10 generation jobs run here, on the triggering user's
	// connection. Without a master key the service still registers
	// and fails jobs honestly with no_connection.
	gen := &outputs.Service{Store: queries, Connections: genConnections, Logger: logger}
	svc := &ingest.Service{
		Store:      queries,
		Blobs:      blobs,
		Sidecar:    ingest.NewSidecarClient(cfg.SidecarURL, cfg.SidecarSecret),
		Resolver:   resolver,
		OCREnabled: cfg.FeatureOCREnabled,
		Logger:     logger,
	}
	logger.Info("worker starting", "sidecar", cfg.SidecarURL)
	return ingest.RunWorkers(ctx, pool, svc, gen, logger)
}

// migrateBlobs copies local blobs to Supabase Storage. It builds both
// stores directly from config regardless of PAGR_BLOB_DRIVER: cutover
// runs it while the driver is still local. A dry run creates nothing;
// if the bucket is not reachable the dry run lists every local blob as
// would-copy. A real run ensures the (private) bucket first.
func migrateBlobs(cfg *config.Config, dryRun bool) error {
	if cfg.SupabaseURL == "" {
		return fmt.Errorf("PAGR_SUPABASE_URL: required for migrate-blobs")
	}
	if cfg.SupabaseServiceKey == "" {
		return fmt.Errorf("PAGR_SUPABASE_SERVICE_KEY: required for migrate-blobs")
	}
	if cfg.SupabaseBucket == "" {
		return fmt.Errorf("PAGR_SUPABASE_BUCKET: required for migrate-blobs")
	}
	ctx := context.Background()
	local, err := blobstore.NewLocal(cfg.BlobPath)
	if err != nil {
		return fmt.Errorf("blob store: %w", err)
	}
	dstStore, err := blobstore.NewSupabase(cfg.SupabaseURL, cfg.SupabaseServiceKey, cfg.SupabaseBucket)
	if err != nil {
		return fmt.Errorf("supabase blob store: %w", err)
	}
	var dst blobstore.BlobStore = dstStore
	if dryRun {
		if err := dstStore.Ping(ctx); err != nil {
			fmt.Printf("migrate-blobs: bucket %q not reachable/missing (%v); dry-run will list all local blobs as would-copy and create nothing\n", cfg.SupabaseBucket, err)
			dst = nil
		}
	} else {
		if err := dstStore.EnsureBucket(ctx); err != nil {
			return fmt.Errorf("ensure bucket: %w", err)
		}
	}
	logf := func(format string, args ...any) {
		fmt.Printf(format+"\n", args...)
	}
	report, err := blobstore.MigrateLocalTo(ctx, local, dst, dryRun, logf)
	fmt.Printf("summary: total=%d copied=%d skipped=%d would_copy=%d\n", report.Total, report.Copied, report.Skipped, report.WouldCopy)
	if err != nil {
		return err
	}
	return nil
}

func migrate(cfg *config.Config, logger *slog.Logger) error {
	ctx := context.Background()
	if cfg.DatabaseURL == "" {
		return fmt.Errorf("PAGR_DATABASE_URL is required for migrate")
	}

	sqlDB, err := migrations.OpenDB(cfg.DatabaseURL)
	if err != nil {
		return err
	}
	defer func() { _ = sqlDB.Close() }()

	pingCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	if err := sqlDB.PingContext(pingCtx); err != nil {
		return fmt.Errorf("ping database: %w", err)
	}

	if err := migrations.Up(ctx, sqlDB); err != nil {
		return err
	}
	version, err := migrations.Version(ctx, sqlDB)
	if err != nil {
		return err
	}
	logger.Info("goose migrations applied", "version", version)

	pool, err := db.NewPool(ctx, cfg.DatabaseURL)
	if err != nil {
		return fmt.Errorf("create database pool for river migrations: %w", err)
	}
	defer pool.Close()

	if err := migrations.UpRiver(ctx, pool); err != nil {
		return err
	}
	logger.Info("river migrations applied")
	return nil
}
