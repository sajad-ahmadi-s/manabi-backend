DROP TRIGGER IF EXISTS exam_answer_keys_validate_question_number ON exam_answer_keys;
DROP FUNCTION IF EXISTS validate_answer_key_question_number();
DROP TRIGGER IF EXISTS exams_reject_frozen_mutation ON exams;
DROP FUNCTION IF EXISTS reject_exam_mutation_after_opening();
DROP TABLE IF EXISTS exam_answer_keys;
DROP TABLE IF EXISTS quota_reservations;
DROP TABLE IF EXISTS exams;
DROP TABLE IF EXISTS files;
DROP TABLE IF EXISTS subscriptions;
