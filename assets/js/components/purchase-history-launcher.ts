import type {createPurchaseHistory} from './purchase-history';

// Keep history queries, charts and ledger rendering outside the initial page bundle.
export function installPurchaseHistory(root: Document | HTMLElement, campaign: number) {
 const dialog=root.querySelector<HTMLDialogElement>('[data-purchase-dialog]');
 let inspector:ReturnType<typeof createPurchaseHistory>|undefined,loading:Promise<void>|undefined,epoch=0;
 const status=root.querySelector<HTMLElement>('[data-purchase-loader-status]');
 async function open(board:number,run=0,trigger?:HTMLElement){
  if(!dialog||board<=0)return;const version=++epoch;
  try{loading??=import('./purchase-history').then(m=>{inspector??=m.createPurchaseHistory(dialog,campaign)}).finally(()=>{loading=undefined});await loading;if(version===epoch){if(status)status.textContent='';inspector?.open(board,run,trigger)}}
  catch{if(status)status.textContent='Purchase history tools could not load. Select Purchase history again to retry.'}
 }
 root.addEventListener('click',event=>{const target=(event.target as Element).closest<HTMLElement>('[data-purchase-board]');if(target){event.preventDefault();void open(Number(target.dataset.purchaseBoard),Number(target.dataset.purchaseRun)||0,target)}});
 window.addEventListener('pagehide',event=>{if(!event.persisted){epoch++;inspector?.cancel()}},{once:true});
 return {open};
}
