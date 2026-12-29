-- Existing announcements and API clients keep their literal text semantics.
ALTER TABLE announcement
    ADD COLUMN format text NOT NULL DEFAULT 'plain' CHECK (format IN ('plain','markdown'));
