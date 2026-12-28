import * as L from 'leaflet';
import 'leaflet/dist/leaflet.css';
interface Point{id:number;type:string;label:string;market:string;address:string;latitude:number|null;longitude:number|null;available:number;list_title?:string}
export interface CoverageMapRenderer{render(points:Point[]):void;focusMarket(market:string):void}
export function createCoverageMap(host:HTMLElement):CoverageMapRenderer{
 const map=L.map(host,{scrollWheelZoom:false,preferCanvas:true}).setView([39,-98],4);let all:Point[]=[];const layer=L.layerGroup().addTo(map);
 L.tileLayer('https://tile.openstreetmap.org/{z}/{x}/{y}.png',{maxZoom:19,attribution:'&copy; <a href="https://www.openstreetmap.org/copyright">OpenStreetMap</a> contributors'}).addTo(map);
 const latlng=(p:Point):L.LatLngTuple=>[Math.max(-85.0511,Math.min(85.0511,p.latitude!)),p.longitude!];
 const fit=(points:Point[])=>{if(points.length)map.fitBounds(L.latLngBounds(points.map(latlng)),{padding:[24,24],maxZoom:14});requestAnimationFrame(()=>map.invalidateSize());};
 return{
  render(points){
   all=points;layer.clearLayers();const grouped=new Map<string,Point[]>();for(const point of points){const key=`${point.latitude},${point.longitude}`;grouped.set(key,[...(grouped.get(key)||[]),point]);}
   for(const group of grouped.values()){
    const first=group[0],body=document.createElement('div');body.className='max-h-60 space-y-4 overflow-y-auto';
    for(const p of group){const item=document.createElement('div'),title=document.createElement('strong'),text=document.createElement('p');title.textContent=p.label;text.textContent=`${p.type==='board'?(p.available===1?'Available':p.available===2?'Unavailable':'Awaiting / unknown'):p.type==='market'?'Market center':'Point of interest'} · ${p.market} · ${p.list_title||''} · ${p.address}`;item.append(title,text);if(p.type==='board'){const link=document.createElement('a');link.href=`/inventory/${p.id}`;link.textContent='Open inventory record';item.append(link);}body.append(item);}
    const color=first.type!=='board'?'#ca8a04':first.available===1?'#15803d':first.available===2?'#be123c':'#64748b';const marker=L.circleMarker(latlng(first),{radius:group.length>1?10:first.type==='board'?6:9,color:'#fff',weight:2,fillColor:color,fillOpacity:.9}).bindPopup(body).addTo(layer);if(group.length>1)marker.bindTooltip(`${group.length} records at this location`);
   }fit(points);
  },
  focusMarket(market){fit(market?all.filter(p=>p.type==='board'&&p.market===market):all);}
 };
}
