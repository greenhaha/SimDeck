const { test } = require('node:test');
const assert = require('node:assert/strict');
const { readFileSync } = require('node:fs');
const { join } = require('node:path');
const { runInNewContext } = require('node:vm');
const source = "const navigator = { language: 'zh-CN' };\n" +
  ['en', 'i18n', 'preview'].map((f) => readFileSync(join(__dirname, '../ui/' + f + '.js'), 'utf8')).join('\n');
function setup() {
  const env = {
    AbortController,
    URLSearchParams,
    setTimeout,
    clearTimeout,
    Blob,
    performance: { now: () => 100 },
    snapshot: { conserve: false },
    cancelAnimationFrame() {},
    window: {},
  };
  const api = runInNewContext(
    source + '\nconst prefs={...previewDefaults}; ({prefs, BurstReader, Preview, percentiles})',
    env,
  );
  const tile = Object.assign(new api.Preview(), {
    epoch: 0,
    ready: true,
    canPreview: () => true,
    edge: () => 480,
    d: { id: 'A', session: 'test' },
    schedule() {},
    mode: 'emulator',
    busy: true,
  });
  tile.boost();
  tile.busy = false;
  return { ...api, tile, env };
}
function packet(n, size = 11) {
  const buf = Buffer.alloc(32 + size);
  buf.writeUInt32BE(size);
  buf.writeUInt32BE(n * 17, 4);
  buf.write(n.toString(16).padStart(24, '0'), 8);
  buf.fill(n, 32);
  return buf;
}
test('burst framing: every split, header boundaries, only newest complete image', () => {
  const { BurstReader } = setup();
  const bytes = Buffer.concat([packet(1), packet(2), packet(3)]);
  for (let n = 1; n <= bytes.length; n++) {
    const parser = new BurstReader();
    let last;
    for (let i = 0; i < bytes.length; i += n) last = parser.push(bytes.subarray(i, i + n)) || last;
    parser.finish();
    assert.equal(parser.count, 3);
    assert.equal(last.offset, 51);
    assert.equal(last.tag, '3'.padStart(24, '0'));
    assert.deepEqual(Buffer.from(last.data), Buffer.alloc(11, 3));
  }
});
test('burst framing rejects corrupt, truncated and oversized streams', () => {
  const { BurstReader } = setup();
  for (const b of [
    Buffer.alloc(0),
    packet(1).subarray(0, 10),
    packet(1).subarray(0, 40),
    packet(0, 0),
    packet(2).fill(255, 8, 32),
    packet(4, 1048577),
    Buffer.concat(Array(31).fill(packet(1))),
    Buffer.concat(Array(9).fill(packet(1, 1048576))),
  ]) {
    const parser = new BurstReader();
    assert.throws(() => {
      parser.push(b);
      parser.finish();
    });
  }
});
test('burst opt-in, exclusive focus, power, visibility, edge and time limits', () => {
  const { prefs, tile, env } = setup();
  assert.equal(tile.wantsBurst(100), false);
  prefs.burst = true;
  assert.equal(tile.wantsBurst(100), true);
  assert.equal(tile.wantsBurst(2000), false);
  for (const [obj, key, value] of [
    [tile, 'mode', 'adb'],
    [tile, 'mode', 'simctl'],
    [tile, 'mode', undefined],
    [prefs, 'fps', 30],
    [tile, 'edge', () => 864],
    [prefs, 'equal', true],
    [env.snapshot, 'conserve', true],
    [tile, 'stale', true],
    [tile, 'canPreview', () => false],
  ]) {
    const old = obj[key];
    obj[key] = value;
    assert.equal(tile.wantsBurst(100), false);
    obj[key] = old;
  }
});
test('stream transport error cools down and restores per-frame pulls', async () => {
  const { prefs, tile, env } = setup();
  prefs.burst = true;
  let seen = [];
  env.request = async (url) => {
    seen.push(url.split('?')[0]);
    if (url.startsWith('burst')) throw Error('broken pipe');
    return { status: 204, headers: new Headers() };
  };
  await tile.capture(false);
  assert.equal(tile.busy, false);
  assert.equal(tile.retryBurst, 15100);
  await tile.capture(false);
  assert.deepEqual(seen, ['burst', 'frame']);
  assert.equal(tile.lastCheck, 100);
});
test('latest presentation closes the superseded bitmap and old session cannot paint', async () => {
  const { prefs, tile, env } = setup();
  prefs.burst = true;
  const read = [packet(1), Buffer.concat([packet(2), packet(3)])];
  let canceled = 0,
    closed = 0,
    draw,
    paint = 0;
  env.requestAnimationFrame = (fn) => {
    draw = fn;
    return 1;
  };
  env.window.createImageBitmap = env.createImageBitmap = async () => ({
    close() {
      closed++;
    },
  });
  env.request = async () => ({
    headers: new Headers({ 'X-Preview': 'emulator' }),
    body: {
      getReader() {
        return {
          read: async () => ({ done: !read.length, value: read.shift() }),
          cancel: async () => {
            canceled++;
          },
        };
      },
    },
  });
  tile.present = () => paint++;
  await tile.capture(false);
  assert.equal(tile.dropped, 2);
  assert.equal(tile.tag, '3'.padStart(24, '0'));
  assert.equal(canceled, 1);
  assert.equal(closed, 1);
  draw(120);
  assert.equal(paint, 1);
  assert.equal(closed, 2);
  read.push(packet(4));
  env.createImageBitmap = async () => {
    tile.epoch++;
    return {
      close() {
        closed++;
      },
    };
  };
  await tile.capture(false);
  assert.equal(tile.pending, null);
  assert.equal(paint, 1);
  assert.equal(closed, 3);
});
test('performance percentiles use nearest rank without mutating the time series', () => {
  const { percentiles } = setup();
  const values = Array.from({ length: 120 }, (_, i) => 120 - i);
  assert.equal(percentiles(values), '60 / 114');
  assert.equal(values[0], 120);
  assert.equal(percentiles([]), '—');
});
test('display metrics are bounded, anonymous and exclude idle intervals', () => {
  const { tile } = setup();
  tile.d = { id: 'private', name: 'personal', session: 's', os: 'Android' };
  tile.markInput(60);
  tile.noteFrame(55, 70);
  tile.noteFrame(75, 90);
  assert.equal(tile.gestures[0], 30);
  tile.idle = 5;
  tile.noteFrame(3000, 3100);
  tile.idle = 0;
  assert.equal(tile.intervals.length, 1);
  for (let j = 1; j < 130; j++) tile.noteFrame(3090 + 55 * j, 3100 + 55 * j);
  const s = tile.metrics();
  assert.equal(s.intervalMs.count, 120);
  assert.equal(s.longOver50ms, 120);
  assert.equal(s.intervalMs.p50p95p99, '55 / 55 / 55');
  assert.doesNotMatch(JSON.stringify(s), /private|personal|session/);
});
test('slow decoder keeps only the newest complete packet across network chunks', async () => {
  const { prefs, tile, env } = setup();
  prefs.burst = true;
  const read = [1, 2, 3, 4, 5].map((n) => packet(n));
  let decoded = [], active = 0, peak = 0;
  env.requestAnimationFrame = () => 1;
  env.request = async () => ({
    headers: new Headers({ 'X-Preview': 'emulator' }),
    body: { getReader: () => ({
      read: async () => ({ done: !read.length, value: read.shift() }),
      cancel: async () => {},
    }) },
  });
  env.window.createImageBitmap = env.createImageBitmap = async (blob) => {
    peak = Math.max(peak, ++active);
    await new Promise((resolve) => setImmediate(resolve));
    decoded.push(new Uint8Array(await blob.arrayBuffer())[0]);
    active--;
    return { close() {} };
  };
  await tile.capture(false);
  assert.deepEqual(decoded, [1, 5]);
  assert.equal(peak, 1);
  assert.equal(tile.dropped, 4);
  assert.equal(tile.tag, '5'.padStart(24, '0'));
});
