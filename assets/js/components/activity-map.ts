import * as L from 'leaflet';
import 'leaflet/dist/leaflet.css';
interface MapPoint {latitude:number;longitude:number;label:string}
// The page depends on this renderer port; a different map provider can replace the adapter.
export interface ActivityMapRenderer {render(host:HTMLElement,points:MapPoint[]):Promise<void>}
class OpenStreetMapRenderer implements ActivityMapRenderer {
 async render(host:HTMLElement,points:MapPoint[]):Promise<void>{
  const valid=points.filter(p=>Number.isFinite(p.latitude)&&Number.isFinite(p.longitude)&&Math.abs(p.latitude)<=85.0511&&Math.abs(p.longitude)<=180);
  if(!valid.length)throw new Error('No valid coordinates');
  host.replaceChildren();const map=L.map(host,{scrollWheelZoom:false}).setView([valid[0].latitude,valid[0].longitude],13);
  L.tileLayer('https://tile.openstreetmap.org/{z}/{x}/{y}.png',{maxZoom:19,attribution:'&copy; <a href="https://www.openstreetmap.org/copyright">OpenStreetMap</a> contributors'}).addTo(map);
  for(const p of valid){const label=document.createElement('span');label.textContent=p.label;L.circleMarker([p.latitude,p.longitude],{radius:8,color:'#ffffff',weight:2,fillColor:'#0e7490',fillOpacity:1}).addTo(map).bindPopup(label);}
  if(valid.length>1)map.fitBounds(L.latLngBounds(valid.map(p=>[p.latitude,p.longitude] as [number,number])),{padding:[24,24],maxZoom:15});
  host.dataset.mapLoaded='true';requestAnimationFrame(()=>map.invalidateSize());
 }
}
export const mapRenderer:ActivityMapRenderer=new OpenStreetMapRenderer();
