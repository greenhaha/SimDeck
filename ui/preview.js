'use strict';
// Schedule capture against the display clock, not the previous JPEG's completion.
// Each visible tile has just one capture and one pending presentation at most.
let lead,
  boostUntil = 0;
// A covered tab never pulls frames. A visible, inactive window can still
// be useful as a monitor, but must not compete with an active gesture.
let previewBackground = typeof document !== 'undefined' && document.hasFocus?.() === false;
let samplingQuality;
function previewLimit() {
  if (!previewBackground || prefs.background === 'full') return prefs.fps;
  return Math.min(prefs.fps, typeof snapshot !== 'undefined' && snapshot.conserve ? 3 : 8);
}
const previewDefaults = {
  background: 'auto',
  burst: false,
  wall: 'auto',
  fps: 60,
  equal: false,
  quality: 'auto',
  meter: false,
};
const channels = {
  get surface() { return tr('iOS · 快速'); },
  get simctl() { return tr('iOS · 兼容'); },
  get emulator() { return tr('Android · 实时'); },
  get adb() { return tr('Android · 兼容'); },
};
// Membership changes only on state/visibility events, not on every animation frame.
const visiblePreviews = new Set();
// In wall mode a thumbnail is an observation, never a touch target.
// Stagger requests across the whole window, including cold tiles whose
// eventual transport is unknown. A stalled screenshot cannot take the hot slot.
let wallMode = false,
  wallTimer,
  wallNext = 0,
  wallBusy = 0;
const wallQueue = new Set();
function pumpWall() {
  clearTimeout(wallTimer);
  const conserve = typeof snapshot !== 'undefined' && snapshot.conserve;
  if (!wallQueue.size || wallBusy >= (conserve ? 1 : 2)) return;
  const wait = wallNext - performance.now();
  if (wait > 0) {
    wallTimer = setTimeout(pumpWall, Math.ceil(wait));
    return;
  }
  const tile = wallQueue.values().next().value;
  wallQueue.delete(tile);
  if (!tile.canPreview() || !tile.thumbnail()) return pumpWall();
  wallBusy++;
  wallNext = performance.now() + (conserve ? 260 : 130);
  tile.capture(true).finally(() => {
    wallBusy--;
    pumpWall();
  });
  pumpWall();
}
function setWallMode(value) {
  if (value === wallMode) return;
  wallMode = value;
  lead = null;
  for (const t of tiles.values()) t.transitionView();
}

const frameQueue = [];
let activeFrames = 0,
  slowFrames = 0;
