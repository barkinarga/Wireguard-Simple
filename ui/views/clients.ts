import { ago, bytes, date, esc } from '../format';
import { on } from '../events';
import { icon } from '../icons';
import { locale, t } from '../i18n';
import { button, empty, page, pageHead, renderMain } from '../render';
import { store } from '../store';
import type { Peer } from '../types';

type SortKey = 'name' | 'status' | 'transfer' | 'handshake';
type Sort = { key: SortKey; descending: boolean };
const pageSize = 50;
const natural: Record<SortKey, boolean> = { name: false, status: false, transfer: true, handshake: true };
const none = '\0'; // The filter value for clients without a group.
const initial = () => ({ query: '', status: 'all', group: '', sort: undefined as Sort | undefined, page: 0 });
let list = initial();
export const selected = new Set<string>();

function compare(key: SortKey): (a: Peer, b: Peer) => number {
  const order = { active: 0, idle: 1, disabled: 2 };
  if (key === 'name') {
    const collator = new Intl.Collator(locale(), { numeric: true });
    return (a, b) => collator.compare(a.name, b.name);
  }
  if (key === 'status') return (a, b) => order[a.status] - order[b.status];
  if (key === 'transfer') return (a, b) => a.rxBytes + a.txBytes - b.rxBytes - b.txBytes;
  return (a, b) => Date.parse(a.lastHandshake ?? '1970-01-01') - Date.parse(b.lastHandshake ?? '1970-01-01');
}
function visible(): Peer[] {
  const query = list.query.trim().toLocaleLowerCase(locale());
  const peers = store.state.peers.filter(peer => (list.status === 'all' || peer.status === list.status)
    && (!list.group || (peer.group || none) === list.group)
    && `${peer.group} ${peer.name} ${peer.address} ${peer.endpoint}`.toLocaleLowerCase(locale()).includes(query));
  if (list.sort) {
    const { key, descending } = list.sort, by = compare(key);
    peers.sort((a, b) => descending ? by(b, a) : by(a, b));
  }
  return peers;
}

