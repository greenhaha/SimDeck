// Real loopback HTTP, browser and canvas. Synthetic frames and no real input.
const fs = require('fs'),
  assert = require('node:assert/strict'),
  pw = require('playwright-core');
const dir = process.env.SIMDECK_QA_DIR,
  base = dir + '/C',
  desktop = new URL(fs.readFileSync(base + 'url', 'utf8'));
const addr = desktop.origin + '/watch.html';
async function command(body, host = desktop) {
  const res = await fetch(host.origin + '/api/lab', {
    method: 'POST',
    headers: { 'X-SimDeck': host.hash.slice(1) },
    body: JSON.stringify(body),
  });
  assert(res.ok);
  return res.json();
}
const waitForText = (p, id, s) =>
  p.waitForFunction(([id, s]) => document.getElementById(id).textContent.includes(s), [id, s]);
async function isolatedNode(browser, engine) {
  const [url, ...keys] = fs.readFileSync(dir + '/Eurl', 'utf8').split('\n');
  const pages = await Promise.all(keys.map(() => browser.newPage({ locale: 'zh-CN' })));
  try {
    assert.equal(pages.length, 2);
    await Promise.all(pages.map(async (p, i) => {
      p.setDefaultTimeout(9000);
      await p.goto(url);
      await p.fill('#key', keys[i]);
      const frame = p.waitForResponse(r => r.url().endsWith('/web/frame') && r.status() === 200);
      await p.click('#join');
      await p.waitForSelector('#desk');
      await frame;
      assert.equal(await p.locator('#devices b').count(), 1);
      assert.equal(await p.innerText('#devices b'), 'Synthetic test ' + i);
      assert.equal(await p.evaluate(() => localStorage.length + sessionStorage.length), 0);
      assert.equal((await p.request.get(new URL('/api/list', url).href)).status(), 404);
    }));
    console.log(engine, 'Node: two simultaneous browser contexts, separate frame access, no admin or storage PASS');
  } finally {
    await Promise.all(pages.map(p => p.close()));
  }
}
async function run(browser, engine) {
  const errors = [],
    size = { width: 1280, height: 832 };
  const d = await browser.newPage({ locale: 'zh-CN', viewport: size });
  d.setDefaultTimeout(8000);
  d.on('pageerror', (e) => errors.push(e.message));
  await d.goto(desktop.href);
  await d.waitForFunction(() => tiles.size === 4);
  await d.evaluate(() => showLab());
  await d.click('[data-lab-tab=grant]');
  assert(await d.isVisible('#open-web'));
  if ((await d.locator('[data-target]:checked').count()) !== 4) await d.click('#lab-all');
  assert(await d.isDisabled('#lab-swipe'));
  await d.check('#lab-write');
  await d.check('#lab-swipe');
  await d.uncheck('#lab-screen');
  assert(!(await d.isChecked('#lab-write')) && !(await d.isChecked('#lab-swipe')));
  await d.check('#lab-screen');
  await d.check('#lab-write');
  await d.check('#lab-swipe');
  await d.click('#lab-go');
  await waitForText(d, 'lab-info', '已授权 4');
  const key = await d.inputValue('#lab-key');
  assert.equal(key.length, 64);
  assert.equal(await d.inputValue('#lab-web'), addr);
  const targets = (
    await (
      await fetch(desktop.origin + '/api/list', { headers: { 'X-SimDeck': desktop.hash.slice(1) } })
    ).json()
  ).devices.map(({ id, session }) => ({ id, session }));
  const ctx = await browser.newContext({ locale: 'zh-CN', viewport: size });
  const p = await ctx.newPage();
  p.on('pageerror', (e) => errors.push(e.message));
  p.setDefaultTimeout(10000);
  let frames = 0,
    inputs = 0,
    skips = 0,
    unchanged = 0,
    images = 0,
    shared = 0,
    leaked = false;
  const record = (page) => {
    page.on('request', (r) => {
      if (
        r.url().includes(key) ||
        r.url().includes(desktop.hash.slice(1)) ||
        r.url().includes('/api/')
      )
        leaked = true;
      if (r.url().endsWith('/web/frame')) frames++;
      if (r.url().endsWith('/web/gesture')) inputs++;
    });
    page.on('response', (r) => {
      if (!r.url().endsWith('/web/frame')) return;
      if (r.headers()['x-shared']) shared++;
      if (r.status() === 204) {
        if (r.headers()['x-skipped']) skips++;
        else unchanged++;
      }
      if (r.status() === 200 && r.headers()['content-type'] === 'image/jpeg') images++;
    });
  };
  record(p);
  const shot = async (id) => {
    if (process.env.WEB_SHOTS)
      await p.screenshot({ path: process.env.WEB_SHOTS + '/' + engine + '-' + id + '.png' });
  };
  const connect = async (page, k) => {
    await page.fill('#key', k);
    await page.click('#join');
    await page.waitForSelector('#desk');
  };
  await p.goto(addr);
  await shot('login');
  await p.fill('#key', 'invalid');
  await p.click('#join');
  await waitForText(p, 'msg', '完整');
  await p.selectOption('#language', 'en');
  assert.equal(await p.title(), 'SimDeck · Viewer');
  assert.match(await p.innerText('#msg'), /full temporary key/);
  assert.equal(await p.innerText('#join'), 'Connect');
  await connect(p, key);
  assert.equal(await p.innerText('#status'), 'Connected');
  const viewerCanvas = await p.locator('#screen').elementHandle();
  await p.selectOption('#language', 'auto');
  assert.equal(await p.innerText('#status'), '已连接');
  assert(await viewerCanvas.evaluate((el) => el === document.getElementById('screen')));
  await p.waitForFunction(
    () => document.querySelectorAll('.thumb canvas:not([hidden])').length === 4,
  );
  await p.waitForTimeout(1100);
  await shot('wall');
  console.log(engine, 'desktop + Web, synthetic 4-up:', {
    images,
    skips,
    unchanged,
    frames,
    mode: await p.textContent('#policy'),
  });
  assert(images >= 4);
  await d.close();
  assert.equal(
    await p.evaluate(() => Object.keys(localStorage).length + Object.keys(sessionStorage).length),
    0,
  );
  const other = await ctx.newPage();
  record(other);
  other.setDefaultTimeout(10000);
  await other.goto(addr);
  await connect(other, key);
  await other.waitForSelector('#screen');
  const prev = images,
    prevShared = shared,
    prevSkips = skips;
  await p.waitForTimeout(1200);
  const fresh = images - prev - (shared - prevShared);
  assert(fresh > 0 && fresh <= 52);
  console.log(engine, 'two Web tabs, 1.2s JPEG responses:', {
    total: images - prev,
    fresh,
    shared: shared - prevShared,
    skips: skips - prevSkips,
  });
  await other.close();
  await p.bringToFront();
  await p.waitForSelector('#screen');
  const saved = p.waitForEvent('download');
  await p.click('#save');
  const download = await saved;
  assert.equal(
    fs
      .readFileSync(await download.path())
      .subarray(1, 4)
      .toString(),
    'PNG',
  );
  await download.delete();
  await p.evaluate(() => {
    Object.defineProperty(document, 'hidden', { configurable: true, value: true });
    document.dispatchEvent(new Event('visibilitychange'));
  });
  await p.waitForTimeout(180);
  assert(!(await p.isVisible('#screen')));
  const suspended = frames;
  await p.waitForTimeout(800);
  assert.equal(frames, suspended);
  await p.evaluate(() => {
    delete document.hidden;
    document.dispatchEvent(new Event('visibilitychange'));
  });
  await p.waitForSelector('#screen');
  console.log(
    engine,
    'PASS: PNG export, simulated hidden page: 0 frame requests in 800ms, visible resumes',
  );
  await p.click('.tile:nth-child(2)');
  await waitForText(p, 'name', 'test 1');
  await p.keyboard.press('ArrowRight');
  await waitForText(p, 'name', 'test 2');
  await p.fill('#query', 'no matching');
  await p.waitForSelector('#empty');
  assert(await p.isDisabled('#checks'));
  await p.fill('#query', 'test 3');
  await waitForText(p, 'count', '1/4');
  await p.click('#checks');
  await p.click('#run');
  await waitForText(p, 'summary', '通过 1 / 1');
  await p.click('#close');
  await p.fill('#query', '');
  await p.click('#checks');
  await p.click('#run');
  await waitForText(p, 'summary', '通过 4 / 4');
  await shot('check');
  await p.click('#close');
  await p.click('#pause');
  await p.waitForTimeout(150);
  const start = frames;
  await p.waitForTimeout(800);
  assert.equal(frames, start);
  await p.click('#refresh');
  await p.waitForFunction(() => !document.getElementById('refresh').disabled);
  assert(frames > start);
  assert.equal(inputs, 0);
  await p.click('#mode');
  assert(!(await p.isVisible('aside')));
  await p.click('#pause');
  fs.writeFileSync(base + 'still', '');
  const before = unchanged;
  await p.waitForTimeout(1300);
  assert(unchanged > before);
  await p.click('#arm');
  await p.waitForSelector('#screen.live');
  await p.keyboard.press('Escape');
  assert.equal(inputs, 0);
  for (const drag of [false, true]) {
    await p.click('#arm');
    await p.waitForSelector('#screen.live');
    const rect = await p.locator('#screen').boundingBox();
    assert(Math.abs(rect.width / rect.height - 0.5) < 0.01);
    const { x, y, width, height } = rect;
    await p.mouse.move(x + width * 0.5, y + height * 0.8);
    await p.mouse.down();
    if (drag) await p.mouse.move(x + width * 0.5, y + height * 0.2, { steps: 5 });
    await p.mouse.up();
    await waitForText(p, 'toast', '操作已发送');
    await p.waitForFunction(() => !document.getElementById('refresh').disabled);
  }
  assert.equal(inputs, 2);
  const trace = fs
    .readFileSync(base + '.events', 'utf8')
    .trim()
    .split('\n')
    .map((s) => s[0])
    .join('')
    .replaceAll('P', '');
  assert.match(trace, /DUDM+U$/);
  fs.unlinkSync(base + 'still');
  await p.click('#mode');
  await p.setViewportSize({ width: 375, height: 778 });
  await p.waitForTimeout(400);
  await shot('mobile');
  assert(await p.evaluate(() => document.documentElement.scrollWidth <= innerWidth));
  await p.selectOption('#language', 'en');
  assert(await p.evaluate(() => document.documentElement.scrollWidth <= innerWidth &&
    document.querySelector('#language').getBoundingClientRect().right <= innerWidth));
  await p.selectOption('#language', 'zh-CN');
  await p.setViewportSize(size);
  await ctx.setOffline(true);
  await waitForText(p, 'status', '重连');
  assert(!(await p.isVisible('#screen')));
  await ctx.setOffline(false);
  await p.waitForSelector('#screen');
  assert.equal(inputs, 2);
  await command({ op: 'take', targets: [targets[0]] });
  await waitForText(p, 'count', '3');
  await command({ op: 'revoke' });
  await p.waitForSelector('#login');
  assert.equal(await p.locator('.tile').count(), 0);
  assert(await p.evaluate(() => document.querySelector('#screen').width === 0));
  const read = await command({ op: 'grant', scopes: ['screen'], targets });
  await connect(p, read.token);
  await p.waitForSelector('#screen');
  assert(!(await p.isVisible('#arm')));
  await p.click('#exit');
  const tree = await command({ op: 'grant', scopes: ['inspect'], targets });
  await connect(p, tree.token);
  await waitForText(p, 'hint', '未授权画面');
  await p.click('#checks');
  assert(await p.isVisible('#assertion'));
  await p.click('#run');
  await waitForText(p, 'summary', '请输入');
  await p.click('#close');
  await p.click('#exit');
  await command({ op: 'revoke' });
  assert(!leaked);
  assert.deepEqual(errors, []);
  await ctx.close();
  console.log(
    engine,
    'PASS: grants, wall, search, read checks, pause, still 204, one-shot gesture trace, offline recovery, takeover, revoke, narrow layout, scope isolation',
    trace,
  );
}
// 32 independent session IDs served from the Go test server's image cache.
// Check the visible working set, not the number of VMs a host can boot.
async function largeWall(browser, engine) {
  const host = new URL(fs.readFileSync(dir + '/Durl', 'utf8'));
  const { devices } = await (
    await fetch(host.origin + '/api/list', { headers: { 'X-SimDeck': host.hash.slice(1) } })
  ).json();
  assert.equal(devices.length, 32);
  const targets = devices.map(({ id, session }) => ({ id, session }));
  const grant = await command({ op: 'grant', scopes: ['screen'], targets }, host);
  const page = await browser.newPage({ locale: 'zh-CN', viewport: { width: 1280, height: 832 } });
  const ids = new Set(),
    errors = [];
  let bad = 0,
    focuses = 0,
    revoked = false,
    rejected = 0;
  page.setDefaultTimeout(10000);
  page.on('pageerror', (e) => errors.push(e.message));
  page.on('request', (r) => {
    if (r.url().endsWith('/web/frame')) {
      const q = r.postDataJSON();
      if (q.focus) focuses++;
      ids.add(q.id);
    }
    if (/\/web\/(arm|gesture|check)$/.test(r.url())) bad++;
  });
  page.on('response', (r) => {
    if (revoked && r.url().endsWith('/web/sessions') && r.status() === 401) rejected++;
    else if (r.status() >= 400) bad++;
  });
  try {
    await page.goto(host.origin + '/watch.html');
    await page.fill('#key', grant.token);
    await page.click('#join');
    await page.waitForSelector('#screen');
    await page.waitForFunction(
      () => document.querySelectorAll('.thumb canvas:not([hidden])').length >= 4,
    );
    assert.equal(await page.locator('.tile').count(), 32);
    const top = ids.size;
    assert(top >= 4 && top <= 10);
    await page.evaluate(() => {
      const el = document.querySelector('#devices');
      el.scrollTop = el.scrollHeight;
    });
    await page.waitForSelector('.tile:last-child canvas');
    assert(
      await page.evaluate(() => document.querySelector('.tile:nth-child(2) canvas').width === 0),
    );
    const bottom = await page.locator('.thumb canvas:not([hidden])').count();
    console.log(
      engine,
      'viewport',
      { bottom, distinct: ids.size },
      await page.evaluate(() => {
        const d = document.querySelector('#devices');
        return [d.clientHeight, d.scrollHeight, d.scrollTop, d.firstChild.offsetHeight];
      }),
    );
    if (process.env.WEB_SHOTS)
      await page.screenshot({ path: process.env.WEB_SHOTS + '/' + engine + '-32.png' });
    assert(bottom > 0 && bottom <= 11 && ids.size < 24);
    await page.setViewportSize({ width: 375, height: 778 });
    await page.evaluate(() => window.scrollTo(0, document.body.scrollHeight));
    await page.waitForFunction(
      () => document.querySelector('#stage').getBoundingClientRect().bottom < 0,
    );
    await page.waitForTimeout(250);
    focuses = 0;
    ids.clear();
    await page.waitForTimeout(900);
    assert.equal(focuses, 0);
    assert(ids.size > 0 && ids.size <= 9);
    console.log(
      engine,
      'PASS: mobile offscreen viewer, focus requests and distinct wall IDs over 900ms:',
      focuses,
      ids.size,
    );
    await page.evaluate(() => window.scrollTo(0, 0));
    await page.setViewportSize({ width: 1280, height: 832 });
    await page.click('.tile:last-child');
    await page.waitForSelector('#screen');
    await page.click('#mode');
    await page.waitForTimeout(200);
    ids.clear();
    await page.waitForTimeout(900);
    assert.equal(ids.size, 1);
    await page.click('#pause');
    await page.waitForTimeout(200);
    ids.clear();
    await page.waitForTimeout(600);
    assert.equal(ids.size, 0);
    revoked = true;
    await command({ op: 'revoke' }, host);
    await page.waitForSelector('#login');
    assert.equal(await page.locator('.tile').count(), 0);
    // Expected 401 for the session heartbeat after revocation.
    assert.equal(rejected, 1);
    assert.equal(bad, 0);
    assert.deepEqual(errors, []);
    console.log(
      engine,
      'PASS: 32 cached sessions: initial distinct IDs, bottom live thumbnails, focus IDs, paused IDs:',
      top,
      bottom,
      1,
      0,
    );
  } finally {
    await page.close();
    await command({ op: 'revoke' }, host);
  }
}
(async () => {
  for (const [engine, exe] of Object.entries({
    webkit: process.env.WEBKIT_BIN,
    chromium: process.env.CHROMIUM_BIN,
  })) {
    const browser = await pw[engine].launch({ headless: true, executablePath: exe });
    try {
      if (!process.env.LARGE_ONLY) await run(browser, engine);
      await isolatedNode(browser, engine);
      await largeWall(browser, engine);
    } finally {
      await browser.close();
    }
  }
})().catch((e) => {
  console.error(String(e.stack).replace(/[a-f0-9]{15,}/gi, '...'));
  process.exitCode = 1;
});
