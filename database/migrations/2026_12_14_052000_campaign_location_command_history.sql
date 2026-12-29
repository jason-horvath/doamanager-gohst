-- Immutable receipts retain human reasons alongside idempotency evidence.
ALTER TABLE locations.receipts ADD COLUMN campaign_id bigint REFERENCES campaign.briefs(campaign_id),ADD COLUMN list_id bigint,ADD COLUMN point_id bigint,ADD COLUMN action text NOT NULL DEFAULT '',ADD COLUMN reason text NOT NULL DEFAULT '';
CREATE INDEX location_receipt_history ON locations.receipts(list_id,created_at DESC);
