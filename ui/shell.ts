import { dateTime, esc } from './format';
import { on } from './events';
import { icon, type IconName } from './icons';
import { serverMessage, t } from './i18n';
import { languageControl } from './language';
import { renderMain } from './render';
import { isDemo, store } from './store';
import type { View } from './types';

const symbols: Record<View, IconName> = { overview: 'grid', peers: 'devices', activity: 'pulse', storage: 'storage', settings: 'settings' };
function titles(): Record<View, string> {
  return { overview: t('Overview'), peers: t('Clients'), activity: t('Activity'), storage: t('Storage & monitoring'), settings: t('Settings') };
}
const views = Object.keys(symbols) as View[];
const requested = () => views.find(view => view === location.hash.slice(1));

export function renderShell(): void {
  const names = titles();
  document.querySelector('#app')!.innerHTML = `<div class="shell">
    <aside class="sidebar" id="sidebar">
      <a href="#overview" class="brand" aria-label="${esc(t('Home'))}">
        <svg viewBox="0 0 40 40" fill="none" aria-hidden="true"><path d="m5 12 7 17 8-13 8 13 7-17" stroke="currentColor" stroke-width="3.5" stroke-linecap="round" stroke-linejoin="round"/></svg>
        <span>wireguard<small>simple</small></span>
      </a>
      <nav aria-label="${esc(t('Main navigation'))}">${views.map(view => `
        <a class="nav-item" href="#${view}">${icon(symbols[view])}<span>${names[view]}</span>${view === 'peers' ? '<b id="client-count"></b>' : ''}</a>`).join('')}
      </nav>
      <div class="sidebar-status"><i class="dot green"></i><span>${t('Local console')}</span><span id="version"></span></div>
      <div class="profile"><span class="avatar">A</span><span><strong id="profile-name"></strong><small id="profile-role"></small></span></div>
    </aside>
    <div class="menu-backdrop"></div>
    <div class="main-wrap">
      <header class="topbar">
        <button type="button" class="icon-btn" data-action="menu" aria-controls="sidebar" aria-expanded="false" aria-label="${esc(t('Open menu'))}">${icon('menu')}</button>
        <strong id="page-title"></strong>
        ${languageControl()}
        <span id="connection" class="connection"></span>
      </header>
      <main id="main"></main>
      <footer>WireGuard Simple</footer>
    </div>
  </div>`;
}
export function updateChrome(): void {
  const { state, view, session, failures } = store;
  if (!state || !document.querySelector('.shell')) return;
  const title = titles()[view];
  document.title = `${title} · WireGuard Simple`;
  const text = (id: string, value: string) => { document.getElementById(id)!.textContent = value; };
  text('page-title', title);
  text('client-count', String(state.peers.length));
  text('version', 'v' + state.version.replace('-dev', ''));
  text('profile-name', isDemo() ? t('Administrator') : session.user);
  text('profile-role', isDemo() ? 'Demo' : t('Administrator'));
  for (const link of document.querySelectorAll('.nav-item')) {
    if (link.getAttribute('href') === '#' + view) link.setAttribute('aria-current', 'page');
    else link.removeAttribute('aria-current');
  }
  const stale = Date.now() - Date.parse(state.updatedAt) > 90_000 || state.warnings.some(warning => warning.startsWith('Monitoring unavailable'));
  const connection = document.querySelector<HTMLElement>('#connection')!;
  connection.title = dateTime(state.updatedAt);
  connection.classList.toggle('offline', stale || failures > 0);
  connection.innerHTML = `<i class="dot ${stale || failures ? 'amber' : 'green'}"></i>${stale ? t('Stale data') : failures ? t('Reconnecting') : t('Live connection')}`;
}
export function warnings(): string {
  const list = store.state.warnings;
  return list.length ? `<div class="notice amber" role="status">${icon('info')}<div>${list.map(text => esc(serverMessage(text))).join('<br>')}</div></div>` : '';
}

function toggleMenu(open: boolean): void {
  const button = document.querySelector<HTMLElement>('[data-action=menu]');
  if (!button || (button.getAttribute('aria-expanded') === 'true') === open) return;
  button.setAttribute('aria-expanded', String(open));
  document.querySelector('.shell')!.classList.toggle('menu-open', open);
  if (open) document.querySelector<HTMLElement>('.nav-item[aria-current]')?.focus();
  else button.focus({ preventScroll: true });
}
export function openRequestedView(): void { store.view = requested() ?? store.view; }

on('click', '[data-action=menu]', () => toggleMenu(true));
on('click', '.menu-backdrop, .sidebar a', () => toggleMenu(false));
document.addEventListener('keydown', event => { if (event.key === 'Escape') toggleMenu(false); });
window.addEventListener('hashchange', () => {
  const next = requested();
  if (!next || next === store.view || !store.state) return;
  store.view = next;
  renderMain();
  updateChrome();
  window.scrollTo(0, 0);
});
