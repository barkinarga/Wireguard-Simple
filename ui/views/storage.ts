import { api } from '../api';
import { closeDialog, confirmDialog, openDialog } from '../dialog';
import { on, onSubmit } from '../events';
import { bytes, esc } from '../format';
import { copy, toast } from '../feedback';
import { field, toggle } from '../forms';
import { icon } from '../icons';
import { t } from '../i18n';
import { refresh } from '../live';
import { button, page, pageHead } from '../render';
import { isDemo, store } from '../store';
import type { Settings } from '../types';

function monitoringPanel(settings: Settings): string {
  return `<section class="panel">
    <header class="panel-head"><div><h2>${t('Monitoring preferences')}</h2><p>${t('Choose what to store for network traffic and events.')}</p></div></header>
    <div class="toggle-row"><span><strong>${t('Live monitoring')}</strong><small>${t('Recent samples stay in RAM. No persistent traffic data is written.')}</small></span><span class="badge green">${t('Always on')}</span></div>
    ${toggle('standardEnabled', settings.standardEnabled, t('Standard logging'), t('Save source IP changes and estimated connection times with traffic and admin history.'))}
    ${toggle('historyEnabled', settings.historyEnabled, t('Traffic history'), t('Record traffic totals at intervals.'), t('OPTIONAL'))}
    ${toggle('auditEnabled', settings.auditEnabled, t('Administrative history'), t('Store client actions, login attempts, and setting changes on disk.'))}
    ${toggle('metricsEnabled', settings.metricsEnabled, t('Prometheus metrics'), t('Enable token-protected /metrics. No separate monitoring service is installed.'))}
  </section>`;
}
function retentionPanel(settings: Settings): string {
  const interval = (seconds: number) => seconds < 60 ? t('{count} seconds', { count: seconds }) : t('{count} minutes', { count: seconds / 60 });
  return `<section class="panel">
    <header class="panel-head"><div><h2>${t('Retention limits')}</h2><p>${t('This budget applies when persistent recording is enabled.')}</p></div></header>
    <div class="form-grid">
      ${field(`${t('Retention period')} (${t('days')})`, 'retentionDays', settings.retentionDays, t('1–30 days; older records are removed.'), 'type="number" min="1" max="30" required')}
      ${field(`${t('Total history budget')} (MB)`, 'budgetMB', settings.budgetMB, t('Includes the history database and transaction journal.'), 'type="number" min="16" max="512" required')}
      <label>${t('Sampling interval')}<select name="sampleSeconds">${[30, 60, 120, 300, 600, 3600].map(value => `<option value="${value}" ${settings.sampleSeconds === value ? 'selected' : ''}>${interval(value)}</option>`).join('')}</select><small>${t('Less frequent sampling means fewer disk writes.')}</small></label>
    </div>
    <p class="panel-note">${icon('shield')}${t('History recording pauses below 64 MB free space. Existing VPN connections continue.')}</p>
    <footer class="panel-actions"><span>${t('Changes take effect when saved.')}</span><button class="btn primary" type="submit">${t('Save preferences')}</button></footer>
  </section>`;
}
function metricsPanel(): string {
  return `<section class="panel">
    <header class="panel-head"><div><h2>${t('Metrics access')}</h2><p>${t('Create a separate, read-only access token for Prometheus.')}</p></div><code>/metrics</code></header>
    <footer class="panel-actions"><span>${t('Add the Bearer token to your monitoring system. It can only read metrics.')}</span>${button('metrics-token', t('Create / rotate access token'))}</footer>
  </section>`;
}
function summary(): string {
  const { settings, resources: r, historyPaused } = store.state;
  const status = historyPaused ? t('Recording paused') : settings.historyEnabled || settings.auditEnabled ? t('Selected recording enabled') : t('Persistent recording off');
  return `<section class="panel card">
    <h2>${t('STORAGE SUMMARY')}</h2>
    <p class="figure">${bytes(r.telemetryBytes)} <small>/ ${settings.budgetMB} MB</small></p>
    <progress value="${r.telemetryBytes}" max="${settings.budgetMB * 1024 ** 2}" aria-label="${esc(t('History storage budget usage'))}"></progress>
    <p><i class="dot ${historyPaused ? 'amber' : 'green'}"></i> ${status}</p>
    <dl>
      <div><dt>${t('Configuration data')}</dt><dd>${bytes(r.controlBytes)}</dd></div>
      <div><dt>${t('History + journal files')}</dt><dd>${bytes(r.telemetryBytes)}</dd></div>
      <div><dt>${t('Free disk space')}</dt><dd>${isDemo() ? '—' : bytes(r.diskFree)}</dd></div>
    </dl>
    <p>${t('Configuration is separate from history. Disabling recording keeps existing records until expiry or cleanup.')}</p>
  </section>
  <section class="panel card">
    <h2>${t('Clear history')}</h2>
    <p>${t('Removes traffic and persistent event records. Clients and server settings are kept.')}</p>
    ${button('clear-history', t('Clear persistent history'), 'trash', 'danger-outline')}
  </section>`;
}
// Standard logging includes traffic and administrative history.
function syncLogging(): void {
  const input = (name: string) => document.querySelector<HTMLInputElement>(`#storage-form [name=${name}]`)!;
  const standard = input('standardEnabled').checked;
  for (const included of [input('historyEnabled'), input('auditEnabled')]) {
    if (standard && !included.disabled) included.dataset.own = String(included.checked);
    if (standard) included.checked = true;
    else if (included.disabled) included.checked = included.dataset.own === 'true';
    included.disabled = standard;
  }
}

