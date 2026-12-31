// Exercise the shipped scheduler without browser dependencies or running devices.
const { test } = require('node:test');
const assert = require('node:assert/strict');
const { readFileSync } = require('node:fs');
const { join } = require('node:path');
const { runInNewContext } = require('node:vm');
const source = "const navigator = { language: 'zh-CN' };\n" +
  ['en', 'i18n', 'preview'].map((f) => readFileSync(join(__dirname, '../ui/' + f + '.js'), 'utf8')).join('\n');

function setup(count = 2) {
  const env = {
    tiles: new Map(),
    paused: false,
    performance: { now: () => 100 },
    clamp: (n, min, max) => Math.min(max, Math.max(min, n)),
    devicePixelRatio: 2,
    setTimeout,
    clearTimeout,
    AbortController,
    URLSearchParams,
    cancelAnimationFrame() {},
  };
  const api = runInNewContext(
    source +
      '\nconst prefs = {...previewDefaults}; ({ Preview, prefs, acquireFrame, releaseFrame, assessPreviewMetrics, PreviewComparison, PreviewRound, reviewRound, background: v => previewBackground = v, wall: v => wallMode = v })',
    env,
  );
  const tiles = Array.from({ length: count }, (_, index) => {
    const t = Object.assign(new api.Preview(), {
      epoch: 0,
      zoom: 1,
      d: { id: String(index), state: 'on' },
      visible: true,
      canPreview() {
        return this.visible;
      },
      schedule() {},
      meter: {},
      input: { sync() {} },
      el: { querySelector: () => ({}) },
    });
    env.tiles.set(index, t);
    t.busy = true;
    t.status();
    t.busy = false;
    return t;
  });
  return { env, tiles, ...api };
}

test('a gesture snapshot must have enough samples on the same visible interactive tile', () => {
  const { tiles: [a, b], assessPreviewMetrics: assess } = setup();
  const host = { warning: false };
  a.mode = b.mode = 'surface';
  a.intervals = Array(30).fill(16);
  b.gestures = Array(5).fill(50);
  assert.equal(assess(host, [a.metrics(), b.metrics()]).status, 'insufficient');
  b.intervals = a.intervals;
  assert.equal(assess(host, [a.metrics(), b.metrics()]).status, 'sampled');
  b.visible = false;
  assert.equal(assess(host, [a.metrics(), b.metrics()]).status, 'insufficient');
  b.visible = true;
  b.stale = true;
  assert.equal(assess(host, [b.metrics()]).visible, 0);
  b.stale = false;
  b.thumbnail = () => true;
  assert.equal(assess(host, [b.metrics()]).visible, 0);
});

test('sampling flags pressure, missing health, retries, compatibility and unmatched gestures', () => {
  const { tiles: [t], assessPreviewMetrics: assess } = setup();
  t.mode = 'emulator';
  t.intervals = Array(30).fill(17);
  t.gestures = Array(5).fill(45);
  for (const host of [undefined, { warning: true }]) {
    assert.equal(assess(host, [t.metrics()]).status, 'limited');
  }
  for (const issue of [{ pending: true }, { missing: 1 }, { failures: 1 }, { fallbacks: 1 },
    { mode: 'adb' }, { mode: 'simctl' }]) {
    const review = assess({ warning: false }, [{ ...t.metrics(), ...issue }]);
    assert.equal(review.status, 'limited');
    assert.ok(review.reasons.length > 0);
  }
  assert.equal(assess(undefined, []).status, 'insufficient');
});

test('boost follows the latest device, expires and respects equal mode', () => {
  const {
    tiles: [a, b],
    prefs,
  } = setup();
  a.busy = b.busy = true;
  assert.deepEqual([a.plan(100), b.plan(100)], [60, 60]);
  a.boost();
  assert.deepEqual([a.plan(110), b.plan(110)], [60, 30]);
  b.boost();
  assert.deepEqual([a.plan(150), b.plan(150)], [30, 60]);
  prefs.equal = true;
  assert.equal(a.plan(150), 60);
  prefs.equal = false;
  assert.equal(a.plan(1900), 60);
  b.visible = false;
  assert.equal(a.plan(150), 60);
});

