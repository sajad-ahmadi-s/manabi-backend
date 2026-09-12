CREATE TABLE result_releases (
    exam_id UUID PRIMARY KEY REFERENCES exams(id) ON DELETE RESTRICT,
    finalized_by UUID NOT NULL REFERENCES accounts(id) ON DELETE RESTRICT,
    finalized_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE TABLE attempt_results (
    attempt_id UUID PRIMARY KEY REFERENCES exam_attempts(id) ON DELETE RESTRICT,
    score NUMERIC(20, 8) NOT NULL,
    max_score NUMERIC(20, 8) NOT NULL CHECK (max_score > 0),
    percentage NUMERIC(8, 4) NOT NULL,
    correct_count INTEGER,
    wrong_count INTEGER,
    unanswered_count INTEGER,
    rank INTEGER CHECK (rank > 0),
    scoring_version INTEGER NOT NULL DEFAULT 1 CHECK (scoring_version > 0),
    scored_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK ((correct_count IS NULL AND wrong_count IS NULL AND unanswered_count IS NULL) OR (correct_count >= 0 AND wrong_count >= 0 AND unanswered_count >= 0))
);

CREATE INDEX attempt_results_rank_index ON attempt_results(rank);
