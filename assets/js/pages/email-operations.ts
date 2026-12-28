import './integration-settings';

const root = document.querySelector<HTMLElement>('[data-email-operations]');
if (root) {
  const settings = root.querySelector<HTMLFormElement>('[data-integration-settings]');
  let dirty = false;
  settings?.addEventListener('input', () => { dirty = true; });
  settings?.addEventListener('integration-settings-saved', () => { dirty = false; });

  root.querySelectorAll<HTMLFormElement>('[data-email-command]').forEach(form => {
    form.addEventListener('submit', async event => {
      event.preventDefault();
      const status = form.querySelector<HTMLElement>('[data-operation-status]')!;
      const button = form.querySelector<HTMLButtonElement>('button')!;
      if (dirty) {
        status.textContent = 'Save configuration changes before this action.';
        return;
      }
      if (!confirm('Apply this reviewed action? Retained message and file evidence will remain unchanged.')) return;
      const data = new FormData(form);
      const action = String(data.get('action') || '');
      const payload: Record<string, unknown> = {};
      data.forEach((value, key) => {
        if (key === 'csrf_token') return;
        payload[key] = ['id', 'revision'].includes(key) ? Number(value)
          : key === 'acknowledged' ? value === '1' : String(value);
      });
      if (action === 'probe' && settings) payload.revision = Number(settings.dataset.revision);
      button.disabled = true;
      status.textContent = action === 'probe' ? 'Validating saved configuration in sandbox mode…' : 'Saving reviewed action…';
      try {
        // Read the attribute: an input named "action" shadows HTMLFormElement.action.
        const endpoint = new URL(form.getAttribute('action')!, location.href).pathname;
        const response = await fetch('/api/v1' + endpoint, {
          method: 'POST', credentials: 'same-origin', cache: 'no-store',
          headers: {'Content-Type': 'application/json', 'X-CSRF-Token': String(data.get('csrf_token') || '')},
          body: JSON.stringify(payload),
        });
        const body = await response.json() as {data?: {message: string}; error?: string; fields?: Record<string, string>};
        if (!response.ok) throw Error(body.fields ? Object.values(body.fields).join(' ') : body.error || 'Action could not be saved. Refresh and review again.');
        status.textContent = body.data?.message || 'Action saved.';
        if (form.hasAttribute('data-reload-on-success')) location.assign('/admin/email');
        else form.querySelector<HTMLInputElement>('[name=request_key]')!.value = crypto.randomUUID();
      } catch (error) {
        status.textContent = error instanceof Error ? error.message : 'Action unavailable. Retained evidence is unchanged.';
      } finally {
        button.disabled = false;
      }
    });
  });
}
