-- Old groups run one task per branch. Only stages containing serial chains
-- need a branch plan. If present, it covers every stage in the snapshot.
ALTER TABLE project_pipeline ADD COLUMN stage_branches jsonb NOT NULL DEFAULT '[]'
    CHECK (jsonb_typeof(stage_branches) = 'array' AND
           (stage_branches = '[]' OR jsonb_array_length(stage_branches) = jsonb_array_length(stage_groups)));

ALTER TABLE named_pipeline ADD COLUMN stage_branches jsonb NOT NULL DEFAULT '[]'
    CHECK (jsonb_typeof(stage_branches) = 'array' AND
           (stage_branches = '[]' OR jsonb_array_length(stage_branches) = jsonb_array_length(stage_groups)));

ALTER TABLE build_run ADD COLUMN stage_branches jsonb NOT NULL DEFAULT '[]'
    CHECK (jsonb_typeof(stage_branches) = 'array' AND
           (stage_branches = '[]' OR jsonb_array_length(stage_branches) = jsonb_array_length(stage_groups)));
