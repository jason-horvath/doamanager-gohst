const form=document.querySelector<HTMLFormElement>('[data-delivery-form]');
if(form){
 const review=form.querySelector<HTMLElement>('[data-delivery-review]');
 form.querySelector<HTMLInputElement>('[data-delivery-check-all]')?.addEventListener('change',event=>{
  const checked=(event.target as HTMLInputElement).checked;
  form.querySelectorAll<HTMLInputElement>('input[name=selected]').forEach(input=>{input.checked=checked});
  if(review)review.hidden=true;
 });
 const action=form.querySelector<HTMLSelectElement>('select[name=action]'),schedule=form.querySelector<HTMLElement>('[data-email-schedule-group]');
 const updateMode=()=>{const active=action&&['send','retry','schedule'].includes(action.value);if(schedule){schedule.hidden=!active;schedule.querySelectorAll<HTMLInputElement|HTMLSelectElement>('input,select').forEach(field=>field.disabled=!active)}};
 action?.addEventListener('change',updateMode);updateMode();
 const invalidate=()=>{if(review){review.hidden=true;const token=form.querySelector<HTMLInputElement>('input[name=review_token]');if(token)token.value=''}};
 form.addEventListener('input',invalidate);form.addEventListener('change',invalidate);
 form.addEventListener('submit',event=>{
  const submit=(event as SubmitEvent).submitter as HTMLButtonElement|null;
  if(submit?.value==='save'&&!window.confirm('Apply this reviewed delivery action to exactly these recipients? Emails already entering transport cannot be recalled.'))event.preventDefault();
 });
}
export {};
