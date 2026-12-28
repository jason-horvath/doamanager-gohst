import type {PlannerRequest,ReviewBoard} from './planner-review';
interface Count {id:number;name:string;count:number}
interface Side {run:{id:number;actor:string;created_at:string;archived:boolean;fingerprint:string;criteria:{engine:string;periods:string;budget:string;units:number};summary:{model_version:string;feature_schema:string}};review_revision:number;totals:{boards:number;total_cost:string;known_impressions:number;unknown_impressions:number;markets:Count[];vendors:Count[]}}
interface Comparison {basis:string;before:Side;after:Side;added:number;removed:number;retained:number;cost_delta:string;warnings:string[];criteria_differences:{field:string;before:string;after:string}[];items:{id:number;state:string;before:ReviewBoard|null;after:ReviewBoard|null;cost_delta:string}[];page:number;total:number}
const el=<K extends keyof HTMLElementTagNameMap>(name:K,text?:string,classes?:string):HTMLElementTagNameMap[K]=>{const n=document.createElement(name);if(text!==undefined)n.textContent=text;if(classes)n.className=classes;return n};
export function createPlannerComparison(root:HTMLElement,api:string,request:PlannerRequest,getRun:()=>number|undefined,flush:()=>Promise<boolean>){
 const output=root.querySelector<HTMLElement>('[data-compare-output]')!,status=root.querySelector<HTMLElement>('[data-compare-status]')!,load=root.querySelector<HTMLButtonElement>('[data-compare-load]')!,prev=root.querySelector<HTMLButtonElement>('[data-compare-prev]')!,next=root.querySelector<HTMLButtonElement>('[data-compare-next]')!;
 const other=root.querySelector<HTMLInputElement>('#compare-run')!,basis=root.querySelector<HTMLSelectElement>('#compare-basis')!,state=root.querySelector<HTMLSelectElement>('#compare-state')!,search=root.querySelector<HTMLInputElement>('#compare-search')!;
 other.min='1';other.step='1';search.maxLength=120;
 let page=1,total=0,epoch=0,abort:AbortController|undefined;
 function render(d:Comparison){
  output.replaceChildren();
  output.append(el('p',`${d.added} added · ${d.removed} removed · ${d.retained} retained · vendor cost difference $${d.cost_delta}`,'font-semibold text-slate-900'));
  for(const warning of d.warnings)output.append(el('p',warning,'text-sm leading-6 text-amber-800'));
  const sides=el('div',undefined,'grid gap-4 sm:grid-cols-2');
  for(const [label,side]of [[d.basis==='engines'?'Signal primary':'Comparison run',d.before],[d.basis==='engines'?'Gemini alternative':'Open run',d.after]] as const){
   const block=el('section',undefined,'min-w-0 rounded-xl border border-slate-200 p-4 text-sm leading-6'),r=side.run,t=side.totals;
   block.append(el('h3',`${label} #${r.id}${r.archived?' · archived':''}`,'font-semibold text-slate-900'),el('p',`${r.criteria.engine} · ${r.summary.model_version||'Native solver'} · ${r.summary.feature_schema||'Feature schema unknown'}`),el('p',`${r.actor} · ${new Date(r.created_at).toLocaleString()}`),el('p',`${t.boards} boards · vendor total $${t.total_cost} · ${r.criteria.periods} periods`),el('p',`${t.known_impressions.toLocaleString()} known source-period impressions · ${t.unknown_impressions} boards with unknown impressions`));
   if(d.basis==='review')block.append(el('p',`Your saved review revision ${side.review_revision}`));
   for(const [name,counts]of [['Markets',t.markets],['Vendors',t.vendors]] as const){const details=el('details'),summary=el('summary',`${name}: ${counts.length}`,'cursor-pointer text-brand-700');details.append(summary);for(const v of counts)details.append(el('p',`${v.name||`Unknown #${v.id}`}: ${v.count}`));block.append(details)}
   const provenance=el('details'),summary=el('summary','Captured input identity','cursor-pointer text-brand-700');provenance.append(summary,el('p',r.fingerprint,'break-all text-xs'));block.append(provenance);sides.append(block);
  }output.append(sides);
  if(d.criteria_differences.length){const details=el('details'),summary=el('summary',`${d.criteria_differences.length} changed planning inputs`,'cursor-pointer text-sm font-semibold text-brand-700');details.append(summary);for(const v of d.criteria_differences)details.append(el('p',`${v.field.replaceAll('_',' ')}: ${v.before} → ${v.after}`,'mt-2 break-words text-xs leading-6 text-slate-600'));output.append(details)}
  const wrapper=el('div',undefined,'overflow-x-auto'),table=el('table',undefined,'w-full text-left text-sm'),thead=el('thead'),tr=el('tr');for(const text of ['Board / market / vendor','Change','Comparison cost','Open run cost','Difference'])tr.append(el('th',text,'p-3 text-xs text-slate-500'));thead.append(tr);table.append(thead);const tbody=el('tbody');
  for(const row of d.items){const b=row.after||row.before!,tr=el('tr',undefined,'border-t border-slate-100'),identity=el('td',undefined,'min-w-48 p-3');const link=el('a',b.number||String(row.id),'text-brand-700 underline');link.href=`/inventory/${row.id}`;identity.append(link,el('p',b.name,'text-xs text-slate-600'),el('p',[b.market,b.vendor].join(' · '),'text-xs text-slate-500'));
   if(row.before&&row.after&&(row.before.market!==row.after.market||row.before.vendor!==row.after.vendor||row.before.name!==row.after.name))identity.append(el('p',`Previously: ${row.before.name} · ${row.before.market} · ${row.before.vendor}`,'text-xs text-amber-800'));
   tr.append(identity,el('td',row.state,'p-3'),el('td',row.before?'$'+row.before.cost:'—','p-3'),el('td',row.after?'$'+row.after.cost:'—','p-3'),el('td','$'+row.cost_delta,'p-3'));tbody.append(tr)}
  table.append(tbody);wrapper.append(table);output.append(wrapper);if(!d.items.length)output.append(el('p','No board differences match this view.','text-sm text-slate-600'));
  status.textContent=`${d.total} matching boards · page ${d.page} · 40 per page. Compared frozen inputs; proposal Media is unchanged.`;
 }
 async function fetchComparison(){
  const id=getRun(),against=Number(other.value),engines=basis.value==='engines';if(!id||(!engines&&(!Number.isSafeInteger(against)||against<=0||against===id))){status.textContent='Enter a different completed run number from this campaign.';return}
  abort?.abort();abort=new AbortController();const signal=abort.signal,version=++epoch;load.disabled=true;prev.disabled=next.disabled=true;status.textContent='Comparing frozen plans…';
  try{if(basis.value==='review'&&!await flush()){status.textContent='Save or reload your current review before comparing saved checks.';return}
   const q=new URLSearchParams({other_run:String(against),basis:basis.value,state:state.value,q:search.value,page:String(page)}),d=await request<Comparison>(`${api}/runs/${id}/${engines?'engine-comparison':'compare'}?${q}`,undefined,signal);
   if(version!==epoch||id!==getRun())return;total=d.total;render(d);prev.disabled=page<=1;next.disabled=page*40>=total;
  }catch(error){if(!signal.aborted){output.replaceChildren();status.textContent=error instanceof Error?error.message:'Comparison failed.'}}finally{if(version===epoch)load.disabled=false}
 }
 load.addEventListener('click',()=>{page=1;void fetchComparison()});
 prev.addEventListener('click',()=>{if(page>1){page--;void fetchComparison()}});next.addEventListener('click',()=>{if(page*40<total){page++;void fetchComparison()}});
 for(const control of [other,basis,state,search])control.addEventListener('input',()=>{reset(false);status.textContent='Comparison inputs changed. Select Compare plans to refresh.'});
 function reset(clear=true){epoch++;abort?.abort();page=1;total=0;load.disabled=false;prev.disabled=next.disabled=true;output.replaceChildren();if(clear){other.value='';status.textContent='Enter a run number from Planning history below.'}}
 return {reset};
}
