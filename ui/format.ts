import { language, locale, t } from './i18n';

export function esc(value: unknown): string {
  return String(value ?? '').replace(/[&<>"']/g, c => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' })[c]!);
}
// Keeps "1.5 GB" in this order inside right-to-left text.
function quantity(value: number, unit: string, maximumFractionDigits = 1): string {
  return `${language() === 'ar' ? '\u200e' : ''}${value.toLocaleString(locale(), { maximumFractionDigits })} ${unit}`;
}
export function bytes(value: number): string {
  const amount = Number.isFinite(value) ? Math.max(0, value) : 0;
  const unit = Math.min(4, Math.floor(Math.log2(amount || 1) / 10));
  return quantity(amount / 1024 ** unit, ['B', 'KB', 'MB', 'GB', 'TB'][unit]);
}
// Traffic is measured in bytes per second and shown in bits per second.
export function rate(value: number): string {
  return value < 125000 ? quantity(value * 8 / 1000, 'Kbps') : quantity(value * 8 / 1e6, 'Mbps', 2);
}
export function ago(value: string | null): string {
  if (!value) return t('Not yet');
  const seconds = Math.max(0, (Date.now() - Date.parse(value)) / 1000);
  const [count, unit] = seconds < 60 ? [seconds, 'second'] as const
    : seconds < 3600 ? [seconds / 60, 'minute'] as const
    : seconds < 86400 ? [seconds / 3600, 'hour'] as const
    : [seconds / 86400, 'day'] as const;
  return new Intl.RelativeTimeFormat(locale(), { numeric: 'always', style: 'short' }).format(-Math.floor(count), unit);
}
export function time(value: string | number, seconds = false): string {
  return new Date(value).toLocaleTimeString(locale(), { hour: '2-digit', minute: '2-digit', ...(seconds ? { second: '2-digit' } : {}) });
}
export function date(value: string | number): string {
  return new Date(value).toLocaleDateString(locale(), { day: 'numeric', month: 'short' });
}
export function dateTime(value: string): string { return new Date(value).toLocaleString(locale()); }
export function amount(count: number, unit: 'minute' | 'hour' | 'day'): string {
  return new Intl.NumberFormat(locale(), { style: 'unit', unit, unitDisplay: 'long' }).format(count);
}
