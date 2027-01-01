#!/usr/bin/env python3
"""Verify CRM changes against real legacy rows in a disposable local database.

Requires the existing DOA development PostgreSQL container, Go, built assets,
Node and Chrome. No source/business records or preview accounts are modified.
"""
import json
import os
from pathlib import Path
import secrets
import re
import signal
import socket
import subprocess
import tempfile
import time
from urllib.parse import quote
from urllib.request import urlopen

ROOT = Path(__file__).resolve().parents[1]
os.chdir(ROOT)
CONTAINER = 'doamanager-gohst-postgres'
settings = dict(item.split('=', 1) for item in json.loads(subprocess.check_output(
    ['docker', 'inspect', CONTAINER, '--format', '{{json .Config.Env}}'], text=True)) if '=' in item)
source_db = settings['POSTGRES_DB']

def query(sql):
    output = subprocess.run(['docker', 'exec', '-i', CONTAINER, 'sh', '-c',
        'exec psql -X -t -A -v ON_ERROR_STOP=1 -U "$POSTGRES_USER" -d "$1"',
        'verify', source_db], input=sql, text=True, capture_output=True, check=True)
    return output.stdout.strip()

def docker_database(script, name):
    subprocess.run(['docker', 'exec', CONTAINER, 'sh', '-c', script, 'verify', name],
                   capture_output=True, text=True, check=True)

def run(command, env, **kwargs):
    result = subprocess.run(command, env=env, text=True, capture_output=True, **kwargs)
    if result.returncode:
        # Command args contain paths/email only; credentials are stdin/env only.
        print(re.sub(r'(name="csrf_token" value=")[^"]+', r'\1[redacted]', result.stdout))
        print(re.sub(r'(name="csrf_token" value=")[^"]+', r'\1[redacted]', result.stderr))
        raise RuntimeError('Verification command failed: ' + ' '.join(command))
    return result

snapshot = int(query('SELECT snapshot_id FROM legacy.current_snapshot'))
# All sampled business values are copied verbatim from the immutable real source.
ids = json.loads(query(f"""
SELECT json_build_object('campaign',p.id,'agency',p.agency_id,'client',p.client_id,
 'owner',p.owner_id,'csr',p.csr_id,'unit',selected.unit_id,'media',selected.id,
 'vendor',selected.company_id,'contact',(SELECT min(c.id) FROM readmodel.contacts c
 WHERE c.snapshot_id=p.snapshot_id AND c.company_id=p.agency_id AND c.status=1 AND c.row_status=1))
FROM readmodel.campaigns p
JOIN readmodel.companies agency ON agency.snapshot_id=p.snapshot_id AND agency.id=p.agency_id AND agency.row_status=1 AND agency.name<>''
JOIN readmodel.companies client ON client.snapshot_id=p.snapshot_id AND client.id=p.client_id
CROSS JOIN LATERAL (SELECT m.id,m.unit_id,u.company_id FROM readmodel.campaign_media m
 JOIN readmodel.inventory u ON u.snapshot_id=m.snapshot_id AND u.id=m.unit_id
 JOIN readmodel.companies vendor ON vendor.snapshot_id=u.snapshot_id AND vendor.id=u.company_id AND vendor.row_status=1 AND vendor.name<>''
 WHERE m.snapshot_id=p.snapshot_id AND m.campaign_id=p.id AND m.status=1 AND m.row_status=1 ORDER BY m.id LIMIT 1) selected
WHERE p.snapshot_id={snapshot} AND p.stage_id=2 AND p.row_status=1
 AND coalesce(p.brief->>'rfpSpecifics','')<>''
 AND EXISTS(SELECT 1 FROM readmodel.contacts c WHERE c.snapshot_id=p.snapshot_id AND c.company_id=p.agency_id AND c.status=1 AND c.row_status=1)
 AND EXISTS(SELECT 1 FROM readmodel.campaign_flights f WHERE f.snapshot_id=p.snapshot_id AND f.campaign_id=p.id AND f.row_status=1)
ORDER BY p.id DESC LIMIT 1;
"""))
if not ids:
    raise RuntimeError('A real campaign/company/contact/inventory sample is required')