const compatible = (t) => t?.mode === 'adb' || t?.mode === 'simctl';
function acquireFrame(tile) {
  const slow = compatible(tile);
  if (activeFrames < 4 && (!slow || slowFrames < 2)) {
    activeFrames++;
    if (slow) slowFrames++;
    return Promise.resolve({ slow });
  }
  return new Promise((resolve) => frameQueue.push({ tile, resolve, slow, at: performance.now() }));
}
function cancelQueued(tile) {
  const i = frameQueue.findIndex((item) => item.tile === tile);
  if (i >= 0) frameQueue.splice(i, 1)[0].resolve(null);
}
function releaseFrame(slot) {
  activeFrames--;
  if (slot?.slow) slowFrames--;
  if (!frameQueue.length) return;
  // Prefer the active gesture, but never bypass a runnable waiter older than 80 ms.
  const now = performance.now();
  let i = frameQueue.findIndex((item) => !item.slow || slowFrames < 2);
  if (i < 0) return;
  if (lead && !prefs.equal && now < boostUntil && now - frameQueue[i].at < 80) {
    const hot = frameQueue.findIndex(
      (item) => item.tile === lead && (!item.slow || slowFrames < 2),
    );
    if (hot >= 0) i = hot;
  }
  const next = frameQueue.splice(i, 1)[0];
  activeFrames++;
  if (next.slow) slowFrames++;
  next.resolve({ slow: next.slow });
}
async function decodeFrame(blob) {
  if (window.createImageBitmap) {
    try {
      return await createImageBitmap(blob);
    } catch {
      /* Older WebKit decoders */
    }
  }
  const image = new Image();
  const url = URL.createObjectURL(blob);
  try {
    image.src = url;
    await image.decode();
    return image;
  } finally {
    URL.revokeObjectURL(url);
  }
}
// Bounded incremental parser. HTTP chunks can split or combine packets.
// Only pass the newest complete JPEG in each chunk to the decoder.
class BurstReader {
  header = new Uint8Array(32);
  used = 0;
  count = 0;
  total = 0;
  push(bytes) {
    let latest;
    while (bytes.length) {
      const buf = this.payload || this.header;
      const take = Math.min(bytes.length, buf.length - this.used);
      buf.set(bytes.subarray(0, take), this.used);
      bytes = bytes.subarray(take);
      this.used += take;
      if (this.used !== buf.length) break;
      this.used = 0;
      const h = new DataView(this.header.buffer);
      if (!this.payload) {
        const size = h.getUint32(0);
        this.total += size;
        if (!size || size > 1048576 || this.total > 8388608 || ++this.count > 30)
          throw Error(tr('帧超限'));
        this.payload = new Uint8Array(size);
      } else {
        const tag = String.fromCharCode(...this.header.subarray(8));
        if (!/^[0-9a-f]{24}$/.test(tag)) throw Error(tr('帧标识错误'));
        latest = { tag, offset: h.getUint32(4), data: buf };
        this.payload = null;
      }
    }
    return latest;
  }
  finish() {
    if (!this.count || this.used || this.payload) throw Error(tr('没有完整画面'));
  }
}
function percentiles(values, ranks = [0.5, 0.95]) {
  if (!values?.length) return '—';
  const sorted = values.slice().sort((a, b) => a - b);
  return ranks.map((n) => Math.round(sorted[Math.ceil(n * sorted.length) - 1])).join(' / ');
}
// Export-time sanity checks only. Never combine one screen's gestures with
// another screen's frames or treat overlapping rolling windows as benchmark runs.
// Keep the original diagnostic strings in exported data. Translate only at display time.
function assessPreviewMetrics(host, devices) {
  const live = devices.filter((d) => d.visible && !d.thumbnail);
  const touched = live.filter((d) => d.gestureToDrawMs.count || d.pending || d.missing);
  const insufficient =
    !touched.length || touched.some((d) => d.intervalMs.count < 30 || d.gestureToDrawMs.count < 5);
  const reasons = [];
  if (!live.length) reasons.push('请恢复预览，选中一台设备并保持画面可见。');
  else if (insufficient)
    reasons.push('请在同一画面连续滑动，至少收集 30 个绘制间隔和 5 次有效输入。');
  if (host?.warning == null) reasons.push('资源状态未知，请稍后重试。');
  else if (host.warning) reasons.push('主机正在降载，请减小负载后重测。');
  if (live.some((d) => d.mode !== 'surface' && d.mode !== 'emulator'))
    reasons.push('有画面未使用快速通道，请分开比较。');
  if (live.some((d) => d.failures || d.fallbacks || d.pending || d.missing))
    reasons.push('存在取帧失败、回退或未配对输入，请检查各屏计数。');
  return {
    status: insufficient ? 'insufficient' : reasons.length ? 'limited' : 'sampled',
    visible: live.length,
    touched: touched.length,
    reasons,
  };
}
class Preview {
  samples = [];
  intervals = [];
  gestures = [];
  failures = 0;
  fallbacks = 0;
  missing = 0;
  attempts = 0;
  markInput(at) {
    this.round?.input(at);
    if (this.inputAt != null) this.missing++;
    this.inputAt = at;
  }
  noteFrame(start, end) {
    if (this.inputAt != null && start >= this.inputAt) {
      const delta = end - this.inputAt;
      this.inputAt = null;
      if (delta > 2500) this.missing++;
      else {
        if (this.gestures.length >= 120) this.gestures.shift();
        this.gestures.push(delta);
      }
    }
    if (this.lastDraw != null && !this.idle && !this.stale && !this.thumbnail()) {
      if (this.intervals.length >= 120) this.intervals.shift();
      this.intervals.push(end - this.lastDraw);
    }
    this.lastDraw = end;
  }
  metrics() {
    const stats = (a) => ({ count: a.length, p50p95p99: percentiles(a, [0.5, 0.95, 0.99]) });
    return {
      os: this.d.os,
      mode: this.mode,
      thumbnail: this.thumbnail(),
      visible: this.canPreview() && !this.stale,
      bursts: this.bursts,
      fps: this.fps,
      pipelineMs: stats(this.samples),
      intervalMs: stats(this.intervals),
      longOver50ms: this.intervals.filter((v) => v > 50).length,
      gestureToDrawMs: stats(this.gestures),
      missing: this.missing,
      pending: this.inputAt != null,
      failures: this.failures,
      requests: this.attempts,
      fallbacks: this.fallbacks,
      burstDrops: this.dropped,
    };
  }
  dropped = 0;
  bursts = 0;
  wantsBurst(now) {
    return (
      prefs.burst &&
      !prefs.equal &&
      previewLimit() === 60 &&
      !snapshot.conserve &&
      lead === this &&
      now < boostUntil &&
      this.ready &&
      !this.stale &&
      (this.mode === 'surface' || this.mode === 'emulator') &&
      now >= (this.retryBurst || 0) &&
      this.edge() <= 768 &&
      this.canPreview()
    );
  }
  async stream(query, controller, epoch, start, wait) {
    const response = await request('burst?' + query, null, controller.signal);
    if (response.status === 204) {
      this.retryBurst = performance.now() + 250;
      this.idle++;
      return;
    }
    const reader = response.body.getReader();
    const parser = new BurstReader();
    const mode = response.headers.get('X-Preview');
    const panel = response.headers.get('X-Panel')?.split('x').map(Number);
    this.bursts++;
    // Drain the network independently of decode. Keep only one complete
    // waiting JPEG (even when the response is split into many chunks).
    let delivered = 0, queued, decoding, failed, stopped = false;
    const active = () => !stopped && epoch === this.epoch &&
      !controller.signal.aborted && this.wantsBurst(performance.now());
    const drain = async () => {
      while (queued && active()) {
        const { packet, fetched } = queued;
        queued = null;
        if (performance.now() - start - packet.offset > 150) {
          continue;
        }
        const image = await decodeFrame(new Blob([packet.data], { type: 'image/jpeg' }));
        if (!active()) {
          image.close?.();
          return;
        }
        const decoded = performance.now();
        this.lastCheck = decoded;
        this.tag = packet.tag;
        if (this.pending) {
          this.dropped++;
          this.pending.image.close?.();
        }
        this.pending = {
          image,
          mode,
          panel,
          wait: delivered ? 0 : wait,
          start: start + packet.offset,
          fetched,
          decoded,
        };
        delivered++;
        if (this.drawTick == null)
          this.drawTick = requestAnimationFrame((t) => {
            this.drawTick = null;
            this.drawPending(t);
          });
      }
    };
    const pump = () => {
      if (!queued || decoding || !active()) return;
      decoding = drain().catch((err) => {
        failed = err;
        controller.abort();
      }).finally(() => {
        decoding = null;
        if (!failed) pump();
      });
    };
    try {
      while (active()) {
        const { value, done } = await reader.read();
        if (failed) throw failed;
        if (done) {
          parser.finish();
          break;
        }
        const packet = parser.push(value);
        if (!packet) continue;
        const fetched = performance.now();
        if (fetched - start - packet.offset > 150) throw Error(tr('连续画面被缓冲'));
        queued = { packet, fetched };
        pump();
      }
      while (decoding) await decoding;
      if (failed) throw failed;
    } finally {
      stopped = true;
      queued = null;
      reader.cancel().catch(() => {});
      if (decoding) await decoding;
      this.dropped += Math.max(0, parser.count - delivered - (parser.payload ? 1 : 0));
    }
  }

