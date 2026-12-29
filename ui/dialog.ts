import { t } from './i18n';
import { esc } from './format';
import { icon } from './icons';
import { on, submit } from './events';
import { store } from './store';

const modal = document.querySelector<HTMLDialogElement>('#modal')!;
type Options = { size?: 'wide' | 'form'; closeAfter?: number; hideWithTab?: boolean; onClose?: () => void };
let options: Options = {};
let timer: ReturnType<typeof setTimeout> | undefined;

export const dialogOpen = (): boolean => modal.open;
export function openDialog(title: string, content: string, next: Options = {}): HTMLDialogElement {
  if (!store.session?.authenticated) return modal;
  closeDialog();
  options = next;
  modal.className = next.size ?? '';
  modal.innerHTML = `<header class="dialog-head">
      <h2 id="modal-title">${esc(title)}</h2>
      <button type="button" class="icon-btn" data-action="close-dialog" aria-label="${esc(t('Close dialog'))}">${icon('close')}</button>
    </header>
    ${content}`;
  if (next.closeAfter) timer = setTimeout(closeDialog, next.closeAfter);
  modal.showModal();
  return modal;
}
export function closeDialog(): void {
  clearTimeout(timer);
  const { onClose } = options;
  options = {};
  if (modal.open) modal.close();
  modal.innerHTML = '';
  onClose?.();
}
function openForm(title: string, content: string, fn: (data: FormData) => Promise<unknown>, next?: Options): void {
  const form = openDialog(title, content, next).querySelector('form')!;
  form.onsubmit = event => {
    event.preventDefault();
    void submit(form, () => fn(new FormData(form)));
  };
}
export function confirmDialog(title: string, text: string, label: string, fn: () => Promise<unknown>): void {
  openForm(title, `<form>
    <p class="lead">${esc(text)}</p>
    <div class="dialog-actions">${cancelButton()}<button type="submit" class="btn danger" data-action="confirm">${esc(label)}</button></div>
  </form>`, fn);
}
export function toolForm(title: string, content: string, save: (data: FormData) => Promise<unknown>, label = t('Save'), next: Options = {}): void {
  openForm(title, `<form class="stack">${content}<button class="btn primary" type="submit">${esc(label)}</button></form>`, save, next);
}
export function cancelButton(): string {
  return `<button type="button" class="btn secondary" data-action="close-dialog">${t('Cancel')}</button>`;
}

on('click', '[data-action=close-dialog]', closeDialog);
modal.addEventListener('cancel', event => { event.preventDefault(); closeDialog(); });
modal.addEventListener('pointerdown', event => {
  const box = modal.getBoundingClientRect();
  if (event.target === modal && (event.clientX < box.left || event.clientX > box.right || event.clientY < box.top || event.clientY > box.bottom)) closeDialog();
});
// Keys and codes do not stay on screen behind another tab or in the page cache.
document.addEventListener('visibilitychange', () => { if (document.hidden && options.hideWithTab) closeDialog(); });
window.addEventListener('pagehide', closeDialog);
