// SPDX-License-Identifier: AGPL-3.0-only

package outputs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/riverqueue/river"

	"github.com/Aboyisalive/Pagr/backend/internal/db"
	"github.com/Aboyisalive/Pagr/backend/internal/events"
	"github.com/Aboyisalive/Pagr/backend/internal/providers"
)

// MaxChunkRows bounds the chunk rows one generation reads. The
// token budget (not the row cap) decides what reaches the provider;
// map-reduce handles notebooks far larger than one call.
const MaxChunkRows = 512

// Args is the River job payload for GenerateOutput. It carries the
// triggering user and their chosen connection/model so generation
// always runs on that user's connection (SPEC 4.4), never the
// notebook owner's. ConnectionID may be empty (most-recently-used
// active connection) and Model may be empty (connection default).
type Args struct {
	OutputID     string `json:"output_id"`
	UserID       string `json:"user_id"`
	ConnectionID string `json:"connection_id,omitempty"`
	Model        string `json:"model,omitempty"`
}

// Kind is the River job kind.
func (Args) Kind() string { return "generate_output" }

// Store is the sqlc surface the job needs. *db.Queries satisfies it.
type Store interface {
	GetOutput(ctx context.Context, id pgtype.UUID) (db.Output, error)
	SetOutputStatus(ctx context.Context, arg db.SetOutputStatusParams) (db.Output, error)
	CompleteOutput(ctx context.Context, arg db.CompleteOutputParams) (db.Output, error)
	GetNotebook(ctx context.Context, id pgtype.UUID) (db.Notebook, error)
	ListGenerationChunks(ctx context.Context, arg db.ListGenerationChunksParams) ([]db.ListGenerationChunksRow, error)
	CreateEvent(ctx context.Context, arg db.CreateEventParams) (db.Event, error)
	CreateStudyItem(ctx context.Context, arg db.CreateStudyItemParams) (db.StudyItem, error)
	DeleteStudyItemsByOutput(ctx context.Context, outputID pgtype.UUID) error
}

// Connections resolves the triggering user's provider connection.
// *providers.ConnectionService satisfies it.
type Connections interface {
	List(ctx context.Context, userID pgtype.UUID) ([]providers.ConnectionView, error)
	Resolve(ctx context.Context, userID, id pgtype.UUID) (providers.Provider, providers.ConnectionView, error)
}

var (
	// ErrNoConnection: the triggering user has no usable connection.
	ErrNoConnection = errors.New("connect a model first (no_connection)")
	// ErrNoModel: the chosen connection has no model to run.
	ErrNoModel = errors.New("this connection has no default model; choose a model (no_model)")
	// ErrNoReadySources: nothing ready/enabled to generate from.
	ErrNoReadySources = errors.New("add a ready source before generating (no_ready_sources)")
)

// Service runs GenerateOutput jobs; the River worker wraps it.
type Service struct {
	Store       Store
	Connections Connections
	Logger      *slog.Logger
}

func (s *Service) log() *slog.Logger {
	if s.Logger != nil {
		return s.Logger
	}
	return slog.Default()
}

// Worker is the River worker for GenerateOutput.
type Worker struct {
	river.WorkerDefaults[Args]
	Svc *Service
}

// Work runs one attempt. Status transitions live in Run: queued ->
// running -> ready, or back to queued while River will retry and
// failed on the last attempt, with the error kept for the UI.
// Timeout bounds one generation attempt (provider call, possibly
// map-reduce over many chunks).
func (w *Worker) Timeout(job *river.Job[Args]) time.Duration {
	return 5 * time.Minute
}

func (w *Worker) Work(ctx context.Context, job *river.Job[Args]) error {
	return w.Svc.Run(ctx, job.Args, job.Attempt, job.MaxAttempts)
}

func parseUUID(s string) (pgtype.UUID, error) {
	var id pgtype.UUID
	if err := id.Scan(s); err != nil {
		return pgtype.UUID{}, err
	}
	return id, nil
}

