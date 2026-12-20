-- 000010_translations.up.sql
-- Question translations carry where they came from and whether a person has
-- checked them: the Uzbek (Latin) text is the official bank, Russian is
-- machine-translated first and reviewed in the admin panel.

ALTER TABLE question_translations ADD COLUMN IF NOT EXISTS review_status VARCHAR(16) NOT NULL DEFAULT 'official'; -- official | machine | approved
ALTER TABLE question_translations ADD COLUMN IF NOT EXISTS reviewed_by BIGINT REFERENCES users(id) ON DELETE SET NULL;
ALTER TABLE question_translations ADD COLUMN IF NOT EXISTS reviewed_at TIMESTAMPTZ;
CREATE INDEX IF NOT EXISTS idx_translations_locale_status ON question_translations(locale, review_status);
