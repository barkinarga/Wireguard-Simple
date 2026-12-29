import { esc } from './format';
import { icon, type IconName } from './icons';
import { store } from './store';
import type { View } from './types';

type Page = { render: () => string; ready?: () => void; leave?: () => void };
const pages = {} as Record<View, Page>;
export function page(view: View, definition: Page): void { pages[view] = definition; }

export function renderMain(): void {
  const main = document.querySelector<HTMLElement>('#main');
  if (!main || !store.state) return;
  main.innerHTML = pages[store.view].render();
  main.dataset.view = store.view;
  pages[store.view].ready?.();
}
export function leavePages(): void { for (const { leave } of Object.values(pages)) leave?.(); }

// Redraws live data without disturbing reading, typing, scrolling or keyboard focus.
let scrolledUntil = 0;
document.addEventListener('scroll', () => { scrolledUntil = performance.now() + 250; }, { passive: true, capture: true });
export function renderLive(): void {
  if (!['overview', 'peers', 'activity'].includes(store.view)) return;
  // Buttons keep focus after a click or a closed dialog; only fields hold input.
  const editing = document.activeElement?.closest('#main input:not([type=checkbox]), #main textarea, #main select');
  if (!editing && !window.getSelection()?.toString() && performance.now() >= scrolledUntil) redrawMain();
}
export function redrawMain(): void {
  const focused = focusSelector();
  const top = window.scrollY;
  renderMain();
  if (focused) document.querySelector<HTMLElement>(focused)?.focus({ preventScroll: true });
  window.scrollTo({ top, behavior: 'instant' });
}
function focusSelector(): string {
  const el = document.activeElement;
  if (!(el instanceof HTMLElement) || !el.closest('#main')) return '';
  if (el.id) return '#' + CSS.escape(el.id);
  if (el.matches('.pick')) return `#main .pick[value="${CSS.escape((el as HTMLInputElement).value)}"]`;
  const data = Object.entries(el.dataset).map(([key, value]) => `[data-${key}="${CSS.escape(value ?? '')}"]`).join('');
  return data && '#main ' + data;
}

export function pageHead(title: string, subtitle: string, buttons = ''): string {
  return `<div class="page-head"><div><h1>${title}</h1><p>${subtitle}</p></div>${buttons ? `<div class="page-actions">${buttons}</div>` : ''}</div>`;
}
export function button(action: string, label: string, name?: IconName, cls = 'secondary', attributes = ''): string {
  return `<button type="button" class="btn ${cls}" data-action="${action}" ${attributes}>${name ? icon(name) : ''}${esc(label)}</button>`;
}
export function empty(name: IconName, title: string, text: string, extra = ''): string {
  return `<div class="empty">${icon(name)}<h3>${title}</h3><p>${text}</p>${extra}</div>`;
}
