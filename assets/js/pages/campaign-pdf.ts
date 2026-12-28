const job=document.querySelector<HTMLElement>('[data-pdf-job]');
if(job&&['queued','running'].includes(job.dataset.state||'')){
 const controller=new AbortController();let timer:ReturnType<typeof setTimeout>;window.addEventListener('pagehide',()=>{controller.abort();clearTimeout(timer);},{once:true});
 const poll=async()=>{try{const response=await fetch(job.dataset.statusUrl!,{credentials:'same-origin',headers:{Accept:'application/json'},signal:controller.signal});if(!response.ok){job.querySelector('[data-pdf-status]')!.textContent='Status could not be refreshed. Reload this page.';return;}const data=(await response.json()).data;if(!['queued','running'].includes(data.state)){location.reload();return;}job.querySelector('[data-pdf-status]')!.textContent=`${data.state} · ${data.progress}%`;job.querySelector<HTMLProgressElement>('progress')!.value=data.progress;}catch(error){if(controller.signal.aborted)return;}if(!controller.signal.aborted)timer=setTimeout(poll,2000);};timer=setTimeout(poll,1500);
}
export{};
