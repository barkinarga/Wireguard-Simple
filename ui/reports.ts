import { api } from './api';
import { openDialog } from './dialog';
import { on } from './events';
import { bytes, dateTime, esc } from './format';
import { action } from './feedback';
import { locale, serverMessage, t } from './i18n';
import { onlyIPv4 } from './routes';
import { isDemo, store } from './store';

type Interval = { peer: string; name: string; ip: string; start: string; last: string; rx: number; tx: number };

on('click', '[data-action=connection-report]', el => {
  const dialog = openDialog(t('Connection report'), `
    <p class="lead">${t('Last 200 matching intervals · First and last observations (UTC), estimated duration and server traffic per source IP.')}</p>
    <div class="form-grid">
      <label>${t('Clients')}<select id="report-client"><option value="">${t('All')}</option>${store.state.peers.map(peer => `<option value="${esc(peer.id)}" ${peer.id === el.dataset.id ? 'selected' : ''}>${esc(peer.name)}</option>`).join('')}</select></label>
      <label>${t('Date')} (UTC)<input id="report-day" type="date"/></label>
    </div>
    <div id="report-results" aria-live="polite"></div>`, { size: 'wide' });
  const client = dialog.querySelector<HTMLSelectElement>('#report-client')!;
  const day = dialog.querySelector<HTMLInputElement>('#report-day')!;
  const results = dialog.querySelector<HTMLElement>('#report-results')!;
  let latest = 0;
  const load = () => void action(async () => {
    const request = ++latest;
    results.textContent = '…';
    const rows = await api<Interval[]>('/api/connections?' + new URLSearchParams({ peer: client.value, day: day.value })).catch(error => {
      if (request === latest) results.textContent = t('Request failed');
      throw error;
    });
    if (request !== latest || !results.isConnected) return;
    if (!rows.length) { results.textContent = t('No history samples yet'); return; }
    const total = (key: 'rx' | 'tx') => bytes(rows.reduce((sum, row) => sum + row[key], 0));
    results.innerHTML = `<p>${t('Received / sent')} · ${total('rx')} / ${total('tx')}</p>${rows.map(row => {
      const seconds = Math.max(0, Math.round((Date.parse(row.last) - Date.parse(row.start)) / 1000));
      const elapsed = seconds < 60 ? t('{count} seconds', { count: seconds }) : t('{count} minutes', { count: Math.floor(seconds / 60) });
      return `<article><strong>${esc(row.name)}</strong> <bdi class="mono">${esc(row.ip || '—')}</bdi>
        <div><bdi dir="ltr">${esc(row.start.slice(0, 19).replace('T', ' '))} – ${esc(row.last.slice(11, 19))}</bdi> · ≈ ${elapsed}</div>
        <div>↓ ${bytes(row.rx)} · ↑ ${bytes(row.tx)}</div></article>`;
    }).join('')}`;
  });
  client.onchange = day.onchange = load;
  load();
});

on('click', '[data-action=diagnostics]', () => {
  const { state, failures } = store, r = state.resources;
  const checks = state.warnings.map(serverMessage);
  if (!state.interfaceUp) checks.push(t('Check WireGuard service'));
  if (failures || Date.now() - Date.parse(state.updatedAt) > 90_000) checks.push(t('Stale data'));
  if (r.diskTotal && r.diskFree < 64 * 1024 ** 2) checks.push(t('Low disk space'));
  if (state.peers.some(peer => peer.enabled && !peer.lastHandshake)) checks.push(t('Check endpoint, UDP port and device profile'));
  if (onlyIPv4(state.server.allowedIPs)) checks.push(t('IPv6 traffic can bypass this VPN.'));
  const rows = [
    ['WireGuard', `${state.server.interface} · ${state.interfaceUp ? t('Active') : t('Disabled')}`],
    [t('Last update'), dateTime(state.updatedAt)],
    [t('CPU'), isDemo() ? '—' : (r.hostCPU / 100).toLocaleString(locale(), { style: 'percent', maximumFractionDigits: 1 })],
    [t('System memory'), `${bytes(r.hostMemoryUsed)} / ${bytes(r.hostMemoryTotal)}`],
    [t('Free disk space'), isDemo() ? '—' : bytes(r.diskFree)],
    [t('UDP port'), state.server.port],
    [t('Clients'), `${state.peers.filter(peer => peer.status === 'active').length} / ${state.peers.length}`],
  ];
  openDialog(t('Diagnostics'), `<dl>${rows.map(([label, value]) => `<div><dt>${esc(label)}</dt><dd>${esc(value)}</dd></div>`).join('')}</dl>
    ${checks.map(check => `<p class="notice amber">${esc(check)}</p>`).join('')}`);
});