// Run executes one generation attempt for a queued output row.
func (s *Service) Run(ctx context.Context, args Args, attempt, maxAttempts int) error {
	outputID, err := parseUUID(args.OutputID)
	if err != nil {
		return river.JobCancel(fmt.Errorf("outputs: bad output id: %w", err))
	}
	userID, err := parseUUID(args.UserID)
	if err != nil {
		return river.JobCancel(fmt.Errorf("outputs: bad user id: %w", err))
	}
	row, err := s.Store.GetOutput(ctx, outputID)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil // deleted while queued; nothing to generate
	}
	if err != nil {
		return err
	}
	if row.Status == "ready" {
		return nil // duplicate delivery; already generated
	}

	fail := func(cause error) error {
		status := "failed"
		if attempt < maxAttempts {
			status = "queued" // River will retry; UI keeps showing progress
		}
		msg := cause.Error()
		if runes := []rune(msg); len(runes) > 500 {
			msg = string(runes[:500])
		}
		// Status write must land even if the job context is done.
		_, _ = s.Store.SetOutputStatus(context.WithoutCancel(ctx), db.SetOutputStatusParams{
			ID:     outputID,
			Status: status,
			Error:  pgtype.Text{String: msg, Valid: true},
		})
		s.log().Warn("generate output failed", "output_id", args.OutputID,
			"attempt", attempt, "status", status, "error", cause)
		return cause
	}

	if _, err := s.Store.SetOutputStatus(ctx, db.SetOutputStatusParams{
		ID: outputID, Status: "running", Error: pgtype.Text{},
	}); err != nil {
		return err
	}

	provider, model, err := s.resolve(ctx, userID, args)
	if err != nil {
		return fail(err)
	}
	nb, err := s.Store.GetNotebook(ctx, row.NotebookID)
	if err != nil {
		return fail(err)
	}
	rows, err := s.Store.ListGenerationChunks(ctx, db.ListGenerationChunksParams{
		NotebookID: row.NotebookID, SourceIds: row.SourceIds, LimitCount: MaxChunkRows,
	})
	if err != nil {
		return fail(err)
	}
	sections, citations := sectionsFromChunks(rows)
	if len(sections) == 0 {
		return fail(ErrNoReadySources)
	}

	result, err := Generate(ctx, provider, model, Request{
		Kind:         row.Kind,
		Language:     row.Language,
		Focus:        row.Focus,
		Instructions: nb.Instructions,
		Sections:     sections,
		ItemCount:    int(row.ItemCount),
		Difficulty:   row.Difficulty,
	})
	if err != nil {
		return fail(err)
	}
	var payload []byte
	if IsStudyKind(row.Kind) {
		// Structured kinds: validated items become study_items
		// rows, each carrying its own citation payloads mapped
		// from the generation context (never model-invented).
		// The output payload keeps the union of citations; body
		// stays empty because the items are the content.
		payload, err = s.persistStudyItems(ctx, row, result.Items, citations)
		if err != nil {
			return fail(err)
		}
	} else {
		// Keep only citations actually cited; strip invalid markers so a
		// model can never fabricate a citation (same rule as chat).
		cited, cleaned := citedItems(result.Body, citations)
		if len(cited) == 0 {
			return fail(fmt.Errorf("outputs: provider cited no valid sources"))
		}
		payload, err = json.Marshal(payloadJSON{
			Body:      strings.TrimSpace(cleaned),
			Citations: citationPayloads(cited),
		})
		if err != nil {
			return fail(err)
		}
	}
	usedSources := row.SourceIds
	if len(usedSources) == 0 {
		seen := map[pgtype.UUID]bool{}
		for _, c := range citations {
			if !seen[c.SourceID] {
				seen[c.SourceID] = true
				usedSources = append(usedSources, c.SourceID)
			}
		}
	}
	if _, err := s.Store.CompleteOutput(ctx, db.CompleteOutputParams{
		ID:        outputID,
		Payload:   payload,
		SourceIds: usedSources,
		Model:     pgtype.Text{String: result.Model, Valid: result.Model != ""},
	}); err != nil {
		return fail(err)
	}
	eventPayload, _ := json.Marshal(map[string]any{
		"output_id": row.ID.String(),
		"kind":      row.Kind,
		"language":  row.Language,
		"version":   row.Version,
		"calls":     result.Calls,
	})
	if err := events.Log(ctx, s.Store, userID, row.NotebookID, "output_generated", eventPayload); err != nil {
		s.log().Warn("output_generated event failed", "error", err)
	}
	return nil
}

