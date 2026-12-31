-- SPDX-License-Identifier: AGPL-3.0-only
-- +goose Up
-- Stage 2 (2A structured generation, 2B flashcards, 2C quizzes),
-- behind PAGR_FEATURE_STUDY_ENABLED (off by default). Flashcards and
-- quizzes are outputs like the Phase 10 kinds, but their content is
-- validated structured JSON persisted as study_items rows, never as
-- free Markdown. item_count/difficulty record what was asked for so
-- regenerate/retry repeat the same shape. Attempts are recorded from
-- day one (Stage 6 scheduling/adaptation reads them later); review
-- state is per user, so recipients can study material they cannot
-- generate. Every table cascades from users/notebooks/outputs, which
-- is what account deletion relies on; export reads them explicitly.
ALTER TABLE outputs DROP CONSTRAINT outputs_kind_check;
ALTER TABLE outputs ADD CONSTRAINT outputs_kind_check
    CHECK (kind IN ('summary', 'study_guide', 'faq', 'briefing',
                    'flashcards', 'quiz'));
ALTER TABLE outputs
    ADD COLUMN item_count integer NOT NULL DEFAULT 0,
    ADD COLUMN difficulty text NOT NULL DEFAULT ''
        CHECK (difficulty IN ('', 'easy', 'medium', 'hard'));

CREATE TABLE study_items (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    output_id     uuid NOT NULL REFERENCES outputs (id) ON DELETE CASCADE,
    notebook_id   uuid NOT NULL REFERENCES notebooks (id) ON DELETE CASCADE,
    position      integer NOT NULL,
    item_type     text NOT NULL
                  CHECK (item_type IN ('flashcard', 'multiple_choice',
                                       'short_answer')),
    prompt        text NOT NULL,
    answer        text NOT NULL DEFAULT '',
    choices       jsonb NOT NULL DEFAULT '[]'::jsonb,
    correct_index integer,
    explanation   text NOT NULL DEFAULT '',
    citations     jsonb NOT NULL DEFAULT '[]'::jsonb,
    created_at    timestamptz NOT NULL DEFAULT now(),
    updated_at    timestamptz NOT NULL DEFAULT now(),
    UNIQUE (output_id, position)
);
CREATE INDEX study_items_notebook_idx ON study_items (notebook_id);

CREATE TABLE study_attempts (
    id            uuid PRIMARY KEY DEFAULT gen_random_uuid(),
    user_id       uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    output_id     uuid NOT NULL REFERENCES outputs (id) ON DELETE CASCADE,
    item_id       uuid NOT NULL REFERENCES study_items (id) ON DELETE CASCADE,
    answer_text   text NOT NULL DEFAULT '',
    choice_index  integer,
    correct       boolean,
    overridden    boolean NOT NULL DEFAULT false,
    grading_note  text NOT NULL DEFAULT '',
    created_at    timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX study_attempts_user_output_idx
    ON study_attempts (user_id, output_id, created_at DESC);

CREATE TABLE study_review_state (
    user_id    uuid NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    item_id    uuid NOT NULL REFERENCES study_items (id) ON DELETE CASCADE,
    output_id  uuid NOT NULL REFERENCES outputs (id) ON DELETE CASCADE,
    known      boolean NOT NULL,
    updated_at timestamptz NOT NULL DEFAULT now(),
    PRIMARY KEY (user_id, item_id)
);
CREATE INDEX study_review_state_user_output_idx
    ON study_review_state (user_id, output_id);

-- +goose Down
DROP TABLE IF EXISTS study_review_state;
DROP TABLE IF EXISTS study_attempts;
DROP TABLE IF EXISTS study_items;
DELETE FROM outputs WHERE kind IN ('flashcards', 'quiz');
ALTER TABLE outputs
    DROP COLUMN IF EXISTS difficulty,
    DROP COLUMN IF EXISTS item_count;
ALTER TABLE outputs DROP CONSTRAINT outputs_kind_check;
ALTER TABLE outputs ADD CONSTRAINT outputs_kind_check
    CHECK (kind IN ('summary', 'study_guide', 'faq', 'briefing'));
