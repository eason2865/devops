-- Keep a durable operation identity when the general request cache expires.
ALTER TABLE deployment_record
    ADD COLUMN operation_key text CHECK (length(operation_key) BETWEEN 1 AND 128),
    ADD UNIQUE (project_id, operation_key);