// resolve picks the triggering user's connection and model: the
// explicit connection from the job, else the most-recently-used
// active one; the explicit model, else the connection default.
func (s *Service) resolve(ctx context.Context, userID pgtype.UUID, args Args) (providers.Provider, string, error) {
	if s.Connections == nil {
		return nil, "", ErrNoConnection
	}
	var targetID pgtype.UUID
	if strings.TrimSpace(args.ConnectionID) != "" {
		id, err := parseUUID(args.ConnectionID)
		if err != nil {
			return nil, "", ErrNoConnection
		}
		targetID = id
	} else {
		views, err := s.Connections.List(ctx, userID)
		if err != nil {
			return nil, "", err
		}
		ordered := orderActive(views)
		if len(ordered) == 0 {
			return nil, "", ErrNoConnection
		}
		targetID = ordered[0].ID
	}
	provider, view, err := s.Connections.Resolve(ctx, userID, targetID)
	if err != nil {
		if errors.Is(err, providers.ErrConnectionNotFound) {
			return nil, "", ErrNoConnection
		}
		return nil, "", err
	}
	model := strings.TrimSpace(args.Model)
	if model == "" {
		model = strings.TrimSpace(view.DefaultModel)
	}
	if model == "" {
		return nil, "", ErrNoModel
	}
	return provider, model, nil
}