export function statusBadge(peer: Peer): string {
  const [color, label] = { active: ['green', t('Active')], idle: ['amber', t('Idle')], disabled: ['muted', t('Disabled')] }[peer.status];
  return `<span class="badge ${color}">${label}</span>`;
}
// The overview shows a plain list; the client page adds selection and sorting.
export function clientTable(peers: Peer[], manage = false): string {
  const heading = (key: SortKey, label: string) => {
    const direction = list.sort?.key === key ? list.sort.descending ? 'descending' : 'ascending' : '';
    return manage
      ? `<th ${direction ? `aria-sort="${direction}"` : ''}>${key === 'name' ? `<label class="select-all"><input type="checkbox" id="select-all"/><span class="sr-only">${t('Select all')}</span></label>` : ''}<button type="button" class="sort" data-action="sort" data-sort="${key}">${label}${icon('sort')}</button></th>`
      : `<th>${label}</th>`;
  };
  const tool = (action: string, name: 'qr' | 'down' | 'dots', label: string, title: string, enabled: boolean, id: string) =>
    `<button type="button" class="icon-btn" data-action="${action}" data-id="${esc(id)}" aria-label="${esc(label)}" title="${esc(title)}" ${enabled ? '' : 'disabled'}>${icon(name)}</button>`;
  return `<table class="client-table ${manage ? 'managed' : ''}">
    <thead><tr>${heading('name', t('CLIENT'))}${heading('status', t('STATUS'))}${heading('transfer', t('TRANSFER'))}${heading('handshake', t('LAST HANDSHAKE'))}<th>${t('ACTIONS')}</th></tr></thead>
    <tbody>${peers.map(peer => `<tr>
      <td><div class="client-name">
        ${manage ? `<input class="pick" type="checkbox" value="${esc(peer.id)}" aria-label="${esc(peer.name)}" ${selected.has(peer.id) ? 'checked' : ''}/>` : ''}
        <span class="symbol">${icon(/server|sunucu/i.test(peer.name) ? 'server' : 'devices')}</span>
        <div><strong>${esc(peer.name)}</strong><small class="mono">${esc(peer.address)}</small>${peer.group ? `<small class="tag">${esc(peer.group)}</small>` : ''}</div>
      </div></td>
      <td>${statusBadge(peer)}</td>
      <td><span class="numbers">↓ ${bytes(peer.rxBytes)}</span><small class="numbers">↑ ${bytes(peer.txBytes)}</small></td>
      <td><span class="numbers">${ago(peer.lastHandshake)}</span>${peer.expiresAt ? `<small>${t('Expires: {date}', { date: date(peer.expiresAt) })}</small>` : ''}</td>
      <td><div class="row-actions">
        ${tool('client-qr', 'qr', t('QR code for {name}', { name: peer.name }), t('QR code'), peer.hasConfig, peer.id)}
        ${tool('client-download', 'down', t('Download configuration for {name}', { name: peer.name }), t('Download configuration'), peer.hasConfig, peer.id)}
        ${tool('client-details', 'dots', t('Details for {name}', { name: peer.name }), t('Client details'), true, peer.id)}
      </div></td>
    </tr>`).join('')}</tbody>
  </table>`;
}
function clientList(): string {
  const peers = visible();
  if (!store.state.peers.length) return empty('devices', t('Create your first connection'), t('Add a client, download its configuration, and connect.'), button('add-client', t('Add client'), 'plus', 'primary'));
  if (!peers.length) return empty('search', t('No matching clients'), t('Try a different name or IP address.'));
  const pages = Math.ceil(peers.length / pageSize);
  list.page = Math.min(list.page, pages - 1);
  const start = list.page * pageSize, shown = peers.slice(start, start + pageSize);
  const pager = pages < 2 ? '' : `<div class="pager">
    <button type="button" class="icon-btn" data-action="page-back" aria-label="${esc(t('Previous page'))}" ${list.page ? '' : 'disabled'}>${icon('back')}</button>
    <span class="numbers">${start + 1}–${start + shown.length} / ${peers.length}</span>
    <button type="button" class="icon-btn" data-action="page-next" aria-label="${esc(t('Next page'))}" ${list.page < pages - 1 ? '' : 'disabled'}>${icon('chevron')}</button>
  </div>`;
  return clientTable(shown, true) + pager;
}
function toolbar(): string {
  const { peers } = store.state;
  const count = (status: string) => peers.filter(peer => status === 'all' || peer.status === status).length;
  const groups = [...new Set(peers.map(peer => peer.group || none))].sort((a, b) => a.localeCompare(b, locale()));
  if (list.group && !groups.includes(list.group)) list.group = '';
  const tabs = [['all', t('All')], ['active', t('Active')], ['idle', t('Idle')], ['disabled', t('Disabled')]];
  const sorts: [SortKey, string][] = [['name', t('Name')], ['status', t('Status')], ['transfer', t('Transferred data')], ['handshake', t('Last handshake')]];
  return `<div class="toolbar">
    <div class="tabs" role="group" aria-label="${esc(t('Status'))}">${tabs.map(([value, label]) => `<button type="button" data-action="status-filter" data-status="${value}" aria-pressed="${list.status === value}">${label} <b>${count(value)}</b></button>`).join('')}</div>
    <select id="client-sort" aria-label="${esc(t('Sort by'))}"><option value="">${t('Sort by')}…</option>${sorts.map(([key, label]) => `<option value="${key}" ${list.sort?.key === key ? 'selected' : ''}>${label}</option>`).join('')}</select>
    ${groups.some(group => group !== none) ? `<select id="client-group" aria-label="${esc(t('Group'))}"><option value="">${t('All groups')}</option>${groups.map(group => `<option value="${esc(group === none ? '-' : '=' + group)}" ${list.group === group ? 'selected' : ''}>${group === none ? t('No group') : esc(group)}</option>`).join('')}</select>` : ''}
    <label class="search">${icon('search')}<input id="client-search" type="search" placeholder="${esc(t('Search name or IP address…'))}" aria-label="${esc(t('Search clients'))}" value="${esc(list.query)}"/><kbd>/</kbd></label>
  </div>`;
}
const selectionButton = () => selected.size ? button('selection', `${t('Selected')} (${selected.size})`) : '';

