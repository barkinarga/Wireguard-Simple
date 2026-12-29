import { api } from '../api';
import { chart, drawReading, trackPointer } from '../chart';
import { on } from '../events';
import { ago, amount, bytes, esc, rate } from '../format';
import { icon, type IconName } from '../icons';
import { locale, t } from '../i18n';
import { button, empty, page, pageHead, renderMain } from '../render';
import { warnings } from '../shell';
import { isDemo, store } from '../store';
import type { Point } from '../types';
import { eventList } from './activity';
import { clientTable } from './clients';

const periods = [1, 6, 24, 168, 720];
let mode: 'live' | 'history' = 'live';
let hours = 6;
let history: { points: Point[]; from: number; to: number } | undefined;

async function loadHistory(): Promise<void> {
  const to = Date.now(), wanted = hours;
  const points = await api<Point[]>('/api/history?hours=' + wanted);
  if (wanted === hours && store.state) history = { points, from: to - wanted * 3600_000, to };
}

function stat(name: IconName, title: string, value: string, extra: string): string {
  // The unit is smaller than the number: "1.2 GB", "4 / 6".
  const [number, unit] = value.split(/ (.*)/);
  return `<article class="stat"><header>${title}${icon(name)}</header><p>${number} <small>${unit}</small></p><footer>${extra}</footer></article>`;
}
function trafficPanel(): string {
  const { settings, points } = store.state;
  const past = mode === 'history';
  const choice = (value: string, label: string) => `<button type="button" data-action="chart" data-mode="${value}" aria-pressed="${mode === value}">${label}</button>`;
  const text = past ? t('Bounded persistent history') : t('{count} samples · RAM buffer', { count: points.length });
  let content: string;
  if (past && !settings.historyEnabled) {
    content = `<div class="chart-empty">${icon('storage')}<h3>${t('History is your choice.')}</h3>
      <p>${t('Live monitoring does not write to disk. Enable history with your own retention and storage limits.')}</p>
      <a class="btn secondary" href="#storage">${t('Manage preferences')}</a></div>`;
  } else if (past) {
    content = history?.points.length ? chart(history.points, history)
      : `<div class="chart-empty">${icon('pulse')}<h3>${t('No history samples yet')}</h3><p>${t('Samples will appear at your selected recording interval.')}</p></div>`;
  } else {
    content = points.length > 1 ? chart(points)
      : `<div class="chart-empty">${icon('pulse')}<h3>${t('Collecting first samples')}</h3><p>${t('The live traffic chart will appear in a few seconds.')}</p></div>`;
  }
  return `<section class="panel traffic-panel">
    <header class="panel-head">
      <div><h2>${past ? t('Traffic history') : t('Live traffic')}</h2><p>${t('Combined traffic from all clients')}</p></div>
      <div class="chart-controls">
        ${past && settings.historyEnabled ? `<select id="chart-period" aria-label="${esc(t('Period'))}">${periods.map(value => `<option value="${value}" ${value === hours ? 'selected' : ''}>${value < 48 ? amount(value, 'hour') : amount(value / 24, 'day')}</option>`).join('')}</select>` : ''}
        <div class="segmented" role="group" aria-label="${esc(t('Chart source'))}">${choice('live', t('Live'))}${choice('history', t('History'))}</div>
      </div>
    </header>
    ${content}
    <footer class="chart-legend">
      <span><i class="key rx"></i>${t('Received (RX)')}</span><span><i class="key tx"></i>${t('Sent (TX)')}</span>
      <span id="chart-reading" data-text="${esc(text)}">${esc(text)}</span>
    </footer>
  </section>`;
}
function resource(label: string, share: number | undefined, note: string): string {
  return `<div class="resource"><div><span>${label}</span><strong>${share === undefined ? '—' : share.toLocaleString(locale(), { style: 'percent', maximumFractionDigits: 1 })}</strong></div>
    <progress max="1" value="${share ?? 0}" aria-label="${esc(label)}"></progress><small>${note}</small></div>`;
}
function healthPanel(): string {
  const { interfaceUp, server, resources: r } = store.state;
  return `<section class="panel health-panel">
    <header class="panel-head"><h2>${t('Server health')}</h2><span class="badge ${interfaceUp ? 'green' : 'amber'}">${interfaceUp ? t('Running') : t('Needs attention')}</span></header>
    <div class="server-identity"><span class="symbol">${icon('server')}</span><div><strong>${esc(server.name)}</strong><small>${esc(server.interface)} · ${esc(server.address)}</small></div></div>
    ${resource(t('CPU'), isDemo() ? undefined : r.hostCPU / 100, isDemo() ? t('Measured on the Linux server') : t('Server-wide usage'))}
    ${resource(t('System memory'), r.hostMemoryTotal ? r.hostMemoryUsed / r.hostMemoryTotal : undefined, r.hostMemoryTotal ? `${bytes(r.hostMemoryUsed)} / ${bytes(r.hostMemoryTotal)}` : t('Measured on the Linux server'))}
    <dl><div><dt>${t('Application data')}</dt><dd>${bytes(r.controlBytes + r.telemetryBytes)}</dd></div>
      <div><dt>${t('Interface')}</dt><dd class="mono">${esc(server.interface)} : ${server.port}</dd></div></dl>
  </section>`;
}
function render(): string {
  const { peers, resources, settings, events } = store.state;
  const sum = (value: (peer: typeof peers[number]) => number) => peers.reduce((total, peer) => total + value(peer), 0);
  const rx = sum(p => p.rxRate), tx = sum(p => p.txRate);
  const active = peers.filter(peer => peer.status === 'active').length;
  return `${pageHead(t('Your network, at a glance.'), t('Connections, traffic, and server health. All in one place.'), button('diagnostics', t('Diagnostics')) + button('add-client', t('Add client'), 'plus', 'primary'))}
    ${warnings()}
    <div class="stats">
      ${stat('devices', t('Active clients'), `${active} / ${peers.length}`, t('Handshake within 3 minutes'))}
      ${stat('pulse', t('Current traffic'), rate(rx + tx), `<span class="rx">↓ ${rate(rx)}</span> <span class="tx">↑ ${rate(tx)}</span>`)}
      ${stat('down', t('Transferred data'), bytes(sum(p => p.rxBytes + p.txBytes)), t('Current WireGuard counters'))}
      ${stat('leaf', t('Application memory'), bytes(resources.appMemory), settings.historyEnabled ? t('History recording on') : t('Persistent traffic recording off'))}
    </div>
    <div class="columns">
      <div>
        ${trafficPanel()}
        <section class="panel clients">
          <header class="panel-head"><div><h2>${t('Clients')} <span class="count">${peers.length}</span></h2><p>${t('Devices on your network and their status')}</p></div><a class="text-btn" href="#peers">${t('View all')}</a></header>
          ${peers.length ? clientTable(peers.slice(0, 5)) : empty('devices', t('Create your first connection'), t('Add a client, download its configuration, and connect.'), button('add-client', t('Add client'), 'plus', 'primary'))}
          <p class="panel-note">${icon('info')}${t('Activity is estimated from the latest handshake.')}</p>
        </section>
      </div>
      <aside>
        ${healthPanel()}
        <section class="panel">
          <header class="panel-head"><h2>${t('Recent activity')}</h2><a class="text-btn" href="#activity">${t('View all')}</a></header>
          ${eventList(events.slice(-3).reverse(), event => ago(event.time))}
        </section>
      </aside>
    </div>`;
}

page('overview', {
  render,
  ready: () => {
    drawReading();
    if (mode === 'history' && history && Date.now() - history.to > 60_000) {
      history.to = Date.now();
      void loadHistory().catch(() => {});
    }
  },
  leave: () => { mode = 'live'; history = undefined; },
});
on('click', '[data-action=chart]', async el => {
  mode = el.dataset.mode === 'history' ? 'history' : 'live';
  if (mode === 'history' && store.state.settings.historyEnabled) await loadHistory();
  renderMain();
});
on('change', '#chart-period', async el => {
  hours = Number((el as HTMLSelectElement).value);
  await loadHistory();
  renderMain();
  document.querySelector<HTMLElement>('#chart-period')?.focus();
});
document.addEventListener('pointermove', trackPointer, { passive: true });
document.addEventListener('pointerdown', trackPointer, { passive: true });
