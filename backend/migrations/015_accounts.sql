CREATE TABLE console_login (
    principal_id bigint PRIMARY KEY REFERENCES principal(id) ON DELETE CASCADE,
    token_hash bytea NOT NULL UNIQUE CHECK (octet_length(token_hash) = 32)
);
