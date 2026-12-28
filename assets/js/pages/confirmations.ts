for (const form of Array.from(document.querySelectorAll<HTMLFormElement>('[data-confirmation-form]'))) {
  const token = form.querySelector<HTMLInputElement>('input[name=review_token]');
  const save = form.querySelector<HTMLButtonElement>('[data-confirmation-save]');
  let dirty = false;
  const invalidate = (): void => {
    dirty = true;
    if (token) token.value = '';
    if (save) save.disabled = true;
    document.querySelector('[data-confirmation-review]')?.setAttribute('aria-label', 'Inputs changed; preview again');
  };
  const updateAction = (): void => {
    const action = form.querySelector<HTMLSelectElement>('[data-confirmation-action]')?.value || '';
    for (const row of Array.from(form.querySelectorAll<HTMLElement>('[data-confirmation-row]'))) {
      const selected = row.querySelector<HTMLInputElement>('input[name=selected]');
      if (!selected) continue;
      selected.disabled = row.getAttribute('data-can-' + action) !== 'true';
      if (selected.disabled) selected.checked = false;
    }
  };
  updateAction(); form.querySelector('[data-confirmation-action]')?.addEventListener('change', updateAction);
  form.addEventListener('input', invalidate);
  form.addEventListener('change', invalidate);
  form.querySelector<HTMLButtonElement>('[data-confirmation-check]')?.addEventListener('click', () => {
    const inputs = Array.from(form.querySelectorAll<HTMLInputElement>('input[name=selected]:not(:disabled)'));
    const checked = inputs.some(input => !input.checked);
    for (const input of inputs) input.checked = checked;
    invalidate();
  });
  form.addEventListener('submit', event => {
    const button = event.submitter;
    if (button instanceof HTMLButtonElement && button.value === 'save') {
      const action = new FormData(form).get('action');
      if ((action === 'reset' || action === 'withdraw') && !window.confirm('Apply this reviewed action only to the checked vendor responses? Earlier answers stay in history. This does not release signed vendor commitments.')) {
        event.preventDefault();
        return;
      }
      // Keep intent in the submitted data; disabling its submitter here can omit it.
      button.setAttribute('aria-disabled', 'true');
    }
    dirty = false;
  });
  window.addEventListener('beforeunload', event => {
    if (dirty) { event.preventDefault(); event.returnValue = ''; }
  });
}

type ConfirmationChoice = {id: number; label: string};
const referenceOptions = document.querySelector<HTMLElement>('[data-confirmation-options-addresses]');
const getOptions = (kind: string): ConfirmationChoice[] => {
  try { return JSON.parse(referenceOptions?.getAttribute('data-confirmation-options-' + kind) || '[]') as ConfirmationChoice[]; }
  catch { return []; }
};
for (const chooser of Array.from(document.querySelectorAll<HTMLElement>('[data-confirmation-choice]'))) {
  const value = chooser.querySelector<HTMLInputElement>('[data-confirmation-choice-value]');
  const label = chooser.querySelector<HTMLLabelElement>('[data-confirmation-choice-label]');
  const results = chooser.querySelector<HTMLElement>('[data-confirmation-choice-results]');
  if (!value || !label || !results) continue;
  const options = getOptions(chooser.dataset.confirmationChoice || '');
  const search = document.createElement('input');
  search.type = 'search'; search.id = value.id + '-search'; search.autocomplete = 'off';
  search.className = 'block w-full min-w-0 rounded-lg border border-slate-300 bg-white p-2.5 text-sm text-slate-900 focus:ring-2 focus:ring-brand-100';
  search.placeholder = 'Search by name'; search.setAttribute('aria-label', label.textContent?.trim() || 'Choose a reference');
  search.value = options.find(option => String(option.id) === value.value)?.label || (value.value ? 'Saved reference #' + value.value : '');
  value.type = 'hidden'; label.htmlFor = search.id; value.insertAdjacentElement('afterend', search);
  const close = (): void => { results.classList.add('hidden'); search.setAttribute('aria-expanded', 'false'); };
  const render = (): void => {
    results.replaceChildren(); const query = search.value.toLowerCase();
    const matches = options.filter(option => option.label.toLowerCase().includes(query) || String(option.id) === query).slice(0, 25);
    for (const option of matches) {
      const button = document.createElement('button'); button.type = 'button'; button.setAttribute('role', 'option');
      button.className = 'block w-full cursor-pointer border-b border-slate-100 p-3 text-left text-sm text-slate-700 hover:bg-brand-50 focus:bg-brand-50';
      button.textContent = option.label;
      button.addEventListener('click', () => { value.value = String(option.id); search.value = option.label; value.dispatchEvent(new Event('change', {bubbles: true})); close(); });
      results.append(button);
    }
    if (!matches.length) { const empty = document.createElement('p'); empty.className = 'p-3 text-sm text-slate-500'; empty.textContent = 'No match. Add a destination or upload a specification below.'; results.append(empty); }
    results.classList.remove('hidden'); search.setAttribute('aria-expanded', 'true');
  };
  search.setAttribute('role', 'combobox'); search.setAttribute('aria-autocomplete', 'list'); search.setAttribute('aria-expanded', 'false');
  results.id = search.id + '-options'; search.setAttribute('aria-controls', results.id);
  search.addEventListener('input', () => { value.value = ''; value.dispatchEvent(new Event('change', {bubbles: true})); render(); });
  search.addEventListener('focus', render);
  search.addEventListener('keydown', event => { if (event.key === 'Escape') close(); if (event.key === 'ArrowDown') { event.preventDefault(); results.querySelector<HTMLButtonElement>('button')?.focus(); } });
  chooser.addEventListener('focusout', () => { setTimeout(() => { if (!chooser.contains(document.activeElement)) close(); }, 0); });
}
