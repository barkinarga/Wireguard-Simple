// Drives the embedded interface in a real browser against demo and live servers.
// Usage: npm run test:ui (set WGS_BROWSER to use a specific Chromium binary)
import { after, before, describe, test } from 'node:test';
import assert from 'node:assert/strict';
import { execFileSync, spawn } from 'node:child_process';
import { createHmac } from 'node:crypto';
import { mkdirSync, mkdtempSync, readFileSync, rmSync } from 'node:fs';
import { createServer } from 'node:net';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { chromium } from 'playwright-core';

const dir = mkdtempSync(join(tmpdir(), 'wgs-ui-'));
const binary = join(dir, 'wgsimple');
const phone = { viewport: { width: 390, height: 844 }, isMobile: true, hasTouch: true };
const servers = [];
let browser, demo;

async function freePort() {
  const probe = createServer().listen(0, '127.0.0.1');
  await new Promise(resolve => probe.once('listening', resolve));
  const { port } = probe.address();
  await new Promise(resolve => probe.close(resolve));
  return port;
}
async function startServer(mode = 'demo') {
  const port = await freePort();
  const origin = `http://127.0.0.1:${port}`;
  const data = join(dir, String(port));
  mkdirSync(join(data, 'wireguard'), { recursive: true });
  servers.push(spawn(binary, ['--mode', mode, '--listen', `127.0.0.1:${port}`, '--data-dir', join(data, 'data'), '--config-dir', join(data, 'wireguard')], { stdio: 'ignore' }));
  for (let i = 0; i < 100; i++) {
    if (await fetch(origin + '/healthz').then(r => r.ok, () => false)) return { origin, data: join(data, 'data') };
    await new Promise(resolve => setTimeout(resolve, 50));
  }
  throw new Error('server did not start');
}

before(async () => {
  execFileSync('go', ['build', '-o', binary, './cmd/wgsimple'], { stdio: 'inherit', env: { ...process.env, CGO_ENABLED: '0' } });
  [demo, browser] = await Promise.all([
    startServer(),
    chromium.launch(process.env.WGS_BROWSER ? { executablePath: process.env.WGS_BROWSER } : { channel: 'chrome' }),
  ]);
});
after(async () => {
  await browser?.close();
  for (const server of servers) server.kill();
  rmSync(dir, { recursive: true, force: true });
});

// Every page fails its test on a script error or a blocked resource.
async function open(t, hash = '', { origin = demo.origin, theme, language, wait = '.shell', expected = /^$/, ...options } = {}) {
  const context = await browser.newContext({ viewport: { width: 1280, height: 900 }, acceptDownloads: true, reducedMotion: 'reduce', ...options });
  await context.addInitScript(([theme, language]) => {
    if (theme) localStorage.setItem('wgs.theme', theme);
    if (language) localStorage.setItem('wgs.language', language);
  }, [theme, language]);
  context.setDefaultTimeout(10_000);
  const page = await context.newPage();
  const problems = [];
  page.on('pageerror', error => problems.push(error.message));
  page.on('console', message => { if (message.type() === 'error' && !expected.test(message.text())) problems.push(message.text()); });
  await page.goto(origin + '/' + hash);
  await page.locator(wait).waitFor();
  t.after(async () => { await context.close(); assert.deepEqual(problems, []); });
  return page;
}
const view = (page, name) => page.locator(`main[data-view="${name}"]`).waitFor();
const names = page => page.locator('.client-table .client-name strong').allTextContents();
async function addClients(page, list) {
  await page.evaluate(async list => {
    const { csrf } = await fetch('/api/session').then(r => r.json());
    for (const body of list) {
      const response = await fetch('/api/peers', { method: 'POST', headers: { 'Content-Type': 'application/json', 'X-CSRF-Token': csrf }, body: JSON.stringify(body) });
      if (!response.ok) throw new Error(await response.text());
    }
  }, list);
  await page.reload();
  await page.locator('.shell').waitFor();
}