test('visible count, idle backoff and fallbacks never override a lower preset', () => {
  const { tiles, prefs } = setup(5);
  const [a] = tiles;
  assert.equal(a.plan(100), 15);
  tiles[4].visible = false;
  tiles[4].status();
  assert.equal(a.plan(100), 30);
  a.idle = 4;
  assert.equal(a.plan(100), 12);
  a.idle = 12;
  assert.equal(a.plan(100), 6);
  a.busy = true;
  a.boost();
  assert.equal(a.plan(100), 60);
  for (const mode of ['simctl', 'adb']) {
    a.mode = mode;
    prefs.fps = 60;
    assert.equal(a.plan(100), 10);
    prefs.fps = 2;
    assert.equal(a.plan(100), 2);
  }
});

test('preview sampling respects viewport, pressure, power and quality buckets', () => {
  const {
    tiles: [a],
    prefs,
  } = setup(1);
  a.pw = 800;
  a.ph = 500;
  assert.equal(a.edge(), 768);
  a.step = 3;
  assert.equal(a.edge(), 480);
  a.step = 0;
  prefs.fps = 2;
  assert.equal(a.edge(), 576);
  prefs.quality = 'light';
  assert.equal(a.edge(), 480);
  prefs.quality = 'sharp';
  a.zoom = 3;
  assert.equal(a.edge(), 1152);
});

test('display callbacks at 60 and 120 Hz do not exceed the capture budget', () => {
  for (const hz of [60, 120])
    for (const fps of [2, 30, 60]) {
      const {
        tiles: [a],
        prefs,
      } = setup(1);
      prefs.fps = fps;
      let requests = 0;
      a.feed = () => requests++;
      for (let i = 0; i < hz * 5; i++) a.clockFrame((i * 1000) / hz);
      assert.equal(requests, fps * 5);
    }
});

test('at most four active captures; release hands the slot to the oldest waiter', async () => {
  const { acquireFrame, releaseFrame } = setup();
  const order = [];
  const pending = Array.from({ length: 6 }, (_, i) => acquireFrame().then(() => order.push(i)));
  await Promise.all(pending.slice(0, 4));
  assert.deepEqual(order, [0, 1, 2, 3]);
  releaseFrame();
  await pending[4];
  assert.deepEqual(order, [0, 1, 2, 3, 4]);
  releaseFrame();
  await pending[5];
  for (let i = 0; i < 4; i++) releaseFrame();
});

test('pause during decode discards the result and releases the bitmap', async () => {
  const {
    tiles: [a],
    env,
  } = setup(1);
  let done,
    entered,
    closed = 0;
  const started = new Promise((resolve) => (entered = resolve));
  const decoded = new Promise((resolve) => (done = resolve));
  env.request = async () => ({ status: 200, headers: { get: () => null }, blob: async () => ({}) });
  env.window = env;
  env.createImageBitmap = () => {
    entered();
    return decoded;
  };
  const inFlight = a.feed();
  await started;
  a.visible = false;
  a.status();
  done({
    close() {
      closed++;
    },
  });
  await inFlight;
  assert.equal(closed, 1);
  assert.equal(a.pending, null);
  assert.equal(a.busy, false);
  assert.equal(a.stale, true);
});

test('pending frame is drawn once before the next request; wake does not race it', () => {
  const {
    tiles: [a],
  } = setup(1);
  const events = [];
  a.pending = {
    image: {
      close() {
        events.push('close');
      },
    },
  };
  a.present = () => events.push('draw');
  a.feed = () => events.push('request');
  a.wake();
  assert.deepEqual(events, []);
  a.clockFrame(101);
  assert.deepEqual(events, ['draw', 'close', 'request']);
  a.busy = true;
  a.wake();
  assert.equal(events.length, 3);
});

test('32 visible screens: bounded jobs, fast lanes reserved, no lost releases', async () => {
  const { tiles, acquireFrame, releaseFrame } = setup(32);
  let max = 0,
    slow = 0,
    peakSlow = 0,
    total = 0;
  for (const [i, t] of tiles.entries()) t.mode = i < 18 ? 'adb' : 'emulator';
  for (let round = 0; round < 50; round++) {
    const jobs = tiles.map(async (t) => {
      const slot = await acquireFrame(t);
      total++;
      if (slot.slow) slow++;
      max = Math.max(max, total);
      peakSlow = Math.max(peakSlow, slow);
      await new Promise((r) => setImmediate(r));
      total--;
      if (slot.slow) slow--;
      releaseFrame(slot);
    });
    await Promise.all(jobs);
  }
  assert.deepEqual([max, peakSlow, total, slow], [4, 2, 0, 0]);
});

