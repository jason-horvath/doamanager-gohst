// Campaign-only controls. Routed forms and profile links work without JavaScript.
const matrix = document.querySelector<HTMLFormElement>('[data-campaign-contact-form]');
if (matrix) {
 const tools = matrix.querySelector<HTMLElement>('[data-contact-tools]');
 if (tools) tools.hidden = false;
 const vendors = () => Array.from(matrix.querySelectorAll<HTMLDetailsElement>('[data-campaign-vendor]'));
 const rows = () => Array.from(matrix.querySelectorAll<HTMLTableRowElement>('[data-campaign-contact]'));
 const onlyAvailability = matrix.querySelector<HTMLInputElement>('[data-availability-only]');
 const expand = matrix.querySelector<HTMLButtonElement>('[data-contact-expand]');
 const syncFilter = () => {
  rows().forEach(row => { row.hidden = !!onlyAvailability?.checked && !row.querySelector<HTMLInputElement>('[data-campaign-role="availability"]')?.checked; });
  vendors().forEach(v => { v.hidden = !!onlyAvailability?.checked && !Array.from(v.querySelectorAll<HTMLTableRowElement>('[data-campaign-contact]')).some(row => !row.hidden); });
  const empty = matrix.querySelector<HTMLElement>('[data-contacts-empty]');
  if (empty) empty.hidden = !onlyAvailability?.checked || rows().some(row => !row.hidden);
 };
 const syncExpand = () => { if (expand) expand.textContent = vendors().filter(v => !v.hidden).every(v => v.open) ? 'Collapse all vendors' : 'Expand all vendors'; };
 onlyAvailability?.addEventListener('change', () => { syncFilter(); syncExpand(); });
 expand?.addEventListener('click', () => { const visible = vendors().filter(v => !v.hidden); const open = !visible.every(v => v.open); visible.forEach(v => { v.open = open; }); syncExpand(); });
 vendors().forEach(v => v.addEventListener('toggle', syncExpand));
 matrix.querySelectorAll<HTMLButtonElement>('[data-use-defaults]').forEach(button => button.addEventListener('click', () => {
  rows().filter(row => !row.hidden).forEach(row => row.querySelectorAll<HTMLInputElement>('[data-campaign-role]:not(:disabled)').forEach(input => {
   input.checked = (button.dataset.useDefaults === 'profile' ? input.dataset.profileDefault : input.dataset.default) === 'true';
  }));
  matrix.dispatchEvent(new Event('change')); syncFilter();
 }));
 matrix.querySelector('[data-clear-roles]')?.addEventListener('click', () => {
  rows().filter(row => !row.hidden).forEach(row => row.querySelectorAll<HTMLInputElement>('[data-campaign-role]:not(:disabled)').forEach(input => { input.checked = false; }));
  matrix.dispatchEvent(new Event('change')); syncFilter();
 });
 matrix.querySelectorAll<HTMLButtonElement>('[data-role-default],[data-clear-role]').forEach(button => button.addEventListener('click', () => {
  const key = button.dataset.roleDefault || button.dataset.clearRole;
  rows().filter(row => !row.hidden).forEach(row => row.querySelectorAll<HTMLInputElement>('[data-campaign-role]:not(:disabled)').forEach(input => {
   if (input.dataset.campaignRole === key) input.checked = !!button.dataset.roleDefault && input.dataset.profileDefault === 'true';
  }));
  matrix.dispatchEvent(new Event('change')); syncFilter();
 }));
 matrix.addEventListener('change', syncFilter);
 syncFilter(); syncExpand();
 protectUnsavedForm(matrix);
}

const create = document.querySelector<HTMLFormElement>('[data-campaign-contact-create]');
if (create) {
 const company = create.querySelector<HTMLSelectElement>('[data-contact-company]');
 const name = create.querySelector<HTMLInputElement>('[name="new_company_name"]');
 const sync = () => { if (name && company) name.disabled = company.value !== '0'; };
 company?.addEventListener('change', sync); sync();
 protectUnsavedForm(create);
}

function protectUnsavedForm(form: HTMLFormElement) {
 const fingerprint = () => { const values: unknown[] = []; new FormData(form).forEach((value, key) => values.push([key, value])); return JSON.stringify(values); };
 const initial = fingerprint(); let submitting = false;
 const dirty = () => fingerprint() !== initial;
 form.addEventListener('change', () => {
  const message = form.querySelector<HTMLElement>('[data-contact-unsaved]');
  if (message) message.hidden = !dirty();
 });
 form.addEventListener('submit', () => { submitting = true; });
 document.querySelector('[data-reload-selections]')?.addEventListener('click', () => { submitting = true; });
 window.addEventListener('beforeunload', event => { if (!submitting && dirty()) { event.preventDefault(); event.returnValue = ''; } });
}
