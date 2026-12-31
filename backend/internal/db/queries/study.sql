-- SPDX-License-Identifier: AGPL-3.0-only

-- Stage 2 study generation (migration 0016): structured items,
-- per-user attempts and review state.

-- name: CreateStudyItem :one
INSERT INTO study_items (
    output_id, notebook_id, position, item_type, prompt, answer,
    choices, correct_index, explanation, citations
)
VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10)
RETURNING *;

-- name: DeleteStudyItemsByOutput :exec
DELETE FROM study_items WHERE output_id = $1;

-- name: ListStudyItemsByOutput :many
SELECT * FROM study_items WHERE output_id = $1 ORDER BY position ASC;

-- name: ListStudyItemsByNotebook :many
SELECT * FROM study_items WHERE notebook_id = $1
ORDER BY created_at ASC, position ASC;

-- name: GetStudyItem :one
SELECT * FROM study_items WHERE id = $1;

-- name: UpdateStudyItem :one
UPDATE study_items
SET prompt        = $2,
    answer        = $3,
    choices       = $4,
    correct_index = $5,
    explanation   = $6,
    updated_at    = now()
WHERE id = $1
RETURNING *;

-- name: DeleteStudyItem :exec
DELETE FROM study_items WHERE id = $1;

-- name: CreateStudyAttempt :one
INSERT INTO study_attempts (
    user_id, output_id, item_id, answer_text, choice_index,
    correct, grading_note
)
VALUES ($1, $2, $3, $4, $5, $6, $7)
RETURNING *;

-- name: ListStudyAttemptsByUserOutput :many
SELECT * FROM study_attempts
WHERE user_id = $1 AND output_id = $2
ORDER BY created_at DESC, id DESC
LIMIT $3;

-- name: ListStudyAttemptsByUserNotebook :many
SELECT a.* FROM study_attempts a
JOIN outputs o ON o.id = a.output_id
WHERE a.user_id = $1 AND o.notebook_id = $2
ORDER BY a.created_at ASC;

-- name: GetStudyAttempt :one
SELECT * FROM study_attempts WHERE id = $1;

-- name: OverrideStudyAttempt :one
-- "I was right": the attempt's owner flips their own verdict; the
-- original grading note is kept for the history.
UPDATE study_attempts
SET correct = $2, overridden = true
WHERE id = $1 AND user_id = $3
RETURNING *;

-- name: UpsertStudyReviewState :one
INSERT INTO study_review_state (user_id, item_id, output_id, known)
VALUES ($1, $2, $3, $4)
ON CONFLICT (user_id, item_id)
DO UPDATE SET known = EXCLUDED.known, updated_at = now()
RETURNING *;

-- name: ListStudyReviewStateByUserOutput :many
SELECT * FROM study_review_state WHERE user_id = $1 AND output_id = $2;

-- name: ListStudyReviewStateByUserNotebook :many
SELECT r.* FROM study_review_state r
JOIN outputs o ON o.id = r.output_id
WHERE r.user_id = $1 AND o.notebook_id = $2
ORDER BY r.updated_at ASC;
