const bell = document.querySelector<HTMLDetailsElement>('[data-notification-bell]');
const badge = bell?.querySelector<HTMLElement>('[data-notification-badge]');
const panel = bell?.querySelector<HTMLElement>('[data-notification-panel]');
let loading = false;
function updateBadge(unread: number) {
 if (!badge || !bell) return;
 badge.hidden = unread === 0; badge.textContent = unread > 99 ? '99+' : String(unread);
 bell.querySelector('summary')?.setAttribute('aria-label', `Notifications, ${unread} unread`);
}
async function refreshCount() {
 if (document.hidden || !bell) return;
 try {
  const response = await fetch('/notifications/count', {headers:{Accept:'application/json'},credentials:'same-origin'});
  if (response.ok) updateBadge((await response.json()).data.unread);
 } catch { /* Keep the last known badge when offline. */ }
}
async function refreshPanel() {
 if (!panel || loading) return;
 loading = true;
 try {
  const response = await fetch('/notifications/recent', {headers:{Accept:'text/html'},credentials:'same-origin'});
  if (!response.ok || response.redirected) throw new Error();
  const fragment = new DOMParser().parseFromString(await response.text(), 'text/html');
  const content = fragment.querySelector<HTMLElement>('[data-unread]');
  if (!content) throw new Error();
  panel.replaceChildren(content);updateBadge(Number(content.dataset.unread));
 } catch { panel.replaceChildren(Object.assign(document.createElement('a'),{href:'/notifications',textContent:'Open notifications'})); }
 finally {loading=false;}
}
bell?.addEventListener('toggle', () => {if (bell.open) void refreshPanel();});
document.addEventListener('keydown',e=>{if(e.key==='Escape'&&bell)bell.open=false;});
document.addEventListener('click',e=>{if(bell?.open&&!bell.contains(e.target as Node))bell.open=false;});
document.addEventListener('submit', async event => {
 const form = event.target as HTMLFormElement;
 if (!form.matches('[data-notification-form]')) return;
 event.preventDefault();const button=form.querySelector<HTMLButtonElement>('button');if(button?.disabled)return;if(button)button.disabled=true;
 try {
  const body=new URLSearchParams();new FormData(form).forEach((value,key)=>{if(typeof value==='string')body.append(key,value);});
  const response = await fetch(form.action,{method:'POST',body,headers:{Accept:'application/json'},credentials:'same-origin'});
  if(!response.ok)throw new Error();
  updateBadge((await response.json()).data.unread);
  if(panel?.contains(form))await refreshPanel();else window.location.reload();
 }catch{if(button){button.disabled=false;button.textContent='Try again';}}
});
void refreshCount();
if(bell)window.setInterval(()=>void refreshCount(),60000);
document.addEventListener('visibilitychange',()=>{if(!document.hidden)void refreshCount();});
export {};
