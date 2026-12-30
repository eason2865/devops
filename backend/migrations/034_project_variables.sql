-- The mutable project defaults are never consulted when a run is replayed.
CREATE TABLE project_variables (
    project_id bigint PRIMARY KEY REFERENCES project,
    version bigint NOT NULL CHECK (version > 0),
    items jsonb NOT NULL CHECK (jsonb_typeof(items) = 'array' AND jsonb_array_length(items) <= 16)
);
ALTER TABLE build_run ADD COLUMN variables_version bigint NOT NULL DEFAULT 0 CHECK (variables_version >= 0);