test('gesture can jump ahead briefly but cannot starve old waiters', async () => {
  for (const [age, equal, expected] of [
    [79, false, 'hot'],
    [80, false, 'old'],
    [20, true, 'old'],
  ]) {
    const { tiles, acquireFrame, releaseFrame, env, prefs } = setup(6);
    prefs.equal = equal;
    const slots = await Promise.all(tiles.slice(0, 4).map(acquireFrame));
    const order = [];
    const old = acquireFrame(tiles[4]).then((slot) => {
      order.push('old');
      return slot;
    });
    tiles[5].busy = true;
    tiles[5].boost();
    const hot = acquireFrame(tiles[5]).then((slot) => {
      order.push('hot');
      return slot;
    });
    env.performance.now = () => 100 + age;
    releaseFrame(slots.pop());
    await Promise.resolve();
    assert.deepEqual(order, [expected]);
    releaseFrame(slots.pop());
    for (const slot of [...slots, await hot, await old]) releaseFrame(slot);
  }
});

test('leaving viewport cancels pending work and restores visible budget', async () => {
  const { tiles, acquireFrame, releaseFrame } = setup(16);
  const a = tiles[0];
  a.pw = 800;
  a.ph = 1600;
  assert.equal(a.plan(100), 7);
  assert.equal(a.edge(), 480);
  a.idle = 12;
  assert.equal(a.plan(100), 3);
  const slots = await Promise.all(tiles.slice(0, 4).map(acquireFrame));
  const queued = tiles.slice(4).map(acquireFrame);
  for (const t of tiles.slice(2)) {
    t.visible = false;
    t.status();
  }
  for (const slot of await Promise.all(queued)) assert.equal(slot, null);
  for (const slot of slots) releaseFrame(slot);
  a.idle = 0;
  assert.equal(a.plan(100), 60);
  assert.equal(a.edge(), 768);
});

test('16 tiles: active screen retains budget, idle peers never exceed target', () => {
  const { tiles, prefs } = setup(16);
  const a = tiles[5];
  a.busy = true;
  a.pw = 800;
  a.ph = 1600;
  a.boost();
  assert.equal(a.plan(101), 60);
  assert.equal(a.edge(), 768);
  assert.equal(tiles[0].plan(101), 5);
  prefs.fps = 2;
  for (const t of tiles) assert.equal(t.plan(101), 2);
});

test('32-card wall: 8/s total, fair FIFO, no hidden work and promotion without stale input', async () => {
  let now = 0,
    seq = 0;
  const timers = new Map(),
    tiles = new Map(),
    order = [];
  const ctx = {
    tiles,
    performance: { now: () => now },
    paused: false,
    devicePixelRatio: 2,
    clamp: (v, a, b) => Math.min(b, Math.max(a, v)),
    cancelAnimationFrame() {},
    setTimeout: (fn, ms) => {
      timers.set(++seq, { fn, at: now + ms });
      return seq;
    },
    clearTimeout: (id) => timers.delete(id),
  };
  const { Preview, setWallMode } = runInNewContext(
    source + '\nconst prefs={...previewDefaults};({Preview,setWallMode})',
    ctx,
  );
  setWallMode(true);
  for (let i = 0; i < 32; i++) {
    const t = Object.assign(new Preview(), {
      epoch: 0,
      d: { id: i, state: 'on' },
      zoom: 1,
      canPreview() {
        return !this.hidden;
      },
      input: { sync() {} },
      meter: {},
      el: {
        querySelector() {
          return {};
        },
      },
      async capture(thumb) {
        order.push([i, now, thumb, this.edge()]);
      },
    });
    tiles.set(i, t);
    t.status();
  }
  const x = tiles.get(30);
  x.hidden = true;
  x.status();
  const hot = tiles.get(31);
  hot.promote();
  assert.ok(hot.stale);
  assert.equal(hot.plan(now), 60);
  assert.equal(order[1][2], false);
  for (let i = 0; i < 40; i++) {
    await Promise.resolve();
    if (!timers.size) break;
    const [key, { fn, at }] = timers.entries().next().value;
    timers.delete(key);
    now = at;
    fn();
  }
  const bg = order.filter((r) => r[2]);
  assert.deepEqual(
    bg,
    Array.from({ length: 30 }, (_, i) => [i, i * 130, true, 192]),
  );
  assert.equal(timers.size, 0);
});

