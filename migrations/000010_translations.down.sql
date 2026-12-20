DROP INDEX IF EXISTS idx_translations_locale_status;
ALTER TABLE question_translations DROP COLUMN IF EXISTS reviewed_at;
ALTER TABLE question_translations DROP COLUMN IF EXISTS reviewed_by;
ALTER TABLE question_translations DROP COLUMN IF EXISTS review_status;
