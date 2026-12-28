interface ProbeResult {
  state: string; summary: string; duration_ms: number; checked_at: string;
  steps?: {name: string; state: string; detail: string}[];
  credential_sources?: Record<string,string>;
}
const form = document.querySelector<HTMLFormElement>('[data-integration-settings]');
if (form) {
  let generation = 0;
  const invalidate = (): void => {
    generation++;
    form.querySelectorAll<HTMLElement>('[data-probe-result]').forEach(result => {
      if (result.textContent) result.textContent = 'Inputs or saved settings changed. Run this check again for the current values.';
    });
  };
  form.addEventListener('input', event => {
    if ((event.target as HTMLElement).matches('[data-setting-field],[data-setting-clear]')) invalidate();
  });
  form.addEventListener('integration-settings-saved', invalidate);
  form.querySelectorAll<HTMLElement>('[data-integration-probe]').forEach(panel => {
    const button = panel.querySelector<HTMLButtonElement>('[data-probe-button]')!;
    const output = panel.querySelector<HTMLElement>('[data-probe-result]')!;
    let pending: {fingerprint: string; key: string}|undefined;
    button.addEventListener('click', async () => {
      const cost = panel.querySelector<HTMLInputElement>('[data-probe-cost]');
      if (cost && !cost.checked) {
        output.textContent = 'Acknowledge possible provider charges and quota use before this sample request.';
        cost.focus(); return;
      }
      const values: Record<string,string> = {}, secrets: Record<string,string> = {};
      form.querySelectorAll<HTMLInputElement>('[data-setting-field]').forEach(input => {
        if (input.readOnly) return;
        (input.dataset.secret === 'true' ? secrets : values)[input.name] = input.value;
      });
      const clear = Array.from(form.querySelectorAll<HTMLInputElement>('[data-setting-clear]:checked')).map(input => input.value);
      const body = {provider: panel.dataset.integrationProbe, revision: Number(form.dataset.revision), values, secrets, clear, cost_acknowledged: !!cost?.checked};
      const fingerprint = JSON.stringify(body);
      if (!pending || pending.fingerprint !== fingerprint) pending = {fingerprint, key: crypto.randomUUID()};
      const sentGeneration = generation;
      output.textContent = 'Testing the current values… Settings will not be saved.';
      button.disabled = true;
      try {
        const response = await fetch('/api/v1/admin/integrations/test', {
          method: 'POST', credentials: 'same-origin', cache: 'no-store',
          headers: {'Content-Type': 'application/json', 'X-CSRF-Token': form.querySelector<HTMLInputElement>('input[name=csrf_token]')!.value},
          body: JSON.stringify({...body, request_key: pending.key}),
        });
        const result = await response.json() as {data?: ProbeResult; error?: string; fields?: Record<string,string>};
        if (sentGeneration !== generation) return;
        if (!response.ok || !result.data) throw Error(response.status === 409 ? 'Saved settings changed. Reload before testing again.' : result.fields ? Object.values(result.fields).join(' ') : result.error || 'The integration test could not establish a result.');
        output.replaceChildren();
        const summary = document.createElement('p');
        summary.className = result.data.state === 'passed' ? 'font-medium text-emerald-800' : result.data.state === 'failed' ? 'font-medium text-rose-800' : 'font-medium text-amber-800';
        summary.textContent = result.data.summary;
        output.append(summary);
        for (const step of result.data.steps || []) {
          const text = document.createElement('p'); text.textContent = `${step.name}: ${step.detail}`; output.append(text);
        }
        const checked = document.createElement('p'); checked.className = 'text-xs text-slate-500';
        checked.textContent = `${result.data.state === 'pending' ? 'Requested' : 'Checked'} ${new Date(result.data.checked_at).toLocaleString()} · ${result.data.duration_ms} ms · settings were not saved.`;
        output.append(checked);
        const sources = result.data.credential_sources || {};
        const entered = Object.values(sources).some(source => source === 'entered in form');
        const source = document.createElement('p'); source.className = 'text-xs text-slate-500';
        source.textContent = entered ? 'Used entered values, with retained credentials and deployment overrides where applicable.' : 'Used retained values and deployment overrides; blank secret inputs kept their current saved credential.';
        if (Object.keys(sources).length) output.append(source);
        if (result.data.state !== 'unknown' && result.data.state !== 'pending') pending = undefined;
      } catch (error) {
        if (sentGeneration === generation) output.textContent = error instanceof Error ? error.message : 'The test result is unavailable. Reusing this test will not automatically repeat a reserved request.';
      } finally { button.disabled = false; }
    });
  });
}
export {};
