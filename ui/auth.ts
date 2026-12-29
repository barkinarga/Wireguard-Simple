import { api, onSessionExpired } from './api';
import { closeDialog } from './dialog';
import { esc } from './format';
import { on, onSubmit } from './events';
import { toast } from './feedback';
import { codeField, field, passwordField } from './forms';
import { icon } from './icons';
import { t } from './i18n';
import { languageControl } from './language';
import { refresh, startPolling, stopPolling } from './live';
import { leavePages } from './render';
import { openRequestedView, renderShell } from './shell';
import { store } from './store';
import type { Session } from './types';

export async function start(): Promise<void> {
  store.session = await api<Session>('/api/session');
  if (!store.session.authenticated) { renderAuth(); return; }
  openRequestedView();
  renderShell();
  await refresh(true);
  startPolling();
}
export function signedOut(): void {
  stopPolling();
  closeDialog();
  leavePages();
  store.session = { ...store.session, authenticated: false, csrf: '' };
  store.state = undefined!;
  renderAuth();
}
export function renderAuth(): void {
  const setup = store.session.setupRequired;
  document.title = 'WireGuard Simple';
  document.querySelector('#app')!.innerHTML = `<div class="auth-page">
    <aside class="auth-story">
      <div class="brand"><img src="/favicon.svg" alt=""/>wireguard simple</div>
      <div>
        <h1>WireGuard Simple</h1>
        <p>${t('WireGuard management, live visibility, and optional recording. One lightweight application.')}</p>
        <ul><li>${icon('shield')}${t('Independent keys')}</li><li>${icon('pulse')}${t('Live monitoring')}</li><li>${icon('leaf')}${t('Bounded resource use')}</li></ul>
      </div>
      <small>${t('WireGuard Simple · Independent VPN management')}</small>
    </aside>
    <section class="auth-main">
      ${languageControl()}
      <form id="auth-form" class="stack">
        <div><h2>${setup ? t('Set up your console.') : t('Welcome back.')}</h2>
        <p>${setup ? t("Create the first administrator account with the server's private setup token.") : t('Sign in to manage your network.')}</p></div>
        ${setup ? passwordField(t('Setup token'), 'token', 'off', t('In the setup-token file in the server data directory.')) : ''}
        ${field(t('Username'), 'username', '', '', 'autocomplete="username" autocapitalize="off" spellcheck="false" maxlength="40" required')}
        ${setup
          ? passwordField(t('Password'), 'password', 'new-password', t('Use at least 12 characters.'), 'minlength="12" required')
            + passwordField(t('Repeat password'), 'repeat', 'new-password')
          : passwordField(t('Password'), 'password', 'current-password')}
        ${!setup && store.session.mfa ? codeField(true) : ''}
        <button type="submit" class="btn primary">${setup ? t('Create administrator account') : t('Sign in')}</button>
        <small class="with-icon">${icon('shield')}${esc(t('Access is restricted to your administrator account.'))}</small>
      </form>
    </section>
  </div>`;
}

onSubmit('#auth-form', async data => {
  const { repeat, ...account } = Object.fromEntries(data);
  if (repeat !== undefined && repeat !== account.password) throw new Error(t('Passwords do not match'));
  await api(store.session.setupRequired ? '/api/setup' : '/api/login', 'POST', account);
  await start();
});
on('click', '[data-action=sign-out]', async () => {
  await api('/api/logout', 'POST');
  signedOut();
});
onSubmit('#password-form', async data => {
  await api('/api/password', 'POST', { current: data.get('current'), password: data.get('password') });
  signedOut();
  toast(t('Password changed. Sign in again.'));
});
// Another administrator may have changed two-step sign-in in the meantime.
onSessionExpired(() => {
  signedOut();
  const shown = store.session;
  void api<Session>('/api/session').then(session => {
    if (shown !== store.session || session.authenticated || session.mfa === shown.mfa) return;
    store.session = session;
    renderAuth();
  }).catch(() => {});
});
