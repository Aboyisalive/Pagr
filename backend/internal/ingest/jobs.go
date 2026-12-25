// SPDX-License-Identifier: AGPL-3.0-only

package ingest

import (
	"context"
	"errors"
	"fmt"
	"log/slog"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"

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

// RunWorkers starts the River worker client and blocks until ctx ends.
func RunWorkers(ctx context.Context, pool *pgxpool.Pool, svc *Service, logger *slog.Logger) error {
	workers := river.NewWorkers()
	river.AddWorker(workers, &IngestWorker{Svc: svc})
	river.AddWorker(workers, &SummarizeWorker{Svc: svc})
	client, err := river.NewClient(riverpgxv5.New(pool), &river.Config{
		Queues:  map[string]river.QueueConfig{river.QueueDefault: {MaxWorkers: 4}},
		Workers: workers,
		Logger:  logger,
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

// ConnectionResolver adapts providers.ConnectionService to
// ProviderResolver: first active connection wins.
type ConnectionResolver struct {
	Svc *providers.ConnectionService
}

var ErrNoConnection = errors.New("ingest: user has no provider connection")

func (r ConnectionResolver) ResolveDefault(ctx context.Context, userID pgtype.UUID) (providers.Provider, string, error) {
	if r.Svc == nil {
		return nil, "", ErrNoConnection
	}
	views, err := r.Svc.List(ctx, userID)
	if err != nil {
		return nil, "", err
	}
	for _, v := range views {
		if v.Status != "active" {
			continue
		}
		provider, view, err := r.Svc.Resolve(ctx, userID, v.ID)
		if err != nil {
			return nil, "", err
		}
		return provider, view.DefaultModel, nil
	}
	return nil, "", ErrNoConnection
}
