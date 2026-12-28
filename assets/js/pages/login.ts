const form = document.querySelector<HTMLFormElement>("[data-login-form]");
const toggle = document.querySelector<HTMLButtonElement>("[data-password-toggle]");
const password = document.querySelector<HTMLInputElement>("#password");

if (toggle && password) {
 toggle.hidden = false;
 toggle.addEventListener("click", () => {
  const revealed = password.type === "password";
  password.type = revealed ? "text" : "password";
  toggle.textContent = revealed ? "Hide password" : "Show password";
  toggle.setAttribute("aria-pressed", String(revealed));
 });
}
form?.addEventListener("submit", () => {
 const button = form.querySelector<HTMLButtonElement>('button[type="submit"]');
 if (button) { button.disabled = true; button.textContent = "Signing in…"; }
});
window.addEventListener("pageshow", () => {
 const button = form?.querySelector<HTMLButtonElement>('button[type="submit"]');
 if (button) { button.disabled = false; button.textContent = "Sign in"; }
});
export {};
