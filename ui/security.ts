import { api } from './api';
import { closeDialog, confirmDialog, openDialog, toolForm } from './dialog';
import { on } from './events';
import { ago, amount, esc } from './format';
import { copy, download, toast } from './feedback';
import { codeField, currentPassword, field, passwordField } from './forms';
import { icon } from './icons';
import { t } from './i18n';
import { refresh } from './live';
import { button } from './render';
import { isDemo, store } from './store';

type Info = { mfa: boolean; recovery: number; idle: number; sessions: { current: boolean; device: string; last: string }[] };
const security = <T>(body: Record<string, unknown>) => api<T>('/api/security', 'POST', body);
let info: Info;

async function sessionsDialog(): Promise<void> {
  info = await api<Info>('/api/security');
  openDialog(t('Sessions'), `<div class="stack">
    ${info.sessions.map(session => `<div class="session"><strong>${session.current ? t('This device') : t('Other device')} · ${ago(session.last)}</strong><small>${esc(session.device)}</small></div>`).join('')}
    ${button('revoke-sessions', t('Sign out other devices'))}
    ${isDemo() ? `<p>${t('Live mode only')}</p>` : `${button('idle-timeout', `${t('Idle timeout')} · ${amount(info.idle, 'minute')}`)}
      ${info.mfa ? `<p>${t('Recovery codes left: {count}', { count: info.recovery })}</p>` : ''}
      ${button('mfa', info.mfa ? t('Disable TOTP') : t('Enable TOTP'))}`}
  </div>`);
}
on('click', '[data-action=sessions]', sessionsDialog);
on('click', '[data-action=revoke-sessions]', async () => {
  await security({ action: 'revoke' });
  await sessionsDialog();
});
on('click', '[data-action=idle-timeout]', () => toolForm(t('Idle timeout'),
  field(t('Minutes (0 = off)'), 'idle', info.idle, '', 'type="number" min="0" max="720" required') + currentPassword(), async data => {
    await security({ action: 'idle', password: data.get('password'), idle: Number(data.get('idle')) });
    await sessionsDialog();
  }));
on('click', '[data-action=mfa]', () => {
  if (info.mfa) {
    toolForm(t('Disable TOTP'), currentPassword() + codeField(true), async data => {
      await security({ action: 'disable', ...Object.fromEntries(data) });
      store.session.mfa = false;
      await sessionsDialog();
    }, t('Disable TOTP'));
    return;
  }
  toolForm(t('Enable TOTP'), currentPassword(), async data => {
    const { secret, qr } = await security<{ secret: string; qr: string }>({ action: 'begin', password: data.get('password') });
    toolForm(t('Enable TOTP'), `<p class="lead">${t('Scan this QR code with your authenticator app, or enter the key.')}</p>
      <div class="qr-container"><img src="${esc(qr)}" alt="${esc(t('QR code'))}"/></div>
      <code id="otp-secret">${esc(secret)}</code>${codeField(false)}`, async fields => {
      const { recovery } = await security<{ recovery: string[] }>({ action: 'enable', code: fields.get('code') });
      store.session.mfa = true;
      recoveryDialog(recovery);
    }, t('Enable TOTP'), { closeAfter: 300_000 });
  });
});
function recoveryDialog(codes: string[]): void {
  const text = codes.join('\n');
  const dialog = openDialog(t('Recovery codes'), `<div class="stack">
    <p class="lead">${t('Save these codes now. Each one signs you in once if you lose your authenticator.')}</p>
    <pre id="recovery-codes">${esc(text)}</pre>
    <div class="split-buttons">${button('copy-codes', t('Copy'), 'copy')}${button('save-codes', t('Download as file'), 'down')}</div>
    ${button('close-dialog', t('Done'), undefined, 'primary')}
  </div>`);
  dialog.querySelector<HTMLElement>('[data-action=copy-codes]')?.addEventListener('click', () => void copy(text));
  dialog.querySelector<HTMLElement>('[data-action=save-codes]')?.addEventListener('click', () => download(new Blob([text + '\n']), 'wireguard-simple-recovery-codes.txt'));
}

/* Backup */
on('click', '[data-action=backup]', () => toolForm(t('Encrypted backup'), `<p class="lead">${t('VPN settings and client keys only')}</p>
  ${currentPassword()}
  ${passwordField(t('Backup passphrase'), 'passphrase', 'new-password', '', 'minlength="12" required')}
  ${passwordField(t('Repeat passphrase'), 'repeat', 'new-password')}`, async data => {
  if (data.get('passphrase') !== data.get('repeat')) throw new Error(t('Passphrases do not match'));
  const { archive } = await api<{ archive: string }>('/api/backup', 'POST', { passphrase: data.get('passphrase'), password: data.get('password') ?? '' });
  download(new Blob([archive]), `vpn-${new Date().toISOString().slice(0, 10)}.wgs`);
  closeDialog();
}, t('Encrypted backup')));
on('click', '[data-action=restore]', () => toolForm(t('Restore VPN'), `<p class="lead">${t('VPN settings and client keys only')}</p>
  ${currentPassword()}
  ${passwordField(t('Backup passphrase'), 'passphrase', 'off', '', 'minlength="12" required')}
  <label class="file-picker">${icon('upload')}<input type="file" name="file" accept=".wgs" aria-label="${esc(t('Encrypted backup'))}" required/></label>`, async data => {
  const file = data.get('file') as File;
  if (file.size > 23 * 1024 ** 2) throw new Error(t('Invalid file'));
  const body = { passphrase: data.get('passphrase'), password: data.get('password') ?? '', archive: await file.text() };
  const { count } = await api<{ count: number }>('/api/restore', 'POST', body);
  confirmDialog(t('Restore VPN'), `${t('Replace current clients and keys?')} (${count})`, t('Restore VPN'), async () => {
    await api('/api/restore', 'POST', { ...body, confirm: true });
    closeDialog();
    await refresh(true);
    toast(t('Restored'));
  });
}, t('Review')));

// Real input keeps a session with an idle timeout alive; polling does not.
let touched = 0;
for (const type of ['pointerdown', 'keydown', 'wheel']) document.addEventListener(type, event => {
  if (!event.isTrusted || !store.session?.authenticated || Date.now() - touched < 15_000) return;
  touched = Date.now();
  void security({ action: 'touch' }).catch(() => {});
}, { passive: true });
