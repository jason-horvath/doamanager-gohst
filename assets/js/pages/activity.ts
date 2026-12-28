// One observer and at most one request per stream. Cursor links also work without JS.
for (const root of Array.from(document.querySelectorAll<HTMLElement>('[data-stream-root]'))) {
 let loading=false, stopped=false;
 const observer='IntersectionObserver' in window?new IntersectionObserver(entries=>{if(entries.some(e=>e.isIntersecting))void loadNext();},{rootMargin:'600px 0px'}):null;
 const nextLink=()=>root.querySelector<HTMLAnchorElement>('[data-feed-next]');
 function observeNext(){const link=nextLink();if(link&&!stopped)observer?.observe(link);}
 async function loadNext(){
  const link=nextLink();if(!link||loading||stopped)return;
  loading=true;observer?.unobserve(link);root.setAttribute('aria-busy','true');link.setAttribute('aria-disabled','true');
  const status=root.querySelector<HTMLElement>('[data-feed-status]');if(status)status.textContent='Loading older activity…';
  try{
   const url=new URL(link.dataset.fragmentUrl||link.href,location.origin);if(url.origin!==location.origin)throw new Error();
   const response=await fetch(url,{credentials:'same-origin',headers:{Accept:'text/html'}});if(!response.ok||response.redirected)throw new Error();
   const doc=new DOMParser().parseFromString(await response.text(),'text/html');
   const incoming=doc.querySelector('[data-stream-items]'),current=root.querySelector('[data-stream-items]');if(!incoming||!current)throw new Error();
   const lastDay=current.querySelectorAll<HTMLElement>('[data-day]'),firstDay=incoming.querySelector<HTMLElement>('[data-day]');
   if(firstDay?.dataset.day===lastDay[lastDay.length-1]?.dataset.day)firstDay?.remove();
   const lastHour=current.querySelectorAll<HTMLElement>('[data-hour]'),firstHour=incoming.querySelector<HTMLElement>('[data-hour]');
   if(firstHour?.dataset.hour===lastHour[lastHour.length-1]?.dataset.hour)firstHour?.remove();
   const ids=new Set(Array.from(current.querySelectorAll<HTMLElement>('[data-event-id]')).map(e=>e.dataset.eventId));
   incoming.querySelectorAll<HTMLElement>('[data-event-id]').forEach(e=>{if(ids.has(e.dataset.eventId))e.remove();});
   current.append(...Array.from(incoming.childNodes));
   const next=doc.querySelector<HTMLAnchorElement>('[data-feed-next]');
   if(next&&next.href!==link.href){link.replaceWith(next);}else{link.remove();stopped=true;observer?.disconnect();const end=doc.querySelector('[data-feed-end]');if(end)root.append(end);}
   if(status)status.textContent='';
  }catch{if(status)status.textContent='Could not load older activity. Use the button to try again.';link.textContent='Try loading older activity again';return;}
  finally{loading=false;root.removeAttribute('aria-busy');link.removeAttribute('aria-disabled');}
  observeNext();
 }
 root.addEventListener('click',e=>{if((e.target as Element).closest('[data-feed-next]')){e.preventDefault();void loadNext();}});
 observeNext();window.addEventListener('pagehide',()=>{stopped=true;observer?.disconnect();},{once:true});
}

// Delegation covers cards appended by the observer as well as initial cards.
document.addEventListener('click',async event=>{
 const target=event.target as Element;
 const mapButton=target.closest<HTMLButtonElement>('[data-load-map]');
 if(mapButton){
  const section=mapButton.closest<HTMLElement>('[data-activity-map]'),canvas=section?.querySelector<HTMLElement>('[data-map-canvas]');if(!section||!canvas||mapButton.disabled)return;
  mapButton.disabled=true;const status=section.querySelector<HTMLElement>('[data-map-status]');if(status)status.textContent='Loading map…';
  try{const {mapRenderer}=await import('../components/activity-map');await mapRenderer.render(canvas,JSON.parse(section.dataset.mapPoints||'[]'));if(status)status.textContent='';}
  catch{mapButton.disabled=false;if(!canvas.contains(mapButton))canvas.replaceChildren(mapButton);if(status)status.textContent='Map could not load. Try again or open Google Maps.';}
 }
 const imageLink=target.closest<HTMLAnchorElement>('[data-image-preview]');
 const dialog=document.querySelector<HTMLDialogElement>('[data-image-viewer]');
 if(imageLink&&dialog){event.preventDefault();const images=Array.from(imageLink.closest('article')!.querySelectorAll<HTMLAnchorElement>('[data-image-preview]'));let index=images.indexOf(imageLink);
  const show=()=>{const img=dialog.querySelector<HTMLImageElement>('[data-viewer-image]')!,source=images[index],label=source.querySelector('img')?.alt||'Activity image';img.src=source.href;img.alt=label;dialog.querySelector('[data-viewer-title]')!.textContent=`${label} · ${index+1} of ${images.length}`;dialog.querySelector<HTMLAnchorElement>('[data-viewer-original]')!.href=source.href;};
  dialog.querySelector<HTMLButtonElement>('[data-viewer-previous]')!.onclick=()=>{index=(index-1+images.length)%images.length;show();};dialog.querySelector<HTMLButtonElement>('[data-viewer-next]')!.onclick=()=>{index=(index+1)%images.length;show();};show();dialog.showModal();
 }
});
export {};
