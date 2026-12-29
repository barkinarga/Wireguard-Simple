import { on } from '../events';
import { date, esc, time } from '../format';
import { download, toast } from '../feedback';
import { icon } from '../icons';
import { serverMessage, t } from '../i18n';
import { button, empty, page, pageHead } from '../render';
import { store } from '../store';
import type { PanelEvent } from '../types';

export function eventList(events: PanelEvent[], details: (event: PanelEvent) => string, levels = false): string {
  if (!events.length) return empty('pulse', t('No activity yet'), t('Administrative actions will appear here.'));
  const level = { info: ['muted', t('Info')], warning: ['amber', t('Warning')], error: ['red', t('Error')] };
  return `<ul class="event-list">${events.map(event => `<li>
      <span class="symbol ${level[event.level][0]}">${icon(event.level !== 'info' ? 'info' : event.action.startsWith('peer') ? 'devices' : 'check')}</span>
      <div><strong>${esc(serverMessage(event.detail))}</strong><small>${details(event)}</small></div>
      ${levels ? `<span class="badge ${level[event.level][0]}">${level[event.level][1]}</span>` : ''}
    </li>`).join('')}</ul>`;
}

page('activity', {
  render: () => {
    const { events, settings } = store.state;
    const details = (event: PanelEvent) => [`${date(event.time)} ${time(event.time, true)}`, esc(event.action), event.source ? `<bdi class="mono">${esc(event.source)}</bdi>` : ''].filter(Boolean).join(' · ');
    return `${pageHead(t('Activity'), t('Client actions, administrator logins, and system events.'),
        (settings.standardEnabled ? button('connection-report', t('Connection report')) : '') + button('export-events', t('Export activity'), 'down'))}
      <section class="panel">
        <header class="panel-head"><h2>${t('Administrative events')} <span class="count">${events.length}</span></h2></header>
        ${eventList([...events].reverse(), details, true)}
      </section>`;
  },
});
on('click', '[data-action=export-events]', () => {
  download(new Blob([JSON.stringify(store.state.events, null, 2)], { type: 'application/json' }), `wgs-activity-${new Date().toISOString().slice(0, 10)}.json`);
  toast(t('Visible activity exported'));
});
