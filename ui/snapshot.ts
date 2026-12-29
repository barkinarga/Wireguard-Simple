import type { Snapshot, SnapshotUpdate } from './types';

const maxPoints = 120, maxEvents = 200;

export function mergeSnapshot(previous: Snapshot | undefined, update: SnapshotUpdate): Snapshot {
  if (!previous || !update.delta) return update;
  const peers = new Map(previous.peers.map(peer => [peer.id, peer]));
  for (const peer of update.peers) peers.set(peer.id, peer);
  const order = update.order ?? previous.peers.map(peer => peer.id);
  return {
    ...update,
    peers: order.flatMap(id => peers.get(id) ?? []),
    points: [...previous.points, ...update.points].slice(-maxPoints),
    events: [...previous.events, ...update.events].slice(-maxEvents),
  };
}
