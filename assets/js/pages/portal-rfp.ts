const root=document.querySelector<HTMLElement>('[data-rfp-workspace]');
if(root){
 const form=root.querySelector<HTMLFormElement>('[data-rfp-draft]');
 const status=root.querySelector<HTMLElement>('[data-rfp-save-status]');
 const finals=Array.from(root.querySelectorAll<HTMLButtonElement>('[data-rfp-submit]'));
 if(form&&status){
  let revision=Number(new FormData(form).get('revision')),dirty=false,saving=false,changes=0,failed=false,timer:ReturnType<typeof setTimeout>|undefined;
  const setStatus=(message:string)=>{status.textContent=message;};
  const enableFinals=()=>finals.forEach(button=>button.disabled=dirty||saving||failed);
  const payload=()=>{
   const data=new FormData(form),number=(v:FormDataEntryValue|null)=>Number(v||0);
   const lines=data.getAll('unit_id').map(raw=>{const id=number(raw),v=(name:string)=>String(data.get(`unit_${id}_${name}`)||'');return {unit_id:id,available:Number(v('available')||0),rate_type:Number(v('rate_type')||0),rate:v('rate'),production:v('production'),installation:v('installation'),market_rate:v('market_rate'),discount:v('discount'),spots:Number(v('spots')||0),first_install:v('first_install')==='1',forced_production:v('forced_production')==='1',start:v('start'),end:v('end'),notes:v('notes')};});
   return {revision,note:String(data.get('note')||''),lines};
  };
  const save=async()=>{
   if(saving||failed||!dirty)return;saving=true;enableFinals();setStatus('Saving draft…');const version=changes;
   try{
    const response=await fetch(`/api/v1${new URL(form.action).pathname}`,{method:'POST',credentials:'same-origin',headers:{'Content-Type':'application/json','X-CSRF-Token':String(new FormData(form).get('csrf_token')||'')},body:JSON.stringify(payload())});
    const body=await response.json();if(!response.ok){failed=response.status===409||response.status===401||response.status===403;throw new Error(body.errors?Object.values(body.errors).join(' '):body.error||'Draft could not be saved.');}
    revision=body.data.revision;root.querySelectorAll<HTMLInputElement>('input[name="revision"]').forEach(input=>input.value=String(revision));dirty=version!==changes;setStatus(dirty?'More changes waiting to save…':'Draft saved. Ready to review and submit.');
   }catch(error){setStatus(`${error instanceof Error?error.message:'Save failed.'} Your entries remain on this page. ${failed?'Reload the current response before trying again.':'Use Save draft to retry.'}`);dirty=true;}
   finally{saving=false;enableFinals();if(dirty&&!failed&&version!==changes)timer=setTimeout(()=>void save(),800);}
  };
  const changed=()=>{dirty=true;changes++;setStatus('Unsaved changes…');enableFinals();clearTimeout(timer);timer=setTimeout(()=>void save(),1000);};
  form.addEventListener('input',changed);form.addEventListener('change',changed);
  form.addEventListener('submit',event=>{event.preventDefault();if(failed){setStatus('Reload the current response before retrying. Your entries remain on this page.');return;}if(!dirty){dirty=true;changes++;}void save();});
  window.addEventListener('beforeunload',event=>{if(dirty||saving){event.preventDefault();event.returnValue='';}});
  root.querySelectorAll<HTMLFormElement>('[data-rfp-final]').forEach(final=>final.addEventListener('submit',event=>{if(dirty||saving||failed){event.preventDefault();setStatus('Save your draft successfully before submitting.');status.scrollIntoView({block:'center'});}}));
 }
}
