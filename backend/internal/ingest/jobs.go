// SPDX-License-Identifier: AGPL-3.0-only

package ingest

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"sort"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"

	"github.com/Aboyisalive/Pagr/backend/internal/outputs"
	"github.com/Aboyisalive/Pagr/backend/internal/providers"
)

// MaxJobAttempts is the River retry budget (plan: 3 attempts, backoff
// is River's default exponential policy).
const MaxJobAttempts = 3

// Client wraps a River client for enqueueing ingestion jobs from the API.
type Client struct {
	river *river.Client[pgx.Tx]
}

// NewInsertClient builds an insert-only River client (API process).
func NewInsertClient(pool *pgxpool.Pool) (*Client, error) {
	c, err := river.NewClient(riverpgxv5.New(pool), &river.Config{})
	if err != nil {
		return nil, fmt.Errorf("ingest: river client: %w", err)
	}
	return &Client{river: c}, nil
}

func (c *Client) EnqueueIngest(ctx context.Context, sourceID pgtype.UUID) error {
	_, err := c.river.Insert(ctx, IngestArgs{SourceID: sourceID.String()},
		&river.InsertOpts{MaxAttempts: MaxJobAttempts})
	return err
}

// EnqueueIngestTx inserts the ingest job inside a caller's transaction,
// so a source row and its job commit (or roll back) together and the
// job can never become visible before the row exists.
func (c *Client) EnqueueIngestTx(ctx context.Context, tx pgx.Tx, sourceID pgtype.UUID) error {
	_, err := c.river.InsertTx(ctx, tx, IngestArgs{SourceID: sourceID.String()},
		&river.InsertOpts{MaxAttempts: MaxJobAttempts})
	return err
}

func (c *Client) EnqueueSummarize(ctx context.Context, sourceID, userID pgtype.UUID) error {
	_, err := c.river.Insert(ctx, SummarizeArgs{SourceID: sourceID.String(), UserID: userID.String()},
		&river.InsertOpts{MaxAttempts: MaxJobAttempts})
	return err
}

// EnqueueGenerateOutput queues a Phase 10 GenerateOutput job. The
// output row already exists (queued); the job carries the
// triggering user and their connection/model.
func (c *Client) EnqueueGenerateOutput(ctx context.Context, args outputs.Args) error {
	_, err := c.river.Insert(ctx, args,
		&river.InsertOpts{MaxAttempts: MaxJobAttempts})
	return err
}

// RunWorkers starts the River worker client and blocks until ctx
// ends. gen is the Phase 10 generation service; nil leaves the
// generate_output kind unregistered (jobs wait, never lost).
func RunWorkers(ctx context.Context, pool *pgxpool.Pool, svc *Service, gen *outputs.Service, logger *slog.Logger) error {
	workers := river.NewWorkers()
	river.AddWorker(workers, &IngestWorker{Svc: svc})
	river.AddWorker(workers, &SummarizeWorker{Svc: svc})
	if gen != nil {
		river.AddWorker(workers, &outputs.Worker{Svc: gen})
	}
	client, err := river.NewClient(riverpgxv5.New(pool), &river.Config{
		Queues:  map[string]river.QueueConfig{river.QueueDefault: {MaxWorkers: 4}},
		Workers: workers,
		Logger:  logger,
		// Phase 12: River's 1m default job timeout is shorter than
		// the sidecar's 120s extraction budget, so long PDFs were
		// cancelled mid-flight. Per-worker Timeout methods refine
		// this; stuck jobs are rescued after 15m.
		JobTimeout:           10 * time.Minute,
		RescueStuckJobsAfter: 15 * time.Minute,
	})
	if err != nil {
		return fmt.Errorf("ingest: river worker client: %w", err)
	}
	// The service enqueues auto-summarize through the same client.
	svc.Enqueuer = &Client{river: client}
	if err := client.Start(ctx); err != nil {
		return fmt.Errorf("ingest: start workers: %w", err)
	}
	<-ctx.Done()
	stopCtx := context.WithoutCancel(ctx)
	return client.Stop(stopCtx)
}

