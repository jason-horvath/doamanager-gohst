#!/usr/bin/env python3
"""Compare original PHP hold reads and indexed native reads without business writes."""
import json, subprocess, sys
from datetime import datetime, timezone
from decimal import Decimal
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
CONTAINER = 'doamanager-gohst-postgres'

def main():
    campaign = int(sys.argv[1]) if len(sys.argv) > 1 else 21172
    if campaign < 1:
        raise ValueError('Positive campaign required')
    source = json.loads(subprocess.check_output(
        ['php', '-d', 'short_open_tag=1', 'scripts/characterize_confirmations.php', str(ROOT.parent / 'doamanager'), str(campaign)],
        cwd=ROOT, text=True))

    def sql(query):
        return subprocess.check_output(
            ['docker', 'exec', '-i', CONTAINER, 'sh', '-c', 'psql -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d "$POSTGRES_DB" -qAt'],
            input='BEGIN READ ONLY; SET LOCAL jit=off;\n' + query + '\nROLLBACK;\n', text=True)

    statement = f"SELECT company_id,max(question->>'vendor'),count(*) FROM confirmation.candidates({campaign},'hold',0,NULL)GROUP BY company_id;"
    rows = json.loads(sql(f"SELECT coalesce(jsonb_agg(question ORDER BY target_id),'[]')FROM confirmation.candidates({campaign},'hold',0,NULL);"))
    native = {row['target_id']: row for row in rows}
    fields = [('unit', 'unit_id'), ('start', 'start'), ('end', 'end'), ('cost', 'vendor_cost'), ('digital', 'digital'), ('width', 'pixel_width'), ('height', 'pixel_height'), ('bleed_width', 'bleed_width'), ('bleed_height', 'bleed_height')]
    differences = 0
    for original in source:
        current = native.get(original['assignment'])
        if current is None:
            raise RuntimeError('An original active placement is missing from the current reader')
        for old, new in fields:
            before, after = original[old], current[new]
            if old in ('start', 'end'):
                equal = (before or '') == after
            else:
                equal = Decimal(str(before or 0)) == Decimal(int(after) if isinstance(after, bool) else str(after or 0))
            differences += not equal
    if differences:
        raise RuntimeError(f'{differences} source cells differ; review source drift before claiming parity')
    plan = json.loads(sql('EXPLAIN(ANALYZE,BUFFERS,FORMAT JSON)' + statement))[0]
    integrity = json.loads(sql("""SELECT jsonb_build_object(
     'core_snapshot',(SELECT snapshot_id FROM legacy.current_snapshot),
     'native_campaign_headers',(SELECT count(*)FROM campaign.records),
     'native_versions',(SELECT count(*)FROM campaign.versions),
     'requests',(SELECT count(*)FROM confirmation.requests),
     'targets',(SELECT count(*)FROM confirmation.targets),
     'responses',(SELECT count(*)FROM confirmation.responses),
     'events',(SELECT count(*)FROM confirmation.events),
     'outbox',(SELECT count(*)FROM confirmation.outbox),
     'addresses',(SELECT count(*)FROM confirmation.addresses));"""))
    result = {
        'verified_at': datetime.now(timezone.utc).isoformat(), 'read_only_business_data': True,
        'campaign': campaign, 'original_active_assignments': len(source), 'native_rows_including_retained': len(rows),
        'compared_cells': len(source) * len(fields), 'differences': differences,
        'compared_fields': [new for _, new in fields],
        'cohort_plan': {'execution_ms': plan['Execution Time'], 'planning_ms': plan['Planning Time'],
                        'shared_hit_blocks': plan['Plan']['Shared Hit Blocks'], 'shared_read_blocks': plan['Plan']['Shared Read Blocks'],
                        'temp_written_blocks': plan['Plan']['Temp Written Blocks']},
        'main_integrity': integrity,
    }
    path = ROOT / '.ai/project/migration/evidence/confirmations-source-comparison.json'
    path.write_text(json.dumps(result, indent=2) + '\n')
    print(json.dumps(result, indent=2))

if __name__ == '__main__':
    main()
