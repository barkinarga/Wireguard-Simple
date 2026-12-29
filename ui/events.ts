import { action, message, toast } from './feedback';

// Views are redrawn often, so listeners live on the document and match by selector.
export function on(type: string, selector: string, handler: (el: HTMLElement, event: Event) => unknown): void {
  document.addEventListener(type, event => {
    const el = event.target instanceof Element ? event.target.closest<HTMLElement>(selector) : null;
    if (el) void action(() => handler(el, event));
  });
}
export function onSubmit(selector: string, handler: (data: FormData, form: HTMLFormElement) => Promise<unknown>): void {
  document.addEventListener('submit', event => {
    const form = event.target;
    if (!(form instanceof HTMLFormElement) || !form.matches(selector)) return;
    event.preventDefault();
    void submit(form, () => handler(new FormData(form), form));
  });
}

// Shows progress on the button and keeps the form and its values on failure.
export async function submit(form: HTMLFormElement, fn: () => Promise<unknown>): Promise<void> {
  if (form.getAttribute('aria-busy') === 'true') return;
  const button = form.querySelector<HTMLButtonElement>('button[type=submit]');
  form.querySelector('.form-feedback')?.remove();
  form.setAttribute('aria-busy', 'true');
  if (button) { button.disabled = true; button.setAttribute('aria-busy', 'true'); }
  try {
    await fn();
  } catch (error) {
    const text = message(error);
    if (form.isConnected) {
      const feedback = document.createElement('p');
      feedback.className = 'form-feedback';
      feedback.setAttribute('role', 'alert');
      feedback.textContent = text;
      form.addEventListener('input', () => feedback.remove(), { once: true });
      (form.querySelector('.dialog-body') ?? form).append(feedback);
      feedback.scrollIntoView({ block: 'nearest', behavior: 'instant' });
    }
    toast(text, true);
  } finally {
    form.removeAttribute('aria-busy');
    if (button) { button.disabled = false; button.removeAttribute('aria-busy'); }
  }
}
