const { test } = require('node:test');
const assert = require('node:assert/strict');
const { readdirSync, readFileSync } = require('node:fs');
const { join } = require('node:path');
const { runInNewContext } = require('node:vm');

const ui = join(__dirname, '../ui');
const read = (file) => readFileSync(join(ui, file), 'utf8');
function setup(languages = ['en-US']) {
  return runInNewContext(
    read('en.js') + '\n' + read('i18n.js') + '\n({ english, locale, tr, document })',
    { navigator: { languages, language: 'en' }, document: { documentElement: {} } },
  );
}

test('automatic selection, explicit overrides and unsupported locales', () => {
  const { locale, tr, document } = setup(['zh-Hant-TW', 'en']);
  assert.equal(locale.language, 'zh-CN');
  assert.equal(locale.resolve('auto', 'zh_CN'), 'zh-CN');
  assert.equal(locale.resolve('unknown', 'de-DE'), 'en');
  assert.equal(locale.resolve('auto', 'zhx'), 'en');
  locale.apply('en');
  assert.equal(document.documentElement.lang, 'en');
  assert.equal(tr('偏好设置'), 'Preferences');
  locale.apply('auto');
  assert.equal(tr('偏好设置'), '偏好设置');
  assert.equal(setup(['fr', 'zh']).locale.language, 'en');
});

test('format arguments once; preserve identifiers, paths, and unknown output', () => {
  const { locale, tr } = setup();
  const name = '画面检查 $& {1} <demo>';
  assert.equal(tr('{0} 台运行中', name), name + ' running');
  assert.equal(tr('constructor'), 'constructor');
  assert.equal(tr('unknown'), 'unknown');
  const path = '/tmp/偏好设置/测试.mov';
  assert.equal(locale.message('录屏已保存：' + path), 'Recording saved: ' + path);
  assert.equal(locale.message('external: 设备尚未就绪'), 'external: 设备尚未就绪');
  assert.equal(locale.message('第 3 轮 · ' + name + ' · 2 步全部通过'), 'Round 3 · ' + name + ' · All 2 steps passed');
  assert.equal(locale.message('画面可读 · 100 × 200 · surface · 4 次 · P50 5 ms · 最慢 6 ms'),
    'Readable screen · 100 × 200 · surface · Samples: 4 · P50 5 ms · Slowest 6 ms');
  assert.equal(locale.message('1 步全部通过'), '1 step passed');
  assert.match(locale.message('第 2 步 · frame：无法读取画面 · 勿自动重试'), /^Step 2 · frame: [^一-龥]+$/);
  assert.equal(locale.message('画面、控件、点按、网页滑动'), 'Screen, UI, tap, Viewer swipe');
  locale.apply('zh-CN');
  assert.equal(locale.message('录屏已保存：' + path), '录屏已保存：' + path);
});

test('all literal UI strings and shipped HTML labels have valid English translations', () => {
  const { english } = setup();
  const slots = (s) => (s.match(/\{\d+\}/g) || []).sort();
  for (const [source, target] of Object.entries(english)) {
    assert.equal(typeof target, 'string', source);
    assert.ok(target.trim(), source);
    assert.deepEqual(slots(source), slots(target), source);
    assert.doesNotMatch(target, /\p{Script=Han}/u, source);
  }
  const check = (source, file) => {
    if (source !== '简体中文' && /\p{Script=Han}/u.test(source))
      assert.ok(Object.hasOwn(english, source), file + ': ' + source);
  };
  for (const file of readdirSync(ui)) {
    if (file.endsWith('.js') && file !== 'en.js') {
      for (const [, source] of read(file).matchAll(/\b(?:(?:tr|translate|loginMessage|disconnect|reasons\.push)\(|return |comparisonNote = )\s*'([^']*)'/g))
        check(source, file);
    } else if (file.endsWith('.html')) {
      const html = read(file);
      for (const [, source] of html.matchAll(/(?:aria-label|title|placeholder|alt)="([^"]+)"/g))
        check(source, file);
      for (const [, source] of html.matchAll(/>([^<>]+)</g)) check(source.trim(), file);
    }
  }
});