  frames = 0;
  lastMeasure = performance.now();
  next = 0;
  idle = 0;
  latency = 0;
  step = 0;
  thumbnail() {
    return wallMode && lead !== this;
  }
  transitionView() {
    wallQueue.delete(this);
    if (this.drawTick != null) cancelAnimationFrame(this.drawTick);
    this.drawTick = null;
    this.epoch++;
    cancelQueued(this);
    this.abort?.abort();
    this.pending?.image.close?.();
    this.pending = null;
    this.stale = true;
    this.error = '';
    this.tag = '';
    this.status();
    this.wake();
  }
  promote() {
    if (!this.thumbnail() || !this.canPreview()) return;
    const old = lead;
    lead = this;
    boostUntil = performance.now() + 1750;
    old?.transitionView();
    this.transitionView();
  }
  status() {
    const on = this.canPreview();
    if (on) visiblePreviews.add(this);
    else {
      visiblePreviews.delete(this);
      wallQueue.delete(this);
      cancelQueued(this);
      if (lead === this && (!wallMode || this.removed || this.d.state !== 'on')) lead = null;
    }
    if (!on && !this.asleep) {
      this.asleep = true;
      this.lastDraw = null;
      if (this.inputAt != null) {
        this.missing++;
        this.inputAt = null;
      }
      this.stale = true;
      this.epoch++;
      clearTimeout(this.timer);
      cancelAnimationFrame(this.tick);
      if (this.drawTick != null) cancelAnimationFrame(this.drawTick);
      this.drawTick = null;
      this.pending?.image.close?.();
      this.pending = null;
      this.abort?.abort();
      this.frames = 0;
      this.fps = null;
      this.meter.hidden = true;
    } else if (on && this.asleep !== false) {
      this.asleep = false;
      this.lastMeasure = performance.now();
      this.wake();
    }
    this.el.classList?.toggle('thumbnail', this.thumbnail());
    const tag = this.el.querySelector('.wall-tag');
    if (tag) {
      tag.hidden = !wallMode || !on;
      tag.textContent = this.thumbnail() ? tr('点击切到实时') : tr('实时');
    }
    this.input.sync();
    const text = this.d.state !== 'on' ? pretty(this.d) : paused ? tr('预览已暂停') : this.error;
    const note = this.el.querySelector('.status');
    if (note.textContent !== text) note.textContent = text;
  }
  boost() {
    if (this.thumbnail()) return;
    const now = performance.now();
    const wake = lead !== this || now > boostUntil || this.idle >= 4;
    lead = this;
    boostUntil = now + 1750;
    if (wake) this.wake();
  }
  wake() {
    if (!this.canPreview()) return;
    clearTimeout(this.timer);
    cancelAnimationFrame(this.tick);
    this.next = 0;
    this.idle = 0;
    if (this.busy || wallQueue.has(this)) return;
    if (this.pending) return this.schedule();
    const now = performance.now();
    this.next = now + 1000 / this.plan(now);
    this.feed();
  }
  plan(now) {
    if (this.thumbnail()) return compatible(this) || this.idle >= 4 ? 0.25 : 0.5;
    if (wallMode)
      return Math.min(
        previewLimit(),
        compatible(this) ? 10 : 60,
        this.idle >= 12 && now > boostUntil ? 6 : 60,
      );
    const active = lead && boostUntil > now && lead.canPreview();
    const priority = active && !prefs.equal;
    let rate = previewLimit();
    if (priority && lead !== this) rate = Math.min(rate, 30);
    if (compatible(this)) rate = Math.min(10, rate);
    if (rate > 2) {
      const count = visiblePreviews.size;
      if (
        typeof snapshot !== 'undefined' &&
        snapshot.conserve &&
        count > 1 &&
        priority &&
        lead !== this
      )
        rate = Math.min(rate, count > 2 ? 8 : 15);
      if (count > 2 && (!priority || lead !== this))
        rate = Math.min(
          rate,
          count <= 4 ? 30 : Math.min(15, Math.max(2, Math.floor((priority ? 90 : 120) / count))),
        );
      if (this.idle >= 4 && !(active && lead === this))
        rate = Math.min(rate, this.idle >= 12 ? (count > 4 ? 3 : 6) : 12);
    }
    return rate;
  }
  edge() {
    if (this.thumbnail()) return 192;
    // Fixed buckets avoid reallocating canvases on every resize or zoom step.
    const size = Math.min(this.pw || 320, this.ph || 640) * this.zoom * (devicePixelRatio || 1);
    const quality = samplingQuality || prefs.quality;
    if (quality === 'sharp') return clamp(Math.ceil(size / 96) * 96, 864, 1152);
    if (quality === 'light') return clamp(Math.ceil(size / 96) * 96, 384, 480);
    const hot = wallMode || (!prefs.equal && lead === this && performance.now() < boostUntil);
    const n = visiblePreviews.size;
    const cap = hot || n <= 2 ? 768 : n <= 4 ? 672 : n <= 8 ? 576 : 480;
    const minEdge = n > 4 && !hot ? 384 : 480;
    const maxEdge = Math.max(minEdge, Math.min(prefs.fps === 2 ? 576 : cap, 768 - this.step * 96));
    return clamp(Math.ceil(size / 96) * 96, minEdge, maxEdge);
  }
  drawPending(now) {
    if (this.asleep || this.removed) return;
    if (this.pending) {
      const frame = this.pending;
      this.pending = null;
      if (this.idle >= 4 && prefs.fps > 2) this.next = now;
      try {
        this.present(frame);
      } catch {
        this.fail(tr('显示画面失败，正在重试…'));
      } finally {
        frame.image.close?.();
      }
    }
  }
  clockFrame(now) {
    if (this.asleep || this.removed) return;
    this.drawPending(now);
    const rate = this.plan(now);
    const period = 1000 / rate;
    if (!this.busy && now >= this.next - Math.min(3, period / 5)) {
      this.next = Math.max(now - period * 0.45, Math.min(now + 3, this.next)) + period;
      return this.feed();
    }
    this.schedule();
  }
  // No display-clock polling while a capture is in flight or a tile is idle.
  schedule() {
    if (this.asleep || this.removed) return;
    // When capture takes a full refresh period, waiting for the next
    // display callback *before* sampling again effectively halves throughput.
    // Overlap the next pull with presentation, never with another pull.
    // A second late frame waits for the display; never starve a pending draw.
    const now = performance.now();
    if (
      this.pending &&
      this.drawTick == null &&
      this.ready &&
      !this.stale &&
      lead === this &&
      now < boostUntil &&
      !prefs.equal &&
      this.plan(now) === 60 &&
      this.pending.mode === this.mode &&
      now >= this.next &&
      !this.busy
    ) {
      this.drawTick = requestAnimationFrame((t) => {
        this.drawTick = null;
        this.drawPending(t);
      });
      this.next = now + 1000 / 60;
      this.feed();
      return;
    }
    const queue = () => {
      this.tick = requestAnimationFrame((t) => this.clockFrame(t));
    };
    const wait = this.pending ? 0 : this.next - performance.now();
    if (wait > 50) this.timer = setTimeout(queue, wait - 15);
    else queue();
  }
  fail(message) {
    this.failures++;
    this.pending?.image.close?.();
    this.pending = null;
    this.stale = true;
    this.error = message;
    this.next = performance.now() + 1200;
    this.status();
  }
  feed() {
    this.queuedAt = performance.now();
    if (this.thumbnail()) {
      wallQueue.add(this);
      pumpWall();
      return;
    }
    return this.capture(false);
  }
  async capture(thumb) {
    if (thumb) this.next = performance.now() + 1000 / this.plan(performance.now());
    this.busy = true;
    const epoch = this.epoch;
    const slow = setTimeout(() => {
      if (epoch === this.epoch) this.fail(tr('正在等待新画面，已临时停用输入'));
    }, 2500);
    const slot = await acquireFrame(this);
    if (!slot) {
      clearTimeout(slow);
      this.busy = false;
      this.schedule();
      return;
    }
    const controller = (this.abort = new AbortController());
    const timeout = setTimeout(() => controller.abort(), 11000);
    try {
      if (epoch !== this.epoch || !this.canPreview()) return;
      const start = performance.now();
      this.attempts++;
      const force = !this.ready || this.stale;
      const wait = start - (this.queuedAt ?? start);
      const query = new URLSearchParams({
        id: this.d.id,
        session: this.d.session || '',
        after: this.tag || '',
        edge: this.edge(),
        force: force ? '1' : '0',
      });
      if (!thumb && !force && this.wantsBurst(start)) {
        const guard = setTimeout(() => controller.abort(), 1200);
        try {
          await this.stream(query, controller, epoch, start, wait);
        } catch {
          controller.abort();
          if (epoch === this.epoch) this.fallbacks++;
          this.retryBurst = performance.now() + 15000;
        } finally {
          clearTimeout(guard);
          this.next = performance.now();
        }
        return;
      }
      const r = await request('frame?' + query, null, controller.signal);
      if (epoch !== this.epoch) return;
      if (r.headers.get('X-Skipped')) {
        this.next = performance.now() + 250;
        return;
      }
      this.lastCheck = performance.now();
      if (r.status === 204) {
        this.idle++;
        return;
      }
      const mode = r.headers.get('X-Preview');
      const panel = r.headers.get('X-Panel')?.split('x').map(Number);
      const blob = await r.blob();
      const fetched = performance.now();
      const image = await decodeFrame(blob);
      const decoded = performance.now();
      if (epoch !== this.epoch || !this.canPreview()) {
        image.close?.();
        return;
      }
      this.tag = r.headers.get('X-Frame-Tag') || '';
      this.pending?.image.close?.();
      this.pending = { image, mode, panel, wait, start, fetched, decoded };
      const elapsed = performance.now() - start;
      this.latency = this.latency ? this.latency * 0.88 + elapsed * 0.12 : elapsed;
      if (!thumb && start > (this.adjustAt || 0) && (samplingQuality || prefs.quality) === 'auto') {
        const budget = 1000 / Math.max(30, prefs.fps);
        if (this.latency > budget * 0.9) this.step = Math.min(3, this.step + 1);
        else if (this.latency < budget * 0.55) this.step = Math.max(0, this.step - 1);
        this.adjustAt = start + 1500;
      }
    } catch (e) {
      if (epoch === this.epoch)
        this.fail(
          e.name === 'AbortError'
            ? tr('获取画面超时，正在重试…')
            : tr('等待画面 · {0}', e.message.slice(0, 72)),
        );
    } finally {
      clearTimeout(timeout);
      clearTimeout(slow);
      this.abort = null;
      this.busy = false;
      releaseFrame(slot);
      this.schedule();
    }
  }
  present({ image, mode, panel, wait, start, fetched, decoded }) {
    const w = image.width,
      h = image.height;
    const [width, height] = panel || [w, h];
    const ratio = width / height;
    const changed = !this.ready || Math.abs(ratio / this.ratio - 1) > 0.006;
    const sync = changed || this.stale || this.mode !== mode || this.error;
    if (this.ready && (changed || this.mode !== mode)) this.input.suspend();
    if (this.img.width !== w || this.img.height !== h) {
      this.img.width = w;
      this.img.height = h;
    }
    this.context.drawImage(image, 0, 0);
    this.width = width;
    this.height = height;
    if (changed) {
      this.ratio = ratio;
      this.size();
    }
    if (mode === 'adb' && this.mode === 'emulator' && this.input.state === 'failed')
      this.input.state = 'ready';
    if (
      this.mode !== mode &&
      !compatible(this) &&
      (mode === 'adb' || mode === 'simctl') &&
      this.ready
    )
      this.fallbacks++;
    this.mode = mode;
    this.frames++;
    const end = performance.now();
    this.noteFrame(start, end);
    this.round?.frame(this, start, end, wait, decoded - fetched);
    if (this.samples.length === 120) this.samples.shift();
    this.samples.push(Math.max(0, end - start + wait));
    this.timing = [wait, fetched - start, decoded - fetched, end - decoded]
      .map(Math.round)
      .join(' / ');
    this.idle = 0;
    if (sync) {
      this.error = '';
      this.stale = false;
      this.ready = true;
      this.space.classList.remove('loading');
      this.status();
    }
  }
  measure(now) {
    if (this.thumbnail() && this.lastCheck && this.canPreview()) {
      const age = Math.floor((now - this.lastCheck) / 1000);
      this.el.querySelector('.wall-tag').textContent =
        tr('{0} · 点击实时', age < 1 ? tr('刚刚') : tr('{0} 秒前', age));
    }
    const dt = now - this.lastMeasure;
    if (dt >= 750) {
      this.fps = Math.round((this.frames * 1000) / dt);
      this.lastMeasure = now;
      this.frames = 0;
    }
    const visible = prefs.meter && this.canPreview() && !this.stale && this.ready;
    this.meter.hidden = !visible;
    if (visible) {
      const text =
        this.fps == null ? '…' : !this.fps && this.idle >= 4 ? tr('静止') : this.fps + ' fps';
      if (this.meter.textContent !== text) this.meter.textContent = text;
      this.meter.title = this.timing
        ? tr('排队 / 取帧 / 解码 / 上屏（ms） · {0}', this.timing)
        : channels[this.mode] || '';
    }
  }
}

