interface CoveragePoint{id:number;type:string;label:string;market:string;address:string;latitude:number|null;longitude:number|null;available:number;list_title?:string}
interface CoverageMap{points:CoveragePoint[];total:number;mapped:number;page:number;has_more:boolean;targets:boolean}
const root=document.querySelector<HTMLElement>('[data-coverage-map]');
if(root){
 const status=root.querySelector<HTMLElement>('[data-map-status]')!,host=root.querySelector<HTMLElement>('[data-map-host]')!,market=root.querySelector<HTMLSelectElement>('[data-map-market]')!,buttons=Array.from(root.querySelectorAll<HTMLButtonElement>('[data-load-coverage-map]'));let renderer:import('../components/coverage-map').CoverageMapRenderer|undefined;let version=0;
 const fetchPoints=async(targets:boolean,state:string):Promise<CoverageMap>=>{
  const params=new URLSearchParams(location.search);params.delete('page');if(state==='waiting')params.set('state','waiting');params.set('targets',String(targets));let page=1;const all:CoveragePoint[]=[];let result:CoverageMap;
  do{params.set('page',String(page));const response=await fetch(`${root.dataset.mapEndpoint}?${params}`,{credentials:'same-origin',headers:{Accept:'application/json'}});if(!response.ok)throw new Error('Map data could not be loaded. Refresh your session or retry.');result=(await response.json()).data as CoverageMap;all.push(...result.points);status.textContent=`Loading ${targets?'targets':'boards'}: ${all.length.toLocaleString()} of ${result.total.toLocaleString()}…`;page++;}while(result.has_more);
  result.points=all;return result;
 };
 for(const button of buttons)button.addEventListener('click',async()=>{
  const run=++version;buttons.forEach(b=>b.disabled=true);host.classList.add('hidden');status.textContent='Loading board and target evidence…';
  try{
   const boards=await fetchPoints(false,button.dataset.loadCoverageMap||'current');const targets=await fetchPoints(true,'current');if(run!==version)return;
   const points=[...boards.points,...targets.points];const valid=points.filter(p=>p.latitude!==null&&p.longitude!==null);host.classList.remove('hidden');
   if(!renderer){const module=await import('../components/coverage-map');renderer=module.createCoverageMap(host);}
   renderer.render(valid);
   const targetList=root.querySelector<HTMLElement>('[data-map-targets]');targetList?.replaceChildren();for(const target of targets.points){const item=document.createElement('li');item.textContent=`${target.label} · ${target.type==='market'?'Market center':'Point of interest'} · ${target.list_title||target.market} · ${target.address}${target.latitude===null?' · Coordinates unavailable':''}`;targetList?.append(item);}
   market.replaceChildren(new Option('All mapped markets',''));for(const name of [...new Set(valid.filter(p=>p.type==='board').map(p=>p.market).filter(Boolean))].sort())market.add(new Option(name,name));market.onchange=()=>renderer?.focusMarket(market.value);
   status.textContent=`${boards.total.toLocaleString()} boards · ${boards.mapped.toLocaleString()} mapped · ${(boards.total-boards.mapped).toLocaleString()} without usable coordinates. ${targets.total.toLocaleString()} campaign targets · ${targets.mapped.toLocaleString()} mapped · ${(targets.total-targets.mapped).toLocaleString()} without usable coordinates.${!valid.length?' No mappable points in this view.':''}`;
   host.dataset.mapLoaded='true';
  }catch(error){status.textContent=error instanceof Error?error.message:'Map loading failed. Retry the map action.';}finally{buttons.forEach(b=>b.disabled=false);}
 });
}
export{};
