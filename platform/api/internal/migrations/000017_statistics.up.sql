-- What the statistics dashboards may read, and the role they read it with.
--
-- Anybody who can open a Grafana dashboard can send its datasource SQL of their
-- own, so the boundary is this role and not the dashboards. odv_grafana sees
-- the views below and no table: no credential, password, contact detail, IP
-- address, webhook URL or audit detail is reachable through them.
--
-- The role has no login until somebody turns the dashboards on; the compose
-- profile sets its password. See "Statistics" in platform/README.md.
CREATE SCHEMA stats;

CREATE VIEW stats.devices AS
SELECT d.id, d.name AS device, COALESCE(c.name, 'No customer') AS customer,
       COALESCE(l.name, '') AS location, d.state, d.connectivity, d.last_seen_at, d.created_at,
       COALESCE(NULLIF(d.client_version, ''), 'Unknown') AS client_version,
       COALESCE(NULLIF(d.os, ''), 'Unknown') AS os,
       -- NULL when the device does not report its permissions.
       r.unattended_ready AS setup_ready,
       r.accessibility, r.battery_exempt, r.overlay, r.notifications
FROM devices d
LEFT JOIN customers c ON c.id = d.customer_id
LEFT JOIN locations l ON l.id = d.location_id
LEFT JOIN device_readiness r ON r.device_id = d.id;

-- One row per stretch a device spent in one state. ended_at is NULL for the
-- stretch it is in now.
--
-- online_change is what the start of the stretch did to the number of devices
-- online, so summing it backwards from the present gives the count at any time.
-- Counting back from now, rather than up from the first row, keeps it right
-- once old rows are gone. A device's oldest row has nothing before it to
-- compare with; STALE is the only state entered from ONLINE.
CREATE VIEW stats.connectivity AS
SELECT e.device_id, d.device, d.customer, d.state, e.connectivity, e.occurred_at AS started_at,
       LEAD(e.occurred_at) OVER w AS ended_at,
       (e.connectivity = 'ONLINE')::int
         - COALESCE(LAG(e.connectivity = 'ONLINE') OVER w, e.connectivity = 'STALE')::int AS online_change
FROM device_connectivity_events e
JOIN stats.devices d ON d.id = e.device_id
WINDOW w AS (PARTITION BY e.device_id ORDER BY e.occurred_at, e.id);

-- Sessions that opened, and browser sessions that did not. A RustDesk session is
-- reported by the device, which does not know which person it was.
CREATE VIEW stats.sessions AS
SELECT s.id, s.start_time AS started_at, s.end_time AS ended_at, s.status::text AS status,
       COALESCE(s.duration_seconds, EXTRACT(EPOCH FROM COALESCE(s.end_time, now()) - s.start_time)::int) AS duration_seconds,
       CASE WHEN s.protocol = 'browser' THEN 'Browser' ELSE 'RustDesk app' END AS opened_with,
       COALESCE(u.display_name, 'RustDesk app') AS technician,
       COALESCE(d.device, 'Deleted device') AS device, COALESCE(d.customer, 'No customer') AS customer
FROM connection_sessions s
LEFT JOIN users u ON u.id = s.user_id
LEFT JOIN stats.devices d ON d.id = s.device_id
WHERE s.status <> 'REQUESTED';

CREATE VIEW stats.events AS
SELECT e.created_at, e.event_type, COALESCE(c.name, d.customer, 'No customer') AS customer,
       COALESCE(d.device, '') AS device
FROM audit_events e
LEFT JOIN stats.devices d ON d.id = e.device_id
LEFT JOIN customers c ON c.id = e.customer_id;

DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'odv_grafana') THEN
        CREATE ROLE odv_grafana NOLOGIN;
    END IF;
    -- A dashboard is never worth slowing the API for.
    ALTER ROLE odv_grafana CONNECTION LIMIT 10;
    ALTER ROLE odv_grafana SET default_transaction_read_only = on;
    ALTER ROLE odv_grafana SET statement_timeout = '15s';
    EXECUTE format('GRANT CONNECT ON DATABASE %I TO odv_grafana', current_database());
    GRANT USAGE ON SCHEMA stats TO odv_grafana;
    GRANT SELECT ON ALL TABLES IN SCHEMA stats TO odv_grafana;
EXCEPTION WHEN insufficient_privilege THEN
    RAISE NOTICE
        'Cannot create the odv_grafana role: % lacks CREATEROLE. Create it by hand, with the grants in this migration, to use the statistics dashboards.',
        current_user;
END $$;
