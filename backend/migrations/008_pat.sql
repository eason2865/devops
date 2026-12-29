CREATE TABLE personal_token (
    id bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    principal_id bigint NOT NULL REFERENCES principal,
    token_hash bytea NOT NULL UNIQUE CHECK (octet_length(token_hash)=32),
    name text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 40),
    created_at timestamptz NOT NULL DEFAULT now(),
    expires_at timestamptz NOT NULL,
    last_used_at timestamptz,
    revoked_at timestamptz,
    CHECK (expires_at>created_at AND expires_at<=created_at+999999*interval '24 hours')
);
CREATE INDEX personal_token_owner ON personal_token(principal_id,id DESC);
