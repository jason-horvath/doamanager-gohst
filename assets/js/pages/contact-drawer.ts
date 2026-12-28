// Page-only enhancement. Ordinary edit links remain usable without JavaScript.
const drawer = document.querySelector<HTMLDialogElement>('[data-contact-drawer]');
if (drawer && typeof drawer.showModal === 'function') mountContactDrawer(drawer);

function mountContactDrawer(dialog: HTMLDialogElement) {
 const content = dialog.querySelector<HTMLElement>('[data-contact-content]')!;
 const message = dialog.querySelector<HTMLElement>('[data-contact-message]')!;
 let opener: HTMLAnchorElement | null = null;
 let loading: AbortController | null = null;
 let initial = '', saving = false, previousOverflow = '';
 const form = () => content.querySelector<HTMLFormElement>('[data-contact-form]');
 const fingerprint = () => { const f = form(); if (!f) return ''; const values: unknown[] = []; new FormData(f).forEach((value,key)=>values.push([key,value])); return JSON.stringify(values); };
 const dirty = () => !!initial && fingerprint() !== initial;
 const discard = () => !dirty() || window.confirm('Discard your unsaved contact changes?');
 const showMessage = (text: string) => { message.textContent = text; message.hidden = false; message.focus(); };
 const close = () => { if (!saving && discard()) dialog.close(); };
 const clearErrors = () => {
  message.hidden = true;
  content.querySelectorAll('[data-contact-error]').forEach(el => el.remove());
  content.querySelectorAll('[aria-invalid]').forEach(el => { el.removeAttribute('aria-invalid'); el.removeAttribute('aria-describedby'); });
 };
 async function load(url: string) {
  loading?.abort(); const request = new AbortController(); loading = request;
  initial = ''; content.textContent = 'Loading contact…'; message.hidden = true;
  try {
   const response = await fetch(url, {credentials: 'same-origin', cache: 'no-store', signal: request.signal});
   if (!response.ok || !response.headers.get('content-type')?.includes('text/html')) throw new Error('Contact unavailable');
   const html = await response.text();
   if (request.signal.aborted || !dialog.open) return;
   // Trusted same-origin templ fragment; contact values are server-escaped.
   content.innerHTML = html;
   if (!form()) throw new Error('Contact unavailable');
   initial = fingerprint(); content.querySelector<HTMLInputElement>('[name="first_name"]')?.focus();
  } catch (error) {
   if (request.signal.aborted) return;
   content.textContent = '';
   if (opener) {
    const fallback = document.createElement('a'); fallback.href = opener.href; fallback.textContent = 'Open full profile editor →';
    fallback.className = 'text-sm font-medium text-brand-700 underline'; content.append(fallback);
   }
   showMessage('Could not load this contact. Close and try again, or use the full profile editor.');
  }
 }
 document.addEventListener('click', event => {
  const anchor = (event.target as Element).closest<HTMLAnchorElement>('a[data-contact-edit]');
  if (!anchor || event.defaultPrevented || event instanceof MouseEvent && (event.button !== 0 || event.metaKey || event.ctrlKey || event.shiftKey || event.altKey)) return;
  event.preventDefault(); opener = anchor;
  previousOverflow = document.body.style.overflow; document.body.style.overflow = 'hidden';
  dialog.showModal(); void load(anchor.dataset.contactEdit!);
 });
 dialog.addEventListener('cancel', event => { event.preventDefault(); close(); });
 dialog.addEventListener('close', () => {
  loading?.abort(); initial = ''; content.replaceChildren();
  document.body.style.overflow = previousOverflow; opener?.focus();
 });
 dialog.addEventListener('click', event => {
  const target = event.target as Element;
  if (target.closest('[data-contact-close]')) close();
  if (target.closest('[data-contact-reload]') && !saving && discard() && opener) void load(opener.dataset.contactEdit!);
  if (target.closest('[data-contact-full-editor]')) {
   if (saving || !discard()) event.preventDefault(); else initial = '';
  }
 });
 window.addEventListener('beforeunload', event => { if (dirty() || saving) event.preventDefault(); });
 dialog.addEventListener('submit', async event => {
  event.preventDefault(); const f = form(); if (!f || saving || f.dataset.conflicted) return;
  const data = new FormData(f);
  const fields = ['first_name','last_name','title','email','office_phone','mobile_phone','home_phone','fax_phone'];
  const roles = ['availability','production','contracts','billing','pop','programmatic'];
  const payload: Record<string, unknown> = {revision: Number(data.get('revision'))};
  fields.forEach(key => payload[key] = String(data.get(key) ?? ''));
  roles.forEach(key => payload[key] = data.has(key));
  clearErrors(); saving = true;
  const controls = Array.from(dialog.querySelectorAll<HTMLButtonElement|HTMLInputElement>('button,input'));
  controls.forEach(el => el.disabled = true);
  try {
   const response = await fetch(f.dataset.updateUrl!, {method:'PATCH', credentials:'same-origin', headers:{'Content-Type':'application/json','X-CSRF-Token':String(data.get('csrf_token') ?? '')}, body:JSON.stringify(payload)});
   const body = response.headers.get('content-type')?.includes('application/json') ? await response.json() : {};
   if (!response.ok) {
    if (response.status === 422 && body.fields) {
     for (const [key, problem] of Object.entries(body.fields)) {
      const input = f.elements.namedItem(key);
      if (!(input instanceof HTMLInputElement)) continue;
      const error = document.createElement('p'); error.id = `quick-${key}-error`; error.dataset.contactError = '';
      error.className = 'mt-1 text-xs text-rose-700'; error.textContent = String(problem);
      input.setAttribute('aria-invalid','true'); input.setAttribute('aria-describedby',error.id); input.parentElement?.append(error);
     }
    }
    if (response.status === 409) {
     f.querySelector<HTMLButtonElement>('[data-contact-reload]')!.hidden = false;
     f.dataset.conflicted = 'true';
    }
    showMessage(body.error ?? 'Unable to save. Your changes are still here; please try again.');
    return;
   }
   const contact = body.data;
   const name = [contact.first_name, contact.last_name].filter(Boolean).join(' ') || 'Unnamed contact';
   const labels: Record<string,string> = {availability:'Availability',production:'Production',contracts:'Contracts',billing:'Billing',pop:'POP',programmatic:'Programmatic'};
   const values: Record<string,string> = {name,title:contact.title,email:contact.email,phone:contact.phone,responsibilities:roles.filter(key=>contact.responsibilities[key]).map(key=>labels[key]).join(', ') || 'No responsibilities selected'};
   document.querySelectorAll<HTMLElement>(`[data-contact-row="${contact.id}"]`).forEach(row => {
    row.querySelectorAll<HTMLElement>('[data-contact-field]').forEach(el => el.textContent = values[el.dataset.contactField!] || '—');
    row.querySelector('[data-contact-edit]')?.setAttribute('aria-label',`Quick edit ${name}`);
   });
   const notice = document.querySelector<HTMLElement>('[data-contact-notice]');
   if (notice) { notice.className = 'mb-5 rounded-lg border border-emerald-200 bg-emerald-50 px-4 py-3 text-sm text-emerald-800'; notice.textContent = `${name} saved.`; }
   initial = ''; dialog.close();
  } catch {
   showMessage('Could not confirm the save. Your changes are still here. Retry, or reload the current contact to check its saved values.');
   f.querySelector<HTMLButtonElement>('[data-contact-reload]')!.hidden = false;
  } finally {
   saving = false; controls.forEach(el => el.disabled = false);
   if (f.dataset.conflicted) f.querySelector<HTMLButtonElement>('button[type="submit"]')!.disabled = true;
  }
 });
}
