import { api, apiFile } from './api';
import { clientAddressIssue, clientAddressPreview, normalizeClientAddress } from './client-address';
import { cancelButton, closeDialog, confirmDialog, openDialog, toolForm } from './dialog';
import { on, onSubmit } from './events';
import { ago, bytes, dateTime, esc } from './format';
import { download, toast } from './feedback';
import { field, passwordField } from './forms';
import { icon } from './icons';
import { t } from './i18n';
import { refresh } from './live';
import { button, renderMain } from './render';
import { findPeer, store } from './store';
import type { Peer, PeerOptions } from './types';
import { selected, statusBadge } from './views/clients';

const gigabyte = 1024 ** 3;
const numeric = ['port', 'mtu', 'persistentKeepalive', 'listenPort', 'fwMark'];
const localTime = (value: number) => new Date(value - new Date(value).getTimezoneOffset() * 60000).toISOString();
const text = (data: FormData, name: string) => String(data.get(name) ?? '').trim();
const isoTime = (data: FormData, name: string) => text(data, name) ? new Date(text(data, name)).toISOString() : null;
const quotaBytes = (data: FormData) => Math.round(Number(data.get('quota')) * gigabyte);

function groupField(value = ''): string {
  const groups = [...new Set(store.state.peers.map(peer => peer.group).filter(Boolean))].sort();
  return field(t('Group'), 'group', value, '', 'maxlength="64" list="client-groups" autocomplete="off"')
    + `<datalist id="client-groups">${groups.map(group => `<option value="${esc(group)}"></option>`).join('')}</datalist>`;
}
const quotaField = (value = 0) => field(t('Monthly quota (GB, 0 = off)'), 'quota', value, '', 'type="number" step="any" min="0" max="1048576" required');

async function change(operation: string, ids: string[], extra: Record<string, unknown> = {}): Promise<void> {
  await api('/api/clients', 'POST', { action: operation, ids, ...extra });
  selected.clear();
  closeDialog();
  await refresh(true);
}

