const form = document.querySelector<HTMLFormElement>('[data-coordination-form]');
if (form) {
 const choices = Array.from(form.querySelectorAll<HTMLInputElement>('input[name="staff"]'));
 const total = form.querySelector<HTMLElement>('[data-coordination-total]');
 const submit = form.querySelector<HTMLButtonElement>('button');
 const update = () => {
  const selected = choices.filter(choice => choice.checked);
  if (total) total.textContent = `${selected.length} / 10 staff accounts selected. Each notice requires separate delivery approval.`;
  if (submit) submit.disabled = selected.length < 1 || selected.length > 10;
 };
 form.addEventListener('change', update);
 form.addEventListener('submit', event => {
  if (choices.filter(choice => choice.checked).length > 10) { event.preventDefault(); update(); }
 });
 update();
}
export {};