// Deliberately separate from the rolling last-120 samples. A run never
// retains screen data, names, input points, tokens or device identifiers.
class PreviewRound {
  constructor(tile, at) {
    this.start = at;
    this.epoch = tile.epoch;
    this.session = tile.d.session;
    this.mode = tile.mode;
    this.base = tile.metrics();
    this.intervals = [];
    this.gestures = [];
    this.pipeline = [];
    this.decode = [];
    this.missing = 0;
  }
  input(at) {
    if (at < this.start || at > this.start + 15000) return;
    if (this.inputAt != null) this.missing++;
    this.inputAt = at;
  }
  frame(tile, start, end, wait, decode) {
    if (start < this.start || end > this.start + 15000) return;
    if (this.pipeline.length >= 2048) {
      this.changed = true;
      return;
    }
    if (tile.mode !== this.mode) this.changed = true;
    this.pipeline.push(Math.max(0, end - start + wait));
    this.decode.push(Math.max(0, decode));
    if (this.lastDraw != null && !tile.idle && !tile.stale && !tile.thumbnail())
      this.intervals.push(end - this.lastDraw);
    this.lastDraw = end;
    if (this.inputAt != null && start >= this.inputAt) {
      const delta = end - this.inputAt;
      this.inputAt = null;
      if (delta > 2500) this.missing++;
      else this.gestures.push(delta);
    }
  }
  finish(tile) {
    const stats = (a) => ({
      count: a.length,
      p95: a.length ? Math.round(a.slice().sort((x, y) => x - y)[Math.ceil(a.length * 0.95) - 1]) : null,
      p50p95p99: percentiles(a, [0.5, 0.95, 0.99]),
    });
    const d = tile.metrics();
    const changed = !!this.changed || this.epoch !== tile.epoch || this.session !== tile.d.session ||
      !d.visible || d.thumbnail || d.mode !== this.mode;
    return {
      os: this.base.os, mode: this.mode, visible: d.visible, thumbnail: d.thumbnail, changed,
      requests: d.requests - this.base.requests, failures: d.failures - this.base.failures,
      fallbacks: d.fallbacks - this.base.fallbacks, bursts: d.bursts - this.base.bursts,
      burstDrops: d.burstDrops - this.base.burstDrops, missing: this.missing,
      pending: this.inputAt != null, intervalMs: stats(this.intervals),
      longOver50ms: this.intervals.filter((v) => v > 50).length,
      pipelineMs: stats(this.pipeline), decodeMs: stats(this.decode),
      gestureToDrawMs: stats(this.gestures),
    };
  }
}

