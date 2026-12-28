import {installPurchaseHistory} from '../components/purchase-history-launcher';
// Selection assistance only. Pricing remains one authoritative server calculation.
for(const form of Array.from(document.querySelectorAll<HTMLFormElement>('[data-media-selection]'))){
 const choices=()=>Array.from(form.querySelectorAll<HTMLInputElement>('input[name="choice_id"]:not(:disabled)'));
 const update=()=>{const status=form.querySelector<HTMLElement>('[data-media-selected]');if(status)status.textContent=`${choices().filter(input=>input.checked).length} entries selected`;};
 form.querySelector('[data-media-select-all]')?.addEventListener('click',()=>{for(const input of choices())input.checked=true;update();});
 form.querySelector('[data-media-clear]')?.addEventListener('click',()=>{for(const input of choices())input.checked=false;update();});
 form.addEventListener('change',update);update();
}
const dialog=document.querySelector<HTMLElement>('[data-purchase-dialog]');
if(dialog)installPurchaseHistory(document,Number(dialog.dataset.campaign));
