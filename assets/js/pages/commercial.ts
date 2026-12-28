export {};
type Option={id:number;label:string;active:boolean;owner_id:number};
type Lookup={data?:Option[];error?:string};
const root=document.querySelector<HTMLElement>('[data-commercial]');
if(root){
 const form=root.querySelector<HTMLFormElement>('[data-commercial-form]');
 if(form){
  const base=root.dataset.base!,token=form.querySelector<HTMLInputElement>('input[name=preview_token]')!,save=form.querySelector<HTMLButtonElement>('[data-commercial-save]')!,status=form.querySelector<HTMLElement>('[data-commercial-status]')!;
  let dirty=false,submitting=false;
  const changed=()=>{dirty=true;token.value='';save.disabled=true;form.querySelector('[data-commercial-review]')?.remove();status.textContent='Values changed. Preview again to review the current proposal and related records.';};
  const field=(name:string)=>form.querySelector<HTMLInputElement>(`[name="field_${name}"]`);
  const referenceName=(name:string)=>form.querySelector<HTMLElement>(`[data-commercial-field="${name}"] [data-reference-name]`)?.textContent??'';
  const updateBuyerCompany=()=>{
   const selects=Array.from(form.querySelectorAll<HTMLSelectElement>('#new_buyer_company,[data-reference-owner]'));for(const select of selects){const old=select.value;select.replaceChildren();
   for(const key of ['agencyId','clientId']){const id=field(key)?.value;if(id&&id!=='0'&&!Array.from(select.options).some(o=>o.value===id)){const o=document.createElement('option');o.value=id;o.textContent=referenceName(key)||`${key==='agencyId'?'Agency':'Advertiser'} #${id}`;select.append(o);}}
   if(Array.from(select.options).some(o=>o.value===old))select.value=old;}
  };
  form.addEventListener('input',e=>{const el=e.target;if(el instanceof HTMLElement&&!el.matches('[data-reference-search],#market-search,#audience-search'))changed();});
  form.addEventListener('change',e=>{if(e.target instanceof HTMLElement&&!e.target.matches('[data-reference-search],#market-search,#audience-search,[data-reference-owner]'))changed();updateBuyerCompany();});
  function search(input:HTMLInputElement,container:HTMLElement,kind:string,owner:()=>string,choose:(o:Option)=>void){
   let timer:ReturnType<typeof setTimeout>|undefined,controller:AbortController|undefined,sequence=0;
   input.addEventListener('input',()=>{if(timer)clearTimeout(timer);controller?.abort();const current=++sequence;timer=setTimeout(async()=>{
    controller=new AbortController();container.replaceChildren();const note=document.createElement('p');note.className='p-3 text-xs text-slate-500';note.textContent='Searching…';container.append(note);
    try{const url=new URL(location.origin+base+'/options');url.searchParams.set('kind',kind);url.searchParams.set('q',input.value.trim());const scope=owner();if(scope)url.searchParams.set('owner_id',scope);const response=await fetch(url,{credentials:'same-origin',headers:{Accept:'application/json'},signal:controller.signal});const payload=await response.json() as Lookup;if(!response.ok||!payload.data)throw Error(payload.error||'Search unavailable.');if(sequence!==current)return;container.replaceChildren();
     for(const o of payload.data.slice(0,25)){const button=document.createElement('button');button.type='button';button.className='block w-full rounded border-b border-slate-100 bg-white p-3 text-left text-sm text-slate-700 hover:bg-sky-50 focus:ring-2 focus:ring-sky-300';button.textContent=o.label;button.addEventListener('click',()=>{choose(o);input.value='';container.replaceChildren();changed();updateBuyerCompany();});container.append(button);}
     if(payload.data.length===0){note.textContent='No matching active records.';container.append(note);}else if(payload.data.length>25){note.textContent='Showing 25 results. Refine the search to find more.';container.append(note);}
    }catch(e){if(e instanceof DOMException&&e.name==='AbortError')return;if(sequence===current){note.textContent=e instanceof Error?e.message:'Search unavailable.';container.replaceChildren(note);}}
   },220);});
  }
  for(const row of Array.from(form.querySelectorAll<HTMLElement>('[data-commercial-field]'))){
   const input=row.querySelector<HTMLInputElement>('[data-reference-search]'),enhanced=row.querySelector<HTMLElement>('[data-reference-enhanced]'),fallback=row.querySelector<HTMLElement>('[data-reference-fallback]');if(!input||!enhanced||!fallback)continue;
   const id=fallback.querySelector<HTMLInputElement>('input')!,name=row.querySelector<HTMLElement>('[data-reference-name]')!,kind=row.dataset.lookup!;enhanced.hidden=false;fallback.hidden=true;
   const owner=()=>kind==='product'?field('clientId')?.value??'':kind==='buyer'?row.querySelector<HTMLSelectElement>('[data-reference-owner]')?.value??'':'';
   search(input,row.querySelector<HTMLElement>('[data-reference-results]')!,kind,owner,o=>{id.value=String(o.id);name.textContent=o.label;id.dispatchEvent(new Event('change',{bubbles:true}));});
   row.querySelector<HTMLButtonElement>('[data-reference-clear]')!.addEventListener('click',()=>{id.value='0';name.textContent='Not assigned';changed();updateBuyerCompany();});
  }
  updateBuyerCompany();
  const marketInput=form.querySelector<HTMLInputElement>('#market_ids'),marketEnhanced=form.querySelector<HTMLElement>('[data-market-enhanced]');
  if(marketInput&&marketEnhanced){
   const chosen=()=>marketInput.value.split(/[\s,]+/).filter(Boolean);let labels:Option[]=[];try{labels=JSON.parse(root!.dataset.marketOptions??'[]')??[];}catch{/* Retained IDs remain usable. */}
   const titles=new Map(labels.map(o=>[String(o.id),o.label]));marketEnhanced.hidden=false;marketInput.closest('div')?.querySelector('label[for=market_ids]')?.setAttribute('hidden','');marketInput.hidden=true;
   const list=form.querySelector<HTMLElement>('[data-market-list]')!,toggle=form.querySelector<HTMLInputElement>('[name=market_selection]')!;
   const paint=()=>{list.replaceChildren();const ids=chosen();for(let i=0;i<ids.length;i++){const id=ids[i],row=document.createElement('div');row.className='flex flex-wrap items-center justify-between gap-3 rounded-lg border border-slate-200 bg-white p-3';const title=document.createElement('span');title.className='text-sm text-slate-700';title.textContent=`${i+1}. ${titles.get(id)??'Market #'+id}`;row.append(title);const actions=document.createElement('div');actions.className='flex gap-3';for(const [label,offset]of [['Move up',-1],['Move down',1],['Remove',0]]as const){const button=document.createElement('button');button.type='button';button.className='text-xs text-sky-700 underline';button.textContent=label;button.disabled=offset===-1&&i===0||offset===1&&i===ids.length-1;button.addEventListener('click',()=>{const next=chosen();if(offset===0)next.splice(i,1);else[next[i],next[i+offset]]=[next[i+offset],next[i]];marketInput.value=next.join(',');toggle.checked=true;paint();changed();});actions.append(button);}row.append(actions);list.append(row);}if(ids.length===0){const p=document.createElement('p');p.className='text-sm text-slate-500';p.textContent='No requested market restriction.';list.append(p);}};
   search(form.querySelector<HTMLInputElement>('#market-search')!,form.querySelector<HTMLElement>('[data-market-results]')!,'market',()=>'',o=>{const ids=chosen();if(!ids.includes(String(o.id)))ids.push(String(o.id));titles.set(String(o.id),o.label);marketInput.value=ids.join(',');toggle.checked=true;paint();});paint();
  }
  const audienceInput=form.querySelector<HTMLInputElement>('#audience-search'),audienceEnhanced=form.querySelector<HTMLElement>('[data-audience-enhanced]'),audiences=form.querySelector<HTMLElement>('[data-audience-list]');
  if(audienceInput&&audienceEnhanced&&audiences){
   audienceEnhanced.hidden=false;const toggle=form.querySelector<HTMLInputElement>('[name=audience_selection]')!;
   const bindRemove=(row:HTMLElement)=>{const button=row.querySelector<HTMLButtonElement>('[data-remove-audience]');if(button)button.hidden=false;button?.addEventListener('click',()=>{row.remove();toggle.checked=true;changed();});};
   for(const row of Array.from(audiences.querySelectorAll<HTMLElement>('[data-audience-row]')))bindRemove(row);
   search(audienceInput,form.querySelector<HTMLElement>('[data-audience-results]')!,'audience',()=>'',o=>{
    if(audiences.querySelector(`[data-audience-row="${o.id}"]`))return;const row=document.createElement('fieldset');row.dataset.audienceRow=String(o.id);row.className='rounded-lg border border-slate-200 bg-white p-4';const legend=document.createElement('legend');legend.className='px-1 text-sm font-semibold text-slate-800';legend.textContent=o.label;row.append(legend);const id=document.createElement('input');id.type='hidden';id.name='audience_ids';id.value=String(o.id);row.append(id);
    const metrics=document.createElement('div');metrics.className='flex flex-wrap gap-4';for(const[key,text]of[['reach','Reach'],['reachPer','Reach %'],['frequency','Frequency'],['trpPer','TRP'],['geoIndex','Index']]){const label=document.createElement('label');label.className='flex items-center gap-2 text-xs text-slate-700';const checkbox=document.createElement('input');checkbox.type='checkbox';checkbox.name='audience_metrics_'+o.id;checkbox.value=key;checkbox.checked=true;checkbox.className='accent-sky-700';label.append(checkbox,document.createTextNode(text));metrics.append(label);}row.append(metrics);
    const label=document.createElement('label');label.className='mt-3 block text-xs text-slate-600';label.append(document.createTextNode('Sex scope '));const sex=document.createElement('select');sex.name='audience_sex_'+o.id;sex.className='rounded border border-slate-300 bg-white p-2 text-slate-900';for(const[value,text]of[['0','All'],['1','Male'],['2','Female']]){const option=document.createElement('option');option.value=value;option.textContent=text;sex.append(option);}label.append(sex);row.append(label);const remove=document.createElement('button');remove.type='button';remove.textContent='Remove dataset';remove.dataset.removeAudience='';remove.className='mt-3 text-xs text-rose-700 underline';row.append(remove);audiences.append(row);bindRemove(row);toggle.checked=true;
   });
  }
  const stage=form.querySelector<HTMLSelectElement>('#status'),job=form.querySelector<HTMLSelectElement>('#jobStatus');
  if(stage&&job){const update=()=>{job.disabled=stage.value!=='2';};stage.addEventListener('change',update);update();}
  form.addEventListener('submit',e=>{if(submitting){e.preventDefault();return;}const reason=form.querySelector<HTMLInputElement>('#reason')!;if(!reason.value.trim()||Array.from(reason.value.trim()).length>1000){e.preventDefault();status.textContent='Add a change reason of 1–1,000 characters.';reason.focus();return;}submitting=true;dirty=false;status.textContent='Checking current proposal and related records…';});
  window.addEventListener('beforeunload',e=>{if(dirty&&!submitting){e.preventDefault();e.returnValue='';}});
 }
}