test('late active frame can overlap one pull, not multiple pulls or lost presentation', () => {
  const {
    tiles: [a],
    env,
    Preview,
  } = setup(1);
  let raf = [],
    pulls = 0,
    closed = 0,
    presented = 0;
  env.requestAnimationFrame = (cb) => raf.push(cb);
  a.schedule = Preview.prototype.schedule;
  a.busy = true;
  a.boost();
  a.busy = false;
  a.ready = true;
  a.stale = false;
  a.mode = 'emulator';
  a.pending = {
    mode: a.mode,
    image: {
      close() {
        closed++;
      },
    },
  };
  a.present = () => presented++;
  a.feed = () => {
    pulls++;
    a.busy = true;
  };
  a.next = 99;
  a.schedule();
  assert.equal(raf.length, 1);
  assert.equal(pulls, 1);
  assert.equal(a.busy, true);
  assert.ok(a.next > 116);
  raf.shift()(116);
  assert.deepEqual([presented, closed, a.pending, a.drawTick, pulls], [1, 1, null, null, 1]);
  a.visible = false;
  a.status();
  a.schedule();
  assert.equal(raf.length, 0);
});

test('changing the wall selection or leaving a tile drops queued drawings', () => {
  const {
    tiles: [a],
    env,
    Preview,
  } = setup(1);
  let closed = 0,
    drawn = 0,
    cb;
  env.requestAnimationFrame = (fn) => {
    cb = fn;
    return 0;
  };
  a.schedule = Preview.prototype.schedule;
  a.busy = true;
  a.boost();
  a.busy = false;
  a.ready = true;
  a.stale = false;
  a.mode = 'surface';
  a.pending = {
    mode: a.mode,
    image: {
      close() {
        closed++;
      },
    },
  };
  a.present = () => drawn++;
  a.feed = () => {
    a.busy = true;
  };
  a.next = 99;
  a.schedule();
  a.visible = false;
  a.status();
  cb(117);
  assert.deepEqual([closed, drawn, a.drawTick], [1, 0, null]);
});

test('under memory pressure the wall keeps only one active pull, 260ms apart', async () => {
  let now = 0,
    finish,
    timer;
  const { wallQueue, pumpWall } = runInNewContext(source + '\n({wallQueue,pumpWall})', {
    snapshot: { conserve: true },
    performance: { now: () => now },
    setTimeout(fn, ms) {
      timer = { fn, ms };
    },
    clearTimeout() {
      timer = null;
    },
  });
  const times = [];
  for (let i = 0; i < 3; i++) {
    wallQueue.add({
      canPreview: () => true,
      thumbnail: () => true,
      capture() {
        times.push(now);
        return new Promise((resolve) => {
          finish = resolve;
        });
      },
    });
  }
  pumpWall();
  now = 300;
  pumpWall();
  assert.deepEqual(times, [0]);
  finish();
  await Promise.resolve();
  assert.deepEqual(times, [0, 300]);
  finish();
  await Promise.resolve();
  assert.equal(timer.ms, 260);
  now += timer.ms;
  timer.fn();
  finish();
  await Promise.resolve();
  assert.deepEqual(times, [0, 300, 560]);
  assert.equal(wallQueue.size, 0);
});
test('pressure throttles non-primary tiles, but not equal-mode pairs', () => {
  const {
    env,
    tiles: [a, b],
    prefs,
  } = setup();
  env.snapshot = { conserve: true };
  a.busy = true;
  a.boost();
  assert.equal(a.plan(110), 60);
  assert.equal(b.plan(110), 15);
  prefs.equal = true;
  assert.equal(b.plan(110), 60);
});