page('storage', {
  render: () => `${pageHead(t('Storage & monitoring'), t('More visibility when you need it. You set the limits.'))}
    <div class="columns">
      <div>
        <form id="storage-form">${monitoringPanel(store.state.settings)}${retentionPanel(store.state.settings)}</form>
        ${store.state.settings.metricsEnabled ? metricsPanel() : ''}
      </div>
      <aside>${summary()}</aside>
    </div>`,
  ready: () => {
    syncLogging();
    document.querySelector('#storage-form')!.addEventListener('restored', syncLogging);
  },
});
on('change', '#storage-form [name=standardEnabled]', syncLogging);
onSubmit('#storage-form', async data => {
  const standardEnabled = data.has('standardEnabled');
  await api('/api/settings', 'PUT', {
    standardEnabled,
    historyEnabled: standardEnabled || data.has('historyEnabled'),
    auditEnabled: standardEnabled || data.has('auditEnabled'),
    metricsEnabled: data.has('metricsEnabled'),
    retentionDays: Number(data.get('retentionDays')),
    budgetMB: Number(data.get('budgetMB')),
    sampleSeconds: Number(data.get('sampleSeconds')),
  });
  await refresh(true);
  toast(t('Monitoring preferences saved'));
});
on('click', '[data-action=clear-history]', () => confirmDialog(t('Clear persistent history?'), t('Traffic and persistent administrative records will be deleted. Clients and settings are kept.'), t('Clear history'), async () => {
  await api('/api/history', 'DELETE');
  closeDialog();
  await refresh(true);
  toast(t('Persistent history cleared'));
}));
on('click', '[data-action=metrics-token]', async () => {
  const { token } = await api<{ token: string }>('/api/metrics-token', 'POST');
  const dialog = openDialog(t('Metrics access token'), `<div class="stack">
    <p class="lead">${t('Shown only once. Creating a new token invalidates the previous token.')}</p>
    <code>${esc(token)}</code>
    <p class="with-icon">${icon('lock')}${t('Read-only metrics access. Cannot perform management actions.')}</p>
    ${button('copy-token', t('Copy token'), 'copy', 'primary')}
  </div>`, { hideWithTab: true });
  dialog.querySelector('[data-action=copy-token]')?.addEventListener('click', () => void copy(token));
});
