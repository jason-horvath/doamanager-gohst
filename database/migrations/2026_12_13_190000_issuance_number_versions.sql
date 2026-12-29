-- Namespace numbering uses row locks and also participates in revision/audit
-- metadata. Align its physical schema with the feature version stamp.
ALTER TABLE financial.issuance_numbers ADD COLUMN revision bigint NOT NULL DEFAULT 1;
