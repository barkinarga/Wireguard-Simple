import { toast } from './feedback';
import { icon } from './icons';
import { language, languages, setLanguage, t } from './i18n';
import { on } from './events';

type Field = HTMLInputElement | HTMLSelectElement | HTMLTextAreaElement;

export function languageControl(): string {
  return `<label class="language-control">${icon('globe')}<span class="sr-only">${t('Language')}</span>
    <select id="language-picker">${languages.map(item => `<option value="${item.code}" lang="${item.code}" ${item.code === language() ? 'selected' : ''}>${item.name}</option>`).join('')}</select>
  </label>`;
}

// Unsaved input survives the redraw. Only the language code is stored.
export function onLanguageChange(redraw: () => void): void {
  on('change', '#language-picker', picker => {
    const forms = [...document.querySelectorAll<HTMLFormElement>('#app form[id]')].map(form => ({
      id: form.id,
      touched: form.dataset.touched,
      fields: [...form.querySelectorAll<Field>('[name]')].map(field => ({ name: field.name, value: field.value, checked: (field as HTMLInputElement).checked })),
    }));
    const top = window.scrollY;
    setLanguage((picker as HTMLSelectElement).value);
    redraw();
    for (const { id, touched, fields } of forms) {
      const form = document.getElementById(id) as HTMLFormElement | null;
      if (!form) continue;
      if (touched) form.dataset.touched = touched;
      for (const { name, value, checked } of fields) {
        const field = form.elements.namedItem(name) as Field | null;
        if (!field) continue;
        field.value = value;
        if (field.type === 'checkbox') (field as HTMLInputElement).checked = checked;
      }
      form.dispatchEvent(new Event('restored'));
    }
    window.scrollTo(0, top);
    document.querySelector<HTMLSelectElement>('#language-picker')?.focus({ preventScroll: true });
    toast(t('Language changed'));
  });
}
