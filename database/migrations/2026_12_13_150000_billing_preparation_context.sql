-- Retain the human business identity even when a later flight edit removes a
-- generated billing row. Existing overrides remain retained if context is absent.
ALTER TABLE financial.preparation_cells
 ADD COLUMN record_kind text CHECK(record_kind IN('assignment','line')),
 ADD COLUMN record_id bigint CHECK(record_id>0),
 ADD COLUMN billing_date date,
 ADD COLUMN charge_type text CHECK(charge_type IN('MEDIA_COST','INSTALL_COST','PRODUCTION_COST'));
CREATE INDEX financial_preparation_record ON financial.preparation_cells(campaign_id,record_kind,record_id,billing_date);
