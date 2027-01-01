#!/usr/bin/env python3
"""Emit typed business projections with current source/native provenance.
Identity and parent keys remain ordinary indexed columns, not JSON predicates.
"""
import json,re
from pathlib import Path
root=Path(__file__).resolve().parents[1];schema=json.loads((root/'app/grid/source_schema.json').read_text())
legacy=lambda table:"SELECT r.source_id,r.data FROM legacy.records r JOIN legacy.current_snapshot s ON s.snapshot_id=r.snapshot_id WHERE r.source_table='"+table+"'"
raw={
'billboard':"SELECT b.source_id,b.data FROM inventory.effective b JOIN legacy.current_snapshot s ON s.snapshot_id=b.snapshot_id",
'proposal_billboard':"SELECT m.id source_id,m.campaign_id,m.unit_id,coalesce(n.data,r.data) data FROM readmodel.effective_campaign_media m JOIN legacy.current_snapshot s ON s.snapshot_id=m.snapshot_id LEFT JOIN campaign_media.entries n ON n.id=m.id LEFT JOIN legacy.records r ON r.snapshot_id=m.snapshot_id AND r.source_table='proposal_billboard' AND r.source_id=m.id",
'proposal':"SELECT r.source_id,r.data||coalesce(b.content,'{}') data FROM legacy.records r JOIN legacy.current_snapshot s ON s.snapshot_id=r.snapshot_id LEFT JOIN campaign.briefs b ON b.campaign_id=r.source_id WHERE r.source_table='proposal'",
'company':"SELECT r.source_id,r.data||jsonb_build_object('companyName',c.name) data FROM legacy.records r JOIN legacy.current_snapshot s ON s.snapshot_id=r.snapshot_id JOIN crm.companies c ON c.id=r.source_id WHERE r.source_table='company'",
'document':"SELECT r.source_id,coalesce(d.data,r.data) data FROM legacy.records r JOIN legacy.current_snapshot s ON s.snapshot_id=r.snapshot_id LEFT JOIN documents.records d ON d.id=r.source_id WHERE r.source_table='document'",
'availability':"SELECT a.id source_id,a.campaign_id,a.unit_id,r.data FROM readmodel.rfp_availability a JOIN legacy.current_snapshot s ON s.snapshot_id=a.snapshot_id JOIN legacy.records r ON r.snapshot_id=a.snapshot_id AND r.source_table='availability' AND r.source_id=a.id UNION ALL SELECT 1000000000000+l.submission_id*1000000000+l.unit_id,q.campaign_id,l.unit_id,jsonb_build_object('id',1000000000000+l.submission_id*1000000000+l.unit_id,'proposalId',q.campaign_id,'billboardId',l.unit_id,'rowStatus',1,'available',l.available,'fourWeekRate',l.four_week_rate,'askingPrice',l.entered_rate,'productionCost',l.production,'installationCost',l.installation,'spots',l.spots,'startDate',l.start_date,'endDate',l.end_date,'notes',l.notes,'rateTypeId',1) FROM rfp.submission_lines l JOIN rfp.submissions sub ON sub.id=l.submission_id JOIN rfp.requests q ON q.id=sub.request_id"
}
for table,kind in [('flight_date','flight'),('billboard_pop','assignment')]:
 raw[table]="SELECT f.id source_id,f.campaign_id,(f.data->>'billboardId')::bigint unit_id,f.data||jsonb_build_object('id',f.id,'proposalId',f.campaign_id,'flightDateId',f.flight_id,'rowStatus',CASE WHEN f.is_deleted THEN 0 ELSE 1 END) data FROM flights.records f WHERE f.kind='"+kind+"' UNION ALL SELECT r.source_id,(r.data->>'proposalId')::bigint,(r.data->>'billboardId')::bigint,r.data FROM legacy.records r JOIN legacy.current_snapshot s ON s.snapshot_id=r.snapshot_id WHERE r.source_table='"+table+"' AND NOT EXISTS(SELECT 1 FROM flights.records f WHERE f.id=r.source_id AND f.kind='"+kind+"')"
extra={'location','lu_advertisingtypeparent','proposal_tab','billboard_tab_data','geopath_demo_category'}
for table in extra:raw[table]="SELECT r.source_id,r.data FROM grid_source.source r JOIN grid_source.import s ON s.snapshot_id=r.snapshot_id WHERE r.source_table='"+table+"'"
for table in ['lu_direction','lu_billboardread']:
 raw[table]=legacy(table)+" UNION ALL SELECT h.source_id,h.data FROM image_history.source h JOIN image_history.import i ON i.snapshot_id=h.snapshot_id WHERE h.source_table='"+table+"' AND NOT EXISTS(SELECT 1 FROM legacy.records r JOIN legacy.current_snapshot s ON s.snapshot_id=r.snapshot_id WHERE r.source_table='"+table+"' AND r.source_id=h.source_id)"
output=[]
for table,columns in schema.items():
 fields=[]
 for c in columns:
  value='j."'+c['name']+'"'
  if re.match(r'(tinyint|smallint|mediumint|int|bigint|float|double|decimal)',c['type']):value="nullif("+value+",'')::"+('bigint' if c['name'].lower().endswith('id') else 'numeric')
  if c['name'].lower()=='id':value='r.source_id'
  if c['name'].lower()=='proposalid'and table in {'proposal_billboard','availability','flight_date','billboard_pop'}:value='r.campaign_id'
  if c['name'].lower()=='billboardid'and table in {'availability','billboard_pop','proposal_billboard'}:value='r.unit_id'
  fields.append(value+' AS "'+c['name'].lower()+'"')
 # Existing view numeric identity types must stay identical on replacement.
 # Identity/parent keys keep bigint types for index predicates; money stays numeric.
 output.append('CREATE OR REPLACE VIEW grid_source.'+table+' AS SELECT '+','.join(fields)+' FROM ('+raw.get(table,legacy(table))+') r CROSS JOIN LATERAL jsonb_to_record(r.data) AS j('+','.join('\"'+c['name']+'\" text' for c in columns)+');')

(root/'database/migrations/2026_12_11_230000_grid_record_projection.sql').write_text('\n'.join(output)+'\n')
print('Typed source projections:',len(schema))
