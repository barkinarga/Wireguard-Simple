import { t } from './i18n';
import { esc } from './format';
import { icon } from './icons';
import { on } from './events';
import { isDemo } from './store';

export function field(label: string, name: string, value: string | number = '', help = '', attributes = ''): string {
  return `<label>${esc(label)}<input name="${name}" value="${esc(value)}" ${attributes}/>${help ? `<small>${esc(help)}</small>` : ''}</label>`;
}
let fields = 0;
export function passwordField(label: string, name: string, autocomplete: string, help = '', attributes = 'required'): string {
  // A dialog can repeat a field of the page behind it.
  const id = `password-${++fields}`;
  return `<div class="field">
    <label for="${id}">${esc(label)}</label>
    <span class="password-input">
      <input id="${id}" name="${name}" type="password" autocomplete="${autocomplete}" maxlength="512" ${attributes}/>
      <button type="button" class="icon-btn" data-action="show-password" aria-label="${esc(t('Show password'))}" aria-pressed="false" ${attributes.includes('disabled') ? 'disabled' : ''}>${icon('eye')}</button>
    </span>
    ${help ? `<small>${esc(help)}</small>` : ''}
  </div>`;
}
// Sensitive actions ask for the password again; the demo has none.
export function currentPassword(): string {
  return isDemo() ? '' : passwordField(t('Current password'), 'password', 'current-password');
}
export function codeField(recovery: boolean): string {
  return recovery
    ? field(t('Verification or recovery code'), 'code', '', '', 'autocomplete="one-time-code" autocapitalize="off" spellcheck="false" maxlength="16" required')
    : field(t('Verification code'), 'code', '', '', 'autocomplete="one-time-code" inputmode="numeric" pattern="[0-9]{6}" required');
}
export function toggle(name: string, checked: boolean, label: string, text: string, tag = ''): string {
  return `<label class="toggle-row">
    <span><strong>${label}${tag ? ` <span class="tag">${tag}</span>` : ''}</strong><small>${text}</small></span>
    <span class="switch"><input type="checkbox" name="${name}" ${checked ? 'checked' : ''}/><i></i></span>
  </label>`;
}

on('click', '[data-action=show-password]', button => {
  const input = button.parentElement!.querySelector('input')!;
  const show = input.type === 'password';
  input.type = show ? 'text' : 'password';
  button.setAttribute('aria-pressed', String(show));
  button.innerHTML = icon(show ? 'hide' : 'eye');
});