function syncSelection(): void {
  const slot = document.querySelector('#selection');
  if (slot) slot.innerHTML = selectionButton();
  const all = document.querySelector<HTMLInputElement>('#select-all');
  if (!all) return;
  const peers = visible(), picked = peers.filter(peer => selected.has(peer.id)).length;
  all.checked = picked > 0 && picked === peers.length;
  all.indeterminate = picked > 0 && picked < peers.length;
}
function renderList(): void {
  document.querySelector('#client-list')!.innerHTML = clientList();
  syncSelection();
}

page('peers', {
  render: () => {
    const known = new Set(store.state.peers.map(peer => peer.id));
    for (const id of selected) if (!known.has(id)) selected.delete(id);
    return `${pageHead(t('Clients'), t('Add devices, manage access, and monitor connection status.'),
        `<span id="selection"></span>${button('import', t('Import'), 'upload')}${button('add-client', t('Add client'), 'plus', 'primary')}`)}
      <section class="panel clients">
        ${toolbar()}
        <div id="client-list">${clientList()}</div>
        <p class="panel-note">${icon('info')}${t('Handshake activity is an estimate. Counters can reset when the interface is recreated.')}</p>
      </section>`;
  },
  ready: syncSelection,
  leave: () => { list = initial(); selected.clear(); },
});

function filter(change: Partial<typeof list>): void {
  Object.assign(list, { page: 0 }, change);
  renderList();
}
on('input', '#client-search', el => filter({ query: (el as HTMLInputElement).value }));
on('change', '#client-group', el => {
  const { value } = el as HTMLSelectElement;
  filter({ group: value === '-' ? none : value.slice(1) });
});
on('change', '#client-sort', el => {
  const key = (el as HTMLSelectElement).value as SortKey | '';
  filter({ sort: key ? { key, descending: natural[key] } : undefined });
});
on('click', '[data-action=status-filter]', el => {
  list.status = el.dataset.status!;
  list.page = 0;
  renderMain();
  document.querySelector<HTMLElement>(`[data-status=${list.status}]`)?.focus();
});
on('click', '[data-action=sort]', el => {
  const key = el.dataset.sort as SortKey;
  filter({ sort: { key, descending: list.sort?.key === key ? !list.sort.descending : natural[key] } });
  document.querySelector<HTMLElement>(`[data-sort=${key}]`)?.focus();
});
on('click', '[data-action=page-back]', () => filter({ page: list.page - 1 }));
on('click', '[data-action=page-next]', () => filter({ page: list.page + 1 }));
on('change', '.pick', el => {
  const { value, checked } = el as HTMLInputElement;
  if (checked) selected.add(value); else selected.delete(value);
  syncSelection();
});
on('change', '#select-all', el => {
  for (const { id } of visible()) if ((el as HTMLInputElement).checked) selected.add(id); else selected.delete(id);
  renderList();
  document.querySelector<HTMLElement>('#select-all')?.focus();
});
document.addEventListener('keydown', event => {
  if (event.key !== '/' || !store.state || document.querySelector('dialog[open]') || document.activeElement?.matches('input, select, textarea')) return;
  event.preventDefault();
  if (store.view !== 'peers') location.hash = 'peers';
  // The view changes with the address first.
  setTimeout(() => document.querySelector<HTMLElement>('#client-search')?.focus());
});
