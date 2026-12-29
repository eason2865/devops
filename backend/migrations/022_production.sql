-- Older production approvals have no image. Preserve history but never use
-- those approvals to authorize an image selected after the review.
ALTER TABLE release_plan
    ADD COLUMN image text,
    ADD CHECK (image IS NULL OR target = 'production'),
    ADD FOREIGN KEY (project_id,run_id,image) REFERENCES run_image(project_id,run_id,image);

ALTER TABLE deployment_record DROP CONSTRAINT deployment_record_target_check;
ALTER TABLE deployment_record ADD CONSTRAINT deployment_record_target_check
    CHECK (target IN ('devops','site','production'));

-- One deployment and at most one restoration per production approval.
CREATE UNIQUE INDEX production_receipt ON deployment_record(project_id,release_id,action)
    WHERE target='production';
