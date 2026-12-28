import type {MapPreferences} from './planner-map-preferences';
export interface ReviewView {focus_id?:number;map?:MapPreferences;direction?:string;zip?:string;history?:string;tier?:string;variant:string;page:number;state:string;sort:string;q:string;market_id:number;vendor_id:number}
export interface ReviewBoard {id:number;number:string;name:string;market_id:number;market:string;vendor_id:number;vendor:string;cost:string;impressions:number|null}
export interface SavedReview {run_id:number;revision:number;fingerprint:string;boards:ReviewBoard[];view:ReviewView;updated_at:string|null;read_only:boolean}
export interface ReviewDraft {board_ids:number[];view:ReviewView}
export type PlannerRequest=<T>(path:string,input?:unknown,signal?:AbortSignal)=>Promise<T>;

/** One run at a time; every write is revisioned and an uncertain retry reuses its receipt key. */
export function createPlannerReview(root:HTMLElement,api:string,request:PlannerRequest,read:()=>ReviewDraft,restore:(saved:SavedReview)=>void){
 const status=root.querySelector<HTMLElement>('[data-review-save-status]')!,save=root.querySelector<HTMLButtonElement>('[data-review-save]')!,reload=root.querySelector<HTMLButtonElement>('[data-review-reload]')!;
 let current:SavedReview|undefined,serial=0,savedSerial=0,pendingSerial=0,generation=0,timer:ReturnType<typeof setTimeout>|undefined,blocked=false;
 let pending:{request_key:string;revision:number;fingerprint:string;board_ids:number[];view:ReviewView}|undefined,inflight:Promise<boolean>|undefined;
 const dirty=()=>serial!==savedSerial||!!pending;
 async function open(id:number){
  const version=++generation;current=undefined;blocked=false;serial=savedSerial=0;pending=undefined;
  const data=await request<SavedReview>(`${api}/runs/${id}/review`);if(version!==generation)return;current=data;restore(data);
  save.disabled=data.read_only;status.textContent=data.read_only?'Archived run: saved review is read-only.':data.updated_at?`Your saved checks restored · revision ${data.revision} · ${new Date(data.updated_at).toLocaleString()}`:'No saved checks yet. Changes save automatically.';
 }
 async function flush():Promise<boolean>{
  if(timer)clearTimeout(timer);
  if(inflight)return inflight;
  if(!current||current.read_only||!dirty())return true;
  const id=current.run_id;
  inflight=(async()=>{
   try{
    while(dirty()){
     if(!pending){pendingSerial=serial;pending={request_key:crypto.randomUUID(),revision:current!.revision,fingerprint:current!.fingerprint,...read()}}
     status.textContent='Saving your checks and filters…';
     const receipt=await request<{revision:number;replayed:boolean}>(`${api}/runs/${id}/review`,pending);
     current!.revision=receipt.revision;pending=undefined;savedSerial=pendingSerial;blocked=false;
    }
    status.textContent=`Your checks and filters are saved · revision ${current!.revision}. Proposal Media is unchanged.`;return true;
   }catch(error){blocked=true;status.textContent=`Checks are still unsaved in this tab. ${error instanceof Error?error.message:'Save failed.'} Retry Save checks now, or explicitly reload the saved review.`;return false}
   finally{inflight=undefined}
  })();return inflight;
 }
 function changed(){
  if(!current||current.read_only)return;
  serial++;status.textContent='Unsaved checks or filters…';if(timer)clearTimeout(timer);
  if(!blocked)timer=setTimeout(()=>void flush(),650);
 }
 save.addEventListener('click',()=>void flush());
 reload.addEventListener('click',async()=>{
  if(!current)return;
  if(inflight)await inflight;
  if(dirty()&&!window.confirm('Replace this tab’s unsaved checks and filters with your latest saved review?'))return;
  if(timer)clearTimeout(timer);
  const id=current.run_id;reload.disabled=true;
  try{const data=await request<SavedReview>(`${api}/runs/${id}/review`);current=data;serial=savedSerial=0;pending=undefined;blocked=false;restore(data);status.textContent=`Saved review loaded · revision ${data.revision}.`}
  catch(error){status.textContent=error instanceof Error?error.message:'Saved review could not load.'}
  finally{reload.disabled=false}
 });
 window.addEventListener('beforeunload',event=>{if(dirty()){event.preventDefault();event.returnValue=''}});
 function suspend(){generation++;if(timer)clearTimeout(timer);current=undefined;serial=savedSerial=0;pending=undefined;blocked=false}
 return {open,changed,flush,dirty,suspend,get revision(){return current?.revision??0},get readOnly(){return current?.read_only??true}};
}