/* New client */
function newClientDialog(): void {
  const { server, peers } = store.state;
  const preview = clientAddressPreview(server.address, peers);
  const optional = (label: string, name: string, placeholder: string, attributes = '') => field(label, name, '', '', `placeholder="${esc(placeholder)}" autocomplete="off" ${attributes}`);
  const number = (min: number, max: number) => `type="number" min="${min}" max="${max}"`;
  openDialog(t('New client'), `<form id="create-form">
    <div class="dialog-body">
      <p class="lead">${t('Name your device. We will generate its keys and allocate an available IP address.')}</p>
      <div class="form-grid">
        <div class="span">${field(t('Client name'), 'name', '', '', `placeholder="${esc(t('e.g. Work MacBook'))}" required maxlength="64" autocomplete="off" autofocus`)}</div>
        ${groupField()}
        ${quotaField()}
        <label>${t('Client VPN address')}<input name="address" value="${esc(preview.next)}" placeholder="${esc(t('Generate automatically'))}" autocomplete="off" spellcheck="false" aria-describedby="client-subnet address-feedback"/>
          <small id="client-subnet">${esc(t('VPN subnet: {subnet}', { subnet: preview.subnet || server.address }))}</small><small id="address-feedback" aria-live="polite"></small></label>
        ${field(t('Access expiry date'), 'expires', '', t('Leave empty for no time limit.'), `type="datetime-local" min="${localTime(Date.now() + 60000).slice(0, 16)}"`)}
      </div>
      <details>
        <summary>${t('Advanced settings')}</summary>
        <p>${t('Leave fields empty to use the defaults. Changes apply only to this client.')}</p>
        <div class="form-grid">
          <label>${t('DNS servers')}<select name="dnsMode"><option value="inherit">${t('Use server defaults')}</option><option value="custom">${t('Custom DNS')}</option><option value="device">${t('Keep device DNS')}</option></select><input name="dns" aria-label="${esc(t('Custom DNS'))}" disabled placeholder="${esc(server.dns || t('Comma-separated IP addresses.'))}" autocomplete="off"/></label>
          ${optional(t('Client Allowed IPs'), 'allowedIPs', server.allowedIPs)}
          ${optional('Endpoint', 'endpoint', server.endpoint || 'SERVER_IP')}
          ${optional(t('UDP port'), 'port', String(server.port), number(1, 65535))}
          ${optional('MTU', 'mtu', String(server.mtu), number(1280, 1500))}
          ${optional(t('Persistent keepalive (seconds)'), 'persistentKeepalive', '25', number(0, 65535))}
          ${optional(t('Client listen port'), 'listenPort', '0', number(0, 65535))}
          ${field('FwMark', 'fwMark', '', t('Linux policy routing. Leave empty unless required.'), `placeholder="0" ${number(0, 4294967295)}`)}
          ${passwordField(t('Client private key'), 'privateKey', 'new-password', '', `placeholder="${esc(t('Generate automatically'))}" spellcheck="false"`)}
          ${passwordField(t('Preshared key'), 'presharedKey', 'new-password', t('A unique key is generated automatically when left empty.'), `placeholder="${esc(t('Generate automatically'))}" spellcheck="false"`)}
        </div>
        <small>${t('0 disables keepalive. Listen port 0 is automatic. Routing settings do not enforce access restrictions.')}</small>
      </details>
    </div>
    <div class="dialog-actions">${cancelButton()}<button class="btn primary" type="submit">${icon('plus')}${t('Create client')}</button></div>
  </form>`, { size: 'form' });
  checkAddress();
}
// The server repeats this check when the client is saved.
function checkAddress(problem?: string): boolean {
  const input = document.querySelector<HTMLInputElement>('#create-form [name=address]')!;
  const issue = clientAddressIssue(store.state.server.address, store.state.peers, input.value);
  const error = problem ?? (issue && t(issue)) ?? '';
  input.setCustomValidity(error);
  input.setAttribute('aria-invalid', String(Boolean(error)));
  document.querySelector('#address-feedback')!.textContent = error || (input.value.trim()
    ? t('This address stays assigned to this client.')
    : t('Leave empty to assign an available address automatically.'));
  return !error;
}
on('click', '[data-action=add-client]', newClientDialog);
on('input', '#create-form [name=address]', () => checkAddress());
on('focusout', '#create-form [name=address]', el => {
  (el as HTMLInputElement).value = normalizeClientAddress((el as HTMLInputElement).value);
  checkAddress();
});
on('change', '#create-form [name=dnsMode]', el => {
  const input = document.querySelector<HTMLInputElement>('#create-form [name=dns]')!;
  input.disabled = (el as HTMLSelectElement).value !== 'custom';
  input.required = !input.disabled;
});
onSubmit('#create-form', async (data, form) => {
  // Another administrator may have used the address since the dialog was opened.
  await refresh(true);
  if (!form.isConnected) return;
  const address = form.elements.namedItem('address') as HTMLInputElement;
  if (!checkAddress()) { address.reportValidity(); return; }
  const options: Record<string, string | number> = {};
  for (const name of ['address', 'allowedIPs', 'endpoint', 'privateKey', 'presharedKey', ...numeric]) {
    const value = name === 'address' ? normalizeClientAddress(address.value) : text(data, name);
    if (value) options[name] = numeric.includes(name) ? Number(value) : value;
  }
  if (data.get('dnsMode') !== 'inherit') options.dns = data.get('dnsMode') === 'custom' ? text(data, 'dns') : '';
  let peer: Peer;
  try {
    peer = await api<Peer>('/api/peers', 'POST', { name: data.get('name'), group: data.get('group'), quota: quotaBytes(data), expiresAt: isoTime(data, 'expires'), options });
  } catch (error) {
    if (!(error instanceof Error) || error.message !== t('Client address is already in use')) throw error;
    checkAddress(error.message);
    address.focus();
    return;
  }
  closeDialog();
  await refresh(true);
  toast(t('Client created'));
  await qrDialog(peer.id).catch(error => { detailsDialog(peer.id); throw error; });
});

