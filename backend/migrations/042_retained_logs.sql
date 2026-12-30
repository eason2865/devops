-- Keep live reads small. Only final uploads can add the sanitized prefix.
-- Old, truncated tails cannot be reconstructed.
ALTER TABLE build_run_log
    ADD COLUMN retained_prefix text,
    ADD COLUMN earlier_truncated boolean NOT NULL DEFAULT false,
    ADD CONSTRAINT retained_log_bounds CHECK (
        (retained_prefix IS NULL AND NOT earlier_truncated)
        OR (retained_prefix IS NOT NULL AND complete AND truncated
            AND octet_length(retained_prefix) > 0
            AND octet_length(retained_prefix) + octet_length(content) <= 131072)
    );
