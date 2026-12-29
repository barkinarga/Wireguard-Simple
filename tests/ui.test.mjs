// Drives the embedded interface in a real browser against the demo server.
// Usage: npm run test:ui (set WGS_BROWSER to use a specific Chromium binary)
import { after, before, describe, test } from 'node:test';
import assert from 'node:assert/strict';
import { execFileSync, spawn } from 'node:child_process';
import { mkdtempSync, readFileSync, rmSync } from 'node:fs';
import { createServer } from 'node:net';
import { tmpdir } from 'node:os';
import { join } from 'node:path';
import { chromium } from 'playwright-core';

const dir = mkdtempSync(join(tmpdir(), 'wgs-ui-'));
let browser, server, origin;

async function freePort() {
  const probe = createServer().listen(0, '127.0.0.1');
  await new Promise(resolve => probe.once('listening', resolve));
  const { port } = probe.address();
  await new Promise(resolve => probe.close(resolve));
  return port;
}

before(async () => {
  const binary = join(dir, 'wgsimple');
  execFileSync('go', ['build', '-o', binary, './cmd/wgsimple'], { stdio: 'inherit', env: { ...process.env, CGO_ENABLED: '0' } });
  const port = await freePort();
  origin = `http://127.0.0.1:${port}`;
  server = spawn(binary, ['--mode', 'demo', '--listen', `127.0.0.1:${port}`, '--data-dir', join(dir, 'data')], { stdio: 'ignore' });
  for (let i = 0; i < 100; i++) {
    if (await fetch(origin + '/healthz').then(r => r.ok, () => false)) break;
    await new Promise(resolve => setTimeout(resolve, 50));
  }
  browser = await chromium.launch(process.env.WGS_BROWSER ? { executablePath: process.env.WGS_BROWSER } : { channel: 'chrome' });
});
after(async () => {
  await browser?.close();
  server?.kill();
  rmSync(dir, { recursive: true, force: true });
});

// Every page fails its test on a script error or a blocked resource.
async function open(t, hash = '', options = {}) {
  const context = await browser.newContext({ viewport: { width: 1280, height: 900 }, acceptDownloads: true, ...options });
  const page = await context.newPage();
  const problems = [];
  page.on('pageerror', error => problems.push(error.message));
  page.on('console', message => { if (message.type() === 'error') problems.push(message.text()); });
  await page.goto(origin + '/' + hash);
  await page.locator('.shell').waitFor();
  t.after(async () => { await context.close(); assert.deepEqual(problems, []); });
  return page;
}

describe('demo console', { concurrency: 4 }, () => {
  test('live view keeps updating after a client dialog is closed', async t => {
    const page = await open(t, '#peers');
    await page.locator('[data-detail]').first().click();
    await page.locator('#close-modal').click();
    // The browser returns focus to the button that opened the dialog.
    await page.evaluate(() => { document.querySelector('#main > *').dataset.stale = '1'; });
    await page.locator('#main > :first-child:not([data-stale])').waitFor({ timeout: 8000 });
  });

  test('live view does not replace a field that is being edited', async t => {
    const page = await open(t, '#peers');
    await page.locator('#peer-search').fill('mac');
    await page.evaluate(() => { document.querySelector('#main > *').dataset.stale = '1'; });
    await page.waitForResponse(r => r.url().includes('/api/snapshot'));
    await page.waitForResponse(r => r.url().includes('/api/snapshot'));
    assert.equal(await page.locator('#main > [data-stale]').count(), 1);
    assert.equal(await page.locator('#peer-search').inputValue(), 'mac');
  });

  test('configuration files are named after the client', async t => {
    const page = await open(t, '#peers');
    const name = await page.locator('.peer-name strong').first().textContent();
    const [download] = await Promise.all([page.waitForEvent('download'), page.locator('[data-download]').first().click()]);
    const file = download.suggestedFilename();
    assert.match(file, /^[a-zA-Z0-9_=+.-]{1,15}\.conf$/);
    assert.equal(file.slice(0, 3).toLowerCase(), name.slice(0, 3).toLowerCase());
    assert.match(readFileSync(await download.path(), 'utf8'), /^\[Interface\]/);
  });
});
