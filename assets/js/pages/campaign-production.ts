const form=document.querySelector<HTMLFormElement>('#production-bulk');
document.querySelectorAll<HTMLButtonElement>('[data-production-select]').forEach(b=>b.addEventListener('click',()=>{document.querySelectorAll<HTMLInputElement>('input[form="production-bulk"][type="checkbox"]:not(:disabled)').forEach(c=>c.checked=b.dataset.productionSelect==='1');}));
form?.addEventListener('submit',e=>{if(!((e as SubmitEvent).submitter?.getAttribute('value')==='shipping'&&form.querySelector<HTMLInputElement>('[name=all_current]')?.checked)&&document.querySelectorAll('input[form="production-bulk"]:checked').length===0){e.preventDefault();window.alert('Select at least one placement.');}});
export {};
