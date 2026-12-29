-- The private key stays on the deployment host. The API stores only a
-- compact encrypted envelope and the pinned identity of the cluster.
ALTER TABLE project_resource
    ADD COLUMN sealed_config text,
    ADD COLUMN api_server text NOT NULL DEFAULT '',
    ADD COLUMN ca_sha256 text NOT NULL DEFAULT '',
    ADD CONSTRAINT cluster_config CHECK (
        (sealed_config IS NULL AND api_server='' AND ca_sha256='') OR
        (kind='kubernetes' AND sealed_config IS NOT NULL AND
         octet_length(sealed_config) BETWEEN 1 AND 60000 AND
         api_server LIKE 'https://%' AND ca_sha256 ~ '^[a-f0-9]{64}$')
    );
