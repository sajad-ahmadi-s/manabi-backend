CREATE TABLE exam_attempts (
    id UUID PRIMARY KEY DEFAULT gen_random_uuid(),
    exam_id UUID NOT NULL REFERENCES exams(id) ON DELETE RESTRICT,
    student_id UUID NOT NULL REFERENCES accounts(id) ON DELETE RESTRICT,
    mode TEXT NOT NULL CHECK (mode IN ('main', 'practice')),
    status TEXT NOT NULL CHECK (status IN ('in_progress', 'submitted', 'timed_out')),
    started_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    deadline_at TIMESTAMPTZ NOT NULL,
    submitted_at TIMESTAMPTZ,
    answer_revision INTEGER NOT NULL DEFAULT 0 CHECK (answer_revision >= 0),
    created_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    CHECK (started_at < deadline_at),
    CHECK ((status = 'submitted' AND submitted_at IS NOT NULL) OR (status <> 'submitted' AND submitted_at IS NULL))
);

CREATE UNIQUE INDEX exam_attempts_one_main_attempt_index ON exam_attempts(exam_id, student_id) WHERE mode = 'main';
CREATE INDEX exam_attempts_exam_status_index ON exam_attempts(exam_id, status);
CREATE INDEX exam_attempts_deadline_index ON exam_attempts(deadline_at) WHERE status = 'in_progress';

CREATE TABLE attempt_answers (
    attempt_id UUID NOT NULL REFERENCES exam_attempts(id) ON DELETE CASCADE,
    question_number INTEGER NOT NULL CHECK (question_number > 0),
    selected_option SMALLINT NOT NULL CHECK (selected_option BETWEEN 0 AND 3),
    revision INTEGER NOT NULL CHECK (revision > 0),
    updated_at TIMESTAMPTZ NOT NULL DEFAULT now(),
    PRIMARY KEY (attempt_id, question_number)
);

CREATE OR REPLACE FUNCTION validate_attempt_answer_question_number()
RETURNS TRIGGER
LANGUAGE plpgsql
AS $$
DECLARE
    maximum_question_number INTEGER;
BEGIN
    SELECT exam.question_count INTO maximum_question_number
    FROM exam_attempts attempt
    JOIN exams exam ON exam.id = attempt.exam_id
    WHERE attempt.id = NEW.attempt_id;
    IF maximum_question_number IS NULL OR NEW.question_number > maximum_question_number THEN
        RAISE EXCEPTION 'attempt answer question number exceeds exam question count' USING ERRCODE = 'check_violation';
    END IF;
    RETURN NEW;
END;
$$;

CREATE TRIGGER attempt_answers_validate_question_number
BEFORE INSERT OR UPDATE ON attempt_answers
FOR EACH ROW EXECUTE FUNCTION validate_attempt_answer_question_number();
