const fs = require('fs'),
  assert = require('assert/strict'),
  cp = require('child_process');
const pw = require('playwright-core');
const dir = process.env.SIMDECK_QA_DIR;
const urls = ['A', 'B', 'C'].map((x) => fs.readFileSync(dir + '/' + x + 'url', 'utf8').trim());
const endpoints = urls.map((u) => new URL(u).port);
const err = [];
const studioUI = process.env.STUDIO_UI === '1';
console.log(studioUI ? 'Independent Studio routes' : 'Desktop routes');
const tab = async (p, id) => p.locator('[data-lab-tab="' + id + '"]').click();
const wait = (p, sel, txt) =>
  p.waitForFunction(([s, t]) => document.querySelector(s)?.textContent.includes(t), [sel, txt], {
    timeout: 6500,
  });
async function run(browser, engine, k) {
  const p = await browser.newPage({ locale: 'zh-CN', viewport: { width: 1310, height: 872 }, deviceScaleFactor: 1 });
  p.setDefaultTimeout(7500);
  p.on('pageerror', (e) => err.push(e.message));
  await p.goto(urls[k]);
  await p.waitForFunction(() => [...tiles.values()].some((t) => t.ready && !t.stale), null, {
    timeout: 12000,
  });
  // Switch while paused. Rebuilding the preview would drop frames and the input session.
  const image = await p.locator('.tile canvas').first().elementHandle();
  await p.click('#pause');
  await p.click('[data-act=settings]');
  await p.click('[data-section=general]');
  await p.selectOption('[data-pref=language]', 'en');
  assert.equal(await p.getAttribute('html', 'lang'), 'en');
  assert.equal(await p.evaluate(() => document.activeElement.dataset.pref), 'language');
  assert.equal(await p.innerText('h1'), 'Device overview');
  assert.equal(await p.getAttribute('#lock', 'aria-label'), 'Lock device input');
  assert.equal(await p.getAttribute('#pause', 'aria-label'), 'Resume live previews');
  assert.equal(await p.getAttribute('.tile [data-act=focus]', 'aria-label'), 'Focus device');
  assert(await image.evaluate((el) => el === document.querySelector('.tile canvas')));
  assert(await p.evaluate(() => paused));
  await p.selectOption('[data-pref=language]', 'zh-CN');
  assert.equal(await p.getAttribute('#query', 'placeholder'), '搜索模拟器');
  await p.click('#dialog [data-act=cancel]');
  await p.click('#pause');
  await p.waitForFunction(() => [...tiles.values()].some((t) => t.ready && !t.stale));
  await p.evaluate(() => showLab());
  await tab(p, 'reports');
  await wait(p, '#lab-recovery', '未开启');
  await p.locator('#lab-recovery button').first().click();
  await wait(p, '#lab-recovery', '已开启');
  await tab(p, 'script');
  await p.locator('#lab-go').click();
  await wait(p, '#lab-info', '通过 1 / 1');
  await wait(p, '#lab-recovery', '本机摘要 1 条');
  await p.locator('#lab-recovery summary').click();
  await wait(p, '.receipt-list', '通过 1/1');
  assert.equal(JSON.parse(await p.inputValue('#lab-data')).results[0].ok, true);
  await tab(p, 'script');
  await p.fill(
    '#lab-steps',
    JSON.stringify([{ op: 'swipe', point: [5000, 8000, 5000, 2000], ms: 370 }]),
  );
  await p.click('#lab-go');
  await wait(p, '#lab-info', '请先勾选');
  await p.check('#lab-permit');
  await p.fill('#lab-steps', '[{"op":"frame"}]');
  assert.equal(await p.isChecked('#lab-permit'), false);
  await p.click('#lab-exit');
  await p.reload();
  await p.waitForFunction(() => [...tiles.values()].some((t) => t.ready && !t.stale));
  await p.evaluate(() => showLab());
  await tab(p, 'reports');
  await wait(p, '#lab-recovery', '本机摘要 1 条');
  const b = p.locator('#lab-recovery button').first();
  await b.click();
  assert.equal(await b.textContent(), '确认关闭并删除');
  await b.click();
  await wait(p, '#lab-recovery', '未开启');
  await p.click('#lab-exit');
  await p.evaluate(() => settings());
  await p.waitForFunction(() => document.querySelector('#resourceStats')?.metrics?.rssMiB > 0);
  await p.waitForTimeout(3100);
  const metrics = await p.evaluate(() => ({
    device: [...tiles.values()][0].metrics(),
    host: document.querySelector('#resourceStats').metrics,
  }));
  assert.ok(metrics.device.pipelineMs.count > 0 && metrics.device.pipelineMs.count <= 120);
  assert.equal(metrics.device.failures, 0);
  assert.ok(!JSON.stringify(metrics).includes('synthetic'));
  // Never write to the workstation clipboard, even if browser permissions allow it.
  await p.evaluate(() => {
    Object.defineProperty(navigator, 'clipboard', {
      configurable: true,
      value: { writeText: async (s) => { window.__qaPerf = JSON.parse(s); } },
    });
  });
  try {
    await p.click('#copy-perf');
    await wait(p, '#perf-review', '滑动样本不足');
    const exported = await p.evaluate(() => window.__qaPerf);
    assert.equal(exported.assessment.status, 'insufficient');
    assert.ok(!JSON.stringify(exported).includes('synthetic'));
    assert.ok(exported.devices.every((d) => !('id' in d || 'name' in d || 'serial' in d)));
    await p.click('#run-start');
    await p.waitForSelector('#run-stop');
    await p.waitForFunction(() => [...tiles.values()][0].round?.pipeline.length >= 2);
    const early = engine === 'chromium';
    if (early) await p.click('#run-stop');
    else {
      // The synthetic Controls process logs events; no real devices here.
      const box = await p.locator('.tile canvas').boundingBox();
      const x = box.x + box.width / 2;
      for (let i=0; i<6; i++) {
        await p.waitForFunction(() => [...tiles.values()][0].input.enabled());
        await p.mouse.move(x, box.y + box.height * 0.75);
        await p.mouse.down();
        await p.waitForTimeout(130);
        await p.mouse.move(x, box.y + box.height * 0.3, {steps:5});
        await p.mouse.up();
        await p.waitForTimeout(320);
      }
    }
    await p.waitForFunction(() => lastRun != null, null, { timeout: 22000 });
    await p.evaluate(() => settings());
    await p.click('#run-copy');
    const run = await p.evaluate(() => window.__qaPerf);
    assert.equal(run.type, 'simdeck-preview-round-v1');
    if (early) assert.equal(run.assessment.status, 'insufficient');
    else {
      assert.ok(run.devices[0].gestureToDrawMs.count>=5);
      assert.notEqual(run.assessment.status, 'insufficient');
      if (run.hosts.some((h)=>h?.warning)) assert.equal(run.assessment.status,'limited');
      console.log(engine, 'synthetic input to next draw (NOT device latency):',run.assessment.status,JSON.stringify(run.devices[0].gestureToDrawMs));
    }
    assert.ok(!JSON.stringify(run).includes('synthetic'));
    assert.ok(run.devices[0].decodeMs.count >= 2);
    assert.ok(run.hosts.length >= 2 && run.hosts[0].capture.reads > 0);
    assert.ok(early ? run.durationMs < 15000 : run.durationMs >= 14990);
    console.log(engine, 'Anonymous time-boxed run PASS', run.durationMs, 'ms, draws', run.devices[0].pipelineMs.count);
    // Re-render an earlier diagnostic in the new language, without changing its JSON.
    await p.click('[data-section=general]');
    await p.selectOption('[data-pref=language]', 'en');
    await p.click('[data-section=performance]');
    assert.doesNotMatch(await p.innerText('#run-summary'), /\p{Script=Han}/u);
    await p.click('#run-copy');
    assert.deepEqual(await p.evaluate(() => window.__qaPerf), run);
    await p.click('[data-section=general]');
    await p.selectOption('[data-pref=language]', 'zh-CN');
    await p.click('[data-section=performance]');
    assert.match(await p.innerText('#run-summary'), /上轮/);
    const original = await p.evaluate(() => prefs.quality);
    await p.click('#run-ab');
    await p.waitForSelector('#run-stop');
    assert.equal(await p.evaluate(() => samplingQuality), 'auto');
    if (!early) await p.waitForFunction(() => [...tiles.values()][0].round?.pipeline.length > 0);
    await p.click('#run-stop');
    await p.waitForFunction(() => !activeRun);
    assert.deepEqual(await p.evaluate(() =>
      [prefs.quality, !samplingQuality, comparison.rows.length]), [original, true, 0]);
    console.log(engine, 'A/B interruption and preference restore PASS');

  } finally {
    await p.evaluate(() => {
      delete navigator.clipboard;
      delete window.__qaPerf;
    });
  }
  console.log(engine, 'UI recovery/frame/consent/delete/diagnostics/anonymous-review PASS', JSON.stringify(metrics));
  await p.evaluate(() => cancel());
  await p.evaluate(() => showLab());
  await tab(p, 'script');
  await p.click('#lab-record');
  await p.waitForFunction(() => [...tiles.values()][0].input.enabled());
  const { x, y, width, height } = await p.locator('.tile canvas').boundingBox();
  await p.mouse.move(x + width / 2, y + height * 0.8);
  await p.mouse.down();
  await p.waitForTimeout(170);
  await p.mouse.move(x + width / 2, y + height * 0.25, { steps: 6 });
  await p.mouse.up();
  await p.waitForFunction(() => recordingSteps?.steps.some((s) => s.op === 'swipe'));
  await p.evaluate(() => showLab());
  const swipe = JSON.parse(await p.inputValue('#lab-steps')).find((s) => s.op === 'swipe');
  assert.ok(swipe.point[1] > 7200 && swipe.point[3] < 3300);
  const base = dir + '/' + ['A', 'B'][k];
  fs.writeFileSync(base + 'still', '');
  await p.waitForTimeout(240);
  await p.fill('#lab-steps', JSON.stringify([swipe]));
  await p.check('#lab-permit');
  await p.click('#lab-go');
  await wait(p, '#lab-info', '通过 1 / 1');
  assert.equal(await p.isChecked('#lab-permit'), false);
  const trace = fs
    .readFileSync(base + '.events', 'utf8')
    .trim()
    .split('\n')
    .map((line) => line[0])
    .join('')
    .replaceAll('P', '');
  assert.match(trace, engine === 'webkit' ? /^(DM*U){7}DM+U$/ : /^DM*UDM+U$/);
  fs.unlinkSync(base + 'still');
  console.log(engine, 'record and replay swipe via simulated Controls PASS', trace);
  await tab(p, 'grant');
  assert.equal(await p.inputValue('#lab-ttl'), '15');
  await p.check('#lab-isolated');
  assert.equal(await p.inputValue('#lab-ttl'),'1');
  assert.ok(await p.isHidden('#open-web'));
  await p.selectOption('#lab-ttl','5');
  await p.check('#lab-write');
  assert.equal(await p.inputValue('#lab-ttl'),'1');
  await p.uncheck('#lab-write');
  await p.click('#lab-go');
  await p.waitForSelector('[data-revoke-task]');
  const taskToken = await p.inputValue('#lab-key');
  assert.ok(taskToken.length > 10);
  // Use the same shipped client and the production HTTP authorization paths,
  // not just the grant list in the administrator UI.
  const taskHealth = (active) => {
    const result = cp.spawnSync(
      process.env.FLEET_BIN || dir + '/simfleet',
      ['-node', 'SCOPE=' + endpoints[k], '-tool', 'health'],
      { env: { SIMFLEET_SCOPE: taskToken }, encoding: 'utf8', timeout: 10000 },
    );
    assert.equal(result.status, active ? 0 : 1);
    assert.ok(!result.stdout.includes(taskToken) && !result.stderr.includes(taskToken));
    const [row] = JSON.parse(result.stdout);
    assert.equal(row.ok, active);
    if (active) {
      assert.equal(row.data.devices, 1);
      assert.equal(row.data.screen, 1);
      assert.equal(row.data.tap, 0);
    } else assert.ok(!row.data);
  };
  taskHealth(true);
  const viewerResponse = await fetch(new URL('/web/sessions', urls[k]), {
    method: 'POST',
    headers: { 'Content-Type': 'application/json', Authorization: 'Bearer ' + taskToken },
    body: '{}',
    signal: AbortSignal.timeout(5000),
  });
  assert.equal(viewerResponse.status, 401);
  await viewerResponse.body?.cancel();
  await p.click('[data-revoke-task]');
  await wait(p,'#lab-info','已撤销独立任务');
  await p.waitForSelector('#lab-secret', {state:'hidden'});
  assert.equal(await p.inputValue('#lab-key'),'');
  taskHealth(false);
  await p.click('#lab-audit-refresh');
  await wait(p, '#lab-audit', '签发只读');
  await wait(p, '#lab-audit', '读取 · 已返回');
  assert.ok(!(await p.innerText('#lab-audit')).includes(taskToken));
  await p.uncheck('#lab-isolated');
  assert.equal(await p.inputValue('#lab-ttl'),'15');
  console.log(engine,'Isolated MCP task: TTL, simfleet scoped read, Viewer denied, revoked read denied, audit PASS');
  await p.selectOption('#lab-ttl', '5');
  await p.click('#lab-go');
  await wait(p, '#lab-info', '已授权');
  const ttl = await p.evaluate(() => Number(document.querySelector('#lab-secret').dataset.until) - Date.now());
  assert(ttl > 285000 && ttl <= 300000);
  console.log(engine, 'Grant TTL: default 15 → issued 5 minutes PASS');
  let token = await p.inputValue('#lab-key');
  assert(token.length > 10);
  if (studioUI) {
    const opened = p.context().waitForEvent('page', { timeout: 6000 });
    await p.click('#open-web');
    const viewer = await opened;
    viewer.setDefaultTimeout(7000);
    await viewer.waitForSelector('#key');
    assert.equal(await viewer.evaluate(() => sessionStorage.length), 0);
    assert.equal(await viewer.evaluate(() => window.opener === null), true);
    await viewer.fill('#key', token);
    await viewer.click('#join');
    await viewer.waitForSelector('#desk');
    await viewer.close();
    await p.bringToFront();
    console.log(
      engine,
      'Studio → isolated Viewer: no opener, no inherited session, grant accepted PASS',
    );
  }
  return { token, p };
}
async function wall(browser) {
  const p = await browser.newPage({ locale: 'zh-CN', viewport: { width: 1392, height: 920 } });
  p.on('pageerror', (e) => err.push(e.message));
  const inputs = [];
  p.on('request', (r) => {
    if (r.method() !== 'POST') return;
    const name = new URL(r.url()).pathname;
    if (studioUI && name === '/studio/session') return;
    if (studioUI && name === '/api/activity' && r.postData() === '{}') return;
    if (name === '/api/action' && r.postDataJSON()?.op === 'connect') return;
    inputs.push(name);
  });
  await p.goto(urls[2]);
  await p.waitForFunction(() => tiles.size === 4);
  await p.evaluate(() => applyPreferences({ wall: 'always' }));
  await p.waitForFunction(() => wallMode && [...tiles.values()].every((t) => t.ready && !t.stale));
  if (studioUI && process.env.WEB_SHOTS)
    await p.screenshot({ path: process.env.WEB_SHOTS + '/webkit-studio-wall.png' });
  const rounds = Number(process.env.WALL_ROUNDS || 4);
  assert.ok(Number.isInteger(rounds) && rounds >= 4 && rounds <= 80);
  const samples = [],
    checkpoints = [];
  const start = Date.now();
  for (let i = 0; i < rounds; i++) {
    const next = p.locator('.tile canvas').nth(i % 4);
    assert.ok(await next.evaluate((c) => c.closest('.tile').classList.contains('thumbnail')));
    const id = await next.evaluate((c) => c.closest('.tile').dataset.id);
    await next.click();
    await p.waitForFunction(
      (id) => {
        const t = tiles.get(id);
        return !t.thumbnail() && t.ready && !t.stale;
      },
      id,
      { timeout: 5000 },
    );
    await p.waitForTimeout(1550);
    const stats = await p.evaluate(() => [...tiles.values()].map((t) => t.metrics()));
    const live = stats.filter((s) => !s.thumbnail);
    assert.equal(live.length, 1);
    assert.ok(live[0].intervalMs.count > 0);
    assert.ok(
      stats.every((s) => s.failures === 0 && s.fallbacks === 0 && s.intervalMs.count <= 120),
    );
    samples.push(live[0].intervalMs.p50p95p99);
    if (!i || (i + 1) % 10 === 0 || i + 1 === rounds) {
      const { rssMiB, hostSwapMiB, warning, feeds } = await p.evaluate(
        async () => await (await request('diagnostics')).json(),
      );
      assert.equal(feeds, 4);
      checkpoints.push({
        after: i + 1,
        rssMiB,
        hostSwapMiB,
        warning,
        requests: stats.reduce((n, t) => n + t.requests, 0),
        longInLatestWindow: live[0].longOver50ms,
      });
    }
  }
  const selected = await p.evaluate(() => lead.d.id);
  await p.evaluate(() => {
    window.dispatchEvent(new Event('blur'));
  });
  assert.ok(await p.evaluate(() => previewBackground && lead.plan(performance.now()) <= 8));
  await p.evaluate(() => {
    window.dispatchEvent(new Event('focus'));
    applyPreferences({background:'pause'});
    window.dispatchEvent(new Event('blur'));
  });
  assert.ok(await p.evaluate(() => [...tiles.values()].every((t) => t.asleep && !t.canPreview())));
  await p.evaluate(() => window.dispatchEvent(new Event('focus')));
  await p.waitForFunction((id) => lead?.d.id === id && !lead.thumbnail() &&
    !lead.asleep && lead.ready && !lead.stale, selected);
  console.log('Wall: idle limit, background pause, promotion preserved on resume PASS');
  assert.deepEqual(inputs, []);
  console.log(
    '4 synthetic feeds: wall promotions, no device writes, no capture errors PASS',
    JSON.stringify({
      rounds,
      seconds: (Date.now() - start) / 1000,
      checkpoints,
      activeIntervalMs: samples.slice(-4),
    }),
  );
  await p.close();
}
(async () => {
  let bs = [];
  try {
    for (const [engine, exe] of Object.entries({
      webkit: process.env.WEBKIT_BIN,
      chromium: process.env.CHROMIUM_BIN,
    })) {
      const browser = await pw[engine].launch({ headless: true, executablePath: exe });
      bs.push(browser);
      bs[bs.length - 1].data = await run(browser, engine, bs.length - 1);
    }
    const step = { op: 'frame' };
    const tmp = fs.mkdtempSync(dir + '/mcp-');
    const file = tmp + '/cases.json',
      cpfile = tmp + '/resume.json';
    fs.writeFileSync(
      file,
      JSON.stringify(Array.from({ length: 6 }, (_, i) => ({ id: 'demo-' + i, steps: [step] }))),
    );
    const exe = process.env.FLEET_BIN || dir + '/simfleet';
    const test = (name, keys, status) => {
      const result = cp.spawnSync(
        exe,
        [
          '-node',
          'A=' + endpoints[0],
          '-node',
          'B=' + endpoints[1],
          '-suite',
          file,
          '-checkpoint',
          cpfile,
          '-retry',
          '1',
          '-preflight',
          '-verify-cached',
          '-parallel',
          '2',
        ],
        { env: { SIMFLEET_A: keys[0], SIMFLEET_B: keys[1] }, encoding: 'utf8', timeout: 30000 },
      );
      if (result.status !== status)
        throw Error(name + ': ' + result.status + ' ' + result.stdout + ' ' + result.stderr);
      const rows = JSON.parse(result.stdout);
      for (const r of rows.filter((r) => r.cached)) { assert.equal(!!r.sessionsVerified,r.ok); assert.equal(r.attempts,0); }
      const passed = rows.filter((r) => r.ok).length,
        cached = rows.filter((r) => r.cached).length;
      console.log(
        'CLI -> two local SimDeck MCP nodes:',
        name,
        JSON.stringify({
          status,
          passed,
          cached,
          attempts: rows.reduce((n, r) => n + r.attempts, 0),
        }),
      );
      assert.deepEqual(
        rows.map((r) => r.node),
        ['A', 'B', 'A', 'B', 'A', 'B'],
      );
      return { passed, cached };
    };
    const keys = bs.map((b) => b.data.token);
    const health = cp.spawnSync(exe, ['-tool', 'health', '-node', 'A='+endpoints[0], '-node', 'B='+endpoints[1]],
      {env: {SIMFLEET_A: keys[0], SIMFLEET_B: 'invalid-test-authorization'}, encoding:'utf8', timeout:10000});
    assert.equal(health.status,1);
    const [a,bad] = JSON.parse(health.stdout);
    assert.equal(a.ok,true);
    assert.equal(a.data.screen,1);
    assert.equal(bad.ok,false);
    assert.ok(!bad.data && !/session|demo|synthetic|token/.test(health.stdout));
    console.log('Fleet health: authorized + unauthorized isolated', JSON.stringify(a.data));
    const watch = cp.spawnSync(exe,
      ['-tool','health','-watch','1s','-count','2','-node','A='+endpoints[0],'-node','B='+endpoints[1]],
      {env:{SIMFLEET_A:keys[0],SIMFLEET_B:'invalid-test-authorization'}, encoding:'utf8',timeout:10000});
    assert.equal(watch.status, 1);
    assert.ok(!watch.stdout.includes(keys[0]) && !/demo|synthetic|token/.test(watch.stdout));
    const states = watch.stdout.trim().split('\n').map((line) =>
      JSON.parse(line).nodes.map((n) => n.state));
    assert.deepEqual(states, [['ok','blocked'],['ok','blocked']]);
    console.log('Fleet watch: isolated 2-round checks with one blocked node PASS');
    assert.deepEqual(test('B unauthorized', [keys[0], 'invalid-test-authorization'], 1), {
      passed: 3,
      cached: 0,
    });
    assert.deepEqual(test('resume B', keys, 0), { passed: 6, cached: 3 });
    assert.deepEqual(test('validate cached sessions', keys, 0), { passed: 6, cached: 6 });
    assert.deepEqual(test('cached but B revoked', [keys[0], 'invalid-test-authorization'], 1), { passed: 3, cached: 6 });
    assert.ok(!/demo|steps|frame|synthetic/.test(fs.readFileSync(cpfile, 'utf8')));
    fs.rmSync(tmp, { recursive: true });
    for (const b of bs) {
      await b.data.p.click('#lab-revoke');
      await wait(b.data.p, '#lab-info', '已撤销');
      await b.data.p.close();
    }
    await wall(bs[0]);
    assert.deepEqual(err, []);
    console.log('No page errors. Both grants revoked. PASS');
  } finally {
    for (const b of bs) await b.close();
  }
})().catch((e) => {
  console.error(String(e.stack).replace(/[a-f0-9]{15,}/gi, '...'));
  process.exitCode = 1;
});
