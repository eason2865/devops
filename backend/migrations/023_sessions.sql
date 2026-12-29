-- A callback must match a browser cookie, state and short-lived PKCE verifier.
-- DELETE ... RETURNING consumes the challenge exactly once across API replicas.
CREATE TABLE oidc_login (
    browser bytea PRIMARY KEY,
    state text NOT NULL,
    nonce text NOT NULL,
    verifier text NOT NULL,
    expires_at timestamptz NOT NULL DEFAULT now() + interval '5 minutes'
);
CREATE INDEX oidc_expiry ON oidc_login(expires_at);

-- The v0.2 baseline rechecks permissions directly and no longer writes this counter.
ALTER TABLE project DROP COLUMN auth_epoch;