// Text and icons must stand out from the surface that is really behind them.
function lowContrast() {
  const parse = value => { const n = value.match(/[\d.]+/g).map(Number); return { r: n[0], g: n[1], b: n[2], a: n[3] ?? 1 }; };
  const over = (top, under) => ({ r: top.r * top.a + under.r * (1 - top.a), g: top.g * top.a + under.g * (1 - top.a), b: top.b * top.a + under.b * (1 - top.a), a: 1 });
  const luminance = c => [c.r, c.g, c.b].map(v => (v /= 255) <= .04045 ? v / 12.92 : ((v + .055) / 1.055) ** 2.4).reduce((sum, v, i) => sum + v * [.2126, .7152, .0722][i], 0);
  const behind = el => {
    const layers = [];
    for (let e = el; e; e = e.parentElement) {
      const color = parse(getComputedStyle(e).backgroundColor);
      if (color.a) layers.push(color);
      if (color.a === 1) break;
    }
    return layers.reduceRight((under, top) => over(top, under), { r: 255, g: 255, b: 255, a: 1 });
  };
  const failures = [];
  const root = document.querySelector('dialog[open]') ?? document.body;
  for (const el of root.querySelectorAll('*')) {
    const icon = el.matches('svg.icon');
    const text = [...el.childNodes].some(n => n.nodeType === 3 && n.textContent.trim());
    if (!icon && !text || el.closest('svg') !== (icon ? el : null) || el.closest(':disabled, .sr-only, option, #toast') || !el.checkVisibility()) continue;
    const style = getComputedStyle(el), size = parseFloat(style.fontSize);
    const need = icon || size >= 24 || size >= 18.6 && Number(style.fontWeight) >= 600 ? 3 : 4.5;
    const under = behind(el), [a, b] = [luminance(over(parse(style.color), under)), luminance(under)].sort((x, y) => y - x);
    const ratio = (a + .05) / (b + .05);
    if (ratio < need) failures.push(`${ratio.toFixed(2)} ${icon ? 'icon' : el.textContent.trim().slice(0, 30)} (${el.className.baseVal ?? el.className} in ${el.parentElement.className})`);
  }
  return [...new Set(failures)];
}
// Nothing may be cut off at the sides, neither by the page nor by its panel.
function overflowing() {
  const width = document.documentElement.clientWidth, problems = [];
  if (document.documentElement.scrollWidth > width) problems.push('page scrolls sideways: ' + document.documentElement.scrollWidth);
  const root = document.querySelector('dialog[open]') ?? document.querySelector('.main-wrap, .auth-page');
  for (const el of root.querySelectorAll('button, a, input, select, textarea, h1, h2, h3, strong, .panel, .badge')) {
    if (!el.checkVisibility() || el.closest('.sr-only')) continue;
    const box = el.getBoundingClientRect(), panel = el.parentElement.closest('.panel, .stats')?.getBoundingClientRect();
    const [left, right] = [Math.max(0, panel?.left ?? 0), Math.min(width, panel?.right ?? width)];
    if (box.width && (box.left < left - 1 || box.right > right + 1)) problems.push(`${el.tagName} ${el.className} ${el.textContent.trim().slice(0, 30)}: ${Math.round(box.left)}–${Math.round(box.right)}`);
  }
  return problems;
}

