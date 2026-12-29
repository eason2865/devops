-- Keep the exact instance settings on each run, independent of later edits.
ALTER TABLE project_pipeline ADD COLUMN task_options jsonb NOT NULL DEFAULT '{}' CHECK(jsonb_typeof(task_options)='object');
ALTER TABLE named_pipeline ADD COLUMN task_options jsonb NOT NULL DEFAULT '{}' CHECK(jsonb_typeof(task_options)='object');
ALTER TABLE build_run ADD COLUMN task_options jsonb NOT NULL DEFAULT '{}' CHECK(jsonb_typeof(task_options)='object');