/* Details */
function detailsDialog(id = ''): void {
  const peer = findPeer(id);
  if (!peer) return;
  const own = `data-id="${esc(id)}"`;
  const { usage, quota } = peer;
  const row = (label: string, value: string, cls = '') => `<div><dt>${label}</dt><dd class="${cls}">${value}</dd></div>`;
  openDialog(peer.name, `<div class="detail-status">${statusBadge(peer)}<span class="mono">${esc(peer.address)}</span>${peer.group ? `<span class="tag">${esc(peer.group)}</span>` : ''}</div>
    ${peer.quotaPaused ? `<p class="notice amber">${icon('info')}${t('Monthly quota reached')}</p>` : ''}
    <dl>
      ${row(t('Last handshake'), ago(peer.lastHandshake))}
      ${row(t('Received / sent'), `${bytes(peer.rxBytes)} / ${bytes(peer.txBytes)}`)}
      ${store.state.settings.historyEnabled || quota ? row(t('Today'), bytes(usage.daily)) + row(t('Week'), bytes(usage.weekly)) + row(t('Month') + ' (UTC)', bytes(usage.monthly) + (quota ? ' / ' + bytes(quota) : '')) : ''}
      ${row('Endpoint', esc(peer.endpoint || t('Not known yet')), 'mono')}
      ${row(t('Access expiry'), peer.expiresAt ? dateTime(peer.expiresAt) : t('Unlimited'))}
    </dl>
    <h3 class="label">${t('CLIENT PUBLIC KEY')}</h3><code>${esc(peer.publicKey)}</code>
    ${peer.hasConfig ? '' : `<p class="lead">${t('This client was imported without its private key. QR codes and configurations cannot be generated.')}</p>`}
    <div class="split-buttons">
      ${button('client-qr', t('QR code'), 'qr', 'secondary', own + (peer.hasConfig ? '' : ' disabled'))}
      ${button('client-download', t('Configuration'), 'down', 'primary', own + (peer.hasConfig ? '' : ' disabled'))}
    </div>
    <div class="button-row">
      ${button('client-edit', t('Edit client'), undefined, 'secondary', own)}
      ${button('client-rotate', t('Rotate keys'), undefined, 'secondary', own)}
      ${store.state.settings.standardEnabled ? button('connection-report', t('Connection report'), undefined, 'secondary', own) : ''}
    </div>
    <div class="detail-access">
      <button type="button" class="text-btn" data-action="client-access" ${own}>${icon(peer.enabled ? 'pause' : 'play')}${peer.enabled ? t('Pause access') : t('Enable access')}</button>
      <button type="button" class="text-btn red" data-action="client-delete" ${own}>${icon('trash')}${t('Delete client')}</button>
    </div>`);
}
on('click', '[data-action=client-details]', el => detailsDialog(el.dataset.id));
on('click', '[data-action=client-access]', async el => {
  const peer = findPeer(el.dataset.id);
  if (!peer) return;
  await api(`/api/peers/${peer.id}`, 'PATCH', { enabled: !peer.enabled });
  closeDialog();
  await refresh(true);
  toast(peer.enabled ? t('Client access paused') : t('Client enabled'));
});
on('click', '[data-action=client-delete]', el => {
  const peer = findPeer(el.dataset.id);
  if (!peer) return;
  confirmDialog(t('Delete client?'), t('Delete VPN access and the stored key for {name} from this server.', { name: peer.name }), t('Delete client'), async () => {
    await api(`/api/peers/${peer.id}`, 'DELETE');
    closeDialog();
    await refresh(true);
    toast(t('Client deleted'));
  });
});
on('click', '[data-action=client-rotate]', el => {
  const id = el.dataset.id!;
  confirmDialog(t('Rotate keys'), t('The old configuration will stop working immediately.'), t('Rotate keys'), async () => {
    await change('rotate', [id]);
    detailsDialog(id);
  });
});
on('click', '[data-action=client-edit]', el => {
  const peer = findPeer(el.dataset.id);
  if (!peer) return;
  const options = peer.options ?? {};
  const range = (min: number, max: number) => `type="number" min="${min}" max="${max}"`;
  toolForm(t('Edit client'), `${field(t('Name'), 'name', peer.name, '', 'required maxlength="64"')}
    ${groupField(peer.group)}
    ${field(t('Access expiry'), 'expires', peer.expiresAt ? localTime(Date.parse(peer.expiresAt)).slice(0, 19) : '', t('Clear for unlimited access. Resume paused clients separately.'), 'type="datetime-local" step="1"')}
    ${quotaField(peer.quota / gigabyte)}
    ${peer.hasConfig ? `<details><summary>${t('Connection settings')}</summary><div class="stack">
      ${field('Endpoint', 'endpoint', options.endpoint)}
      ${field(t('UDP port'), 'port', options.port, '', range(1, 65535))}
      ${field(t('Client Allowed IPs'), 'allowedIPs', options.allowedIPs)}
      ${field('DNS', 'dns', options.dns)}
      ${field('MTU', 'mtu', options.mtu, '', range(1280, 1500))}
      ${field(t('Persistent keepalive (seconds)'), 'persistentKeepalive', options.persistentKeepalive, '', range(0, 65535))}
    </div></details>` : ''}`, async data => {
    const next: Record<string, unknown> = { ...options };
    if (peer.hasConfig) for (const name of ['endpoint', 'port', 'allowedIPs', 'dns', 'mtu', 'persistentKeepalive'] satisfies (keyof PeerOptions)[]) {
      const value = text(data, name);
      if (value) next[name] = numeric.includes(name) ? Number(value) : value;
      // An empty DNS value means "keep the device's DNS" and stays as it is.
      else if (name !== 'dns' || options.dns !== '') delete next[name];
    }
    await change('edit', [peer.id], { name: data.get('name'), group: data.get('group'), quota: quotaBytes(data), expiresAt: isoTime(data, 'expires'), options: peer.hasConfig ? next : null });
    toast(t('Saved'));
  });
});

