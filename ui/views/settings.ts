import { api } from '../api';
import { cancelButton, closeDialog, confirmDialog, openDialog } from '../dialog';
import { on, onSubmit, submit } from '../events';
import { esc } from '../format';
import { action, copy, toast } from '../feedback';
import { field, passwordField } from '../forms';
import { icon } from '../icons';
import { duration, t } from '../i18n';
import { refresh } from '../live';
import { button, page, pageHead } from '../render';
import { onlyIPv4 } from '../routes';
import { isDemo, store } from '../store';
import { themeControl } from '../theme';

type Policy = { mode: string; allowlist: string[] | null };
const releases = 'https://github.com/barkinarga/Wireguard-Simple/releases/latest';

function accessPanel(): string {
  return `<form id="access-form" class="panel">
    <header class="panel-head"><div><h2>${t('Panel access')}</h2><p>${t('Control who can reach the management panel. VPN clients are unaffected.')}</p></div></header>
    <div class="form-grid">
      <label>${t('Access mode')}<select name="mode"><option value="public">${t('Public access')}</option><option value="local">${t('This server only')}</option><option value="lan">${t('Private networks only')}</option></select>
        <small>${t('Private networks include VPN and LAN addresses; this is based on source IP, not location.')}</small></label>
      <label>${t('IP allowlist')}<textarea name="allowlist" rows="4" maxlength="4096" spellcheck="false" placeholder="203.0.113.10&#10;10.0.0.0/8"></textarea>
        <small>${t('Optional IPs or CIDRs, separated by commas or lines. This server is always allowed. Behind a trusted proxy, the address it reports is checked.')}</small></label>
    </div>
    ${location.protocol === 'https:' ? '' : `<p class="panel-note">${icon('info')}${t('HTTP is unencrypted. Use HTTPS on untrusted networks.')}</p>`}
    <footer class="panel-actions"><button class="btn primary" type="submit" disabled>${t('Save access')}</button></footer>
  </form>`;
}
function maintenancePanel(): string {
  return `<section class="panel">
    <header class="panel-head"><h2>${t('Security and maintenance')}</h2></header>
    <div class="button-row padded">
      ${button('sessions', t('Sessions') + ' · TOTP')}
      ${button('backup', t('Encrypted backup'))}
      ${button('restore', t('Restore VPN'))}
      ${button('diagnostics', t('Diagnostics'))}
      ${button('updates', t('Check for updates'))}
    </div>
    <div class="form-grid">${themeControl()}</div>
  </section>`;
}
function serverPanel(): string {
  const { server, interfaceUp } = store.state;
  // WireGuard cannot change these while the interface is running.
  const fixed = interfaceUp && !isDemo() ? 'readonly' : '';
  const maintenance = t('Changing the address/MTU of a running interface requires maintenance.');
  return `<form id="server-form" class="panel">
    <header class="panel-head"><div><h2>${t('WireGuard server')}</h2><p>${t('Configuration changes apply to the selected interface.')}</p></div><span class="badge muted mono">${esc(server.interface)}</span></header>
    <div class="form-grid">
      ${field(t('Server name'), 'name', server.name, '', 'required maxlength="64"')}
      ${field('Endpoint', 'endpoint', server.endpoint, t('The public IP address or domain clients connect to.'), 'placeholder="vpn.example.com" spellcheck="false"')}
      ${field(t('VPN address'), 'address', server.address, fixed ? maintenance : t('Example: 10.64.0.1/24'), `required spellcheck="false" ${fixed}`)}
      ${field(t('UDP port'), 'port', server.port, '', 'type="number" min="1" max="65535" required')}
      <div class="field">
        ${field(t('DNS servers'), 'dns', server.dns, t('Comma-separated IP addresses.'), 'spellcheck="false"')}
        ${button('server-dns', t('Use server DNS'))}
      </div>
      <div class="field">
        ${field(t('Client Allowed IPs'), 'allowedIPs', server.allowedIPs, t('Example: 0.0.0.0/0 or private subnets.'), 'required spellcheck="false"')}
        <div id="ipv6-warning" class="notice amber"><span>${t('IPv6 traffic can bypass this VPN.')} ${t('Add ::/0, save, then download the client configurations again.')}</span>${button('protect-ipv6', t('Add {route}', { route: '::/0' }))}</div>
      </div>
      ${field('MTU', 'mtu', server.mtu, maintenance, `type="number" min="1280" max="1500" required ${fixed}`)}
    </div>
    <footer class="panel-actions"><button class="btn primary" type="submit">${t('Apply server settings')}</button></footer>
  </form>`;
}
function passwordPanel(): string {
  const attributes = isDemo() ? 'disabled' : 'required';
  return `<form id="password-form" class="panel">
    <header class="panel-head"><div><h2>${t('Administrator password')}</h2><p>${isDemo() ? t('Available on a live Linux installation.') : t('Changing the password signs out all administrator sessions.')}</p></div></header>
    <div class="form-grid">
      ${passwordField(t('Current password'), 'current', 'current-password', '', attributes)}
      ${passwordField(t('New password'), 'password', 'new-password', t('At least 12 characters.'), `minlength="12" ${attributes}`)}
    </div>
    <footer class="panel-actions"><button class="btn secondary" type="submit" ${isDemo() ? 'disabled' : ''}>${t('Change password')}</button></footer>
  </form>`;
}
function serverCard(): string {
  const { server, interfaceUp, version, startedAt } = store.state;
  return `<section class="panel card">
    <h2>${t('An independent management layer')}</h2>
    <p>${t('Linux handles WireGuard traffic. Existing VPN connections stay up when the panel stops.')}</p>
    <dl>
      <div><dt>${t('Interface')}</dt><dd class="mono">${esc(server.interface)}</dd></div>
      <div><dt>${t('Status')}</dt><dd>${interfaceUp ? t('Running') : t('Not ready')}</dd></div>
      <div><dt>${t('Version')}</dt><dd>${esc(version)}</dd></div>
      <div><dt>${t('Uptime')}</dt><dd>${duration(startedAt)}</dd></div>
    </dl>
    <h3 class="label">${t('SERVER PUBLIC KEY')}</h3><code>${esc(server.publicKey)}</code>
    <button type="button" class="text-btn" data-action="copy-key">${icon('copy')}${t('Copy public key')}</button>
  </section>
  ${isDemo() ? '' : button('sign-out', t('Sign out'), 'logout')}`;
}
const serverField = (name: string) => document.querySelector<HTMLInputElement>(`#server-form [name=${name}]`)!;
function checkRoutes(): void { document.querySelector<HTMLElement>('#ipv6-warning')!.hidden = !onlyIPv4(serverField('allowedIPs').value); }

