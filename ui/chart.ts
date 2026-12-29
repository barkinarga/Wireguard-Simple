import { t } from './i18n';
import { esc, date, rate, time } from './format';
import type { Point } from './types';

type Series = 'rx' | 'tx';
type Box = { from: number; to: number; max: number; width: number; height: number };
const width = 760, height = 210;

// Five labels with a round step in bits per second, highest first.
export function scale(peak: number): number[] {
  const step = Math.max(peak * 8, 10_000) / 4;
  const power = 10 ** Math.floor(Math.log10(step));
  const round = [1, 2, 2.5, 5, 10].find(n => n * power >= step * .999)! * power;
  return [4, 3, 2, 1, 0].map(n => n * round / 8);
}
export function axis(from: number, to: number): { at: number; date: boolean }[] {
  return [0, 1, 2, 3, 4].map(i => ({ at: from + (to - from) * i / 4, date: to - from > 36 * 3600_000 }));
}
// Positions follow the clock. The line breaks where samples are missing.
export function segments(points: Point[], key: Series, box: Box): { x: number; y: number }[][] {
  const times = points.map(point => Date.parse(point.time));
  const gaps = times.slice(1).map((at, i) => at - times[i]).sort((a, b) => a - b);
  const limit = Math.max(90_000, 3 * (gaps[Math.floor(gaps.length / 2)] ?? 0));
  const parts: { x: number; y: number }[][] = [];
  points.forEach((point, i) => {
    if (!i || times[i] - times[i - 1] > limit) parts.push([]);
    parts.at(-1)!.push({
      x: (times[i] - box.from) / Math.max(1, box.to - box.from) * box.width,
      y: box.height - Math.min(1, point[key] / box.max) * box.height,
    });
  });
  return parts;
}

let shown: { points: Point[]; from: number; to: number } | undefined;
let pointed: number | undefined;

export function chart(points: Point[], span?: { from: number; to: number }): string {
  const from = span?.from ?? Date.parse(points[0].time), to = span?.to ?? Date.parse(points.at(-1)!.time);
  const steps = scale(Math.max(...points.flatMap(point => [point.rx, point.tx])));
  const box = { from, to, max: steps[0], width, height };
  const line = (key: Series) => segments(points, key, box);
  const path = (parts: ReturnType<typeof line>) => parts.map(part => {
    const [first, ...rest] = part.map(p => `${p.x.toFixed(1)},${p.y.toFixed(1)}`);
    // A single sample still gets a visible dot.
    return `M${first} ${rest.length ? rest.map(p => 'L' + p).join(' ') : 'h.1'}`;
  }).join(' ');
  const rx = line('rx');
  const area = rx.map(part => `M${part[0].x.toFixed(1)},${height} ${part.map(p => `L${p.x.toFixed(1)},${p.y.toFixed(1)}`).join(' ')} V${height} Z`).join(' ');
  shown = { points, from, to };
  return `<div class="chart">
    <div class="chart-y">${steps.map(value => `<span>${rate(value)}</span>`).join('')}</div>
    <div class="chart-plot">
      <svg viewBox="0 0 ${width} ${height}" preserveAspectRatio="none" role="img" aria-label="${esc(t('Received and sent traffic chart'))}">
        ${steps.map((_, i) => `<line class="grid" x1="0" x2="${width}" y1="${i * height / 4}" y2="${i * height / 4}"/>`).join('')}
        <path class="area" d="${area}"/>
        <path class="line rx" d="${path(rx)}"/>
        <path class="line tx" d="${path(line('tx'))}"/>
        <line class="pointer" x1="0" x2="0" y1="0" y2="${height}" visibility="hidden"/>
      </svg>
      <div class="chart-x">${axis(from, to).map(label => `<span>${label.date ? date(label.at) : time(label.at)}</span>`).join('')}</div>
    </div>
  </div>`;
}

// Shows the sample nearest to the pointer below the chart, also after a redraw.
export function drawReading(): void {
  const reading = document.querySelector<HTMLElement>('#chart-reading');
  const pointer = document.querySelector('.chart .pointer');
  if (!reading || !pointer || !shown) return;
  const at = pointed;
  const visible = at !== undefined && shown.points.length > 0;
  pointer.setAttribute('visibility', visible ? 'visible' : 'hidden');
  if (!visible) { reading.textContent = reading.dataset.text ?? ''; return; }
  const { points, from, to } = shown;
  const target = from + (to - from) * at;
  const distance = (point: Point) => Math.abs(Date.parse(point.time) - target);
  const nearest = points.reduce((best, point) => distance(point) < distance(best) ? point : best);
  const x = String((Date.parse(nearest.time) - from) / Math.max(1, to - from) * width);
  pointer.setAttribute('x1', x);
  pointer.setAttribute('x2', x);
  const long = to - from > 24 * 3600_000;
  reading.textContent = `${long ? date(nearest.time) + ' ' : ''}${time(nearest.time, !long)} · ↓ ${rate(nearest.rx)} · ↑ ${rate(nearest.tx)}`;
}
export function trackPointer(event: PointerEvent): void {
  const plot = event.target instanceof Element ? event.target.closest('.chart svg') : null;
  const box = plot?.getBoundingClientRect();
  const next = box ? Math.min(1, Math.max(0, (event.clientX - box.left) / box.width)) : undefined;
  if (next === pointed) return;
  pointed = next;
  drawReading();
}