header = json.loads(query(f'SELECT metadata FROM legacy.snapshots WHERE id={snapshot}'))
company_ids = ','.join(str(int(ids[key])) for key in ('agency', 'client', 'vendor'))
owner_ids = ','.join(str(int(ids.get(key) or 0)) for key in ('owner', 'csr'))
filters = {
    'document': "source_id IN(SELECT (data->>'documentId')::bigint FROM legacy.records WHERE snapshot_id="+str(snapshot)+" AND source_table='activity_feed_event' AND data->>'documentId' IS NOT NULL)",
    'insertion_order': "source_id IN(SELECT (data->>'subjectId')::bigint FROM legacy.records WHERE snapshot_id="+str(snapshot)+" AND source_table='activity_feed_event' AND data->>'subjectType'='insertion_order')",
    'proposal_pop': "source_id IN(SELECT (data->>'subjectId')::bigint FROM legacy.records WHERE snapshot_id="+str(snapshot)+" AND source_table='activity_feed_event' AND data->>'subjectType'='proposal_pop')",
    'activity': "source_id IN(SELECT (data->>'subjectId')::bigint FROM legacy.records WHERE snapshot_id="+str(snapshot)+" AND source_table='activity_feed_event' AND data->>'subjectType'='proposal_activity')",
    'company': f'source_id IN ({company_ids})', 'contacts': f"source_id={int(ids['contact'])}",
    'billboard': f"source_id={int(ids['unit'])} OR source_id IN(SELECT (data->>'billboardId')::bigint FROM legacy.records WHERE snapshot_id={snapshot} AND source_table='activity_feed_event' AND data->>'billboardId' IS NOT NULL)", 'proposal': f"source_id={int(ids['campaign'])}",
    'flight_date': f"(data->>'proposalId')::bigint={int(ids['campaign'])}",
    'proposal_billboard': f"source_id={int(ids['media'])}",
    'proposal_billboard_details': 'false', 'proposal_billboard_blacklist': 'false',
    'users': 'true',
    'proposal_market': f"(data->>'proposalId')::bigint={int(ids['campaign'])}",
    'proposal_locations': f"(data->>'proposalId')::bigint={int(ids['campaign'])}",
    'location_lists': f"source_id IN(SELECT (data->>'locationListId')::bigint FROM legacy.records WHERE snapshot_id={snapshot} AND source_table='proposal_locations' AND (data->>'proposalId')::bigint={int(ids['campaign'])})",
}
tables = ['company', 'contacts', 'billboard', 'plu_states', 'lu_advertisingtype', 'lu_market',
          'proposal', 'flight_date', 'proposal_billboard', 'proposal_billboard_details',
          'proposal_billboard_blacklist', 'lu_proposalstatus', 'lu_jobstatus', 'products', 'users',
          'proposal_market','lu_cancellation_clause','lu_billingTypes','lu_billingTimes','lu_coveragetype','proposal_locations','location_lists','activity_feed_event','activity_feed_notification','activity_notification_preference','document','insertion_order','proposal_pop','activity']
