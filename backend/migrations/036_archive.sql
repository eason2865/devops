-- Generic CI produces a downloadable ZIP only, never a deployment target.
ALTER TABLE local_source
    DROP CONSTRAINT local_source_kind_check,
    ADD CONSTRAINT local_source_kind_check CHECK (kind IN ('stack','site','archive'));

ALTER TABLE project_pipeline
    DROP CONSTRAINT project_pipeline_kind_check,
    ADD CONSTRAINT project_pipeline_kind_check CHECK (kind IN ('stack','site','archive'));

ALTER TABLE named_pipeline
    DROP CONSTRAINT named_pipeline_kind_check,
    ADD CONSTRAINT named_pipeline_kind_check CHECK (kind IN ('stack','site','archive'));

ALTER TABLE project_repository
    DROP CONSTRAINT project_repository_kind_check,
    ADD CONSTRAINT project_repository_kind_check CHECK (kind IN ('stack','site','archive'));
