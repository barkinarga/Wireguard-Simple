import test from 'node:test';
import assert from 'node:assert/strict';
import { build } from 'esbuild';

async function load(entry) {
  const bundled = await build({ entryPoints: [entry], bundle: true, write: false, platform: 'node', format: 'esm' });
  return import('data:text/javascript;base64,' + Buffer.from(bundled.outputFiles[0].contents).toString('base64'));
}
const { mergeSnapshot } = await load('ui/snapshot.ts');
const { scale, segments, axis } = await load('ui/chart.ts');

const peer = (id, rxBytes = 0) => ({ id, name: id, rxBytes });
const full = {
  cursor: 'a', version: '1', peers: [peer('a'), peer('b'), peer('c')],
  points: [{ time: '2026-01-01T00:00:00Z' }], events: [{ id: '1' }],
};

test('updates replace changed clients and keep the rest', () => {
  const next = mergeSnapshot(full, {
    delta: true, cursor: 'b', version: '2', peers: [peer('b', 9)],
    points: [{ time: '2026-01-01T00:00:03Z' }], events: [{ id: '2' }],
  });
  assert.deepEqual(next.peers, [peer('a'), peer('b', 9), peer('c')]);
  assert.equal(next.points.length, 2);
  assert.deepEqual(next.events.map(e => e.id), ['1', '2']);
  assert.equal(next.version, '2');
  assert.equal(next.cursor, 'b');
});

test('updates add, remove and reorder clients', () => {
  const next = mergeSnapshot(full, { delta: true, cursor: 'b', peers: [peer('d')], order: ['c', 'd', 'a'], points: [], events: [] });
  assert.deepEqual(next.peers.map(p => p.id), ['c', 'd', 'a']);
});

test('a full snapshot replaces everything', () => {
  const next = { cursor: 'z', peers: [peer('x')], points: [], events: [] };
  assert.equal(mergeSnapshot(full, next), next);
  assert.equal(mergeSnapshot(undefined, next), next);
});

test('the live buffers stay bounded', () => {
  const many = n => Array.from({ length: n }, (_, i) => ({ id: String(i), time: String(i) }));
  const next = mergeSnapshot({ ...full, points: many(120), events: many(200) }, { delta: true, peers: [], points: many(5), events: many(5) });
  assert.equal(next.points.length, 120);
  assert.equal(next.events.length, 200);
  assert.equal(next.points.at(-1).time, '4');
});

const at = (seconds, rx = 1000) => ({ time: new Date(seconds * 1000).toISOString(), rx, tx: 0, active: 0 });

test('chart positions follow time, not the sample number', () => {
  const [line] = segments([at(0), at(10), at(40)], 'rx', { from: 0, to: 40_000, max: 1000, width: 400, height: 100 });
  assert.deepEqual(line.map(p => p.x), [0, 100, 400]);
  assert.deepEqual(line.map(p => p.y), [0, 0, 0]);
});

test('chart lines break where samples are missing', () => {
  const points = [at(0), at(30), at(60), at(3600), at(3630)];
  const parts = segments(points, 'rx', { from: 0, to: 3_630_000, max: 1000, width: 100, height: 100 });
  assert.deepEqual(parts.map(p => p.length), [3, 2]);
});

test('the traffic axis uses round steps above the highest sample', () => {
  // 1.65 Mbps and 0.9 Kbps, given in bytes per second.
  assert.deepEqual(scale(1.65e6 / 8).map(v => v * 8), [2e6, 1.5e6, 1e6, 5e5, 0]);
  assert.deepEqual(scale(900 / 8).map(v => v * 8), [1e4, 7500, 5000, 2500, 0]);
  assert.ok(scale(8.1e6 / 8)[0] * 8 >= 8.1e6);
});

test('time labels are spread evenly and show dates for longer periods', () => {
  assert.deepEqual(axis(0, 4 * 3600_000).map(l => l.at), [0, 3600_000, 7200_000, 10800_000, 14400_000]);
  assert.equal(axis(0, 4 * 3600_000)[0].date, false);
  assert.equal(axis(0, 7 * 86400_000)[0].date, true);
});
