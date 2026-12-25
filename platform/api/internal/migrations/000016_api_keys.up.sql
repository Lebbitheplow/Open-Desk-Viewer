-- Credentials for scripts and other systems.
--
-- A key acts for the administrator who created it and can never do more than
-- that person can now: their account is read on every request, so disabling or
-- demoting them stops the key. On top of that a key is limited by can_write and
-- by the list of routes that accept keys at all; see internal/apiv1/apikeys.go.
--
-- Only the hash is stored. The value is shown once, when it is created.
CREATE TABLE api_keys (
    id           UUID PRIMARY KEY DEFAULT uuid_generate_v4(),
    name         VARCHAR(100) NOT NULL,
    token_hash   CHAR(64) NOT NULL UNIQUE,
    -- The start of the value, so a key found in a script can be matched to a row.
    prefix       VARCHAR(16) NOT NULL,
    can_write    BOOLEAN NOT NULL DEFAULT false,
    created_by   BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    created_at   TIMESTAMPTZ NOT NULL DEFAULT now(),
    -- NULL means it does not expire.
    expires_at   TIMESTAMPTZ,
    last_used_at TIMESTAMPTZ,
    last_used_ip VARCHAR(64),
    revoked_at   TIMESTAMPTZ
);

CREATE INDEX idx_api_keys_created_by ON api_keys(created_by);
