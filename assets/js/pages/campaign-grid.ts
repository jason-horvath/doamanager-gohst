
for (const form of Array.from(document.querySelectorAll<HTMLFormElement>('[data-grid-capture]'))) {
 form.addEventListener('submit',()=>{const button=form.querySelector<HTMLButtonElement>('[data-grid-capture-button]');if(button)button.disabled=true;const status=form.querySelector<HTMLElement>('[data-grid-capture-status]');if(status)status.textContent='Capturing and inspecting your source… Larger inventory scopes may take a minute.';});
}
let dirty=false;
document.addEventListener('input',event=>{if(event.target instanceof HTMLElement&&event.target.closest('form'))dirty=true;});
const active=new Set(Array.from(document.querySelectorAll<HTMLElement>('[data-grid-job]')).filter(el=>['queued','running'].includes(el.dataset.state||'')));
if(active.size){const timer=window.setInterval(async()=>{
 if(document.hidden)return;
 for(const el of Array.from(active)){
  try{
   const response=await fetch(el.dataset.statusUrl||'',{headers:{Accept:'application/json'}});if(!response.ok){window.clearInterval(timer);return;}const {data:j}=await response.json();
   const state=el.querySelector<HTMLElement>('[data-grid-status]');if(state)state.textContent=`Export #${j.id} · ${j.state}`;
   const numbers=el.querySelector<HTMLElement>('[data-grid-progress-text]');if(numbers)numbers.textContent=`${j.format} · revision ${j.revision} · ${j.processed} / ${j.total} rows`;
   const progress=el.querySelector<HTMLProgressElement>('progress');if(progress){progress.max=Math.max(1,j.total);progress.value=j.processed;}
   if(['queued','running'].includes(j.state))continue;
   active.delete(el);if(!active.size)window.clearInterval(timer);
   if(!dirty){window.location.reload();return;}
   el.dataset.state=j.state;el.querySelector('form[action$="/cancel"]')?.remove();
   if(j.state==='ready'){
    const link=document.createElement('a');link.textContent=`Download ${j.asset.name}`;link.href=(el.dataset.statusUrl||'').replace(/^\/api\/v1/,'')+'/download';link.className='mt-4 inline-block text-sm font-semibold text-brand-700 underline';el.append(link);
    const note=document.createElement('p');note.textContent='Export complete. Your unsaved mapping changes are still here.';note.className='mt-3 text-xs text-slate-500';el.append(note);
   }else if(j.error){const note=document.createElement('p');note.setAttribute('role','alert');note.textContent=j.error;note.className='mt-3 text-sm text-rose-800';el.append(note);}
  }catch{ /* Keep the retained status visible and retry after a connection failure. */ }
 }
},3000);}
