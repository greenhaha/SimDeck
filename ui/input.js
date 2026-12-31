'use strict';
// USB keyboard usages. Use physical keys, not the host's IME or clipboard.
const usages = {
  Enter: 40,
  NumpadEnter: 40,
  Backspace: 42,
  Tab: 43,
  Space: 44,
  Minus: 45,
  Equal: 46,
  BracketLeft: 47,
  BracketRight: 48,
  Backslash: 49,
  Semicolon: 51,
  Quote: 52,
  Backquote: 53,
  Comma: 54,
  Period: 55,
  Slash: 56,
  Delete: 76,
  ArrowRight: 79,
  ArrowLeft: 80,
  ArrowDown: 81,
  ArrowUp: 82,
};
function usage(code) {
  if (/^Key[A-Z]$/.test(code)) return code.charCodeAt(3) - 61;
  if (/^(Digit|Numpad)[0-9]$/.test(code)) return 30 + ((Number(code.slice(-1)) + 9) % 10);
  return usages[code];
}
const isText = (k) => k <= 39 || (k >= 44 && k <= 56);

class DeviceInput {
  constructor(tile) {
    this.t = tile;
    const { space, glass, el, d } = tile;
    this.ios = d.os === 'iOS';
    this.state = this.ios ? 'idle' : 'ready';
    this.queue = [];
    this.dot = el.querySelector('.touch-dot');
    this.hint = el.querySelector('.control-note');
    this.kb = tile.button('keyboard');
    glass.setAttribute('role', 'group');
    glass.setAttribute('aria-label', tr('{0} · 点按操作，Esc 退出键盘', d.name));
    glass.tabIndex = -1;
    space.addEventListener('pointerdown', (e) => this.start(e));
    space.addEventListener('pointermove', (e) => this.move(e));
    space.addEventListener('pointerup', (e) => this.end(e));
    space.addEventListener('pointercancel', (e) => {
      if (this.drag?.id === e.pointerId) this.stop();
    });
    space.addEventListener('lostpointercapture', (e) => {
      if (this.drag?.id === e.pointerId) this.stop();
    });
    space.addEventListener('wheel', (e) => this.wheel(e), { passive: false });
    glass.addEventListener('contextmenu', (e) => e.preventDefault());
    glass.addEventListener('keydown', (e) => this.key(e));
    glass.addEventListener('focus', () => {
      if (this.enabled()) this.paintFocus(true);
      else if (!this.t.thumbnail()) glass.blur();
    });
    glass.addEventListener('blur', () => {
      this.paintFocus(false);
      this.stop();
    });
    // Safari doesn't move focus to a clicked button. Preserve until click toggles.
    this.kb.addEventListener('mousedown', (e) => e.preventDefault());
  }
  visible() {
    const t = this.t;
    return !t.thumbnail() && !!t.ready && !t.stale && !t.error && t.canPreview() && !prefs.locked;
  }
  enabled() {
    return this.visible() && this.state === 'ready' && !dialog.open;
  }
  sync() {
    const visible = this.visible();
    if (visible && this.state === 'idle') return this.connect();
    const select = this.t.thumbnail() && this.t.canPreview();
    const display = select ? 'select' : visible ? this.state : 'hidden';
    if (this.display === display) return;
    this.display = display;
    if (!visible) this.suspend();
    const active = visible && this.state === 'ready';
    this.t.space.classList.toggle('interactive', active);
    this.kb.disabled = this.t.button('home').disabled = !active;
    const glass = this.t.glass;
    glass.setAttribute('aria-disabled', String(!active && !select));
    glass.tabIndex = select ? 0 : -1;
    glass.setAttribute('role', select ? 'button' : 'group');
    glass.setAttribute(
      'aria-label',
      this.t.d.name + (select ? tr(' · 切换到实时画面') : tr(' · 点按操作，Esc 退出键盘')),
    );
    this.hint.hidden = !visible || active;
    this.hint.querySelector('span').textContent =
      this.state === 'failed' ? tr('仅预览') : tr('正在连接控制…');
    this.hint.querySelector('button').hidden = this.state !== 'failed';
    this.hint.title = this.reason || '';
  }
  connect() {
    if (!this.visible() || this.state === 'connecting') return;
    this.reason = '';
    if (!this.ios) {
      this.state = 'ready';
      this.sync();
      return;
    }
    this.state = 'connecting';
    this.sync();
    this.send('connect');
  }
  paintFocus(on) {
    this.t.el.classList.toggle('typing', on);
    this.kb.setAttribute('aria-pressed', String(on));
    this.kb.title = on ? tr('退出键盘输入 · Esc') : tr('将键盘输入发送至此设备');
    this.kb.setAttribute('aria-label', this.kb.title);
  }
  toggle() {
    if (!this.enabled()) return;
    const g = this.t.glass;
    if (document.activeElement === g) g.blur();
    else {
      g.focus({ preventScroll: true });
      notify(tr('{0} · 键盘已连接，按 Esc 退出', this.t.d.name), 2000);
    }
  }
  suspend() {
    this.stop();
    if (document.activeElement === this.t.glass) this.t.glass.blur();
    if (this.t.el.classList.contains('typing')) this.paintFocus(false);
  }
  stop() {
    const s = this.drag;
    this.drag = null;
    this.t.space.classList.remove('moving');
    if (s && this.t.space.hasPointerCapture(s.id)) this.t.space.releasePointerCapture(s.id);
    this.scroll = null;
    cancelAnimationFrame(this.scrollFrame);
    clearTimeout(this.scrollTimer);
    clearInterval(this.keep);
    this.dot.classList.remove('on');
    this.queue = this.queue.filter((item) => item.op === 'connect');
    if (this.held && this.current !== 'release') this.send('release');
  }
  // Only one HTTP request per tile in flight. Do not replay failed gestures.
  send(op, points) {
    if (op === 'down' || op === 'tap' || op === 'swipe') this.t.markInput?.(performance.now());
    if (op !== 'connect' && op !== 'release') this.t.boost();
    const d = this.t.d;
    const last = this.queue.at(-1);
    if (op === 'move' && last?.op === 'move') {
      last.points = points;
      last.at = performance.now();
      return;
    }
    if (
      !this.ios &&
      op === 'key' &&
      isText(points[0]) &&
      last?.op === 'key' &&
      isText(last.points[0]) &&
      last.points.length < 64 &&
      last.points.at(-2) !== 34
    ) {
      last.points.push(...points);
      return;
    }
    if (this.queue.length >= 48) {
      this.stop();
      notify(tr('{0} · 输入过快，已清空等待中的操作', d.name));
      return;
    }
    this.queue.push({
      op,
      points,
      id: d.id,
      session: d.session,
      serial: d.serial,
      transport: d.transport,
      at: performance.now(),
    });
    this.drain();
  }
  async drain() {
    if (this.current || !this.queue.length) return;
    const item = this.queue.shift();
    const { at, ...body } = item;
    const { op } = body;
    if (!['release', 'connect'].includes(op) && performance.now() - at > 1500) {
      this.stop();
      notify(tr('{0} · 设备响应慢，已取消过期输入', this.t.d.name));
      return;
    }
    this.current = op;
    if (op === 'down') this.held = true;
    try {
      const res = await request('action', body, AbortSignal.timeout(8500));
      await res.json();
      if (typeof recordStep === 'function') recordStep(this, item);
      if (['up', 'release', 'home'].includes(op)) this.held = false;
      if (op === 'connect') {
        this.state = 'ready';
        this.sync();
      }
    } catch (e) {
      // An interrupted response doesn't tell us whether a down reached the device.
      // Only a neutral release is safe to send; never retry an actual interaction.
      if (op === 'release') this.held = false;
      if (!this.t.removed) {
        const failed = this.state === 'failed';
        this.reason =
          e.name === 'TimeoutError'
            ? tr('输入响应超时，请重试控制')
            : e instanceof TypeError
              ? tr('连接已中断，请重试控制')
              : e.message;
        this.state = 'failed';
        this.suspend();
        this.sync();
        if (!failed) notify(this.t.d.name + ' · ' + this.reason, 5600);
      }
    } finally {
      this.current = null;
      this.drain();
    }
  }
  nav(op) {
    if (!this.enabled()) {
      notify(tr('请先恢复设备画面并连接控制'));
      return;
    }
    this.suspend();
    if (op === 'paste') this.send('key', [25, 227]);
    else this.send(op);
  }
  key(e) {
    if (this.t.thumbnail() && ['Enter', ' '].includes(e.key)) {
      e.preventDefault();
      e.stopPropagation();
      if (!e.repeat) this.t.promote();
      return;
    }
    if (e.key === 'Escape') {
      e.preventDefault();
      e.stopPropagation();
      this.suspend();
      return;
    }
    if (
      !this.enabled() ||
      document.activeElement !== this.t.glass ||
      e.metaKey ||
      e.ctrlKey ||
      e.altKey ||
      e.isComposing
    )
      return;
    const k = usage(e.code);
    if (!k || (e.shiftKey && k === 43)) return;
    e.preventDefault();
    e.stopPropagation();
    const upper = e.shiftKey !== (!!e.getModifierState?.('CapsLock') && k <= 29);
    this.send('key', [k, upper ? 225 : 0]);
  }
  get live() {
    return this.ios || this.t.mode === 'emulator';
  }
  point(e) {
    const r = this.t.glass.getBoundingClientRect();
    const w = this.ios ? 1000000 : this.t.width - 1,
      h = this.ios ? 1000000 : this.t.height - 1;
    return [
      clamp(Math.round(((e.clientX - r.left) * w) / r.width), 0, w),
      clamp(Math.round(((e.clientY - r.top) * h) / r.height), 0, h),
    ];
  }
  showDot(e) {
    const r = this.t.space.getBoundingClientRect();
    this.dot.style.transform = 'translate(' + (e.clientX - r.x) + 'px,' + (e.clientY - r.y) + 'px)';
    this.dot.classList.add('on');
  }
  start(e) {
    const t = this.t;
    if (e.isPrimary && e.button === 0 && t.thumbnail() && t.glass.contains(e.target)) {
      e.preventDefault();
      t.promote();
      return;
    }
    if (this.drag || !e.isPrimary || !t.ready || ![0, 1].includes(e.button)) return;
    const screen = t.glass.contains(e.target);
    if (e.target.closest('button')) return;
    const pan = t.zoom > 1 && (!screen || !this.enabled() || e.altKey || e.button === 1);
    if (!pan && (!screen || e.button !== 0 || !this.enabled())) return;
    e.preventDefault();
    menu.hidden = true;
    this.finishWheel();
    if (!pan) t.glass.focus({ preventScroll: true });
    t.space.setPointerCapture(e.pointerId);
    const p = this.point(e);
    this.drag = {
      id: e.pointerId,
      pan,
      point: p,
      last: p,
      x: e.clientX,
      y: e.clientY,
      ox: t.x,
      oy: t.y,
      time: performance.now(),
    };
    if (pan) {
      t.space.classList.add('moving');
      return;
    }
    if (!this.live) t.boost();
    this.showDot(e);
    if (this.live) {
      this.send('down', p);
      this.keep = setInterval(() => {
        if (!this.drag) return;
        if (!this.enabled() || performance.now() - this.drag.time >= 60000) {
          this.stop();
          notify(tr('{0} · 已释放长时间按住的触控', this.t.d.name));
        } else this.send('move', this.drag.last);
      }, 1500);
    }
  }
  move(e) {
    const s = this.drag,
      t = this.t;
    if (!s || s.id !== e.pointerId) return;
    if (e.pointerType === 'mouse' && !e.buttons) return this.stop();
    if (s.pan) {
      t.x = s.ox + e.clientX - s.x;
      t.y = s.oy + e.clientY - s.y;
      t.transform();
      return;
    }
    this.showDot(e);
    if (!this.live) return;
    const p = this.point(e);
    if (p[0] === s.last[0] && p[1] === s.last[1]) return;
    s.last = p;
    this.send('move', p);
  }
  end(e) {
    const s = this.drag;
    if (!s || s.id !== e.pointerId) return;
    this.drag = null;
    clearInterval(this.keep);
    this.dot.classList.remove('on');
    this.t.space.classList.remove('moving');
    if (s.pan) return;
    const p = this.point(e),
      dt = Math.round(performance.now() - s.time);
    if (this.live) this.send('up', p);
    else if (Math.hypot(e.clientX - s.x, e.clientY - s.y) < 5 && dt < 420)
      this.send('tap', s.point);
    else this.send('swipe', [...s.point, ...p, clamp(dt, 75, 3000)]);
  }
  finishWheel() {
    cancelAnimationFrame(this.scrollFrame);
    clearTimeout(this.scrollTimer);
    const s = this.scroll;
    this.scroll = null;
    if (!s || !s.began) return;
    if (this.live) this.send('up', s.last);
    else this.send('swipe', [...s.point, ...s.last, 170]);
  }
  wheel(e) {
    if (e.ctrlKey || e.metaKey) {
      e.preventDefault();
      if (Date.now() - (this.lastZoom || 0) > 95) {
        this.t.changeZoom(e.deltaY < 0 ? 'in' : 'out');
        this.lastZoom = Date.now();
      }
      return;
    }
    if (
      !this.enabled() ||
      this.drag ||
      !this.t.glass.contains(e.target) ||
      !menu.hidden ||
      !document.hasFocus()
    )
      return;
    if (!prefs.hoverScroll && document.activeElement !== this.t.glass) {
      if (
        !this.scrollHint &&
        canvas.scrollHeight <= canvas.clientHeight &&
        Math.abs(e.deltaY) > 3
      ) {
        this.scrollHint = true;
        notify(tr('先点击屏幕或键盘按钮，再滚动设备内容'), 2400);
      }
      return;
    }
    e.preventDefault();
    const r = this.t.glass.getBoundingClientRect();
    const unit = e.deltaMode === 1 ? 18 : e.deltaMode === 2 ? r.height * 0.65 : 1;
    if (!this.scroll) {
      this.scroll = { point: this.point(e), x: e.clientX, y: e.clientY, dx: 0, dy: 0 };
    }
    const s = this.scroll;
    s.dx += (unit * e.deltaX * prefs.sensitivity) / 100;
    s.dy += (unit * e.deltaY * prefs.sensitivity) / 100;
    // Discard trackpad noise; a tiny scroll must not turn into a tap.
    clearTimeout(this.scrollTimer);
    this.scrollTimer = setTimeout(() => this.finishWheel(), this.live ? 95 : 75);
    if (!s.began && Math.hypot(s.dx, s.dy) < 7) return;
    const x = clamp(s.x - s.dx, r.left + 1, r.right - 1),
      y = clamp(s.y - s.dy, r.top + 1, r.bottom - 1);
    if (!s.began && Math.hypot(s.x - x, s.y - y) < 6) return;
    const target = this.point({ clientX: x, clientY: y });
    const edge = x !== s.x - s.dx || y !== s.y - s.dy;
    const now = performance.now();
    // Spread a discrete wheel notch over a few display frames. A trackpad
    // already emits closely spaced deltas: follow it without an animation queue.
    const coarse = Math.hypot(e.deltaX, e.deltaY) * unit >= 45 && (!s.at || now - s.at > 45);
    s.at = now;
    if (!s.began && this.live) this.send('down', s.point);
    s.began = true;
    cancelAnimationFrame(this.scrollFrame);
    if (!this.live || !coarse || edge) {
      s.last = target;
      if (this.live) this.send('move', s.last);
      if (edge) this.finishWheel();
      return;
    }
    const from = s.last || s.point;
    const step = (time) => {
      if (this.scroll !== s) return;
      const u = clamp((time - now + 10) / 62, 0, 1);
      const next = from.map((p, i) => Math.round(p + (target[i] - p) * u * (2 - u)));
      if (!s.last || s.last[0] !== next[0] || s.last[1] !== next[1]) {
        s.last = next;
        this.send('move', next);
      }
      if (u < 1) this.scrollFrame = requestAnimationFrame(step);
    };
    step(now);
  }
}
