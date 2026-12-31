const { test } = require('node:test');
const assert = require('node:assert/strict');
const fs = require('node:fs');
const vm = require('node:vm');
const path = require('node:path');

function recorder(ios = false) {
  const ctx = vm.createContext({
    navigator: { language: 'zh-CN' },
    clamp: (x, min, max) => Math.min(max, Math.max(min, x)),
    notify() {},
  });
  for (const f of ['en', 'i18n', 'lab'])
    vm.runInContext(fs.readFileSync(path.join(__dirname, '../ui/' + f + '.js'), 'utf8'), ctx);
  vm.runInContext(`syncLab=()=>{};recordingSteps={id:"d",session:"s",steps:[],elapsed:0};`, ctx);
  return {
    input(op, points, at, session = 's') {
      ctx.recordStep(
        { ios, t: { width: 1001, height: 2001 } },
        { id: 'd', session, op, points, at },
      );
    },
    steps() {
      return JSON.parse(vm.runInContext('JSON.stringify(recordingSteps.steps)', ctx));
    },
  };
}
test('Record only completed short taps for the original session', () => {
  const r = recorder();
  r.input('tap', [100, 0], 0, 'stale');
  r.input('key', [10], 0);
  r.input('swipe', [0, 0, 1, 1], 10);
  r.input('down', [0, 0], 20);
  r.input('move', [80, 80], 40);
  r.input('up', [0, 0], 50);
  r.input('down', [0, 0], 60);
  r.input('up', [0, 0], 500);
  r.input('down', [0, 0], 550);
  r.input('release', [], 560);
  r.input('up', [0, 0], 570);
  assert.deepEqual(r.steps(), []);
  r.input('down', [500, 1000], 600);
  r.input('up', [500, 1000], 650);
  r.input('tap', [1000, 0], 750);
  assert.deepEqual(r.steps(), [
    { op: 'tap', point: [5000, 5000] },
    { op: 'wait', ms: 100 },
    { op: 'tap', point: [9999, 0] },
  ]);
});
test('iOS recorder normalizes coordinates and bounds duration and count', () => {
  const r = recorder(true);
  for (let i = 0; i < 45; i++) r.input('tap', [500000, 1000000], i * 15000);
  const steps = r.steps();
  assert.equal(steps.length, 40);
  assert.deepEqual(steps[0].point, [5000, 9999]);
  assert.equal(
    steps.reduce((n, v) => n + (v.ms || 0), 0),
    30000,
  );
});
test('swipe recorder bounds gaps, never converts a loop into a tap', () => {
  const r = recorder();
  r.input('tap', [0, 0], 0);
  r.input('down', [100, 200], 100);
  r.input('move', [500, 500], 200);
  r.input('up', [900, 1800], 400);
  r.input('swipe', [500, 1000, 1000, 0, 220], 800);
  r.input('down', [0, 0], 900);
  r.input('move', [900, 900], 950);
  r.input('up', [0, 0], 1000);
  assert.deepEqual(r.steps(), [
    { op: 'tap', point: [0, 0] },
    { op: 'wait', ms: 100 },
    { op: 'swipe', point: [1000, 1000, 8999, 8999], ms: 300 },
    { op: 'wait', ms: 180 },
    { op: 'swipe', point: [5000, 5000, 9999, 0], ms: 220 },
  ]);
});
test('iOS swipe recordings never exceed 30 seconds', () => {
  const r = recorder(true);
  for (let n = 0; n < 12; n++) {
    r.input('down', [0, 0], n * 3000);
    r.input('up', [1e6, 1e6], n * 3000 + 3000);
  }
  assert.equal(r.steps().length, 10);
  assert.deepEqual(r.steps()[0].point, [0, 0, 9999, 9999]);
});