function reviewRound(devices, hosts, interrupted) {
  const known = hosts.length >= 2 && hosts.every((d) => typeof d?.warning === 'boolean');
  const warning = hosts.some((d) => d?.warning);
  const review = assessPreviewMetrics({ warning: warning || (known ? false : null) }, devices);
  if (interrupted || devices.some((d) => d.changed)) {
    review.reasons.push('采样提前结束或预览环境变化，请保持同一布局重测。');
    if (review.status === 'sampled') review.status = 'limited';
  }
  return review;
}

// Keep device generations and window geometry private, even on clipboard export.
// Alternate one manual run at a time. A rejected run never advances the series.
class PreviewComparison {
  #context;
  rows = [];
  get next() {
    return this.rows.length >= 10 ? null : this.rows.length % 2 ? 'light' : 'auto';
  }
  add(run, context) {
    if (!this.next || run.quality !== this.next) return '本轮模式不匹配。';
    if (run.assessment.status !== 'sampled') return '本轮未计入，请按上方提示重测。';
    const hits = run.devices.filter((d) => d.gestureToDrawMs.count);
    if (hits.length !== 1) return '一次只在一台设备上滑动。';
    const d = hits[0];
    const key = JSON.stringify([context, run.devices.indexOf(d)]);
    if (this.#context && key !== this.#context)
      return '设备、操作目标或布局已变。请恢复原环境或重置对照。';
    this.#context = key;
    this.rows.push({
      quality: run.quality, durationMs: run.durationMs, os: d.os, mode: d.mode,
      targetFPS: run.targetFPS, visible: run.devices.length,
      gestures: d.gestureToDrawMs.count, frames: d.pipelineMs.count, intervals: d.intervalMs.count,
      gestureP95: d.gestureToDrawMs.p95, intervalP95: d.intervalMs.p95,
      decodeP95: d.decodeMs.p95, longOver50ms: d.longOver50ms,
      requests: d.requests, failures: d.failures, burstDrops: d.burstDrops,
    });
    return '';
  }
  report() {
    if (this.next) return null;
    const group = (quality) => {
      const rows = this.rows.filter((d) => d.quality === quality);
      const range = (key) => {
        const values = rows.map((d) => d[key]).sort((a, b) => a - b);
        return { min: values[0], median: values[2], max: values[4] };
      };
      return { gestureP95: range('gestureP95'), intervalP95: range('intervalP95'),
        decodeP95: range('decodeP95') };
    };
    return { type: 'simdeck-preview-comparison-v1', warmupMs: 2000,
      auto: group('auto'), light: group('light'), rounds: this.rows };
  }
}
