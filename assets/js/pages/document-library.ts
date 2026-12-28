for (const host of Array.from(document.querySelectorAll<HTMLElement>('[data-library-owner-picker]'))) {
 const query=host.querySelector<HTMLInputElement>('[data-owner-query]')!;
 const button=host.querySelector<HTMLButtonElement>('[data-owner-search]')!;
 const results=host.querySelector<HTMLSelectElement>('[data-owner-results]')!;
 const status=host.querySelector<HTMLElement>('[data-owner-status]')!;
 const target=document.getElementById(host.dataset.ownerTarget!) as HTMLInputElement|null;
 const kindField=document.getElementById(host.dataset.ownerKindField||'') as HTMLSelectElement|null;
 let version=0;
 const reset=()=>{version++;results.replaceChildren(new Option('Search to choose an entity',''));status.textContent='';};
 kindField?.addEventListener('change',()=>{reset();if(target)target.value='';});
 results.addEventListener('change',()=>{if(target&&results.value){target.value=results.value;status.textContent='Entity selected. Save the form to apply the association.';}});
 button.addEventListener('click',async()=>{
  const owner=host.dataset.ownerKind||kindField?.value;if(!owner){status.textContent='Choose an entity type first.';return;}
  const attempt=++version;button.disabled=true;status.textContent='Searching…';
  try{const response=await fetch('/api/v1/documents/owners?'+new URLSearchParams({owner,q:query.value}),{credentials:'same-origin',headers:{Accept:'application/json'}});if(!response.ok||response.redirected)throw Error();const data:{value:string;label:string}[]=(await response.json()).data;if(attempt!==version)return;results.replaceChildren(new Option('Choose a matching entity',''));for(const o of data)results.add(new Option(`${o.label} (#${o.value})`,o.value));status.textContent=data.length?'Choose a result, then save the form.':'No current entities match.';}catch{if(attempt===version)status.textContent='Search is unavailable. Try again or enter a known entity ID.';}finally{button.disabled=false;}
 });
}
