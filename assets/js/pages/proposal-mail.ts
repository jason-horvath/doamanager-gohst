interface Metrics{total:number;attention:number;active:number;accepted:number;held:number;scheduled:number}
const root=document.querySelector<HTMLElement>('[data-proposal-queue]');
if(root){
 const status=root.querySelector<HTMLElement>('[data-queue-refresh-status]')!,enabled=root.querySelector<HTMLInputElement>('[data-queue-auto]')!,form=root.querySelector<HTMLFormElement>('[data-queue-filters]')!;
 const initial:Record<string,number>={};root.querySelectorAll<HTMLElement>('[data-queue-metric]').forEach(el=>{initial[el.dataset.queueMetric!]=Number(el.textContent)});
 let pending=false;
 root.querySelector<HTMLButtonElement>('[data-queue-refresh]')?.addEventListener('click',()=>location.reload());
 async function check(){
  if(!enabled.checked||document.visibilityState!=='visible'||pending||form.contains(document.activeElement))return;
  pending=true;const controller=new AbortController(),timeout=setTimeout(()=>controller.abort(),10000);
  try{
   const url=new URL(location.href);url.pathname='/api/v1'+url.pathname;
   const response=await fetch(url,{credentials:'same-origin',cache:'no-store',signal:controller.signal,headers:{Accept:'application/json'}});
   if(!response.ok){status.textContent=response.status===401?'Sign in again to refresh queue information.':'Queue refresh unavailable. Your current filters and view are preserved.';return}
   const body=await response.json() as {data:{metrics:Metrics;token:string}};
   const changed=body.data.token!==root?.dataset.queueToken||Object.entries(body.data.metrics).some(([key,value])=>key in initial&&initial[key]!==value);
   status.textContent=changed?'Queue totals changed. Refresh the view to load current rows.':`Checked ${new Date().toLocaleTimeString()}. Current view and filters are preserved.`;
  }catch{status.textContent='Queue refresh unavailable. Use Refresh view to check again.'}finally{clearTimeout(timeout);pending=false}
 }
 setInterval(()=>void check(),30000);
 document.addEventListener('visibilitychange',()=>{if(document.visibilityState==='visible')void check()});
}
export {};
