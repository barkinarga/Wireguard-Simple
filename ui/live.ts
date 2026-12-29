import { api } from './api';
import { dialogOpen } from './dialog';
import { toast } from './feedback';
import { serverMessage } from './i18n';
import { redrawMain, renderLive } from './render';
import { updateChrome } from './shell';
import { mergeSnapshot } from './snapshot';
import { store } from './store';
import type { SnapshotUpdate } from './types';

const notable = ['auth.password', 'auth.revoke', 'backup.export'];
let poll: ReturnType<typeof setInterval> | undefined;
let pending: Promise<void> | undefined;
let lastAlert = '';

// `force` waits for data that is newer than the call and always redraws.
export async function refresh(force = false): Promise<void> {
  if (pending) {
    if (!force) return;
    await pending.catch(() => {});
    return refresh(true);
  }
  if (!store.session?.authenticated || (document.hidden && !force)) return;
  pending = load(force);
  try { await pending; } finally { pending = undefined; }
}
async function load(force: boolean): Promise<void> {
  const session = store.session;
  try {
    const update = await api<SnapshotUpdate>('/api/snapshot?since=' + encodeURIComponent(store.state?.cursor ?? ''));
    if (session !== store.session || !session.authenticated) return;
    store.state = mergeSnapshot(store.state, update);
    store.failures = 0;
    announce();
    if (force) redrawMain();
    else if (!dialogOpen()) renderLive();
  } catch (error) {
    store.failures++;
    if (force) throw error;
  } finally {
    updateChrome();
  }
}
function announce(): void {
  const alert = store.state.events.filter(event => event.level !== 'info' || notable.includes(event.action)).at(-1);
  if (alert && lastAlert && alert.id !== lastAlert) toast(serverMessage(alert.detail), true);
  lastAlert = alert?.id ?? 'none';
}
export function startPolling(): void {
  stopPolling();
  poll = setInterval(() => { void refresh(); }, 3000);
}
export function stopPolling(): void {
  clearInterval(poll);
  lastAlert = '';
}
document.addEventListener('visibilitychange', () => { if (!document.hidden) void refresh(); });
