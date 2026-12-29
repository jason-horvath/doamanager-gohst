DROP INDEX production.production_external_order;
CREATE UNIQUE INDEX production_external_order ON production.orders(((snapshot->>'printer_id')::bigint),provider_id) WHERE provider_id<>'';
