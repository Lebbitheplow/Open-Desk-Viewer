-- What a device says about its own setup.
--
-- Being online is not the same as being reachable: an Android device whose
-- accessibility service was switched off still sends heartbeats, and a
-- technician only finds out when the session shows a screen that ignores every
-- tap. The client now reports the grants it holds with each heartbeat.
--
-- One row per device, holding the latest report. A device that reports nothing
-- (the desktop clients, and Android builds older than this) has no row, which
-- the portal shows as unknown rather than as a problem.
CREATE TABLE device_readiness (
    device_id        UUID PRIMARY KEY REFERENCES devices(id) ON DELETE CASCADE,

    accessibility    BOOLEAN NOT NULL,
    battery_exempt   BOOLEAN NOT NULL,
    overlay          BOOLEAN NOT NULL,
    notifications    BOOLEAN NOT NULL,
    -- Whether a screen capture token is held, or would be granted silently.
    projection       BOOLEAN NOT NULL,
    locked           BOOLEAN NOT NULL,

    -- How the screen is being captured now: 'projection', 'screenshot', or
    -- empty when no session is open.
    capture_mode     VARCHAR(16) NOT NULL DEFAULT '',

    manufacturer     VARCHAR(64) NOT NULL DEFAULT '',
    model            VARCHAR(64) NOT NULL DEFAULT '',
    os_version       VARCHAR(32) NOT NULL DEFAULT '',

    -- The grants a session needs with nobody holding the device. Accessibility
    -- both injects input and answers the capture dialog, so projection is not
    -- in the list: it follows from the first one.
    unattended_ready BOOLEAN NOT NULL
        GENERATED ALWAYS AS (accessibility AND battery_exempt AND overlay) STORED,

    -- When the report last changed, not when it was last received.
    -- devices.last_seen_at already says that.
    changed_at       TIMESTAMPTZ NOT NULL DEFAULT now()
);

CREATE INDEX idx_device_readiness_not_ready ON device_readiness(device_id) WHERE NOT unattended_ready;
