'use strict';
// No timers or DOM here. One focus, plus one round-robin wall budget per page.
const WatchPlan = {
  pick(items, now, wallAt, pressure) {
    const limit = pressure ? 1 : 2;
    if (now < wallAt || items.filter((t) => t.pending === 'wall').length >= limit) return;
    let next;
    for (const t of items) {
      if (!t.visible || t.focus || t.pending || t.due > now) continue;
      if (!next || t.started < next.started) next = t;
    }
    return next;
  },
  interval({ focus, still, mode, android, failures, skipped }, pressure) {
    if (failures) return Math.min(5000, 300 * 2 ** Math.min(5, failures));
    const base = focus && !android ? 34 : 128;
    const floor = mode === 'adb' || mode === 'simctl' ? 550 : base * (pressure ? 2 : 1);
    if (skipped) return floor + 12;
    return Math.max(
      floor,
      Math.min(focus ? 500 : 3200, base * 2 ** Math.floor(Math.min(15, still) / 3)),
    );
  },
  point(x, y, rect, width, height) {
    const u = (x - rect.left) / rect.width,
      v = (y - rect.top) / rect.height;
    if (!(u >= 0 && u < 1 && v >= 0 && v < 1 && width > 0 && height > 0)) return null;
    return [Math.floor(u * width), Math.floor(v * height)];
  },
};
if (typeof module !== 'undefined') module.exports = WatchPlan;
