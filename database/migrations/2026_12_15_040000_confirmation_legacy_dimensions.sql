-- MySQL DECIMAL dimensions such as 588.00 are exact whole inches, not errors.
-- Fractions, negative/out-of-range values and malformed originals remain unknown;
-- their original bytes are retained and flagged instead of rounding silently.
CREATE FUNCTION confirmation.whole_number(value text)RETURNS bigint LANGUAGE plpgsql IMMUTABLE AS $$DECLARE n numeric;BEGIN
 IF value IS NULL OR trim(value)=''THEN RETURN NULL;END IF;
 n=value::numeric;IF n<0 OR n>2147483647 OR n<>trunc(n)THEN RETURN NULL;END IF;RETURN n::bigint;
 EXCEPTION WHEN OTHERS THEN RETURN NULL;
END$$;
CREATE OR REPLACE FUNCTION confirmation.candidates(c bigint,k text,v bigint,ids bigint[] DEFAULT NULL)
RETURNS TABLE(target_id bigint,company_id bigint,unit_id bigint,question jsonb) LANGUAGE sql STABLE AS $$
WITH campaign AS MATERIALIZED(SELECT p.id,p.snapshot_id,p.start_raw,p.end_raw,e.data FROM readmodel.effective_campaigns p JOIN legacy.current_snapshot s ON s.snapshot_id=p.snapshot_id JOIN campaign.effective e ON e.snapshot_id=p.snapshot_id AND e.source_id=p.id WHERE p.id=c),
assignments AS MATERIALIZED(SELECT a.id,a.flight_id,a.data,a.is_deleted,f.data flight_data,f.is_deleted flight_deleted FROM flights.records a LEFT JOIN flights.records f ON f.campaign_id=c AND f.kind='flight' AND f.id=a.flight_id WHERE a.campaign_id=c AND a.kind='assignment'),
windows AS MATERIALIZED(SELECT nullif(data->>'billboardId','')::bigint unit_id,jsonb_agg(DISTINCT jsonb_build_object('start',coalesce(nullif(data->>'startDate',''),flight_data->>'startDate',''),'end',coalesce(nullif(data->>'endDate',''),flight_data->>'endDate','')))dates FROM assignments WHERE NOT is_deleted AND NOT coalesce(flight_deleted,true)GROUP BY 1),
base AS MATERIALIZED(
 SELECT a.id,coalesce(nullif(a.data->>'companyId','')::bigint,0) expected_vendor,nullif(a.data->>'billboardId','')::bigint unit_id,a.data d,
 coalesce(nullif(a.data->>'startDate',''),a.flight_data->>'startDate','')s,coalesce(nullif(a.data->>'endDate',''),a.flight_data->>'endDate','')e,
 NOT a.is_deleted AND NOT coalesce(a.flight_deleted,true) parents,
 a.data->>'vendorPeriodCost' cost,a.data->>'vendorSpots' spots,
 CASE coalesce(a.data->>'onHold','0') WHEN '1' THEN 'accepted'WHEN '2'THEN 'declined'WHEN '3'THEN 'backup'ELSE 'unrequested'END state,
 coalesce(a.data->>'holdReason','') reason,coalesce(a.data->>'primaryHoldExpiresAt','') backup,coalesce(a.data->>'reconfirmationRequestedAt','') requested,
 jsonb_build_array(a.data-ARRAY['onHold','holdReason','primaryHoldExpiresAt','holdProductionDetails'],a.flight_data) basis
 FROM assignments a WHERE k='hold' AND(ids IS NULL OR a.id=ANY(ids))
 UNION ALL
 SELECT m.id,0,m.unit_id,coalesce(n.data,r.data,'{}'),p.start_raw,p.end_raw,m.status=1 AND m.row_status=1,m.vendor_quote::text,coalesce(n.data->>'spots',r.data->>'spots','1'),
 CASE WHEN coalesce(n.data->>'reconfirmedAt',r.data->>'reconfirmedAt','')NOT IN('','0','0000-00-00 00:00:00')THEN 'accepted'WHEN coalesce(n.data->>'reconfirmationRequestedAt',r.data->>'reconfirmationRequestedAt','')NOT IN('','0','0000-00-00 00:00:00')THEN 'pending'ELSE 'unrequested'END,'','',coalesce(n.data->>'reconfirmationRequestedAt',r.data->>'reconfirmationRequestedAt',''),
 jsonb_build_array(coalesce(n.data,r.data,'{}')-ARRAY['reconfirmedAt','reconfirmationRequestedAt'],w.dates)
 FROM campaign p JOIN readmodel.effective_campaign_media m ON m.snapshot_id=p.snapshot_id AND m.campaign_id=p.id LEFT JOIN campaign_media.entries n ON n.id=m.id LEFT JOIN legacy.records r ON r.snapshot_id=m.snapshot_id AND r.source_table='proposal_billboard' AND r.source_id=m.id LEFT JOIN windows w ON w.unit_id=m.unit_id
 WHERE k='reconfirm' AND m.row_status=1 AND m.status=1 AND(ids IS NULL OR m.id=ANY(ids))
)
SELECT x.id,coalesce(b.company_id,0),x.unit_id,jsonb_build_object(
 'target_id',x.id,'unit_id',x.unit_id,'company_id',coalesce(b.company_id,0),'kind',k,'number',coalesce(nullif(b.unit_number,''),'Board #'||x.unit_id),'vendor',coalesce(co.name,'Unresolved vendor'),'market',coalesce(b.market,''),'format',coalesce(b.media_type,''),'digital',coalesce(ir.is_digital,false),
 'start',coalesce(x.s,''),'end',coalesce(x.e,''),'windows',CASE WHEN k='hold'THEN jsonb_build_array(jsonb_build_object('start',x.s,'end',x.e))ELSE coalesce(w.dates,jsonb_build_array(jsonb_build_object('start',x.s,'end',x.e)))END,
 'vendor_cost',coalesce(x.cost,''),'quoted_cost',coalesce(quote.four_week_rate::text,''),'spots',coalesce(x.spots,''),
 'pixel_width',coalesce(confirmation.whole_number(x.d->'holdProductionDetails'->>'pixel_width'),confirmation.whole_number(bd.data->>'adWidth'),0),'pixel_height',coalesce(confirmation.whole_number(x.d->'holdProductionDetails'->>'pixel_height'),confirmation.whole_number(bd.data->>'adHeight'),0),'bleed_width',coalesce(confirmation.whole_number(x.d->'holdProductionDetails'->>'bleed_width'),confirmation.whole_number(bd.data->>'bleedWidth'),0),'bleed_height',coalesce(confirmation.whole_number(x.d->'holdProductionDetails'->>'bleed_height'),confirmation.whole_number(bd.data->>'bleedHeight'),0),'ship_to_id',coalesce(nullif(x.d->'holdProductionDetails'->>'ship_to_id','')::bigint,nullif(bd.data->>'shipToLocationId','')::bigint,0),'dimensions_need_review',EXISTS(SELECT 1 FROM unnest(ARRAY[bd.data->>'adWidth',bd.data->>'adHeight',bd.data->>'bleedWidth',bd.data->>'bleedHeight'])value WHERE coalesce(value,'')<>''AND confirmation.whole_number(value)IS NULL),'custom_spec_id',coalesce(nullif(x.d->'holdProductionDetails'->>'spec_document_id','')::bigint,0),'official_spec_id',coalesce(nullif(bd.data->>'customSpecsheetId','')::bigint,0),
 'available',coalesce(x.parents AND b.row_status=1 AND b.status=1 AND co.business_status=1 AND NOT co.is_deleted AND co.type_id=3 AND ir.unit_id IS NOT NULL AND(x.expected_vendor=0 OR x.expected_vendor=co.id),false),'source_state',CASE WHEN k='reconfirm'AND coalesce(quote.reconfirmed,false)THEN CASE WHEN quote.available=2 THEN 'declined'ELSE 'accepted'END ELSE x.state END,'source_reason',x.reason,'source_backup',x.backup,'source_requested',greatest(x.requested,coalesce(quote.requested,'')),
 'basis',encode(sha256(convert_to(jsonb_build_array(x.basis,bd.data,p.start_raw,p.end_raw,w.dates,quote.id)::text,'UTF8')),'hex'))
 FROM base x CROSS JOIN campaign p LEFT JOIN readmodel.inventory b ON b.snapshot_id=p.snapshot_id AND b.id=x.unit_id LEFT JOIN inventory.effective bd ON bd.snapshot_id=p.snapshot_id AND bd.source_table='billboard' AND bd.source_id=x.unit_id LEFT JOIN crm.companies co ON co.id=b.company_id LEFT JOIN readmodel.rfp_inventory_rules ir ON ir.snapshot_id=p.snapshot_id AND ir.unit_id=x.unit_id LEFT JOIN windows w ON w.unit_id=x.unit_id
 LEFT JOIN LATERAL(SELECT a.id,a.available,a.four_week_rate,coalesce(raw.data->>'isReconfirmed','0')='1' reconfirmed,raw.data->>'reconfirmationRequestedAt' requested FROM readmodel.rfp_availability a LEFT JOIN legacy.records raw ON raw.snapshot_id=a.snapshot_id AND raw.source_table='availability' AND raw.source_id=a.id WHERE a.snapshot_id=p.snapshot_id AND a.campaign_id=c AND a.unit_id=x.unit_id AND a.row_status=1 ORDER BY a.id DESC LIMIT 1)quote ON true
 WHERE(v=0 OR b.company_id=v)
$$;
