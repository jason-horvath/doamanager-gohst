// Pure original UI functions only: no PHP bootstrap, database or provider calls.
import {readFileSync} from 'node:fs';
import vm from 'node:vm';
const source=readFileSync(process.argv[2]+'/summaryProposal_aiPlanner.php','utf8');
function original(name){const start=source.indexOf('        function '+name+'(');if(start<0)throw Error('Missing original '+name);const end=source.indexOf('\n        }',start);return source.slice(start,end+10).trim()}
const state={sortKey:'value',sortDir:'asc',tableFilter:'all',tableZipFilter:'all',selected:{},activeExistingIds:new Set()},sandbox=vm.createContext({state,isRecommendedPlanRow:r=>!!r.recommended,isQualifiedAlternativeRow:r=>!!r.alternative,boardHasPurchaseHistory:r=>r.history>0});
const compare=vm.runInContext('('+original('compareRows')+')',sandbox),matches=vm.runInContext('('+original('rowMatchesTableFilter')+')',sandbox),layer=vm.runInContext('('+original('candidateLayer')+')',sandbox);
for(const direction of ['asc','desc']){state.sortDir=direction;const rows=[{value:null},{value:2},{value:1}].sort(compare);if(rows.at(-1).value!==null||rows[0].value!==(direction==='asc'?1:2))throw Error('Original null-last sort semantics changed')}
for(const [zip,row,want]of [['inside',{geoMatchTier:'inside'},true],['inside',{geoMatchTier:'nearby'},false],['nearby',{geoMatchTier:'nearby'},true],['unclassified',{geoMatchTier:''},true],['zip:00101',{matchedTargetZips:['00101']},true],['zip:00101',{matchedTargetZips:['00102']},false]]){state.tableZipFilter=zip;if(matches(row,'candidateOnly')!==want)throw Error('Original ZIP filter changed')}
state.selected={1:true,2:true};state.activeExistingIds=new Set([1,3]);const layers=[1,2,3,4].map(layer);if(layers.join(',')!=='overlap,aiSelected,inProposal,candidateOnly')throw Error('Original membership layers changed');
const select=id=>[...source.match(new RegExp('<select id="'+id+'"[^>]*>([\\s\\S]*?)</select>'))[1].matchAll(/<option value="([^"]+)"/g)].map(v=>v[1]);
process.stdout.write(JSON.stringify({sort_keys:select('aiPlannerSort'),row_filters:select('aiPlannerRowFilter'),nulls_last_both_directions:true,zip_cases:6,layers,pure_original_functions:true})+'\n');