// ConnectionLister is the providers.ConnectionService surface that
// ConnectionResolver needs. *providers.ConnectionService satisfies it.
type ConnectionLister interface {
	List(ctx context.Context, userID pgtype.UUID) ([]providers.ConnectionView, error)
	Resolve(ctx context.Context, userID, id pgtype.UUID) (providers.Provider, providers.ConnectionView, error)
}

// ConnectionResolver adapts a connection service to ProviderResolver.
//
// Connection choice (AI plan: the automatic default is the most
// recently used/connected provider): active connections are ordered by
// last_used_at descending (never-used connections last), then by
// created_at descending (most recently connected first) — never the
// oldest connection. A candidate that fails to resolve, or that yields
// no usable model, is skipped in favour of the next candidate.
//
// Model choice: the connection's default_model when set. Otherwise the
// resolver asks the provider for its model list (ListModels) and picks
// the first free model, falling back to the first listed model; if no
// candidate yields a model it fails with ErrNoUsableModel rather than
// calling the provider model-less (which could only fail downstream
// with a confusing model_unavailable).
type ConnectionResolver struct {
	Svc ConnectionLister
}

var (
	ErrNoConnection  = errors.New("ingest: user has no provider connection")
	ErrNoUsableModel = errors.New("ingest: no provider connection has a usable model")
)

func (r ConnectionResolver) ResolveDefault(ctx context.Context, userID pgtype.UUID) (providers.Provider, string, error) {
	if r.Svc == nil {
		return nil, "", ErrNoConnection
	}
	views, err := r.Svc.List(ctx, userID)
	if err != nil {
		return nil, "", err
	}
	ordered := orderConnectionViews(views)
	if len(ordered) == 0 {
		return nil, "", ErrNoConnection
	}
	var firstErr error
	for _, v := range ordered {
		provider, view, err := r.Svc.Resolve(ctx, userID, v.ID)
		if err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		model := strings.TrimSpace(view.DefaultModel)
		if model == "" {
			models, listErr := provider.ListModels(ctx)
			if listErr != nil {
				if firstErr == nil {
					firstErr = listErr
				}
				continue
			}
			model = pickSaneModel(models)
		}
		if model == "" {
			if firstErr == nil {
				firstErr = ErrNoUsableModel
			}
			continue
		}
		return provider, model, nil
	}
	if errors.Is(firstErr, ErrNoUsableModel) {
		return nil, "", firstErr
	}
	return nil, "", fmt.Errorf("%w: %w", ErrNoUsableModel, firstErr)
}

// orderConnectionViews keeps only active connections, most recently
// used first (never-used last), then most recently created first.
func orderConnectionViews(views []providers.ConnectionView) []providers.ConnectionView {
	ordered := make([]providers.ConnectionView, 0, len(views))
	for _, v := range views {
		if v.Status == "active" {
			ordered = append(ordered, v)
		}
	}
	sort.SliceStable(ordered, func(i, j int) bool {
		a, b := ordered[i], ordered[j]
		if (a.LastUsedAt == nil) != (b.LastUsedAt == nil) {
			return a.LastUsedAt != nil
		}
		if a.LastUsedAt != nil && b.LastUsedAt != nil && !a.LastUsedAt.Equal(*b.LastUsedAt) {
			return a.LastUsedAt.After(*b.LastUsedAt)
		}
		if !a.CreatedAt.Equal(b.CreatedAt) {
			return a.CreatedAt.After(b.CreatedAt)
		}
		return a.ID.String() < b.ID.String()
	})
	return ordered
}

// pickSaneModel chooses a model from a provider's model list for
// background summarisation: the first free model if there is one (free
// tiers are the norm for lazy summaries), otherwise the first listed.
func pickSaneModel(models []providers.Model) string {
	for _, m := range models {
		if m.Free && strings.TrimSpace(m.ID) != "" {
			return m.ID
		}
	}
	for _, m := range models {
		if strings.TrimSpace(m.ID) != "" {
			return m.ID
		}
	}
	return ""
}
