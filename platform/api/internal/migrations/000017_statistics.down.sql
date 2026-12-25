DROP SCHEMA IF EXISTS stats CASCADE;

-- The role is kept, as odv_app is: it belongs to the server rather than to this
-- database, and another database may be using it.
DO $$
BEGIN
    IF EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'odv_grafana') THEN
        EXECUTE format('REVOKE CONNECT ON DATABASE %I FROM odv_grafana', current_database());
    END IF;
END $$;