describe('demo console', { concurrency: 6 }, () => {
  test('live view keeps updating after a client dialog is closed', async t => {
    const page = await open(t, '#peers');
    await page.locator('[data-action=client-details]').first().click();
    await page.locator('dialog [data-action=close-dialog]').first().click();
    // The browser returns focus to the button that opened the dialog.
    await page.evaluate(() => { document.querySelector('#main > *').dataset.stale = '1'; });
    await page.locator('#main > :first-child:not([data-stale])').waitFor({ timeout: 8000 });
  });

  test('live view does not replace a field that is being edited', async t => {
    const page = await open(t, '#peers');
    await page.locator('#client-search').fill('mac');
    await page.evaluate(() => { document.querySelector('#main > *').dataset.stale = '1'; });
    await page.waitForResponse(r => r.url().includes('/api/snapshot'));
    await page.waitForResponse(r => r.url().includes('/api/snapshot'));
    assert.equal(await page.locator('#main > [data-stale]').count(), 1);
    assert.equal(await page.locator('#client-search').inputValue(), 'mac');
  });

  test('configuration files are named after the client', async t => {
    const page = await open(t, '#peers');
    const [name] = await names(page);
    const [download] = await Promise.all([page.waitForEvent('download'), page.locator('[data-action=client-download]').first().click()]);
    const file = download.suggestedFilename();
    assert.match(file, /^[a-zA-Z0-9_=+.-]{1,15}\.conf$/);
    assert.equal(file.slice(0, 3).toLowerCase(), name.slice(0, 3).toLowerCase());
    assert.match(readFileSync(await download.path(), 'utf8'), /^\[Interface\]/);
  });

  test('an open panel asks for changes only', async t => {
    const page = await open(t);
    const update = await page.waitForResponse(r => r.url().includes('/api/snapshot?since='));
    const body = await update.json();
    assert.equal(body.delta, true);
    assert.ok(body.points.length <= 2);
    await page.waitForResponse(r => r.url().includes('/api/snapshot?since='));
    assert.equal(await page.locator('.client-table tbody tr').count(), 5);
  });

  for (const theme of ['light', 'dark']) {
    test(`text and icons are readable in the ${theme} theme`, async t => {
      const page = await open(t, '', { theme });
      const found = {};
      const check = async name => { const list = await page.evaluate(lowContrast); if (list.length) found[name] = list; };
      for (const name of ['overview', 'peers', 'activity', 'storage', 'settings']) {
        await page.locator(`.nav-item[href="#${name}"]`).click();
        await view(page, name);
        await check(name);
      }
      await page.locator('.nav-item[href="#peers"]').click();
      await view(page, 'peers');
      for (const action of ['client-details', 'client-qr', 'add-client', 'import']) {
        await page.locator(`[data-action=${action}]`).first().click();
        await page.locator('dialog[open]').waitFor();
        await check(action);
        await page.locator('dialog [data-action=close-dialog]').first().click();
      }
      assert.deepEqual(found, {});
    });
  }

  // System fonts differ in width by more than a tenth; wide letters stand in for them.
  for (const [language, spacing] of [['en', ''], ['de', ''], ['ar', ''], ['de', '.06em']]) {
    test(`everything fits from a phone to a laptop (${language}${spacing && ', wide font'})`, async t => {
      const page = await open(t, '', { ...phone, language });
      await page.evaluate(spacing => { document.documentElement.style.letterSpacing = spacing; }, spacing);
      const found = {};
      for (const width of [390, 768, 1024, 1366]) {
        await page.setViewportSize({ width, height: 844 });
        for (const name of ['overview', 'peers', 'activity', 'storage', 'settings']) {
          await page.evaluate(name => { location.hash = name; }, name);
          await view(page, name);
          const list = await page.evaluate(overflowing);
          if (list.length) found[`${name} ${width}`] = list;
        }
        await page.evaluate(() => { location.hash = 'peers'; });
        await view(page, 'peers');
        for (const action of ['client-details', 'client-qr', 'add-client']) {
          await page.locator(`[data-action=${action}]`).first().click();
          await page.locator('dialog[open]').waitFor();
          const list = await page.evaluate(overflowing);
          if (list.length) found[`${action} ${width}`] = list;
          await page.locator('dialog [data-action=close-dialog]').first().click();
        }
      }
      assert.deepEqual(found, {});
    });
  }

  test('the server health card uses the full width on a phone', async t => {
    const page = await open(t, '', phone);
    const [health, traffic] = await Promise.all(['.health-panel', '.traffic-panel'].map(s => page.locator(s).boundingBox()));
    assert.equal(Math.round(health.width), Math.round(traffic.width));
  });

  test('the phone menu closes on an outside tap, on Escape and after a choice', async t => {
    const page = await open(t, '', phone);
    const menu = page.locator('.sidebar');
    const toggle = page.locator('[data-action=menu]');
    await toggle.click();
    await menu.waitFor({ state: 'visible' });
    await page.touchscreen.tap(370, 500);
    await menu.waitFor({ state: 'hidden' });
    assert.equal(await toggle.getAttribute('aria-expanded'), 'false');
    await toggle.click();
    await menu.waitFor({ state: 'visible' });
    await page.keyboard.press('Escape');
    await menu.waitFor({ state: 'hidden' });
    await toggle.click();
    await page.locator('.nav-item[href="#overview"]').click();
    await menu.waitFor({ state: 'hidden' });
  });

  test('clients can be sorted', async t => {
    const page = await open(t, '#peers');
    const original = await names(page);
    const byName = [...original].sort((a, b) => a.localeCompare(b));
    await page.locator('th [data-sort=name]').click();
    assert.deepEqual(await names(page), byName);
    assert.equal(await page.locator('th[aria-sort=ascending]').count(), 1);
    await page.locator('th [data-sort=name]').click();
    assert.deepEqual(await names(page), byName.reverse());
    await page.locator('th [data-sort=transfer]').click();
    assert.equal((await names(page)).at(-1), 'Guest device');
    // The choice survives the next live update.
    await page.waitForResponse(r => r.url().includes('/api/snapshot'));
    assert.equal((await names(page)).at(-1), 'Guest device');
  });

  test('clients can be filtered by group, selected together and paged', async t => {
    const { origin } = await startServer();
    const page = await open(t, '#peers', { origin });
    assert.equal(await page.locator('#client-group').count(), 0, 'no group filter without groups');
    assert.equal(await page.locator('.pager').count(), 0, 'no pages for a short list');
    await addClients(page, Array.from({ length: 60 }, (_, i) => ({ name: `Client ${i}`, group: i < 55 ? 'Office' : 'Home' })));
    await view(page, 'peers');
    assert.equal(await page.locator('.client-table tbody tr').count(), 50);
    await page.locator('[data-action=page-next]').click();
    assert.equal(await page.locator('.client-table tbody tr').count(), 16);

    await page.locator('#client-group').selectOption('Home');
    assert.equal(await page.locator('.client-table tbody tr').count(), 5);
    assert.equal(await page.locator('[data-action=selection]').count(), 0, 'no selection button without a selection');
    await page.locator('#select-all').check();
    assert.match(await page.locator('[data-action=selection]').textContent(), /5/);
    await page.locator('.client-table .pick').first().uncheck();
    assert.match(await page.locator('[data-action=selection]').textContent(), /4/);
    assert.equal(await page.locator('#select-all').evaluate(box => box.indeterminate), true);

    await page.locator('[data-action=selection]').click();
    await page.locator('[data-action=batch][data-operation=pause]').click();
    await page.locator('dialog [data-action=confirm]').click();
    await page.locator('dialog').waitFor({ state: 'hidden' });
    assert.equal(await page.locator('.client-table .badge.muted').count(), 4);
    assert.equal(await page.locator('[data-action=selection]').count(), 0);
  });

  test('a new client gets its group and quota and shows its QR code', async t => {
    const { origin } = await startServer();
    const page = await open(t, '#peers', { origin });
    await page.locator('[data-action=add-client]').first().click();
    await page.locator('dialog [name=name]').fill('Tablet');
    await page.locator('dialog [name=group]').fill('Family');
    await page.locator('dialog [name=quota]').fill('20');
    await page.locator('dialog [type=submit]').click();
    await page.locator('.qr-container img').waitFor();
    assert.match(await page.locator('dialog h2, dialog p').allTextContents().then(list => list.join(' ')), /Tablet/);
    const peers = await page.evaluate(() => fetch('/api/snapshot').then(r => r.json()).then(s => s.peers));
    const created = peers.find(p => p.name === 'Tablet');
    assert.equal(created.group, 'Family');
    assert.equal(created.quota, 20 * 1024 ** 3);
  });

  test('traffic history offers a period', async t => {
    const { origin } = await startServer();
    const page = await open(t, '#storage', { origin });
    await page.locator('label:has([name=historyEnabled])').click();
    await page.locator('#storage-form [type=submit]').click();
    await page.locator('#toast.visible').waitFor();
    await page.locator('.nav-item[href="#overview"]').click();
    const [first] = await Promise.all([page.waitForResponse(/\/api\/history/), page.locator('[data-action=chart][data-mode=history]').click()]);
    assert.match(first.url(), /hours=6$/);
    const [second] = await Promise.all([page.waitForResponse(/\/api\/history/), page.locator('#chart-period').selectOption('168')]);
    assert.match(second.url(), /hours=168$/);
    await page.waitForResponse(r => r.url().includes('/api/snapshot'));
    assert.equal(await page.locator('#chart-period').inputValue(), '168');
  });

  test('the chart shows the values under the pointer', async t => {
    const page = await open(t);
    await page.locator('.chart svg').hover();
    assert.match(await page.locator('#chart-reading').textContent(), /bps/);
  });

  test('server settings warn about IPv6 traffic outside the tunnel', async t => {
    const { origin } = await startServer();
    const page = await open(t, '#settings', { origin });
    const field = page.locator('#server-form [name=allowedIPs]');
    assert.equal(await field.inputValue(), '0.0.0.0/0');
    await page.locator('[data-action=protect-ipv6]').click();
    assert.equal(await field.inputValue(), '0.0.0.0/0, ::/0');
    assert.equal(await page.locator('#ipv6-warning').isVisible(), false);
    await field.fill('10.64.0.0/24');
    assert.equal(await page.locator('#ipv6-warning').isVisible(), false);
    await field.fill('0.0.0.0/0');
    assert.equal(await page.locator('#ipv6-warning').isVisible(), true);
    await page.locator('[data-action=protect-ipv6]').click();
    await page.locator('#server-form [type=submit]').click();
    await page.locator('#toast.visible').waitFor();
    assert.equal(await page.evaluate(() => fetch('/api/snapshot').then(r => r.json()).then(s => s.server.allowedIPs)), '0.0.0.0/0, ::/0');
  });

  test('a port change is confirmed in the panel', async t => {
    const { origin } = await startServer();
    const page = await open(t, '#settings', { origin });
    await page.locator('#server-form [name=port]').fill('51999');
    await page.locator('#server-form [type=submit]').click();
    await page.locator('dialog [data-action=close-dialog]').last().click();
    const port = () => page.evaluate(() => fetch('/api/snapshot').then(r => r.json()).then(s => s.server.port));
    assert.equal(await port(), 51820);
    assert.equal(await page.locator('#server-form [name=port]').inputValue(), '51999');
    await page.locator('#server-form [type=submit]').click();
    await page.locator('dialog [data-action=confirm]').click();
    await page.locator('#toast.visible').waitFor();
    assert.equal(await port(), 51999);
  });

  test('a failed confirmation explains itself in the dialog', async t => {
    const page = await open(t, '#peers', { expected: /500/ });
    await page.route('**/api/clients', route => route.fulfill({ status: 500, json: { error: 'Save failed; previous WireGuard configuration restored' } }));
    await page.locator('.pick').first().check();
    await page.locator('[data-action=selection]').click();
    await page.locator('[data-operation=pause]').click();
    await page.locator('dialog [data-action=confirm]').click();
    await page.locator('dialog .form-feedback', { hasText: 'Save failed' }).waitFor();
    // Notices are drawn above the open dialog.
    assert.ok(await page.locator('#toast').evaluate(el => el.matches(':popover-open')));
    assert.ok(await page.locator('dialog [data-action=confirm]').isEnabled());
  });

  test('keyboard focus survives an action that redraws the page', async t => {
    const page = await open(t, '#peers');
    await page.locator('[data-action=client-details]').nth(1).click();
    await page.locator('dialog [data-action=client-access]').click();
    await page.locator('dialog:not([open])').waitFor({ state: 'attached' });
    await page.locator('#toast.visible').waitFor();
    assert.equal(await page.evaluate(() => document.activeElement.getAttribute('aria-label')), 'Details for iPhone 16');
  });

  test('unsaved settings survive a language change', async t => {
    const page = await open(t, '#settings');
    await page.locator('#server-form [name=name]').fill('Draft name');
    await page.locator('#language-picker').selectOption('tr');
    assert.equal(await page.locator('.nav-item[href="#settings"] span').textContent(), 'Ayarlar');
    assert.equal(await page.locator('#server-form [name=name]').inputValue(), 'Draft name');
  });
});

