import { t } from './i18n';

let timer: ReturnType<typeof setTimeout>;

export function toast(message: string, error = false): void {
  const el = document.querySelector<HTMLElement>('#toast')!;
  // Showing it again moves the notice above a dialog opened since.
  el.hidePopover?.();
  el.showPopover?.();
  el.textContent = message;
  el.className = error ? 'visible error' : 'visible';
  clearTimeout(timer);
  timer = setTimeout(() => { el.className = ''; el.hidePopover?.(); }, 4500);
}
export function message(error: unknown): string { return error instanceof Error ? error.message : t('Action failed'); }

// Runs a user action and reports its failure.
export async function action(fn: () => unknown): Promise<void> {
  try { await fn(); } catch (error) { toast(message(error), true); }
}
export async function copy(text: string): Promise<void> {
  await navigator.clipboard.writeText(text);
  toast(t('Copied'));
}
export function download(blob: Blob, name: string): void {
  const link = document.createElement('a');
  link.href = URL.createObjectURL(blob);
  link.download = name;
  link.click();
  setTimeout(() => URL.revokeObjectURL(link.href), 1000);
}
