import { renderAuth, start } from './auth';
import './client-dialogs';
import { esc } from './format';
import { icon } from './icons';
import { initLanguage, t } from './i18n';
import { onLanguageChange } from './language';
import { renderMain } from './render';
import './reports';
import './security';
import { renderShell, updateChrome } from './shell';
import { store } from './store';
import { initTheme } from './theme';
import './views/activity';
import './views/clients';
import './views/overview';
import './views/settings';
import './views/storage';

function redraw(): void {
  if (!store.state) { renderAuth(); return; }
  renderShell();
  renderMain();
  updateChrome();
}

initTheme();
initLanguage();
onLanguageChange(redraw);
const loading = document.querySelector('.boot p');
if (loading) loading.textContent = t('Loading network console…');
start().catch(error => {
  document.querySelector('#app')!.innerHTML = `<div class="boot">${icon('info')}<h2>${t('Cannot connect to the console')}</h2><p>${esc(error instanceof Error ? error.message : '')}</p><button type="button" class="btn secondary">${t('Retry')}</button></div>`;
  document.querySelector('.boot button')!.addEventListener('click', () => location.reload());
});
