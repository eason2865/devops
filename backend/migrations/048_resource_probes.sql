-- Keep only the newest observation. A resource edit invalidates the old
-- snapshot by version, without coupling probe writes to deployment state.
CREATE TABLE resource_probe (
    project_id bigint NOT NULL,
    resource_id bigint NOT NULL,
    resource_version bigint NOT NULL CHECK (resource_version > 0),
    observed_at timestamptz NOT NULL,
    reporter_id bigint NOT NULL REFERENCES principal,
    status text NOT NULL CHECK (status IN ('ok','degraded','failed')),
    error text CHECK (error IN ('timeout','unreachable','permission_denied',
        'identity_mismatch','invalid_response','tool_unavailable','too_many_nodes')),
    node_count smallint CHECK (node_count BETWEEN 0 AND 80),
    ready_count smallint CHECK (ready_count BETWEEN 0 AND node_count),
    details jsonb CHECK (jsonb_typeof(details)='object'),
    PRIMARY KEY (project_id,resource_id),
    FOREIGN KEY (project_id,resource_id) REFERENCES project_resource(project_id,id) ON DELETE CASCADE,
    CHECK ((status='failed')=(error IS NOT NULL) AND (status='failed')=(details IS NULL)),
    CHECK ((node_count IS NULL)=(ready_count IS NULL) AND (node_count IS NULL OR status<>'failed'))
);
