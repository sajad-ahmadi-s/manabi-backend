CREATE TABLE subscriptions (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    organizer_id UUID NOT NULL UNIQUE REFERENCES accounts(id) ON DELETE RESTRICT,
    status TEXT NOT NULL CHECK (status IN ('active', 'expired', 'cancelled')),
    period_starts_at TIMESTAMPTZ NOT NULL,
    period_ends_at TIMESTAMPTZ NOT NULL,
    active_exam_limit INTEGER NOT NULL CHECK (active_exam_limit >= 0),
    main_participant_limit INTEGER NOT NULL CHECK (main_participant_limit >= 0),
    publication_limit INTEGER NOT NULL CHECK (publication_limit >= 0),
    storage_limit_bytes BIGINT NOT NULL CHECK (storage_limit_bytes >= 0),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK (period_starts_at < period_ends_at)
);

CREATE TABLE quota_reservations (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    organizer_id UUID NOT NULL REFERENCES accounts(id) ON DELETE RESTRICT,
    exam_id UUID,
    kind TEXT NOT NULL CHECK (kind IN ('active_exam', 'publication', 'main_participant', 'storage')),
    quantity BIGINT NOT NULL CHECK (quantity > 0),
    status TEXT NOT NULL CHECK (status IN ('active', 'released', 'expired')),
    expires_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    released_at TIMESTAMPTZ
);

CREATE INDEX quota_reservations_active_organizer_kind_index ON quota_reservations(organizer_id, kind) WHERE status = 'active';

CREATE TABLE files (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    owner_id UUID NOT NULL REFERENCES accounts(id) ON DELETE RESTRICT,
    purpose TEXT NOT NULL CHECK (purpose IN ('booklet', 'descriptive_answer', 'export')),
    object_key TEXT NOT NULL UNIQUE CHECK (char_length(object_key) BETWEEN 1 AND 512 AND object_key ~ '^[a-zA-Z0-9/_.-]+$'),
    original_name TEXT NOT NULL CHECK (char_length(original_name) BETWEEN 1 AND 255),
    media_type TEXT NOT NULL CHECK (media_type IN ('application/pdf', 'image/jpeg', 'image/png', 'image/webp')),
    byte_size BIGINT NOT NULL CHECK (byte_size > 0),
    checksum_sha256 BYTEA NOT NULL CHECK (octet_length(checksum_sha256) = 32),
    state TEXT NOT NULL CHECK (state IN ('reserved', 'verified', 'attached', 'deleted')),
    reservation_expires_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    verified_at TIMESTAMPTZ,
    deleted_at TIMESTAMPTZ
);

CREATE INDEX files_owner_state_index ON files(owner_id, state);
CREATE INDEX files_reservation_expiry_index ON files(reservation_expires_at) WHERE state = 'reserved';

CREATE TABLE exams (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    organizer_id UUID NOT NULL REFERENCES accounts(id) ON DELETE RESTRICT,
    public_slug TEXT NOT NULL UNIQUE CHECK (public_slug ~ '^[A-Za-z0-9_-]{16,96}$'),
    title TEXT NOT NULL CHECK (char_length(title) BETWEEN 1 AND 200),
    type TEXT NOT NULL CHECK (type IN ('multiple_choice', 'descriptive')),
    lifecycle TEXT NOT NULL CHECK (lifecycle IN ('draft', 'scheduled', 'active', 'closed', 'finalized', 'cancelled')) DEFAULT 'draft',
    question_count INTEGER NOT NULL CHECK (question_count > 0 AND question_count <= 1000),
    opens_at TIMESTAMPTZ NOT NULL,
    closes_at TIMESTAMPTZ NOT NULL,
    duration_seconds INTEGER NOT NULL CHECK (duration_seconds > 0),
    booklet_file_id UUID REFERENCES files(id) ON DELETE RESTRICT,
    negative_mark_numerator INTEGER NOT NULL DEFAULT 0 CHECK (negative_mark_numerator >= 0),
    negative_mark_denominator INTEGER NOT NULL DEFAULT 1 CHECK (negative_mark_denominator > 0),
    practice_enabled BOOLEAN NOT NULL DEFAULT FALSE,
    practice_attempt_limit INTEGER NOT NULL DEFAULT 0 CHECK (practice_attempt_limit >= 0),
    archived_at TIMESTAMPTZ,
    frozen_at TIMESTAMPTZ,
    cancelled_at TIMESTAMPTZ,
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK (opens_at < closes_at),
    CHECK (duration_seconds <= EXTRACT(EPOCH FROM closes_at - opens_at)::INTEGER),
    CHECK ((practice_enabled AND practice_attempt_limit > 0) OR (NOT practice_enabled AND practice_attempt_limit = 0))
);

ALTER TABLE quota_reservations ADD CONSTRAINT quota_reservations_exam_id_fkey FOREIGN KEY (exam_id) REFERENCES exams(id) ON DELETE CASCADE;

CREATE INDEX exams_organizer_created_index ON exams(organizer_id, created_at DESC);
CREATE INDEX exams_lifecycle_schedule_index ON exams(lifecycle, opens_at, closes_at);

CREATE TABLE exam_answer_keys (
    exam_id UUID NOT NULL REFERENCES exams(id) ON DELETE CASCADE,
    question_number INTEGER NOT NULL CHECK (question_number > 0),
    correct_option SMALLINT NOT NULL CHECK (correct_option BETWEEN 0 AND 3),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (exam_id, question_number)
);

CREATE OR REPLACE FUNCTION reject_exam_mutation_after_opening()
RETURNS TRIGGER
LANGUAGE plpgsql
AS $$
BEGIN
    IF OLD.frozen_at IS NOT NULL AND (
        NEW.question_count <> OLD.question_count OR
        NEW.duration_seconds <> OLD.duration_seconds OR
        NEW.opens_at <> OLD.opens_at OR
        NEW.closes_at <> OLD.closes_at OR
        NEW.booklet_file_id IS DISTINCT FROM OLD.booklet_file_id OR
        NEW.negative_mark_numerator <> OLD.negative_mark_numerator OR
        NEW.negative_mark_denominator <> OLD.negative_mark_denominator OR
        NEW.practice_enabled <> OLD.practice_enabled OR
        NEW.practice_attempt_limit <> OLD.practice_attempt_limit
    ) THEN
        RAISE EXCEPTION 'frozen exam fields cannot be changed' USING ERRCODE = 'check_violation';
    END IF;
    NEW.updated_at = now();
    RETURN NEW;
END;
$$;

CREATE TRIGGER exams_reject_frozen_mutation
BEFORE UPDATE ON exams
FOR EACH ROW EXECUTE FUNCTION reject_exam_mutation_after_opening();

CREATE OR REPLACE FUNCTION validate_answer_key_question_number()
RETURNS TRIGGER
LANGUAGE plpgsql
AS $$
DECLARE
    maximum_question_number INTEGER;
BEGIN
    SELECT question_count INTO maximum_question_number FROM exams WHERE id = NEW.exam_id;
    IF NEW.question_number > maximum_question_number THEN
        RAISE EXCEPTION 'answer key question number exceeds exam question count' USING ERRCODE = 'check_violation';
    END IF;
    RETURN NEW;
END;
$$;

CREATE TRIGGER exam_answer_keys_validate_question_number
BEFORE INSERT OR UPDATE ON exam_answer_keys
FOR EACH ROW EXECUTE FUNCTION validate_answer_key_question_number();
