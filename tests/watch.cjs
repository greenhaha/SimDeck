const { test } = require('node:test');
const assert = require('node:assert/strict');
const plan = require('../ui/watch-scheduler.js');

test('32 visible devices: fair rotation, one focus, hidden and busy excluded', () => {
  const group = Array.from({ length: 32 }, (_, i) => ({
    visible: i !== 3,
    focus: !i,
    started: -1,
    due: 0,
    pending: i === 1 ? 'wall' : '',
  }));
  const seen = new Set();
  for (let time = 0; time < 29 * 128; time += 128) {
    const t = plan.pick(group, time, time, false);
    assert(t && !t.focus && !t.pending && t.visible);
    seen.add(t);
    t.started = time;
  }
  assert.equal(seen.size, 29);
  assert.equal(plan.pick(group, 0, 0, true), undefined);
  assert.equal(plan.pick(group, 0, 10, false), undefined);
  group[2].pending = 'wall';
  assert.equal(plan.pick(group, 12000, 0, false), undefined);
});
test('static, driver fallback and memory pressure scheduling', () => {
  const item = { focus: true, still: 0 };
  assert.equal(plan.interval(item, false), 34);
  assert.equal(plan.interval(item, true), 68);
  assert.equal(plan.interval({ ...item, android: true }, true), 256);
  assert.equal(plan.interval({ ...item, mode: 'adb' }, false), 550);
  assert.equal(plan.interval({ ...item, mode: 'simctl' }, false), 550);
  assert.equal(plan.interval({ ...item, still: 200 }, false), 500);
  assert.equal(plan.interval({ ...item, focus: false, still: 200 }, false), 3200);
  assert.equal(plan.interval({ ...item, failures: 99 }, false), 5000);
  assert(plan.interval({ ...item, skipped: true }, true) > 68);
});
test('scaled canvas uses original pixels, rejects margins, out-of-bounds and hidden surfaces', () => {
  const rect = { left: 5, top: 15, width: 100, height: 200 };
  assert.deepEqual(plan.point(55, 115, rect, 640, 1280), [320, 640]);
  assert.deepEqual(plan.point(5, 15, rect, 640, 1280), [0, 0]);
  for (const p of [
    [105, 85],
    [5, 215],
    [0, 20],
    [15, 12],
    [NaN, 20],
  ])
    assert.equal(plan.point(...p, rect, 640, 1280), null);
  assert.equal(plan.point(20, 20, rect, 0, 0), null);
});
