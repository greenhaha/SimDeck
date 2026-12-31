// Run the actual macOS CLI with an empty home, absent Xcode and no real Android tools.
// Never print a ticket or session key, including on test failures.
const assert = require('node:assert/strict');
const fs = require('node:fs');
const os = require('node:os');
const path = require('node:path');
const { spawn, spawnSync } = require('node:child_process');
const { createInterface } = require('node:readline');
const { once } = require('node:events');
const pw = require('playwright-core');

const bin = process.env.STUDIO_BIN;
if (process.platform !== 'darwin' || !bin || !path.isAbsolute(bin))
  throw Error('Set STUDIO_BIN to the absolute macOS simdeck binary path');
const options = (home) => ({
  cwd: home,
  env: {
    HOME: home,
    LC_ALL: 'zh_CN.UTF-8',
    PATH: '/usr/bin:/bin',
    DEVELOPER_DIR: home + '/no-xcode',
    ANDROID_HOME: home + '/sdk',
    TMPDIR: home,
  },
});
const shot = async (p, name) => {
  if (process.env.WEB_SHOTS)
    await p.screenshot({ path: path.join(process.env.WEB_SHOTS, name + '.png') });
};
function start(home, port = 0) {
  const c = spawn(bin, ['studio', '--no-open', '--port', String(port)], options(home));
  const done = once(c, 'exit');
  const lines = createInterface({ input: c.stdout })[Symbol.asyncIterator]();
  const link = async () => {
    const timer = setTimeout(() => c.kill('SIGTERM'), 15000);
    try {
      while (true) {
        const line = await lines.next();
        if (line.done) throw Error('Studio failed to start');
        if (line.value.startsWith('http://127.0.0.1:')) return new URL(line.value);
      }
    } finally {
      clearTimeout(timer);
    }
  };
  return {
    link,
    async renew() {
      c.stdin.write('\n');
      return link();
    },
    async stop() {
      c.kill('SIGINT');
      const timer = setTimeout(() => c.kill('SIGKILL'), 12000);
      try {
        const [status] = await done;
        assert.equal(status, 0);
      } finally {
        clearTimeout(timer);
      }
    },
  };
}
async function run(browser, engine) {
  const home = fs.mkdtempSync(path.join(os.tmpdir(), 'simdeck-studio-'));
  const errors = [];
  const page = async () => {
    const p = await browser.newPage({ locale: 'zh-CN', viewport: { width: 1280, height: 832 } });
    p.on('pageerror', (e) => errors.push(e.message));
    p.setDefaultTimeout(7000);
    return p;
  };
  let svc = start(home);
  try {
    const url = await svc.link();
    const api = async (key) =>
      (await fetch(url.origin + '/api/list', { headers: { 'X-SimDeck': key } })).status;
    assert.equal(await api(''), 403);
    assert.equal(await api(url.hash.slice(1)), 403);
    for (const args of [[], ['--port', url.port]]) {
      const dup = spawnSync(bin, ['studio', '--no-open', ...args], {
        ...options(home),
        timeout: 5000,
      });
      assert.equal(dup.status, 1);
      assert(dup.stderr.toString().includes(args.length ? '端口' : '独占'));
    }
    const p = await page();
    let redeemed = 0;
    p.on('response', (r) => {
      if (r.url().endsWith('/studio/session')) redeemed = r.status();
    });
    await p.goto(url.href);
    await p.waitForSelector('#empty [data-act=scan-now], .studio-gate');
    assert.equal(redeemed, 200);
    assert.equal(p.url(), url.origin + '/studio/');
    assert((await p.title()).includes('Studio'));
    assert(await p.isVisible('.brand small'));
    assert.equal(await p.evaluate(() => Object.keys(localStorage).length), 0);
    const key = await p.evaluate(() => sessionStorage.getItem('simdeck.studio.session'));
    assert(key?.length === 64);
    assert.equal(await api(key), 200);
    await shot(p, engine + '-studio-empty');
    const replay = await page();
    await replay.goto(url.href);
    await replay.waitForSelector('.studio-gate');
    assert((await replay.innerText('h1')).includes('过期'));
    await replay.goto(url.origin);
    await replay.waitForSelector('.studio-gate');
    assert.equal(await replay.locator('[data-act=launch]').count(), 0);
    await replay.close();
    const activitySent = p.waitForResponse((r) => r.url().endsWith('/api/activity'));
    await p.click('[data-act=settings]');
    assert.equal((await activitySent).status(), 204);
    const saved = p.waitForResponse(
      (r) => r.request().method() === 'POST' && r.url().endsWith('/api/preferences'),
    );
    await p.selectOption('[data-pref=fps]', '30');
    assert.equal((await saved).status(), 200);
    await p.click('[data-section=storage]');
    assert(!(await p.isVisible('[data-store=pick]')));
    assert((await p.innerText('#storage')).includes('SIMDECK_CAPTURES'));
    const chooseLanguage = async (language) => {
      await p.click('[data-section=general]');
      const save = p.waitForResponse(
        (r) => r.request().method() === 'POST' && r.url().endsWith('/api/preferences'),
      );
      await p.selectOption('[data-pref=language]', language);
      assert.equal((await save).status(), 200);
      assert.equal(await p.evaluate(async () => (await (await request('preferences')).json()).language), language);
    };
    await chooseLanguage('en');
    assert.equal(await p.title(), 'SimDeck Studio · Device overview');
    assert.equal(await p.innerText('[data-section=general]'), 'General');
    assert.equal(await p.getAttribute('[data-pref=language]', 'aria-label'), 'Interface language');
    await p.reload();
    await p.waitForSelector('#empty [data-act=scan-now]');
    assert.equal(await p.evaluate(() => prefs.fps), 30);
    assert.equal(await p.getAttribute('html', 'lang'), 'en');
    assert.equal(await p.getAttribute('#query', 'placeholder'), 'Search simulators');
    await p.click('[data-act=settings]');
    await chooseLanguage('auto');
    assert.equal(await p.getAttribute('html', 'lang'), 'zh-CN');
    await p.click('#dialog [data-act=cancel]');
    // Introduce two non-executable guests after login. Only list commands may run.
    for (const [name, command, result] of [
      ['platform-tools/adb', 'devices -l', 'List of devices attached'],
      ['emulator/emulator', '-list-avds', 'Pixel_Studio\nPixel_Tablet'],
    ]) {
      const file = path.join(home, 'sdk', name);
      fs.mkdirSync(path.dirname(file), { recursive: true });
      fs.writeFileSync(file, `#!/bin/sh\n[ "$*" = "${command}" ] || exit 1\necho '${result}'\n`, {
        mode: 0o700,
      });
    }
    const listed = spawnSync(bin, ['node', '--list'], { ...options(home), timeout: 9000 });
    assert.equal(listed.status, 0);
    assert(listed.stdout.toString().includes('暂无已就绪'));
    const offline = spawnSync(bin, ['node', '--device', 'android:Pixel_Studio'], { ...options(home), timeout: 9000 });
    assert.equal(offline.status, 1);
    assert.equal(offline.stdout.length, 0);
    console.log(engine, 'Node CLI: empty ready list and offline target rejected, no key issued PASS');
    await p.click('#empty [data-act=scan-now]');
    await p.waitForFunction(
      () => snapshot.devices.length === 2 && snapshot.devices.every((d) => d.state === 'off'),
    );
    await p.waitForSelector('#dialog button[data-act=cancel]:enabled');
    await p.click('#dialog button[data-act=cancel]');
    await p.fill('#query', 'Pixel Studio');
    assert.equal(await p.locator('#inventory .device-row').count(), 1);
    const next = await svc.renew();
    assert.equal(await api(key), 200);
    const other = await page();
    await other.goto(next.href);
    await other.waitForSelector('#inventory .device-row');
    assert.equal(await api(key), 403);
    await p.bringToFront();
    await p.waitForSelector('.studio-gate');
    await p.close();
    const nextKey = await other.evaluate(() => sessionStorage.getItem('simdeck.studio.session'));
    await other.click('[data-act=settings]');
    await other.click('[data-section=connection]');
    await other.click('[data-act=logout]');
    await other.waitForSelector('.studio-gate');
    assert.equal(await api(nextKey), 403);
    assert.equal(await other.evaluate(() => sessionStorage.length), 0);
    const lastLink = await svc.renew();
    const active = other;
    // A pasted URL in an open tab can change just the hash, without a load.
    await active.evaluate((hash) => {
      location.hash = hash;
    }, lastLink.hash);
    await active.waitForSelector('#inventory .device-row');
    const last = await active.evaluate(() => sessionStorage.getItem('simdeck.studio.session'));
    await active.close();
    assert.equal(await api(last), 200);
    await svc.stop();
    svc = start(home, url.port);
    const again = await svc.link();
    assert.equal(again.origin, url.origin);
    assert.equal(await api(last), 403);
    const after = await page();
    await after.goto(again.href);
    await after.waitForSelector('#inventory .device-row');
    assert.equal(await after.evaluate(() => prefs.fps), 30);
    let lists = 0;
    after.on('request', (req) => {
      if (req.url().endsWith('/api/list')) lists++;
    });
    await after.evaluate(() => {
      Object.defineProperty(document, 'hidden', { configurable: true, value: true });
      document.dispatchEvent(new Event('visibilitychange'));
    });
    await after.waitForTimeout(1500);
    assert.equal(lists, 0);
    const refresh = after.waitForResponse((r) => r.url().endsWith('/api/list'));
    await after.evaluate(() => {
      delete document.hidden;
      document.dispatchEvent(new Event('visibilitychange'));
    });
    assert.equal((await refresh).status(), 200);
    await svc.stop();
    svc = null;
    await after.waitForSelector('.studio-gate', { timeout: 12000 });
    assert((await after.innerText('h1')).includes('断开'));
    assert.equal(await after.evaluate(() => sessionStorage.length), 0);
    assert.equal(await after.evaluate(() => token), '');
    await shot(after, engine + '-studio-disconnected');
    await after.close();
    assert.deepEqual(errors, []);
    console.log(
      engine,
      'Studio CLI: one-use link, no app, empty SDK → import 2 mock AVDs, prefs, reload, rotation, logout, same-tab new link, hidden poll suspension, port conflict, duplicate instance, SIGINT + restart, disconnect PASS',
    );
  } finally {
    try {
      await svc?.stop();
    } finally {
      fs.rmSync(home, { recursive: true, force: true });
    }
  }
}
(async () => {
  for (const [engine, exe] of Object.entries({
    webkit: process.env.WEBKIT_BIN,
    chromium: process.env.CHROMIUM_BIN,
  })) {
    const b = await pw[engine].launch({ headless: true, executablePath: exe });
    try {
      await run(b, engine);
    } finally {
      await b.close();
    }
  }
})().catch((e) => {
  console.error(String(e.stack).replace(/[0-9a-f]{40,}/g, '[redacted]'));
  process.exitCode = 1;
});
