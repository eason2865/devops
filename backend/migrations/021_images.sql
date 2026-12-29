-- Each receipt pins the repository and manifest digest together. Existing
-- receipts cannot be changed by either application role.
CREATE TABLE run_image (
  project_id bigint NOT NULL,
  run_id bigint NOT NULL,
  image text NOT NULL CHECK (length(image) <= 512 AND image ~ '@sha256:[0-9a-f]{64}$'),
  created_by bigint NOT NULL REFERENCES principal,
  created_at timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (project_id,run_id,image),
  FOREIGN KEY (project_id,run_id) REFERENCES build_run(project_id,id)
);
