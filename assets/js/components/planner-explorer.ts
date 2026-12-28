import type {ReviewView} from './planner-review';
export interface SelectionCard {board:{id:number};eligible:boolean;total_cost:string;impressions:number|null}
export interface SelectionPage<T> {items:T[];total:number;page:number;review_revision:number}

/** Collect the entire bounded view before the caller replaces any checks. */
export async function collectPlannerSelection<T extends SelectionCard>(fetchPage:(page:number)=>Promise<SelectionPage<T>>,current:()=>boolean):Promise<T[]|undefined>{
 const rows:T[]=[],seen=new Set<number>();let total:number|undefined,revision:number|undefined;
 for(let page=1;page<=50;page++){
  if(!current())return;
  const d=await fetchPage(page);if(!current())return;
  total??=d.total;revision??=d.review_revision;
  if(!Number.isInteger(total)||total<0||total>2000||d.total!==total||d.page!==page||d.review_revision!==revision||d.items.length>40)throw Error('The candidate view changed or is incomplete. Existing checks were kept.');
  for(const b of d.items){if(!Number.isSafeInteger(b.board.id)||b.board.id<=0||seen.has(b.board.id))throw Error('Duplicate or invalid candidate page. Existing checks were kept.');seen.add(b.board.id);rows.push(b)}
  if(rows.length>total)throw Error('Candidate counts did not reconcile. Existing checks were kept.');
  if(rows.length===total)return rows.filter(b=>b.eligible);
  if(!d.items.length)throw Error('A candidate page was missing. Existing checks were kept.');
 }
 throw Error('The candidate view exceeded its bound. Existing checks were kept.');
}
interface Option {value:string;label:string}
export interface ExplorerMeta {run_total:number;review_revision:number;zip_match_unknown:number;zips:Option[];tiers:Option[];sort_note:string;markets:Option[];vendors:Option[]}
const zipOptions:Option[]=[{value:'all',label:'All ZIP classes'},{value:'inside',label:'Inside target ZIP / legacy match'},{value:'border',label:'Nearby ZIP boundary'},{value:'unclassified',label:'Outside / unclassified'}];

export function createPlannerExplorer(root:HTMLElement,variant:()=>string){
 const control=(key:string)=>root.querySelector<HTMLInputElement|HTMLSelectElement>(`#review-${key}`)!;
 const ensure=(select:HTMLSelectElement,value:string)=>{if(!Array.from(select.options).some(v=>v.value===value))select.add(new Option(`Selected: ${value}`,value));select.value=value};
 let focusID=0;
 const focusNote=root.querySelector<HTMLElement>('[data-explorer-focus]')!;
 const showFocus=()=>{focusNote.hidden=focusID===0;focusNote.querySelector('span')!.textContent=`Focused board #${focusID}. Ordinary filter edits clear this focus.`};
 const read=():ReviewView=>({focus_id:focusID,variant:variant(),page:1,state:control('state').value,sort:control('sort').value,direction:control('direction').value,zip:control('zip').value,history:control('history').value,tier:control('tier').value,q:control('q').value,market_id:Number(control('market_id').value),vendor_id:Number(control('vendor_id').value)});
 function restore(v:ReviewView){focusID=v.focus_id||0;showFocus();for(const [key,value]of Object.entries({state:v.state||'all',sort:v.sort||'rank',direction:v.direction||'auto',zip:v.zip||'all',history:v.history||'all',tier:v.tier||'all',market_id:String(v.market_id||0),vendor_id:String(v.vendor_id||0)}))ensure(control(key) as HTMLSelectElement,value);control('q').value=v.q||''}
 function render(d:ExplorerMeta){
  for(const [key,options]of [['market_id',[{value:'0',label:'All markets'},...d.markets]],['vendor_id',[{value:'0',label:'All vendors'},...d.vendors]],['zip',[...zipOptions,...d.zips.map(v=>({...v,label:'Target ZIP '+v.label}))]],['tier',[{value:'all',label:'All allocated tiers'},{value:'none',label:'Not allocated to a tier'},...d.tiers]]]as const){const select=control(key) as HTMLSelectElement,value=select.value;select.replaceChildren(...options.map(v=>new Option(v.label||v.value,v.value)));ensure(select,value)}
  root.querySelector<HTMLElement>('[data-explorer-note]')!.textContent=`${d.run_total.toLocaleString()} frozen candidates · your saved review revision ${d.review_revision}. ${d.sort_note||''}${d.zip_match_unknown?` ${d.zip_match_unknown} older cards lack per-target ZIP evidence; specific-ZIP filters cannot classify those cards.`:''}`;
 }
 function query(page:number,revision?:number){const q=new URLSearchParams();for(const [key,value]of Object.entries(read()))q.set(key,String(value));q.set('page',String(page));if(revision!==undefined)q.set('review_revision',String(revision));return q}
 const checkedSensitive=()=>['checked','overlap','candidate_only'].includes(control('state').value);
 const signature=()=>JSON.stringify(read());
 function clearDetailFilters(){restore({...read(),state:'all',zip:'all',history:'all',tier:'all',market_id:0,vendor_id:0,q:'',focus_id:0})}
 return {read,restore,render,query,checkedSensitive,signature,clearDetailFilters,focus(id:number){clearDetailFilters();focusID=id;showFocus()},clearFocus(){focusID=0;showFocus()}};
}
