export {};
const root=document.querySelector<HTMLElement>('[data-campaign-formats]');
if(root){
 const form=root.querySelector<HTMLFormElement>('[data-format-form]');
 if(form){
  const choices=Array.from(form.querySelectorAll<HTMLElement>('[data-format-choice]'));
  const boxes=Array.from(form.querySelectorAll<HTMLInputElement>('input[name=ids]'));
  const token=form.querySelector<HTMLInputElement>('input[name=preview_token]')!;
  const save=form.querySelector<HTMLButtonElement>('[data-format-save]')!;
  const status=form.querySelector<HTMLElement>('[data-format-status]')!;
  const selection=form.querySelector<HTMLElement>('[data-format-selection]')!;
  const search=form.querySelector<HTMLInputElement>('#format-search')!;
  const clear=form.querySelector<HTMLButtonElement>('[data-format-clear]')!;
  let dirty=false,submitting=false;
  const count=()=>{const n=boxes.filter(b=>b.checked).length;selection.textContent=n?`${n} format${n===1?'':'s'} selected.`:'Any format · no preference filter.';};
  const changed=()=>{dirty=true;token.value='';save.disabled=true;form.querySelector('[data-format-review]')?.remove();status.textContent='Preferences changed. Preview again to review current eligibility.';count();};
  form.querySelector<HTMLElement>('[data-format-search]')!.hidden=false;clear.hidden=false;
  search.addEventListener('input',()=>{const q=search.value.trim().toLocaleLowerCase();for(const choice of choices)choice.hidden=!(choice.dataset.label??'').toLocaleLowerCase().includes(q);});
  for(const box of boxes)box.addEventListener('change',changed);
  form.querySelector<HTMLInputElement>('#reason')!.addEventListener('input',changed);
  clear.addEventListener('click',()=>{for(const box of boxes)box.checked=false;changed();});
  form.addEventListener('submit',e=>{if(submitting){e.preventDefault();return;}const reason=form.querySelector<HTMLInputElement>('#reason')!;if(!reason.value.trim()||new TextEncoder().encode(reason.value.trim()).length>500){e.preventDefault();status.textContent='Add a change reason of 1–500 bytes.';reason.focus();return;}submitting=true;dirty=false;status.textContent='Checking current preferences and inventory…';});
  window.addEventListener('beforeunload',e=>{if(dirty&&!submitting){e.preventDefault();e.returnValue='';}});count();
 }
}
