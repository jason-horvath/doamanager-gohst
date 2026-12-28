-- Staff login identity only. CRM contacts may legitimately share an email.
-- Existing collisions must be resolved explicitly; do not silently merge rows.
CREATE UNIQUE INDEX users_email_identity ON users (lower(btrim(email)));