// orderActive keeps active connections, most recently used first
// (never-used last), then most recently created first — the same
// default-connection rule as chat and summarize.
func orderActive(views []providers.ConnectionView) []providers.ConnectionView {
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

// sectionsFromChunks numbers chunk rows as citation sections,
// skipping blank chunks. Numbers are global across sources.
func sectionsFromChunks(rows []db.ListGenerationChunksRow) ([]Section, []citationRef) {
	sections := make([]Section, 0, len(rows))
	citations := make([]citationRef, 0, len(rows))
	for _, row := range rows {
		text := strings.TrimSpace(row.Text)
		if text == "" {
			continue
		}
		n := len(sections) + 1
		sections = append(sections, Section{N: n, SourceTitle: row.SourceTitle, Text: text})
		quote := []rune(row.Text)
		if len(quote) > quoteChars {
			quote = append(quote[:quoteChars-1], '…')
		}
		citations = append(citations, citationRef{
			N: n, ChunkID: row.ID, SourceID: row.SourceID,
			SourceTitle: row.SourceTitle, Page: row.Page,
			Quote: string(quote), CharStart: row.CharStart, CharEnd: row.CharEnd,
		})
	}
	return sections, citations
}

// payloadJSON is the stored OutputPayload shape (Appendix C):
// Markdown body plus the citations array, same as chat.
type payloadJSON struct {
	Body      string            `json:"body"`
	Citations []citationPayload `json:"citations"`
}

type citationPayload struct {
	N           int    `json:"n"`
	ChunkID     string `json:"chunk_id"`
	SourceID    string `json:"source_id"`
	SourceTitle string `json:"source_title"`
	Page        *int32 `json:"page,omitempty"`
	Quote       string `json:"quote"`
	CharStart   int32  `json:"char_start"`
	CharEnd     int32  `json:"char_end"`
}

func citationPayloads(cited []citationRef) []citationPayload {
	out := make([]citationPayload, 0, len(cited))
	for _, c := range cited {
		p := citationPayload{
			N: c.N, ChunkID: c.ChunkID.String(), SourceID: c.SourceID.String(),
			SourceTitle: c.SourceTitle, Quote: c.Quote,
			CharStart: c.CharStart, CharEnd: c.CharEnd,
		}
		if c.Page.Valid {
			page := c.Page.Int32
			p.Page = &page
		}
		out = append(out, p)
	}
	return out
}

// quoteChars is the citation quote length (Appendix C: first 200
// characters of the chunk), matching chat citations.
const quoteChars = 200

// citationRef is one numbered chunk a generated [n] can point at.
type citationRef struct {
	N           int
	ChunkID     pgtype.UUID
	SourceID    pgtype.UUID
	SourceTitle string
	Page        pgtype.Int4
	Quote       string
	CharStart   int32
	CharEnd     int32
}

var markerRE = regexp.MustCompile(`\[(\d{1,3})\]`)

// citedItems returns the citations actually cited (n order,
// deduplicated) plus the body with invalid [n] markers stripped —
// the same rule as chat, so a model can never fabricate a citation.
func citedItems(body string, citations []citationRef) ([]citationRef, string) {
	byN := make(map[int]citationRef, len(citations))
	for _, c := range citations {
		byN[c.N] = c
	}
	cited := map[int]bool{}
	cleaned := markerRE.ReplaceAllStringFunc(body, func(marker string) string {
		n, err := strconv.Atoi(marker[1 : len(marker)-1])
		if err != nil {
			return marker
		}
		if _, ok := byN[n]; !ok {
			return ""
		}
		cited[n] = true
		return marker
	})
	cleaned = strings.ReplaceAll(cleaned, "  ", " ")
	items := make([]citationRef, 0, len(cited))
	for n := range cited {
		items = append(items, byN[n])
	}
	sort.Slice(items, func(i, j int) bool { return items[i].N < items[j].N })
	return items, cleaned
}

// persistStudyItems replaces the output's study items with the
// validated set (idempotent across River retries of the same row)
// and returns the output payload: empty body plus the union of
// item citations. An item citing a section outside the generation
// context fails the whole generation — ParseStructured already
// rejects those, so this is the belt to its braces.
func (s *Service) persistStudyItems(ctx context.Context, row db.Output, items []StudyItem, citations []citationRef) ([]byte, error) {
	if len(items) == 0 {
		return nil, fmt.Errorf("outputs: provider returned no study items")
	}
	byN := make(map[int]citationRef, len(citations))
	for _, c := range citations {
		byN[c.N] = c
	}
	// Validate every citation before writing anything.
	itemCitations := make([][]citationRef, len(items))
	union := map[int]citationRef{}
	for i, item := range items {
		for _, n := range item.Citations {
			ref, ok := byN[n]
			if !ok {
				return nil, fmt.Errorf("outputs: item %d cites unknown source [%d]", i+1, n)
			}
			itemCitations[i] = append(itemCitations[i], ref)
			union[n] = ref
		}
	}
	if err := s.Store.DeleteStudyItemsByOutput(ctx, row.ID); err != nil {
		return nil, err
	}
	for i, item := range items {
		choices, err := json.Marshal(item.Choices)
		if err != nil {
			return nil, err
		}
		if item.Choices == nil {
			choices = []byte("[]")
		}
		cites, err := json.Marshal(citationPayloads(itemCitations[i]))
		if err != nil {
			return nil, err
		}
		var correct pgtype.Int4
		if item.CorrectIndex != nil {
			correct = pgtype.Int4{Int32: int32(*item.CorrectIndex), Valid: true}
		}
		if _, err := s.Store.CreateStudyItem(ctx, db.CreateStudyItemParams{
			OutputID:     row.ID,
			NotebookID:   row.NotebookID,
			Position:     int32(i),
			ItemType:     item.Type,
			Prompt:       item.Prompt,
			Answer:       item.Answer,
			Choices:      choices,
			CorrectIndex: correct,
			Explanation:  item.Explanation,
			Citations:    cites,
		}); err != nil {
			return nil, err
		}
	}
	unionList := make([]citationRef, 0, len(union))
	for _, ref := range union {
		unionList = append(unionList, ref)
	}
	sort.Slice(unionList, func(i, j int) bool { return unionList[i].N < unionList[j].N })
	return json.Marshal(payloadJSON{Body: "", Citations: citationPayloads(unionList)})
}
