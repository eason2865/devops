-- Preserve the exact auxiliary Git revisions even after the operator rebinds.
-- Only aliases and immutable Git object IDs are stored, never clone locations.
ALTER TABLE local_source ADD COLUMN extra_sources jsonb NOT NULL DEFAULT '[]'
    CHECK (jsonb_typeof(extra_sources) = 'array' AND jsonb_array_length(extra_sources) <= 8);
ALTER TABLE build_run ADD COLUMN extra_sources jsonb NOT NULL DEFAULT '[]'
    CHECK (jsonb_typeof(extra_sources) = 'array' AND jsonb_array_length(extra_sources) <= 8);
