DROP TABLE IF EXISTS viewer_sessions;

ALTER TABLE users DROP COLUMN IF EXISTS sessions_revoked_at;

DROP INDEX IF EXISTS idx_customers_address_trgm;
DROP INDEX IF EXISTS idx_customers_contact_email_trgm;
DROP INDEX IF EXISTS idx_customers_contact_name_trgm;
DROP INDEX IF EXISTS idx_customers_name_trgm;

ALTER TABLE customers
    DROP COLUMN IF EXISTS address,
    DROP COLUMN IF EXISTS contact_phone,
    DROP COLUMN IF EXISTS contact_email,
    DROP COLUMN IF EXISTS contact_name;
