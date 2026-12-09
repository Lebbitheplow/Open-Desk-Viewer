-- Device claims: registering a device by link instead of by a baked-in token.
--
-- A generic client that carries no enrollment token asks for a claim. It gets a
-- short human code and a link to show, plus a poll secret it keeps to itself.
-- An administrator signs in to the portal, opens the link or types the code,
-- chooses the customer the device belongs to, and approves. The device's next
-- poll then receives a single-use enrollment token minted for that choice, and
-- redeems it through the ordinary /api/enroll path.
--
-- Nothing in this table is a credential on its own. The poll secret is stored
-- only as a SHA-256 hash, like every other secret here, and the enrollment
-- token is minted at the moment the device collects it rather than at approval,
-- so no plaintext token ever sits in the database waiting to be fetched.
CREATE TABLE device_claims (
    id                  UUID PRIMARY KEY DEFAULT uuid_generate_v4(),
    -- What the administrator types or follows: XXXX-XXXX from an alphabet with
    -- no 0/O or 1/I, so it can be read off a phone screen without mistakes.
    code                VARCHAR(16) NOT NULL UNIQUE,
    secret_hash         VARCHAR(64) NOT NULL,

    -- What the device said about itself when it asked, shown to the approver so
    -- they can tell the device in front of them from one they were not
    -- expecting. Self-reported, so informational only.
    rustdesk_id         VARCHAR(64),
    hostname            VARCHAR(255),
    os                  VARCHAR(255),
    serial              VARCHAR(255),
    client_ip           VARCHAR(64),

    status              VARCHAR(16) NOT NULL DEFAULT 'pending'
                        CHECK (status IN ('pending', 'approved', 'denied', 'consumed')),

    -- The approver's choice, carried onto the enrollment token at collection.
    customer_id         UUID REFERENCES customers(id) ON DELETE CASCADE,
    location_id         UUID REFERENCES locations(id) ON DELETE SET NULL,
    device_group_id     UUID REFERENCES device_groups(id) ON DELETE SET NULL,
    decided_by          BIGINT REFERENCES users(id) ON DELETE SET NULL,
    decided_at          TIMESTAMPTZ,

    enrollment_token_id UUID REFERENCES enrollment_tokens(id) ON DELETE SET NULL,

    expires_at          TIMESTAMPTZ NOT NULL,
    created_at          TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX idx_device_claims_expires_at ON device_claims(expires_at);