/* Configuration */
async function qrDialog(id = ''): Promise<void> {
  const peer = findPeer(id);
  if (!peer) return;
  const session = store.session;
  const { blob } = await apiFile(`/api/peers/${id}/qr`);
  if (session !== store.session || document.hidden) return;
  const url = URL.createObjectURL(blob);
  openDialog(t('Connect your device'), `<p class="lead">${esc(t('Open WireGuard on {name} and scan the QR code.', { name: peer.name }))}</p>
    <div class="qr-container"><img src="${url}" alt="${esc(t('WireGuard configuration QR code for {name}', { name: peer.name }))}" width="360" height="360"/></div>
    <p class="with-icon">${icon('lock')}<span>${t('This QR code contains the device access key. Do not share it.')} ${t('Closes after 60 seconds')}.</span></p>
    <div class="dialog-actions">
      ${button('client-download', t('Download as file'), 'down', 'secondary', `data-id="${esc(id)}"`)}
      ${button('close-dialog', t('Done'), undefined, 'primary')}
    </div>`, { closeAfter: 60_000, hideWithTab: true, onClose: () => URL.revokeObjectURL(url) });
}
on('click', '[data-action=client-qr]', el => qrDialog(el.dataset.id));
on('click', '[data-action=client-download]', async el => {
  const { blob, name } = await apiFile(`/api/peers/${el.dataset.id}/config`);
  download(blob, name);
  toast(t('Configuration downloaded'));
});

/* Several clients */
const selection = () => store.state.peers.filter(peer => selected.has(peer.id));
function names(): string {
  const all = selection().map(peer => peer.name);
  return all.slice(0, 10).join(', ') + (all.length > 10 ? ` +${all.length - 10}` : '');
}
const operations = () => ({ pause: t('Pause access'), resume: t('Enable access'), delete: t('Delete client') });
on('click', '[data-action=selection]', () => {
  openDialog(`${t('Selected')} (${selected.size})`, `<div class="stack"><p class="lead">${esc(names())}</p>
    ${Object.entries(operations()).map(([operation, label]) => button('batch', label, undefined, operation === 'delete' ? 'danger-outline' : 'secondary', `data-operation="${operation}"`)).join('')}
    ${button('clear-selection', t('Clear selection'))}</div>`);
});
on('click', '[data-action=clear-selection]', () => {
  selected.clear();
  closeDialog();
  renderMain();
});
on('click', '[data-action=batch]', el => {
  const operation = el.dataset.operation as keyof ReturnType<typeof operations>;
  const label = operations()[operation], ids = selection().map(peer => peer.id);
  confirmDialog(label, names(), label, async () => {
    await change(operation, ids);
    toast(t('Saved'));
  });
});

/* Import */
on('click', '[data-action=import]', () => {
  openDialog(t('Import server configuration'), `<form id="import-form" class="stack">
    <p class="lead">${t('Review matching clients before import')}</p>
    <label class="file-picker">${icon('upload')}<span>${t('Choose a .conf file')}</span><input id="import-file" type="file" accept=".conf,.txt"/></label>
    <label>${t('Server configuration')}<textarea name="config" rows="9" spellcheck="false" placeholder="[Interface]&#10;PrivateKey = …&#10;Address = 10.64.0.1/24&#10;ListenPort = 51820" required></textarea></label>
    <label class="check"><input type="checkbox" required/><span>${t('Keep matching keys and access limits')}</span></label>
    <p class="with-icon">${icon('shield')}${t('Hooks and commands are rejected. Server files do not contain client private keys.')}</p>
    <div class="dialog-actions">${cancelButton()}<button class="btn primary" type="submit">${t('Review')}</button></div>
  </form>`, { size: 'wide' });
});
on('change', '#import-file', async el => {
  const file = (el as HTMLInputElement).files?.[0];
  if (!file) return;
  if (file.size > 256 * 1024) throw new Error(t('File must be at most 256 KB'));
  document.querySelector<HTMLTextAreaElement>('#import-form textarea')!.value = await file.text();
});
onSubmit('#import-form', async data => {
  const body = { config: data.get('config') };
  const preview = await api<{ Added: number; Matched: number; Retained: number }>('/api/import?preview=1', 'POST', body);
  confirmDialog(t('Import'), `${t('New')} ${preview.Added} · ${t('Matched')} ${preview.Matched} · ${t('Disabled')} ${preview.Retained}`, t('Import'), async () => {
    await api('/api/import', 'POST', body);
    closeDialog();
    await refresh(true);
    toast(t('Configuration imported'));
  });
});
