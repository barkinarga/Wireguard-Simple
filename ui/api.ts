import { serverMessage, t } from './i18n';
import { store } from './store';

let expired = (): void => {};
export function onSessionExpired(fn: () => void): void { expired = fn; }

async function request(path: string, method = 'GET', body?: unknown): Promise<Response> {
  const session = store.session;
  const response = await fetch(path, {
    method,
    credentials: 'same-origin',
    headers: {
      ...(body !== undefined ? { 'Content-Type': 'application/json' } : {}),
      ...(session?.csrf ? { 'X-CSRF-Token': session.csrf } : {}),
    },
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  if (response.ok) return response;
  const failure = await response.json().catch(() => ({ error: `${t('Request failed')} (${response.status})` })) as { error?: string };
  if (response.status === 401 && session?.authenticated && session === store.session) expired();
  throw new Error(serverMessage(failure.error));
}
export async function api<T = unknown>(path: string, method?: string, body?: unknown): Promise<T> {
  return await (await request(path, method, body)).json() as T;
}
export async function apiFile(path: string): Promise<{ blob: Blob; name: string }> {
  const response = await request(path);
  const name = /filename="([^"]+)"/.exec(response.headers.get('Content-Disposition') ?? '')?.[1];
  return { blob: await response.blob(), name: name ?? 'wireguard.conf' };
}
