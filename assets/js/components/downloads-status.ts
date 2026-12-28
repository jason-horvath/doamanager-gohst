type Job={id:number;state:string;progress:number;current:string;error:string;warnings:string[]|null;expired:boolean;expires_at:string};
const cards=Array.from(document.querySelectorAll<HTMLElement>('[data-download-job]'));
let delivered:number[]=[];try{delivered=JSON.parse(localStorage.getItem("doa-downloads-delivered")||"[]");if(!Array.isArray(delivered))delivered=[];}catch{/* Optional storage. */}
let tracked:number[]=[];try{tracked=JSON.parse(localStorage.getItem('doa-downloads-pending')||'[]');if(!Array.isArray(tracked))tracked=[];}catch{/* Storage may be unavailable. */}
for(const card of cards)if(card.dataset.downloadTrack==='true'&&!tracked.includes(Number(card.dataset.downloadJob))&&!delivered.includes(Number(card.dataset.downloadJob)))tracked.push(Number(card.dataset.downloadJob));
const save=()=>{try{localStorage.setItem('doa-downloads-pending',JSON.stringify(tracked.slice(-100)));}catch{/* Manual download remains available. */}};save();
function update(j:Job){
 for(const card of cards.filter(c=>Number(c.dataset.downloadJob)===j.id)){
  const text=(selector:string,value:string)=>{const el=card.querySelector(selector);if(el)el.textContent=value;};
  text('[data-download-state]',`${j.state} · ${j.progress}%`);text('[data-download-current]',j.current);text('[data-download-error]',j.error);text('[data-download-expiry]',new Date(j.expires_at).toLocaleString());
  const bar=card.querySelector<HTMLProgressElement>('progress');if(bar)bar.value=j.progress;
  const warnings=card.querySelector('[data-download-warnings]');if(warnings)warnings.replaceChildren(...(j.warnings||[]).map(w=>Object.assign(document.createElement('li'),{textContent:w})));
  for(const [selector,show]of [['[data-download-file]',j.state==='ready'&&!j.expired],['[data-download-contents]',j.state==='ready'&&!j.expired],['[data-download-cancel]',!j.expired&&['queued','running'].includes(j.state)],['[data-download-retry]',!j.expired&&['failed','cancelled'].includes(j.state)],['[data-download-expired]',j.expired]]as const){const el=card.querySelector<HTMLElement>(selector);if(el)el.hidden=!show;}
 }
 if(tracked.includes(j.id)&&(j.expired||['ready','failed','cancelled'].includes(j.state))){tracked=tracked.filter(id=>id!==j.id);save();if(j.state==='ready'&&!j.expired&&!delivered.includes(j.id)){delivered.push(j.id);try{localStorage.setItem('doa-downloads-delivered',JSON.stringify(delivered.slice(-200)));}catch{/* Keep manual download available. */}const a=document.createElement('a');a.href=`/downloads/${j.id}/download`;a.download='';a.hidden=true;document.body.append(a);a.click();a.remove();}}
}
let busy=false;
async function poll(){if(document.hidden||busy)return;busy=true;try{const response=await fetch('/api/v1/downloads',{credentials:'same-origin',headers:{Accept:'application/json'}});if(!response.ok||response.redirected)return;const data=(await response.json()).data;const jobs:Job[]=data.jobs;const badge=document.querySelector('[data-download-badge]');const count=jobs.filter(j=>!j.expired&&['queued','running'].includes(j.state)).length;if(badge)badge.textContent=count?` (${count} active)`:'';jobs.forEach(update);const seen=new Set(jobs.map(j=>j.id));const extra=new Set([...tracked,...cards.map(c=>Number(c.dataset.downloadJob))]);for(const id of extra){if(seen.has(id))continue;const r=await fetch(`/api/v1/downloads/${id}`,{credentials:'same-origin'});if(r.ok)update((await r.json()).data);}}catch{/* Retain the last known status while offline. */}finally{busy=false;}}
if(document.querySelector('[data-download-badge]')||cards.length||tracked.length){void poll();window.setInterval(()=>void poll(),5000);document.addEventListener('visibilitychange',()=>{if(!document.hidden)void poll();});}
export {};
