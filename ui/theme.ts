import { on } from './events';
import { t } from './i18n';

const key = 'wgs.theme';
const system = matchMedia('(prefers-color-scheme: dark)');
let theme = 'auto';

function apply(next: string): void {
  theme = next;
  const night = theme === 'dark' || (theme === 'auto' && system.matches);
  document.documentElement.classList.toggle('night', night);
  document.querySelector('meta[name=theme-color]')?.setAttribute('content', night ? '#101e1b' : '#f4f7f6');
}
export function initTheme(): void {
  let saved: string | null = null;
  try { saved = localStorage.getItem(key); } catch { /* Storage can be unavailable in private browsers. */ }
  apply(saved ?? 'auto');
  system.addEventListener('change', () => apply(theme));
}
export function themeControl(): string {
  const choices = [['auto', t('System')], ['light', t('Light')], ['dark', t('Dark')]];
  return `<label>${t('Theme')}<select id="theme">${choices.map(([value, label]) => `<option value="${value}" ${value === theme ? 'selected' : ''}>${label}</option>`).join('')}</select></label>`;
}
on('change', '#theme', el => {
  apply((el as HTMLSelectElement).value);
  try { localStorage.setItem(key, theme); } catch { /* The choice still applies to this page. */ }
});
