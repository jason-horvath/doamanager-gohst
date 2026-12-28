const container=document.querySelector<HTMLElement>('[data-billing-scroll]');
const unit=document.querySelector<HTMLElement>('[data-billing-unit]');
if(container&&unit){const update=()=>container.style.setProperty('--billing-unit-width',`${unit.getBoundingClientRect().width}px`);update();const observer=new ResizeObserver(update);observer.observe(unit);observer.observe(container);window.addEventListener('pagehide',()=>observer.disconnect(),{once:true});}
document.querySelector<HTMLButtonElement>('[data-billing-print]')?.addEventListener('click',()=>window.print());
// Links remain usable without scripts. The server emits the complete export URL.
export {};