# These regression fixtures deliberately exercise the supported version-4 subset.
header['version']=4
header['columns']={table:header['columns'][table] for table in tables}
name = 'doamanager_slice_test_' + secrets.token_hex(5)
server = None
with tempfile.TemporaryDirectory(prefix='crm-real-', dir=ROOT / 'tmp') as private:
    private = Path(private)
    fixture = private / 'source.ndjson'
    fd = os.open(fixture, os.O_CREAT | os.O_EXCL | os.O_WRONLY, 0o600)
    with os.fdopen(fd, 'w') as out:
        out.write(json.dumps(header) + '\n')
        for table in tables:
            raw = query(f"SELECT json_build_object('kind','row','table','{table}','data',data) FROM legacy.records WHERE snapshot_id={snapshot} AND source_table='{table}' AND ({filters.get(table, 'true')}) ORDER BY source_id")
            rows = raw.splitlines() if raw else []
            for row in rows:
                out.write(row + '\n')
            out.write(json.dumps({'kind': 'table_end', 'table': table, 'count': len(rows)}) + '\n')
        out.write(json.dumps({'kind': 'complete'}) + '\n')
    env = os.environ.copy()
    env.update(DB_NAME=name, APP_ENV_KEY='development', SESSION_STORE='file',
               SESSION_FILE_PATH=str(private / 'sessions'), RATE_LIMIT_ENABLED='false')
    # Use actual mapped Docker port; never expose the password as an argument.
    mapping = subprocess.check_output(['docker', 'port', CONTAINER, '5432/tcp'], text=True).splitlines()[0]
    port = mapping.rsplit(':', 1)[1]
    env.update(DB_HOST='127.0.0.1', DB_PORT=port, DB_USER=settings['POSTGRES_USER'], DB_PASSWORD=settings['POSTGRES_PASSWORD'])
    env['DOA_TEST_DATABASE_DSN'] = ('postgresql://' + quote(settings['POSTGRES_USER'], safe='') + ':' +
        quote(settings['POSTGRES_PASSWORD'], safe='') + '@127.0.0.1:' + port + '/' + name + '?sslmode=disable')
    for key, value in ids.items():
        env['DOA_REAL_' + key.upper() + '_ID'] = str(value or 0)
    env['DOA_REAL_CRM_FIXTURE'] = str(fixture)
    env['DOA_BROWSER_STAFF_EMAIL'] = 'crm-verification@example.invalid'
    env['DOA_BROWSER_STAFF_PASSWORD'] = secrets.token_urlsafe(24)
    env['DOA_ACTIVITY_STAFF_EMAIL'] = 'jason@digitaloutdooradvertising.com'
    env['DOA_ACTIVITY_STAFF_PASSWORD'] = secrets.token_urlsafe(24)
    docker_database('createdb -U "$POSTGRES_USER" "$1"', name)
    try:
        run(['go', 'run', './cmd/migrate', 'run'], env)
        run(['go', 'run', './cmd/legacy', 'import', '-file', str(fixture)], env)
        run(['go', 'run', './cmd/admin', '-email', env['DOA_BROWSER_STAFF_EMAIL'],
             '-first-name', 'Verification', '-last-name', 'Administrator', '-password-stdin'],
             env, input=env['DOA_BROWSER_STAFF_PASSWORD'])
        run(['go', 'run', './cmd/admin', '-email', env['DOA_ACTIVITY_STAFF_EMAIL'],
             '-first-name', 'Jason', '-last-name', 'Horvath', '-password-stdin'],
             env, input=env['DOA_ACTIVITY_STAFF_PASSWORD'])
        run(['go', 'run', './cmd/activity', '-account-email', env['DOA_ACTIVITY_STAFF_EMAIL'], '-legacy-user-id', '51'], env)
        tested = run(['go', 'test', '-race', './app/migration', '-run', '^TestReal(CRMCommands|Activity)$', '-count=1', '-v'], env)
        print(tested.stdout)
        with socket.socket() as available:
            available.bind(('127.0.0.1', 0))
            app_port = available.getsockname()[1]
        env.update(APP_ENV_KEY='production', APP_PORT=str(app_port), APP_URL=f'http://localhost:{app_port}',
                   PLAYWRIGHT_BASE_URL=f'http://localhost:{app_port}', DOA_ALLOW_CRM_MUTATIONS='1', DOA_ALLOW_ACTIVITY_MUTATIONS='1')
        with (private / 'server.log').open('w') as log:
            server = subprocess.Popen(['go', 'run', './cmd/web'], env=env, stdout=log, stderr=log, start_new_session=True)
            for _ in range(400):
                try:
                    with urlopen(env['APP_URL'], timeout=1):
                        break
                except OSError:
                    if server.poll() is not None:
                        raise RuntimeError('Disposable web server exited')
                    time.sleep(0.1)
            else:
                raise RuntimeError('Disposable web server did not become ready')
            browser = run(['npx', 'playwright', 'test', 'tests/browser/crm-edit.spec.ts','tests/browser/company-navigation.spec.ts','tests/browser/rich-text.spec.ts','tests/browser/campaign-markets.spec.ts','tests/browser/activity.spec.ts'], env)
            print(browser.stdout)
        print('PASS: real source records, isolated edits, audit, conflicts, deletion/restore, UI/API and linked-name checks.')
    finally:
        if server is not None:
            try:
                os.killpg(server.pid, signal.SIGTERM)
                server.wait(timeout=15)
            except (ProcessLookupError, subprocess.TimeoutExpired):
                if server.poll() is None:
                    os.killpg(server.pid, signal.SIGKILL)
                    server.wait(timeout=5)
        docker_database('dropdb -U "$POSTGRES_USER" --force "$1"', name)
        print('Removed disposable database, private source fixture, test credentials and verification server.')