function authenticatorCode(secret, time = Date.now()) {
  const bits = [...secret].map(c => 'ABCDEFGHIJKLMNOPQRSTUVWXYZ234567'.indexOf(c).toString(2).padStart(5, '0')).join('');
  const key = Buffer.from(bits.match(/.{8}/g).map(b => parseInt(b, 2)));
  const counter = Buffer.alloc(8);
  counter.writeBigUInt64BE(BigInt(Math.floor(time / 30000)));
  const digest = createHmac('sha1', key).update(counter).digest();
  return String((digest.readUInt32BE(digest.at(-1) & 15) & 0x7fffffff) % 1e6).padStart(6, '0');
}

test('live setup, two-step sign-in and recovery', async t => {
  const { origin, data } = await startServer('live');
  const page = await open(t, '#settings', { origin, wait: '#auth-form', expected: /401/ });
  const field = name => page.locator(`#auth-form [name=${name}]`);
  const password = 'correct horse battery';

  // First setup repeats the password.
  await field('token').fill(readFileSync(join(data, 'setup-token'), 'utf8').trim());
  await field('username').fill('admin');
  await field('password').fill(password);
  await field('repeat').fill('something else entirely');
  await page.locator('#auth-form [type=submit]').click();
  await page.locator('#auth-form .form-feedback').waitFor();
  assert.equal(await field('password').getAttribute('type'), 'password');
  await page.locator('.password-input:has([name=password]) [data-action=show-password]').click();
  assert.equal(await field('password').getAttribute('type'), 'text');
  await field('repeat').fill(password);
  await page.locator('#auth-form [type=submit]').click();
  await view(page, 'settings');

  // Enabling two-step sign-in shows a QR code, then the recovery codes once.
  await page.locator('[data-action=sessions]').click();
  await page.locator('dialog [data-action=mfa]').click();
  await page.locator('dialog').getByLabel('Current password', { exact: true }).fill(password);
  await page.locator('dialog [type=submit]').click();
  await page.locator('dialog .qr-container img').waitFor();
  assert.ok(await page.locator('dialog .qr-container img').evaluate(img => img.decode().then(() => img.naturalWidth > 100)));
  const secret = (await page.locator('#otp-secret').textContent()).trim();
  await page.locator('dialog [name=code]').fill(authenticatorCode(secret));
  await page.locator('dialog [type=submit]').click();
  await page.locator('#recovery-codes').waitFor();
  const codes = (await page.locator('#recovery-codes').textContent()).trim().split(/\s+/);
  assert.equal(codes.length, 8);
  await page.locator('dialog [data-action=close-dialog]').last().click();

  // A recovery code signs in instead of the authenticator.
  await page.locator('[data-action=sign-out]').click();
  await field('username').fill('admin');
  await field('password').fill(password);
  await field('code').fill(codes[0]);
  await page.locator('#auth-form [type=submit]').click();
  await view(page, 'settings');
  await page.locator('[data-action=sessions]').click();
  await page.getByText('Recovery codes left: 7').waitFor();
  await page.locator('dialog [data-action=close-dialog]').first().click();
  await page.locator('.nav-item[href="#activity"]').click();
  await view(page, 'activity');
  assert.match(await page.locator('.event-list').textContent(), /Recovery code used to sign in.*127\.0\.0\.1/s);
});
