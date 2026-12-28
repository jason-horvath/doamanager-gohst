import '../components/upload-area';
const form = document.querySelector<HTMLFormElement>('[data-mail-attachment-selection]');
if (form) {
  const status = form.querySelector<HTMLElement>('[data-mail-selection-total]')!;
  const update = (): void => {
    let count = 0, bytes = 0;
    form.querySelectorAll<HTMLElement>('[data-mail-file]').forEach(row => {
      if (row.querySelector<HTMLInputElement>('input[name=file]')?.checked) { count++; bytes += Number(row.dataset.size); }
    });
    status.textContent = `${count} / 5 files · ${(bytes / 1048576).toFixed(2)} / 2 MiB selected`;
    const valid = count <= 5 && bytes <= 2097152;
    status.classList.toggle('text-rose-700', !valid);
    form.querySelector<HTMLButtonElement>('button[type=submit],button:not([type])')!.disabled = !valid;
  };
  form.addEventListener('change', update);
  update();
}
