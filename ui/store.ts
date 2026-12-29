import type { Session, Snapshot, View } from './types';

// Shared state. `state` is set while an administrator is signed in.
export const store = {
  session: undefined as unknown as Session,
  state: undefined as unknown as Snapshot,
  view: 'overview' as View,
  failures: 0,
};
export const isDemo = (): boolean => store.state.mode === 'demo';
export const findPeer = (id = '') => store.state.peers.find(peer => peer.id === id);
