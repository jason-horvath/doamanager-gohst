const form=document.querySelector<HTMLFormElement>('[data-download-builder]');
if(form){
 const choices=Array.from(form.querySelectorAll<HTMLInputElement>('[data-download-choice]'));
 const sync=()=>{
  const count=choices.filter(c=>c.checked).length;const summary=form.querySelector('[data-download-selection]');if(summary)summary.textContent=`${count} documents selected`;
  const set=(box:HTMLInputElement,items:HTMLInputElement[])=>{box.checked=items.length>0&&items.every(c=>c.checked);box.indeterminate=items.some(c=>c.checked)&&!box.checked;};
  form.querySelectorAll<HTMLInputElement>('[data-download-column]').forEach(box=>set(box,choices.filter(c=>c.dataset.downloadChoice===box.dataset.downloadColumn)));
  form.querySelectorAll<HTMLElement>('[data-download-market]').forEach(row=>{const box=row.querySelector<HTMLInputElement>('[data-download-row]');if(box)set(box,Array.from(row.querySelectorAll<HTMLInputElement>('[data-download-choice]')));});
 };
 form.addEventListener('change',e=>{const box=e.target as HTMLInputElement;if(box.matches('[data-download-column]'))choices.filter(c=>c.dataset.downloadChoice===box.dataset.downloadColumn).forEach(c=>c.checked=box.checked);if(box.matches('[data-download-row]'))box.closest('[data-download-market]')?.querySelectorAll<HTMLInputElement>('[data-download-choice]').forEach(c=>c.checked=box.checked);sync();});
 form.querySelectorAll<HTMLButtonElement>('[data-download-all]').forEach(b=>b.addEventListener('click',()=>{choices.forEach(c=>c.checked=b.dataset.downloadAll==='1');sync();}));sync();
}
export {};
