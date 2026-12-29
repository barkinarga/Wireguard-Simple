import test from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs';
import { gzipSync } from 'node:zlib';
import { build } from 'esbuild';

const bundled = await build({ stdin: { contents: "export * from './ui/i18n'; export * from './ui/format';", resolveDir: '.' }, bundle: true, write: false, platform: 'node', format: 'esm' });
const i18n = await import('data:text/javascript;base64,' + Buffer.from(bundled.outputFiles[0].contents).toString('base64'));
const en = JSON.parse(fs.readFileSync('ui/locales/en.json', 'utf8'));
const placeholders = value => [...value.matchAll(/\{([a-zA-Z]+)\}/g)].map(m => m[1]).sort();

test('all ten languages have every message and preserve interpolation fields', () => {
  assert.equal(i18n.languages.length, 10);
  for (const { code } of i18n.languages) {
    const catalog = JSON.parse(fs.readFileSync(`ui/locales/${code}.json`, 'utf8'));
    assert.deepEqual(Object.keys(catalog).sort(), Object.keys(en).sort(), code);
    for (const [key, value] of Object.entries(catalog)) {
      assert.equal(typeof value, 'string', `${code}: ${key}`);
      assert.ok(value.trim(), `${code}: ${key}`);
      assert.deepEqual(placeholders(value), placeholders(en[key]), `${code}: ${key}`);
      assert.doesNotMatch(value, /[<>]/, `${code}: translations are text, not markup`);
    }
  }
});

const sources = (dir, extension) => fs.readdirSync(dir, { recursive: true, encoding: 'utf8' })
  .filter(name => name.endsWith(extension) && !name.endsWith('_test.go')).map(name => fs.readFileSync(`${dir}/${name}`, 'utf8')).join('\n');

test('every message is used by the interface or the server', () => {
  const ui = sources('ui', '.ts'), server = sources('internal/app', '.go');
  const aliases = new Set(Object.values(JSON.parse(fs.readFileSync('ui/locales/server-messages.json', 'utf8'))));
  const quoted = key => [`'${key.replaceAll("'", "\\'")}'`, `"${key}"`, '`' + key + '`'];
  const unused = Object.keys(en).filter(key => !quoted(key).some(q => ui.includes(q)) && !server.includes(`"${key.replace('{value}', '')}"`) && !aliases.has(key));
  assert.deepEqual(unused, []);
});

test('every administrative event is translated', () => {
  const server = sources('internal/app', '.go');
  const details = [...server.matchAll(/\.Event(?:From)?\((?:[^,"]+, )?"(?:info|warning|error)", "[a-z.]+", "([^"]+)"( ?\+)?/g)].map(m => m[2] ? m[1] + '{value}' : m[1]);
  assert.ok(details.length > 15, `found ${details.length} events`);
  assert.deepEqual([...new Set(details)].filter(detail => !Object.hasOwn(en, detail)), []);
});

test('fresh, unsupported and unavailable preferences all default to English', () => {
  for (const saved of [null, '', 'xx', '__proto__', '{"locale":"tr"}']) {
    i18n.initLanguage({ getItem: () => saved, setItem: () => assert.fail('initialization must not write') });
    assert.equal(i18n.language(), 'en');
    assert.equal(i18n.t('Overview'), 'Overview');
  }
  i18n.initLanguage({ getItem: () => { throw Error('storage disabled'); }, setItem() {} });
  assert.equal(i18n.language(), 'en');
});

test('only the chosen language code is persisted and restored', () => {
  const values = new Map();
  const storage = { getItem: key => values.get(key) ?? null, setItem: (key, value) => values.set(key, value) };
  i18n.setLanguage('tr', true, storage);
  assert.deepEqual([...values], [['wgs.language', 'tr']]);
  i18n.setLanguage('en', false);
  i18n.initLanguage(storage);
  assert.equal(i18n.t('Overview'), 'Genel bakış');
  i18n.setLanguage('fr', true, { getItem() {}, setItem() { throw Error('storage full'); } });
  assert.equal(i18n.t('Overview'), 'Vue d’ensemble');
});

test('language and direction switch back from Arabic to English', () => {
  globalThis.document = { documentElement: {} };
  try {
    i18n.setLanguage('ar', false);
    assert.deepEqual(document.documentElement, { lang: 'ar', dir: 'rtl' });
    assert.equal(i18n.locale(), 'ar');
    i18n.setLanguage('en', false);
    assert.deepEqual(document.documentElement, { lang: 'en', dir: 'ltr' });
  } finally { delete globalThis.document; }
});

test('interpolation preserves names literally and formats numeric values per locale', () => {
  const name = '$& <img src=x> {count}';
  i18n.setLanguage('de', false);
  assert.equal(i18n.t('Details for {name}', { name }), `Details zu ${name}`);
  assert.equal(i18n.t('{count} samples · RAM buffer', { count: 1234 }), '1.234 Messungen · RAM-Puffer');
  i18n.setLanguage('en', false);
  assert.equal(i18n.t('{count} samples · RAM buffer', { count: 1234 }), '1,234 samples · RAM buffer');
});

test('amounts keep the number before the unit in right-to-left text', () => {
  i18n.setLanguage('en', false);
  assert.deepEqual([i18n.bytes(1536), i18n.rate(1e6)], ['1.5 KB', '8 Mbps']);
  i18n.setLanguage('ar', false);
  // The invisible mark makes the browser lay out number and unit from left to right.
  for (const text of [i18n.bytes(1536), i18n.bytes(0), i18n.rate(1e6), i18n.rate(10)]) assert.match(text, /^\u200e[\d.,]+ [A-Za-z]+$/);
});

test('new and legacy server events localize while preserving client names', () => {
  i18n.setLanguage('es', false);
  assert.equal(i18n.serverMessage('Invalid setup token'), 'Token de configuración no válido');
  assert.equal(i18n.serverMessage('kurulum anahtarı geçersiz'), 'Token de configuración no válido');
  assert.equal(i18n.serverMessage('İstemci eklendi: Test <device>'), 'Cliente añadido: Test <device>');
  assert.equal(i18n.serverMessage('Client added: Test <device>'), 'Cliente añadido: Test <device>');
  assert.match(i18n.serverMessage('Client deleted: Laptop, Phone +3'), /^(?!Client deleted).*: Laptop, Phone \+3$/);
  i18n.setLanguage('en', false);
  assert.equal(i18n.serverMessage('WireGuard yanıtı boyut sınırını aşıyor'), 'WireGuard response exceeds the size limit');
  assert.equal(i18n.serverMessage('wg: operating system diagnostic'), 'wg: operating system diagnostic');
  assert.equal(i18n.serverMessage('__proto__'), '__proto__');
  assert.equal(i18n.serverMessage('constructor'), 'constructor');
  assert.equal(i18n.serverMessage(null), 'Request failed');
});

test('all embedded UI languages fit a 100 KiB compressed script budget', () => {
  const script = fs.readFileSync('internal/web/dist/app.js');
  assert.ok(script.length < 512 * 1024, `uncompressed UI: ${script.length}`);
  assert.ok(gzipSync(script).length < 100 * 1024, `compressed UI: ${gzipSync(script).length}`);
});
