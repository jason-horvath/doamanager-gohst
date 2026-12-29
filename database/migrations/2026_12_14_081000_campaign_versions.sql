CREATE FUNCTION campaign.business_data(doc jsonb)RETURNS jsonb LANGUAGE sql IMMUTABLE AS $$SELECT coalesce(jsonb_object_agg(key,value),'{}') FROM jsonb_each(doc)WHERE key!~*'(password|secret|token|credential|cookie|authorization|session|private_?key|access_?key)'$$;
ALTER TABLE campaign.versions ADD COLUMN summary jsonb NOT NULL DEFAULT '{}',ADD COLUMN fields jsonb NOT NULL DEFAULT '{}';
CREATE FUNCTION campaign.snapshot(c bigint)RETURNS jsonb LANGUAGE sql STABLE AS $$
 SELECT jsonb_build_object(
 'fields',coalesce((SELECT jsonb_object_agg(j.key,j.value) FROM campaign.effective e CROSS JOIN LATERAL jsonb_each(e.data||jsonb_build_object('version',p.version,'rowStatus',p.row_status)||CASE WHEN EXISTS(SELECT 1 FROM campaign_pdf.settings WHERE campaign_id=c)THEN jsonb_build_object('agencyBillboardIdDisplayFormat',(SELECT format FROM campaign_pdf.settings WHERE campaign_id=c))ELSE '{}'::jsonb END)j WHERE e.snapshot_id=p.snapshot_id AND e.source_id=p.id AND j.key=ANY(ARRAY['id','version','rowStatus','dateCreated','dateToOpen','dateToContract','quickbooksInvoiceNumber','createdByApi','campaignName','title','agencyId','clientId','productId','contactId','userId','csrId','teamId','plantId','oohBudget','cancellationId','billingTypeId','billingTime','crPercent','photoFee','strength','agencyApproval','hideFromVendors','specsRequested','popsRequested','startDate','endDate','dueDate','clientDueDate','dateSubmitted','holdUntilDate','hardTakeDownDate','coverageTypeId','locationRadius1','locationRadius2','locationRadius3','maxClientProximity','zipCodes','counties','geopathRange','geopathRatingsBy','creativeContactName','creativeContactPhone','creativeContactEmail','agencyCampaignId','externalId','showKey','vendorOnMap','agencyBillboardIdDisplayFormat','status','jobStatus','lostReasonId','lostReason'])),'{}'),
 'brief',coalesce((SELECT content FROM campaign.briefs WHERE campaign_id=c),'{}'),
 'formats',coalesce((SELECT to_jsonb(format_ids) FROM campaign.format_preferences WHERE campaign_id=c),(SELECT to_jsonb(array_agg(DISTINCT type_id ORDER BY type_id)FILTER(WHERE type_id>0))FROM readmodel.rfp_ad_types WHERE snapshot_id=p.snapshot_id AND campaign_id=c),'[]'),
 'markets',coalesce((SELECT jsonb_agg(jsonb_build_object('id',m.market_id,'order',m.sort_order,'reference',m.agency_contract_number) ORDER BY m.sort_order,m.id)FROM readmodel.effective_campaign_markets m WHERE m.snapshot_id=p.snapshot_id AND m.campaign_id=c),'[]'),
 'audiences',coalesce((SELECT jsonb_agg(data ORDER BY id)FROM campaign.effective_audiences WHERE campaign_id=c),'[]'),
 'locations',coalesce((SELECT jsonb_agg(jsonb_build_object('list_id',k.list_id,'role',k.role,'revision',k.revision,'scope',l.scope,'client_id',l.client_id,'deleted',l.is_deleted,'library_revision',l.revision,'points_version',l.points_version)ORDER BY k.role,k.list_id)FROM locations.effective_links k LEFT JOIN locations.effective_lists l ON l.id=k.list_id WHERE k.campaign_id=c AND NOT k.is_deleted),'[]'),
 'media',coalesce((SELECT jsonb_agg(jsonb_build_object('id',m.id,'unit_id',m.unit_id,'data',campaign.business_data(coalesce(n.data,r.data,jsonb_build_object('billboardId',m.unit_id,'proposalId',c,'status',m.status,'rowStatus',m.row_status,'lineNumber',m.line_number,'vendorQuote',m.vendor_quote,'clientRate',m.client_rate))),'revision',coalesce(n.revision,0)) ORDER BY m.id) FROM readmodel.effective_campaign_media m LEFT JOIN campaign_media.entries n ON n.id=m.id LEFT JOIN legacy.records r ON r.snapshot_id=m.snapshot_id AND r.source_table='proposal_billboard'AND r.source_id=m.id WHERE m.snapshot_id=p.snapshot_id AND m.campaign_id=c),'[]'),
 'flights',coalesce((SELECT jsonb_agg(jsonb_build_object('kind',kind,'id',id,'revision',revision,'data',campaign.business_data(data),'deleted',is_deleted)ORDER BY kind,id)FROM flights.records WHERE campaign_id=c),'[]'),
 'details',coalesce((SELECT jsonb_agg(jsonb_build_object('id',id,'media_id',media_id,'data',campaign.business_data(data))ORDER BY id)FROM campaign.effective_details WHERE campaign_id=c),'[]'),
 'exclusions',coalesce((SELECT jsonb_agg(unit_id ORDER BY id)FROM readmodel.effective_campaign_blacklist WHERE snapshot_id=p.snapshot_id AND campaign_id=c),'[]'),
 'contacts',coalesce((SELECT jsonb_agg(jsonb_build_object('id',contact_id,'availability',availability,'production',production,'contracts',contracts,'pop',pop)ORDER BY contact_id) FROM rfp.campaign_contacts WHERE campaign_id=c),'[]'),
 'layout',coalesce((SELECT fields FROM grid.layouts WHERE campaign_id=c),'[]'),
 'layout_sources',coalesce((SELECT jsonb_agg(r.data ORDER BY r.source_id)FROM grid_source.source r JOIN grid_source.import i ON i.snapshot_id=r.snapshot_id WHERE r.source_table IN('proposal_spreadsheet','proposalCustomFields')AND(r.data->>'proposalId')::bigint=c),'[]'),
 'snapshots',jsonb_build_object('core',p.snapshot_id,'grid',(SELECT snapshot_id FROM grid_source.import),'locations',(SELECT snapshot_id FROM rfp_coverage.import),'planner',(SELECT snapshot_id FROM planner.source_import)))
 FROM readmodel.effective_campaigns p JOIN legacy.current_snapshot s ON s.snapshot_id=p.snapshot_id WHERE p.id=c
