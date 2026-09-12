CREATE TABLE descriptive_answer_images (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    attempt_id UUID NOT NULL REFERENCES exam_attempts(id) ON DELETE RESTRICT,
    file_id UUID NOT NULL UNIQUE REFERENCES files(id) ON DELETE RESTRICT,
    position INTEGER NOT NULL CHECK (position >= 0 AND position < 20),
    accepted_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    frozen_at TIMESTAMPTZ,
    UNIQUE (attempt_id, position)
);

CREATE TABLE descriptive_scores (
    attempt_id UUID PRIMARY KEY REFERENCES exam_attempts(id) ON DELETE RESTRICT,
    score NUMERIC(5, 2) CHECK (score >= 0 AND score <= 20),
    feedback TEXT CHECK (char_length(feedback) <= 4000),
    marked_by UUID REFERENCES accounts(id) ON DELETE RESTRICT,
    marked_at TIMESTAMPTZ,
    CHECK ((score IS NULL AND marked_by IS NULL AND marked_at IS NULL) OR (score IS NOT NULL AND marked_by IS NOT NULL AND marked_at IS NOT NULL))
);
