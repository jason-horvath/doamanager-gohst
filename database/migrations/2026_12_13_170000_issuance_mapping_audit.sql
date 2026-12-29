-- Reference mappings are business settings, not transport bodies/secrets. Keep
-- their before/after values visible in the existing sanitized audit trail.
ALTER TABLE financial.issuance_mappings RENAME COLUMN payload TO configuration;
