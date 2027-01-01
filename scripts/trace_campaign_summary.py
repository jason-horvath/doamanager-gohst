#!/usr/bin/env python3
"""Inventory literal campaign dependencies without executing the legacy app.

This is a reproducible reference map, not semantic or runtime parity evidence.
Dynamic routes, business rules, permissions and provider effects need review.
"""
import argparse,hashlib,json,re,subprocess
from collections import deque
from pathlib import Path

def main():
 parser=argparse.ArgumentParser(description=__doc__)
 parser.add_argument('--source',type=Path,required=True)
 parser.add_argument('--out',type=Path,default=Path('.ai/project/migration/evidence/campaign-source-trace.json'))
 args=parser.parse_args();root=args.source.expanduser().resolve()
 if not(root/'summary_proposal.php').is_file():raise SystemExit('summary_proposal.php not found')
 seeds=['summary_proposal.php','summaryProposal_contacts.php','summaryProposal_vendorResponses.php','summaryProposal_billboards.php','summaryProposal_perfectPlan.php','edit_marketMap.php','mapping/map.php','summaryCompany_activities.php','summaryProposal_flights.php','summaryProposal_insertionOrders.php','summaryProposal_ioMbox.php','summaryProposal_billing.php','summaryProposal_printing.php','summary_notes.php','summary_documents.php','summary_mailQueue.php','summary_changeLog.php','summaryProposal_quickbooks.php','createSpreadsheet.php','edit_proposal.php','edit_note.php','includes/class/class.note.php','includes/class/class.noteLookup.php','includes/class/class.proposal.php','includes/class/class.flightDate.php','js/main.js','edit_flightDates.php','edit_creative.php','edit_flightDateBillboard.php','edit_dynamicContent.php','includes/class/class.creative.php','includes/class/class.creativeDimensions.php','includes/class/class.billboardPop.php','includes/class/class.dynamicContent.php','includes/class/class.conflictingAds.php','core/Flights/RateSyncService.php','core/Flights/RateSyncApi.php','core/Flights/views/rate-sync.php','js/flight-rate-sync.js','vendor-actions/uploadCreative.php','summaryProposal_flightCoverageBillboards.php','js/proposal_flight_coverage.js','includes/inc.functions.php']
 queue=deque((p,0)for p in seeds);seen=set();files=[];edges=[];boundaries=[]
 file_pattern=re.compile(r'(?<![A-Za-z0-9_./-])/?([A-Za-z0-9_.-]+(?:/[A-Za-z0-9_.-]+)*\.(?:php|js|ts))\b')
 dispatch=re.compile(r'''\$_(GET|POST|REQUEST)\s*\[\s*['"]([A-Za-z0-9_-]+)['"]\s*\]|\b(get|post)\(\s*['"]([A-Za-z0-9_-]+)['"]''')
 routes=re.compile(r'[?&](?:amp;)?p=([A-Za-z_][A-Za-z0-9_]*)')
 boundary={'includes/class/config.php','config.php','index.php'}
 while queue:
  rel,depth=queue.popleft()
  if rel in seen:continue
  seen.add(rel);path=(root/rel).resolve()
  if not path.is_relative_to(root)or not path.is_file():boundaries.append({'path':rel,'reason':'missing_or_outside_source'});continue
  raw=path.read_bytes();content=raw.decode('utf-8',errors='replace')
  params=[];methods=[];dynamic=[]
  for number,line in enumerate(content.splitlines(),1):
   for m in dispatch.finditer(line):params.append({'line':number,'method':m[1]or m[3].upper(),'key':m[2]or m[4]})
   for m in re.finditer(r'\b([A-Za-z_][A-Za-z0-9_]*)::([A-Za-z_][A-Za-z0-9_]*)\s*\(',line):methods.append({'line':number,'class':m[1],'method':m[2]})
   if re.search(r'\b(?:include|require)(?:_once)?\s*\(?\s*\$',line):dynamic.append(number)
   refs={m[1]for m in file_pattern.finditer(line)}|{m[1]+'.php'for m in routes.finditer(line)}
   for target in sorted(refs):
    choices=[root/target,path.parent/target]
    dest=next((p.resolve()for p in choices if p.is_file()and p.resolve().is_relative_to(root)),None)
    resolved=dest.relative_to(root).as_posix()if dest else None
    edges.append({'from':rel,'line':number,'reference':target,'resolved':resolved})
    if not resolved:continue
    if resolved in boundary or any(part in resolved.split('/')for part in ['vendor','node_modules','PHPExcel','phppowerpoint']):
     boundaries.append({'path':resolved,'reason':'bootstrap_or_dependency_boundary'});continue
    # Shared JS and large domain classes identify downstream references, but
    # following all of those would conflate the campaign workflow with the app.
    if depth<2 and rel not in ['js/main.js','includes/inc.functions.php'] and not rel.startswith('includes/class/'):
     queue.append((resolved,depth+1))
  files.append({'path':rel,'sha256':hashlib.sha256(raw).hexdigest(),'lines':len(content.splitlines()),'reference_depth':depth,'request_keys':params,'static_calls':methods,'dynamic_include_lines':dynamic,'behavior_status':'requires_behavior_trace'})
 revision=subprocess.check_output(['git','-C',str(root),'rev-parse','HEAD'],text=True).strip()
 result={'entrypoint':'summary_proposal.php','source_revision':revision,'scope':'Literal references through depth 2 plus explicit campaign tab, note, flight/creative/rate/coverage domain and shared-JS seeds. Source working-file hashes are authoritative; references can include comments and inactive code.','limitations':['Not a PHP/JavaScript parser or runtime call graph.','Interpolated paths and variable-selected dispatch require manual tracing.','A discovered reference does not prove deployment or business parity.','Source hashes capture local changes independently of the Git revision.'],'files':sorted(files,key=lambda f:f['path']),'references':sorted(edges,key=lambda e:(e['from'],e['line'],e['reference'])),'boundaries':sorted({json.dumps(b,sort_keys=True)for b in boundaries})}
 result['boundaries']=[json.loads(b)for b in result['boundaries']]
 args.out.parent.mkdir(parents=True,exist_ok=True);args.out.write_text(json.dumps(result,indent=2)+'\n')
 print(f"Scanned {len(files)} source files; recorded {len(edges)} literal references. Behavior trace remains explicit per workflow.")
if __name__=='__main__':main()