$$;
CREATE FUNCTION campaign.capture_version(c bigint,n integer,why text)RETURNS void LANGUAGE plpgsql AS $$DECLARE doc jsonb;a bigint;summary jsonb;BEGIN
 a=nullif(nullif(current_setting('record_audit.actor_id',true),''),'0')::bigint;
 doc=campaign.snapshot(c);IF doc IS NULL THEN RAISE EXCEPTION 'A version requires a current campaign';END IF;
 summary=jsonb_build_object('media',(SELECT count(*)FROM jsonb_array_elements(doc->'media')m WHERE m->'data'->>'rowStatus'='1'AND m->'data'->>'status'='1'),'removed',(SELECT count(*)FROM jsonb_array_elements(doc->'media')m WHERE m->'data'->>'rowStatus'='1'AND m->'data'->>'status'='2'),'details',jsonb_array_length(doc->'details'),'formats',jsonb_array_length(doc->'formats'),'markets',jsonb_array_length(doc->'markets'),'locations',jsonb_array_length(doc->'locations'),'exclusions',jsonb_array_length(doc->'exclusions'),'contacts',jsonb_array_length(doc->'contacts'),'audiences',jsonb_array_length(doc->'audiences'),'layout',jsonb_array_length(doc->'layout'));
 INSERT INTO campaign.versions(campaign_id,number,actor_id,reason,digest,payload,summary,fields)VALUES(c,n,a,why,encode(sha256(convert_to(doc::text,'UTF8')),'hex'),doc,summary,doc->'fields');
END$$;
CREATE FUNCTION campaign.mark_changed(c bigint,why text,force boolean DEFAULT false)RETURNS integer LANGUAGE plpgsql AS $$DECLARE n integer;BEGIN
 IF coalesce(current_setting('record_audit.actor_kind',true),'')<>'user' OR NOT force AND coalesce(current_setting('campaign.version_batch',true),'')='1' THEN RETURN NULL;END IF;
 PERFORM pg_advisory_xact_lock(617230421,c::integer);
 SELECT greatest(coalesce(version,0)+1,1) INTO n FROM readmodel.effective_campaigns p JOIN legacy.current_snapshot s ON s.snapshot_id=p.snapshot_id WHERE p.id=c;
 IF n IS NULL THEN RETURN NULL;END IF;
 INSERT INTO campaign.counters(campaign_id,number)VALUES(c,n)ON CONFLICT(campaign_id)DO UPDATE SET number=excluded.number;
 PERFORM campaign.capture_version(c,n,why);RETURN n;
END$$;
CREATE FUNCTION campaign.related_version()RETURNS trigger LANGUAGE plpgsql AS $$BEGIN
 IF TG_OP='UPDATE' AND record_audit.content(to_jsonb(NEW)) IS NOT DISTINCT FROM record_audit.content(to_jsonb(OLD)) THEN RETURN NEW;END IF;
 -- Source seed INSERTs are baselines. New proposal copies are explicitly batched.
 IF TG_OP='INSERT' AND TG_TABLE_NAME='briefs' THEN RETURN NEW;END IF;
 PERFORM campaign.mark_changed(NEW.campaign_id,coalesce(nullif(current_setting('campaign.change_reason',true),''),current_setting('record_audit.operation',true),'Proposal preferences updated'));
 RETURN NEW;END$$;
DO $$DECLARE t text;BEGIN FOREACH t IN ARRAY ARRAY['campaign.briefs','campaign.format_preferences','campaign.market_preferences','campaign.audience_preferences','rfp.campaign_settings','campaign_pdf.settings']LOOP EXECUTE format('CREATE TRIGGER zzz_proposal_version AFTER INSERT OR UPDATE ON %s FOR EACH ROW EXECUTE FUNCTION campaign.related_version()',t);END LOOP;END$$;
CREATE FUNCTION campaign.check_source(s bigint)RETURNS void LANGUAGE plpgsql AS $$BEGIN
 IF EXISTS(SELECT 1 FROM campaign.records n LEFT JOIN legacy.records r ON r.snapshot_id=s AND r.source_table='proposal'AND r.source_id=n.campaign_id WHERE n.source_data IS NOT NULL AND r.data IS DISTINCT FROM n.source_data)THEN RAISE EXCEPTION 'Proposal source drift requires reviewed merge; native edits were not overwritten';END IF;
END$$;
