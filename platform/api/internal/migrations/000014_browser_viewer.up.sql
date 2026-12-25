-- Remote view in the browser, and searching for a device by who owns it.

-- ---------- Customer contact details ----------
--
-- A technician answering the phone knows a person, a number or a street, not a
-- device name. Until now a customer was a code and a name, so none of what the
-- caller could say about themselves led to their machine.
ALTER TABLE customers
    ADD COLUMN contact_name  VARCHAR(255),
    ADD COLUMN contact_email VARCHAR(255),
    ADD COLUMN contact_phone VARCHAR(64),
    ADD COLUMN address       TEXT;

-- The device search matches substrings of these, so each gets the trigram index
-- a leading-wildcard ILIKE needs.
CREATE INDEX idx_customers_name_trgm ON customers USING gin (name gin_trgm_ops);
CREATE INDEX idx_customers_contact_name_trgm ON customers USING gin (contact_name gin_trgm_ops);
CREATE INDEX idx_customers_contact_email_trgm ON customers USING gin (contact_email gin_trgm_ops);
CREATE INDEX idx_customers_address_trgm ON customers USING gin (address gin_trgm_ops);

-- ---------- Sign out everywhere ----------
--
-- Ending a Keycloak session stops new access tokens being issued and does
-- nothing about the one already in a browser, which stays valid until it
-- expires. A token issued before this moment is refused regardless.
ALTER TABLE users ADD COLUMN sessions_revoked_at TIMESTAMPTZ;

-- ---------- Browser viewer sessions ----------
--
-- One row per browser session. connection_sessions remains the history that
-- reports and the audit screen read; this is the live half: the ticket that
-- opens the stream, and the flag that closes it.
--
-- The ticket is a single-use bearer secret with a lifetime of seconds, stored
-- only as a SHA-256 hash like every other secret here. It exists because a
-- browser cannot put an Authorization header on a WebSocket, and the usual
-- alternative is an access token in a URL that ends up in a proxy log.
CREATE TABLE viewer_sessions (
    id                       UUID PRIMARY KEY DEFAULT uuid_generate_v4(),
    connection_session_id    UUID NOT NULL UNIQUE REFERENCES connection_sessions(id) ON DELETE CASCADE,
    device_id                UUID NOT NULL REFERENCES devices(id) ON DELETE CASCADE,
    user_id                  BIGINT NOT NULL REFERENCES users(id) ON DELETE CASCADE,
    view_only                BOOLEAN NOT NULL DEFAULT false,

    ticket_hash              VARCHAR(64) NOT NULL UNIQUE,
    ticket_expires_at        TIMESTAMPTZ NOT NULL,

    -- How many times the API has answered this session's password challenge.
    login_proofs             INTEGER NOT NULL DEFAULT 0,

    created_at               TIMESTAMPTZ NOT NULL DEFAULT now(),
    -- Set when the ticket is spent, which is also what makes it single use.
    started_at               TIMESTAMPTZ,
    -- Moved forward by whichever API process holds the socket. A row that stops
    -- moving belongs to a process that died, and is reaped.
    last_alive_at            TIMESTAMPTZ,

    termination_requested_at TIMESTAMPTZ,
    termination_requested_by BIGINT REFERENCES users(id) ON DELETE SET NULL,

    ended_at                 TIMESTAMPTZ,
    end_reason               VARCHAR(64)
);

CREATE INDEX idx_viewer_sessions_open ON viewer_sessions(created_at) WHERE ended_at IS NULL;
CREATE INDEX idx_viewer_sessions_user_id ON viewer_sessions(user_id);
CREATE INDEX idx_viewer_sessions_device_id ON viewer_sessions(device_id);