async function loadPolicy(): Promise<void> {
  const form = document.querySelector<HTMLFormElement>('#access-form')!;
  const policy = await api<Policy>('/api/panel-access');
  if (!form.isConnected) return;
  if (!form.dataset.touched) {
    (form.elements.namedItem('mode') as HTMLSelectElement).value = policy.mode;
    (form.elements.namedItem('allowlist') as HTMLTextAreaElement).value = (policy.allowlist ?? []).join('\n');
  }
  form.querySelector<HTMLButtonElement>('[type=submit]')!.disabled = false;
}

page('settings', {
  render: () => `${pageHead(t('Server settings'), t('Manage connection settings and administrator access.'))}
    <div class="columns">
      <div>
        ${accessPanel()}
        ${maintenancePanel()}
        ${serverPanel()}
        <section class="panel import-panel"><span class="symbol">${icon('upload')}</span><div><h2>${t('Have an existing WireGuard configuration?')}</h2><p>${t('Import interface and clients from a server .conf file. Executable hooks are rejected.')}</p></div>${button('import', t('Import'))}</section>
        ${passwordPanel()}
      </div>
      <aside>${serverCard()}</aside>
    </div>`,
  ready: () => {
    checkRoutes();
    document.querySelector('#server-form')!.addEventListener('restored', checkRoutes);
    void action(loadPolicy);
  },
});

on('input', '#access-form', form => { form.dataset.touched = 'true'; });
onSubmit('#access-form', async data => {
  const policy = { mode: data.get('mode'), allowlist: String(data.get('allowlist')).split(/[\s,]+/).filter(Boolean) };
  confirmDialog(t('Save panel access?'), t('Access changes may disconnect you. Keep SSH access available for recovery.'), t('Save access'), async () => {
    const { temporary } = await api<{ temporary?: boolean }>('/api/panel-access', 'PUT', policy);
    closeDialog();
    if (temporary) toast(t('Temporary access rule expires in 60 seconds'), true);
    else toast(t('Panel access saved'));
  });
});

on('input', '#server-form [name=allowedIPs]', checkRoutes);
on('click', '[data-action=protect-ipv6]', () => {
  serverField('allowedIPs').value += ', ::/0';
  checkRoutes();
  serverField('allowedIPs').focus();
});
on('click', '[data-action=server-dns]', async () => {
  const { dns } = await api<{ dns: string }>('/api/network-defaults');
  if (!dns) throw new Error(t('Server DNS could not be detected. Enter DNS addresses manually.'));
  if (serverField('dns')) serverField('dns').value = dns;
});
onSubmit('#server-form', async (data, form) => {
  const text = (name: string) => String(data.get(name)).trim();
  const { server } = store.state;
  const next = { ...server, name: text('name'), endpoint: text('endpoint'), address: text('address'), port: Number(data.get('port')), dns: text('dns'), allowedIPs: text('allowedIPs'), mtu: Number(data.get('mtu')) };
  const save = async () => {
    await api('/api/server', 'PUT', next);
    await refresh(true);
    toast(isDemo() ? t('Demo server settings updated') : t('Server settings applied'));
  };
  if (next.port === server.port) return save();
  confirmDialog(`${t('UDP port')}: ${server.port} → ${next.port}`, t('Check provider firewall and update existing clients. Continue?'), t('Apply server settings'), async () => {
    closeDialog();
    await submit(form, save);
  });
});
on('click', '[data-action=copy-key]', () => copy(store.state.server.publicKey));
on('click', '[data-action=updates]', async () => {
  const { available, version } = await api<{ available: boolean; version: string }>('/api/updates');
  openDialog(t('Check for updates'), `<p class="lead">${available ? `${esc(store.state.version)} → ${esc(version)}` : `${esc(store.state.version)} · ${t('Up to date')}`}</p>
    <div class="dialog-actions">${available ? `${cancelButton()}<a class="btn primary" target="_blank" rel="noopener noreferrer" href="${releases}">${t('New version')}</a>` : button('close-dialog', t('Done'), undefined, 'primary')}</div>`);
});