test('a timed run cannot borrow earlier gestures, old sessions or an incomplete host reading', () => {
  const { tiles: [t], PreviewRound, reviewRound } = setup();
  t.mode = 'surface';
  t.d.session = 'private-generation';
  t.stale = false;
  t.gestures = Array(120).fill(999);
  t.failures = 4;
  const r = new PreviewRound(t, 100);
  t.round = r;
  t.markInput(90);
  r.frame(t, 50, 112, 0, 1);
  assert.equal(r.finish(t).pipelineMs.count, 0);
  for (let i = 0; i < 31; i++) {
    const start = 150 + i * 20;
    if (i % 6 === 0) t.markInput(start - 1);
    r.frame(t, start, start + 8, 2, 3);
  }
  r.frame(t, 20000, 20010, 0, 1);
  const row = r.finish(t);
  assert.equal(row.failures, 0);
  assert.equal(row.intervalMs.count, 30);
  assert.equal(row.gestureToDrawMs.p50p95p99, '9 / 9 / 9');
  assert.equal(row.decodeMs.p50p95p99, '3 / 3 / 3');
  assert.equal(row.pipelineMs.count, 31);
  assert.ok(!JSON.stringify(row).includes('private'));
  const normal = { warning: false };
  const health = [normal, normal];
  assert.equal(reviewRound([row], health).status, 'sampled');
  assert.equal(reviewRound([row], health, true).status, 'limited');
  assert.equal(reviewRound([row], [normal, null, normal]).status, 'limited');
  assert.equal(reviewRound([row], [normal, { warning: true }, normal]).status, 'limited');
  t.d.session = 'new';
  assert.equal(reviewRound([r.finish(t)], health).status, 'limited');
});

test('visible inactive windows yield capacity, keep user limits, and release it on focus', () => {
  const {env, prefs, tiles:[tile], background, wall} = setup();
  env.snapshot = {conserve:false};
  tile.busy = tile.ready = true;
  tile.mode = 'surface';
  tile.stale = false;
  prefs.burst = true;
  tile.boost();
  background(true);
  assert.equal(tile.plan(150), 8);
  assert.equal(tile.wantsBurst(150), false);
  env.snapshot.conserve = true;
  assert.equal(tile.plan(150), 3);
  prefs.fps = 2;
  assert.equal(tile.plan(150), 2);
  prefs.fps = 60;
  prefs.background = 'full';
  assert.equal(tile.plan(150), 60);
  prefs.background = 'auto';
  wall(true);
  assert.equal(tile.plan(150), 3);
  tile.visible = false;
  tile.status();
  tile.visible = true;
  tile.status();
  assert.equal(tile.thumbnail(), false);
  background(false);
  assert.equal(tile.plan(150), 60);
  tile.removed = true;
  tile.visible = false;
  tile.status();
  assert.equal(tile.thumbnail(), true);
});

test('comparison keeps only matched, alternating valid runs and exports no private context', () => {
  const { PreviewComparison } = setup();
  const group = new PreviewComparison();
  const run = (p95) => ({
    quality: group.next, assessment: {status:'sampled'}, durationMs: 15000,
    devices: [{id:'private', gestureToDrawMs:{count:5,p95}, intervalMs:{count:50,p95:20},
      pipelineMs:{count:51}, decodeMs:{p95:3}}, {gestureToDrawMs:{count:0}}],
  });
  assert.equal(group.next, 'auto');
  assert.ok(group.add({...run(1), assessment:{status:'limited'}},'private-session'));
  assert.equal(group.add(run(90),'private-session'), '');
  assert.equal(group.next,'light');
  assert.ok(group.add(run(2),'private-session-replaced'));
  assert.ok(group.add({...run(3), quality:'auto'},'private-session'));
  const reversed = run(5);
  reversed.devices.reverse();
  assert.ok(group.add(reversed,'private-session'));
  reversed.devices[0].gestureToDrawMs.count = 5;
  assert.ok(group.add(reversed,'private-session'));
  assert.equal(group.rows.length,1);
  assert.equal(group.report(), null);
  for (const ms of [48,42,34,62,50,85,40,52,20])
    assert.equal(group.add(run(ms),'private-session'), '');
  assert.equal(group.next,null);
  const report = group.report();
  assert.equal(report.auto.gestureP95.median,62);
  assert.equal(report.light.gestureP95.median,40);
  assert.equal(report.light.gestureP95.min,20);
  assert.equal(report.auto.gestureP95.max,90);
  assert.equal(report.rounds.length,10);
  assert.ok(!JSON.stringify(group).includes('private'));
  assert.ok(!JSON.stringify(report).includes('private'));
});
