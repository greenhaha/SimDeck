'use strict';
const $ = (s) => document.querySelector(s),
  $$ = (s) => [...document.querySelectorAll(s)];
const mac = navigator.platform.startsWith('Mac'),
  bridge = window.webkit?.messageHandlers?.host;
let token = studio ? '' : location.hash.slice(1);
const dialog = $('#dialog'),
  menu = $('#menu'),
  canvas = $('#canvas'),
  inv = $('#inventory');
const prefs = {
  language: 'auto',
  layout: 'auto',
  ...previewDefaults,
  sensitivity: 100,
  tablets: false,
  headless: false,
  hostGPU: false,
  locked: false,
  hoverScroll: false,
};
const tiles = new Map(),
  checked = new Set(),
  pending = new Set(),
  folded = new Set();
let snapshot = { ready: false, devices: [], tools: {} },
  platform = 'all',
  multi = false,
  paused = false,
  focusID = '',
  lastList = '',
  polling = false;
let lastSnapshot = '';
let dialogType = '',
  launchSet = new Set(),
  toStop = [],
  lastError = 0;
locale.bind();
function refreshLanguage() {
  locale.apply(prefs.language);
  if (studio) document.title = tr('SimDeck Studio · 设备总览');
  // Keep preview canvases, input sessions and any active sampling intact.
  lastList = '';
  $('#empty').dataset.state = '';
  if (!studio) {
    host('language:' + locale.language);
    window.setDeckLanguage?.(locale.language);
  }
  for (const tile of tiles.values()) tile.translateControls();
}
if (studio) document.title = tr('SimDeck Studio · 设备总览');
if (studio) $('.brand').insertAdjacentHTML('beforeend', '<small>Studio</small>');
else if (mac) document.body.classList.add('mac');
$$('[data-icon]').forEach((el) => (el.innerHTML = icon(el.dataset.icon)));
function host(data) {
  bridge?.postMessage(data);
}
function applyPreferences(o) {
  if (['zh-CN', 'en', 'auto'].includes(o.language)) prefs.language = o.language;
  if (['auto', 'full', 'pause'].includes(o.background)) prefs.background = o.background;
  if (['auto', 'columns', 'rows'].includes(o.layout)) prefs.layout = o.layout;
  if (['auto', 'always', 'never'].includes(o.wall)) prefs.wall = o.wall;
  if ([2, 30, 60].includes(o.fps)) prefs.fps = o.fps;
  else if ([12, 24].includes(o.fps)) prefs.fps = 60;
  if (['auto', 'sharp', 'light'].includes(o.quality)) prefs.quality = o.quality;
  if ([65, 100, 140].includes(o.sensitivity)) prefs.sensitivity = o.sensitivity;
  for (const key of [
    'tablets',
    'headless',
    'hostGPU',
    'locked',
    'hoverScroll',
    'meter',
    'equal',
    'burst',
  ])
    if (typeof o[key] === 'boolean') prefs[key] = o[key];
  refreshLanguage();
  if (prefs.locked) labRequest('lock').catch((e) => notify(e.message));
  render();
}
function savePrefs() {
  if (studio) return studioAuth.save(prefs);
  host(prefs);
  if (window.saveDeckPreferences)
    window.saveDeckPreferences(prefs).catch(() => notify(tr('无法保存偏好设置')));
}
function notify(message, ms = 3600) {
  if (!$('#toast')) return;
  const el = document.createElement('div');
  el.textContent = message;
  $('#toast').append(el);
  if ($('#toast').childElementCount > 4) $('#toast').firstChild.remove();
  setTimeout(() => el.remove(), ms);
}
async function request(endpoint, data, signal) {
  if (!token) throw new Error(tr('请先连接工作台'));
  const options = { signal, redirect: 'error', headers: { 'X-SimDeck': token } };
  if (data) {
    options.method = 'POST';
    options.headers['Content-Type'] = 'application/json';
    options.body = JSON.stringify(data);
  }
  const res = await fetch('/api/' + endpoint, options);
  if (studio && res.status === 403) studioAuth.disconnect();
  if (!res.ok) throw new Error(locale.message((await res.text()).trim()));
  return res;
}
let deviceIndex = new Map();
const dev = (id) => deviceIndex.get(id);
const running = () => snapshot.devices.filter((d) => d.state !== 'off' || d.recording);
const devices = () =>
  snapshot.devices.filter(
    (d) => d.queue || !d.tablet || prefs.tablets || d.state !== 'off' || d.recording,
  );
function match(d, q) {
  return [d.name, d.version, d.avd, d.serial]
    .join(' ')
    .toLowerCase()
    .includes(q.trim().toLowerCase());
}
function pretty(d) {
  if (d.queue) return locale.message(d.wait) || tr('启动排队 · 第 {0} 位', d.queue);
  if (d.state === 'starting') return tr('正在启动…');
  if (d.state === 'stopping') return tr('正在关闭…');
  return (d.agent ? 'Agent ' + locale.message(d.agent) + ' · ' : '') + (d.pool ? tr('测试池 · ') : '') + d.version;
}
let listFailures = 0;
const timers = [];
function stopClient() {
  token = '';
  paused = true;
  if (activeRun) {
    clearInterval(activeRun.tick);
    clearInterval(activeRun.health);
    activeRun = null;
    samplingQuality = undefined;
  }
  timers.forEach(clearInterval);
  if (dialog.open) dialog.close();
  for (const t of tiles.values()) {
    t.input.suspend();
    t.visibility.disconnect();
    t.watch.disconnect();
    t.removed = true;
    t.status();
  }
  tiles.clear();
}
async function poll(force = false) {
  if (!token || (document.hidden && !force)) return;
  if (polling) {
    if (!force) return polling;
    await polling;
    if (polling) return polling; // Another caller already started the fresh request.
  }
  let done;
  polling = new Promise((resolve) => {
    done = resolve;
  });

  try {
    let data;
    try {
      data = await (await request('list')).text();
      listFailures = 0;
    } catch (err) {
      if (studio && ++listFailures >= 3) return studioAuth.offline();
      throw err;
    }
    if (!force && data === lastSnapshot && !snapshot.notices?.length) return;
    lastSnapshot = data;
    snapshot = JSON.parse(data);
    deviceIndex = new Map(snapshot.devices.map((d) => [d.id, d]));
    for (const msg of snapshot.notices || []) notify(locale.message(msg), 5400);
    render();
  } catch (err) {
    if (Date.now() - lastError > 6000) {
      notify(tr('连接异常：{0}', err.message));
      lastError = Date.now();
    }
  } finally {
    polling = false;
    done();
  }
}
async function perform(op, id = '', points, session) {
  if (id && pending.has(id)) return;
  if (id) pending.add(id);
  const d = dev(id);
  const progress = { shot: tr('正在截屏…'), record: tr('正在启动录屏…'), finish: tr('正在保存录屏…') }[op];
  const button = progress && tiles.get(id)?.button(op);
  const timer =
    button &&
    setTimeout(() => {
      button.setAttribute('aria-busy', 'true');
      button.setAttribute('aria-description', progress);
      button.classList.add('waiting');
    }, 350);
  try {
    const { result } = await (
      await request('action', {
        op,
        id,
        points,
        session: session ?? (op === 'finish' ? d?.recordSession : d?.session),
        headless: prefs.headless,
        hostGPU: prefs.hostGPU,
      })
    ).json();
    if (op === 'shot') notify(tr('截屏已保存：{0}', result));
    if (op === 'refresh') setTimeout(poll, 500);
  } catch (e) {
    notify((d ? d.name + tr('：') : '') + e.message, 5500);
  } finally {
    if (button) {
      clearTimeout(timer);
      button.removeAttribute('aria-busy');
      button.removeAttribute('aria-description');
      button.classList.remove('waiting');
    }
    pending.delete(id);
    render();
    await poll(true);
  }
}
function box(yes) {
  return `<span class="box">${yes ? icon('check', 13) : ''}</span>`;
}
function rowHTML(d, picker = false) {
  const id = esc(d.id),
    on = d.state === 'on',
    off = d.state === 'off',
    yes = (picker ? launchSet : checked).has(d.id);
  const checkMode = picker || multi,
    blocked = d.queue || pending.has(d.id) || (!on && !off);
  const btnText = checkMode ? tr('选择') : on ? (focusID === d.id ? tr('取消聚焦') : tr('聚焦')) : tr('启动');
  const end = d.queue
    ? btn('cancelStart', 'x', tr('取消排队 · {0}', d.name), '', 16)
    : blocked
      ? '<span class="loader tiny"></span>'
      : checkMode
        ? box(yes)
        : on
          ? `<span class="led ${d.recording ? 'red' : ''}"></span>${btn('stop', 'power', tr('关闭 {0}', d.name), 'stop', 16)}`
          : btn('start', 'play', tr('启动 {0}', d.name), 'start', 13);
  return `<div class="device-row ${off ? 'off' : ''} ${yes && checkMode ? 'checked' : ''} ${!picker && focusID === d.id ? 'highlight' : ''}" data-id="${id}" title="${esc(d.name + ' · ' + d.version)}">
   <span class="mini ${d.os.toLowerCase()} ${d.tablet ? 'tablet' : ''}"></span>
   <button class="caption" data-act="choose" aria-label="${esc(btnText + ' ' + d.name)}" ${blocked ? 'disabled' : ''}><b>${esc(d.name)}</b><small>${esc(pretty(d))}</small></button>${end}</div>`;
}
function filtered() {
  const query = $('#query').value;
  return devices().filter((d) => (platform === 'all' || platform === d.os) && match(d, query));
}
function inventory() {
  if (!snapshot.ready) return;
  const list = filtered();
  const searching = !!$('#query').value;
  // A search can reveal a folded group without changing the matching device IDs.
  const outline = JSON.stringify([
    platform,
    searching,
    list,
    focusID,
    multi,
    [...checked],
    [...folded],
    [...pending],
  ]);
  if (lastList === outline) return;
  lastList = outline;
  $('#platforms').hidden = snapshot.host === 'windows';
  $('#select').textContent = multi ? tr('完成') : tr('多选');
  $$('[data-os]').forEach((b) => {
    const selected = platform === b.dataset.os;
    b.classList.toggle('picked', selected);
    b.setAttribute('aria-pressed', String(selected));
  });
  inv.innerHTML =
    ['running', 'queue', 'off']
      .map((k) => {
        const group = list.filter((d) =>
          d.queue
            ? k === 'queue'
            : k === 'off'
              ? d.state === 'off'
              : k === 'running' && d.state !== 'off',
        );
        if (!group.length) return '';
        const ids = group.filter((d) => ['off', 'on'].includes(d.state)).map((d) => d.id);
        const isFolded = folded.has(k) && !searching;
        const label = k === 'running' ? tr('运行中') : k === 'queue' ? tr('启动队列') : tr('已关机');
        return `<div class="group"><div class="group-title">
   <button data-act="fold" data-key="${k}" class="${isFolded ? 'fold' : ''}">${icon('down')}${label}<span class="count">${group.length}</span></button>
   ${multi && k !== 'queue' && ids.length ? `<button data-key="${k}" data-act="all" class="link">${ids.every((id) => checked.has(id)) ? tr('取消全选') : tr('全选')}</button>` : ''}
   </div>${isFolded ? '' : group.map((d) => rowHTML(d)).join('')}</div>`;
      })
      .join('') ||
    (devices().length
      ? `<p class="no-results">${tr('没有匹配的模拟器')}<br><button class="link" data-act="clear-filter">${tr('清除筛选')}</button></p>`
      : `<p class="no-results">${tr('尚无可见设备')}<br><button class="link" data-act="manage">${tr('导入或创建模拟器…')}</button></p>`);
  const selected = [...checked].map(dev).filter(Boolean),
    start = selected.filter((d) => d.state === 'off').length,
    stop = selected.filter((d) => d.state === 'on').length;
  $('#selection').innerHTML = multi
    ? `<p class="hint">${tr('已选择 {0} 台设备', selected.length)}</p><div><button class="primary" data-act="batch-start" ${!start ? 'disabled' : ''}>${tr('启动 ({0})', start)}</button><button data-act="batch-stop" class="secondary" ${!stop ? 'disabled' : ''}>${tr('关闭 ({0})', stop)}</button></div>`
    : '';
}
function updateBar() {
  const launchButton = $('.toolbar [data-act="launch"]');
  const text = snapshot.ready && !devices().length ? tr('添加模拟器') : tr('启动设备');
  if (launchButton.textContent !== text) launchButton.innerHTML = icon('plus') + text;
  const n = running().filter((d) => d.state === 'on').length;
  const focus = dev(focusID);
  $('h1').textContent = focus ? tr('单机视图') : wallMode ? tr('设备墙') : tr('设备总览');
  $('#summary').innerHTML = !snapshot.ready
    ? tr('正在查找模拟器…')
    : `<span class="led ${paused || prefs.locked ? 'amber' : n ? '' : 'gray'}"></span>${paused ? tr('已暂停预览') : prefs.locked ? tr('已锁定输入') : tr('{0} 台运行中', n)}`;
  $('#summary').title = snapshot.conserve ? tr('内存紧张 · 已减少后台预览与自动化并发') : '';
  if (previewBackground && prefs.background !== 'full' && snapshot.ready && n && !paused) {
    $('#summary').textContent = prefs.background === 'pause' ? tr('后台已暂停') : tr('后台节能');
    $('#summary').title = tr('回到此窗口自动恢复实时预览，可在偏好设置调整。');
  }
  const warning = snapshot.warnings?.length ? btn('settings', 'warn', tr('检查开发工具'), '', 17) : '';
  if ($('#warning').innerHTML !== warning) $('#warning').innerHTML = warning;
  const pauseTitle = paused ? tr('恢复实时预览') : tr('暂停实时预览');
  if ($('#pause').classList.contains('active') !== paused || $('#pause').title !== pauseTitle) {
    $('#pause').innerHTML = icon(paused ? 'play' : 'pause');
    $('#pause').title = pauseTitle;
    $('#pause').setAttribute('aria-label', $('#pause').title);
    $('#pause').classList.toggle('active', paused);
  }
  $('#pause').disabled = !n;
  const lock = $('#lock');
  const lockTitle = prefs.locked ? tr('解锁设备输入') : tr('锁定设备输入');
  if (lock.getAttribute('aria-pressed') !== String(prefs.locked) || lock.title !== lockTitle) {
    lock.setAttribute('aria-pressed', String(prefs.locked));
    lock.innerHTML = icon(prefs.locked ? 'locked' : 'unlocked');
    lock.title = lockTitle;
    lock.setAttribute('aria-label', lock.title);
  }
  $$('.layout button').forEach((b) =>
    b.classList.toggle('picked', b.dataset.layout === prefs.layout && !focus),
  );
}
function render() {
  const active = running();
  if (!active.some((d) => d.id === focusID)) focusID = '';
  for (const id of checked) if (!dev(id)) checked.delete(id);
  const count = active.filter((d) => d.state === 'on').length;
  setWallMode(
    !focusID &&
      (prefs.wall === 'always'
        ? count > 1
        : prefs.wall === 'auto' && count > (snapshot.conserve ? 2 : 4)),
  );
  syncLab();
  updateBar();
  inventory();
  const ids = new Set(active.map((d) => d.id));
  for (const [id, t] of tiles) {
    const next = dev(id);
    if (
      !ids.has(id) ||
      t.d.session !== next?.session ||
      t.d.serial !== next?.serial ||
      t.d.transport !== next?.transport
    ) {
      t.input.suspend();
      t.visibility.disconnect();
      t.removed = true;
      t.status();
      t.watch.disconnect();
      t.el.remove();
      tiles.delete(id);
    }
  }
  for (const d of active) {
    let t = tiles.get(d.id);
    if (!t) {
      t = new Tile(d);
      tiles.set(d.id, t);
      canvas.append(t.el);
    }
    t.update(d);
  }
  const empty = $('#empty');
  if (!active.length) {
    const state = !snapshot.ready ? 'wait' : devices().length ? 'off' : 'none';
    const emptyKey =
      state === 'none' ? JSON.stringify([state, snapshot.tools, snapshot.devices.length]) : state;
    if (empty.dataset.state !== emptyKey) {
      empty.dataset.state = emptyKey;
      empty.innerHTML =
        state === 'wait'
          ? '<div class="loader"></div>'
          : icon('phones', 52) +
            (state === 'off'
              ? `<h2>${tr('暂无运行中的模拟器')}</h2><p>${tr('从设备列表启动一台模拟器，或一次选择多台设备并排查看。')}</p><button class="primary" data-act="launch">${tr('{0}启动设备', icon('plus'))}</button>`
              : noDevices());
    }
  } else if (empty.innerHTML) {
    empty.innerHTML = '';
    empty.dataset.state = '';
  }
  layout();
}
function layout() {
  const items = [...tiles.values()].filter((t) => !t.el.hidden);
  const n = items.length;
  if (!n) return;
  const w = canvas.clientWidth,
    h = canvas.clientHeight;
  let cols = 1,
    rows = 1,
    best = -Infinity;
  if (prefs.layout === 'auto') {
    for (let c = 1; c <= n; c++) {
      const r = Math.ceil(n / c),
        cw = w / c,
        rh = h / r;
      if (cw < 265 && c > 1) continue;
      const score =
        Math.min((cw - 32) * 2.06, rh - (rh <= 570 ? 110 : 152)) * (1 - ((r * c - n) / n) * 0.14);
      if (score > best) {
        best = score;
        cols = c;
      }
    }
  } else if (prefs.layout === 'columns') cols = n;
  rows = Math.ceil(n / cols);
  const hMin = prefs.layout === 'rows' ? Math.min(h, 600) : 346;
  canvas.style.gridTemplateColumns = `repeat(${cols},minmax(265px,1fr))`;
  canvas.style.gridTemplateRows = `repeat(${rows},minmax(${hMin}px,1fr))`;
}
new ResizeObserver(layout).observe(canvas);
function duration(ms) {
  let s = Math.floor(Math.max(0, ms) / 1000);
  return [Math.floor(s / 3600), Math.floor((s % 3600) / 60), s % 60]
    .slice(s >= 3600 ? 0 : 1)
    .map((x) => String(x).padStart(2, '0'))
    .join(':');
}
const zooms = [0.5, 0.65, 0.8, 0.9, 1, 1.15, 1.3, 1.5, 1.75, 2, 2.5, 3];
const clamp = (v, l, h) => Math.max(l, Math.min(h, v));
class Tile extends Preview {
  constructor(d) {
    super();
    this.d = d;
    this.zoom = 1;
    this.x = 0;
    this.y = 0;
    this.epoch = 0;
    this.error = '';
    this.ratio = d.tablet ? 0.75 : 0.46;
    const ios = d.os === 'iOS',
      el = (this.el = document.createElement('article'));
    el.className = 'tile ' + d.os.toLowerCase();
    el.dataset.id = d.id;
    el.innerHTML = `<div class="device-head"><span class="os ${d.os.toLowerCase()}">${icon(ios ? 'apple' : 'android', ios ? 19 : 22)}</span>
   <b title="${esc(d.name)}">${esc(d.name)}</b><small></small><span class="fps-meter" hidden></span><span class="capturetime"></span>${btn('more', 'more', tr('更多操作'), 'more', 16)}</div>
   <div class="screen-space loading">
    <div class="phone"><i></i><i></i><i></i><i></i><div class="glass"><canvas role="img" aria-label="${tr('{0} 实时画面', esc(d.name))}" ></canvas></div></div>
    <span class="wall-tag" hidden></span>
    <div class="touch-dot" aria-hidden="true"></div>
    <div class="control-note" hidden><span role="status"></span><button data-act="reconnect">${tr('重试控制')}</button></div>
    <div class="status" role="status"></div>
   </div>
   <div class="dock"><div class="tools">
    ${btn('shot', 'camera', tr('截屏'), '', 20)}${btn('record', 'record', tr('开始录屏'), '', 19)}
    <span class="sep"></span>
    ${btn('home', 'home', tr('主屏幕'), '', 18)}${btn('keyboard', 'keyboard', tr('键盘输入'), '', 19)}
    <span class="sep"></span>
    ${btn('out', 'minusZoom', tr('缩小'), '', 19)}
    <button class="percentage" data-act="reset" title="${tr('适应窗口')}">100%</button>
    ${btn('in', 'plusZoom', tr('放大'), '', 19)}
    <span class="sep"></span>
    ${btn('focus', 'expand', tr('单独查看'), '', 18)}
   </div></div>`;
    this.space = el.querySelector('.screen-space');
    this.phone = el.querySelector('.phone');
    this.img = el.querySelector('canvas');
    this.context = this.img.getContext('2d', { alpha: false });
    this.meter = el.querySelector('.fps-meter');
    this.glass = el.querySelector('.glass');
    this.watch = new ResizeObserver(() => this.size());
    this.watch.observe(this.space);
    this.offscreen = true;
    this.input = new DeviceInput(this);
    this.visibility = new IntersectionObserver(
      ([entry]) => {
        this.offscreen = !entry.isIntersecting;
        this.status();
      },
      { root: canvas },
    );
    this.visibility.observe(el);
  }
  button(act) {
    return this.el.querySelector(`[data-act="${act}"]`);
  }
  translateControls() {
    const labels = {
      more: tr('更多操作'), shot: tr('截屏'), home: tr('主屏幕'),
      record: tr('开始录屏'), finish: tr('停止录屏'),
      out: tr('缩小'), in: tr('放大'), reset: tr('适应窗口'),
    };
    for (const [action, label] of Object.entries(labels)) {
      const button = this.button(action);
      if (!button) continue;
      button.title = label;
      if (action !== 'reset') button.setAttribute('aria-label', label);
    }
    delete this.button('focus').dataset.focused;
    this.img.setAttribute('aria-label', tr('{0} 实时画面', this.d.name));
    this.button('reconnect').textContent = tr('重试控制');
    this.input.display = null;
    this.input.paintFocus(this.el.classList.contains('typing'));
  }
  update(d) {
    this.d = d;
    this.el.hidden = !!focusID && focusID !== d.id;
    this.el.querySelector('small').textContent = pretty(d);
    const fc = this.button('focus'),
      focused = focusID === d.id;
    if (fc.dataset.focused !== String(focused)) {
      fc.dataset.focused = focused;
      fc.innerHTML = icon(focused ? 'shrink' : 'expand');
      fc.title = focused ? tr('返回总览') : tr('单独查看');
      fc.setAttribute('aria-label', fc.title);
    }
    const rec = this.button('record') || this.button('finish');
    if (rec.classList.contains('recording') !== !!d.recording) {
      rec.classList.toggle('recording', !!d.recording);
      rec.innerHTML = icon(d.recording ? 'finish' : 'record', 19);
      rec.dataset.act = d.recording ? 'finish' : 'record';
      rec.title = d.recording ? tr('停止录屏') : tr('开始录屏');
      rec.setAttribute('aria-label', rec.title);
    }
    rec.disabled = !!d.saving || (!d.recording && d.state !== 'on') || pending.has(d.id);
    this.button('shot').disabled = d.state !== 'on' || pending.has(d.id);
    this.el.querySelector('.device-head').classList.toggle('recording', !!d.recording);
    this.clock();
    this.status();
  }
  clock() {
    const d = this.d;
    this.el.querySelector('.capturetime').textContent = d.recording
      ? d.saving
        ? tr('保存中…')
        : '● ' + duration(Date.now() - d.recording)
      : '';
  }
  canPreview() {
    return (
      !this.removed &&
      !this.el.hidden &&
      !paused &&
      !(previewBackground && prefs.background === 'pause') &&
      !this.offscreen &&
      this.d.state === 'on' &&
      !document.hidden
    );
  }
  size() {
    const w = this.space.clientWidth,
      h = this.space.clientHeight;
    if (!w || !h) return;
    const portrait = this.ratio <= 1,
      ratio = this.ratio;
    const shortMath = portrait ? ratio : 1 / ratio;
    const factor = this.d.os === 'iOS' ? 0.034 : 0.029;
    const outerRatio = portrait
      ? (shortMath * (1 + 2 * factor)) / (1 + 2 * factor * shortMath)
      : (1 + 2 * factor * shortMath) / (shortMath * (1 + 2 * factor));
    let width = Math.min(w - 42, (h - 26) * outerRatio);
    let height = width / outerRatio;
    const short = Math.min(width, height),
      b = (short * factor) / (1 + 2 * factor);
    const r = short * (this.d.tablet ? 0.061 : this.d.os === 'iOS' ? 0.193 : 0.147);
    this.pw = width;
    this.ph = height;
    this.phone.style.cssText = `width:${width}px;height:${height}px;--radius:${r}px;--bezel:${b}px;--edge:${Math.max(1, b * 0.27)}px`;
    this.transform();
  }
  transform() {
    const limitX = Math.max(0, (this.pw * this.zoom - this.space.clientWidth) / 2 + 18),
      limitY = Math.max(0, (this.ph * this.zoom - this.space.clientHeight) / 2 + 16);
    this.x = clamp(this.x, -limitX, limitX);
    this.y = clamp(this.y, -limitY, limitY);
    this.phone.style.transform = `translate(${this.x}px,${this.y}px) scale(${this.zoom})`;
    this.space.classList.toggle('zoomed', this.zoom > 1);
    this.button('reset').textContent = Math.round(100 * this.zoom) + '%';
    this.button('out').disabled = this.zoom === zooms[0];
    this.button('in').disabled = this.zoom === zooms.at(-1);
  }
  changeZoom(op) {
    this.input.stop();
    this.zoom =
      op === 'reset'
        ? 1
        : zooms[clamp(zooms.indexOf(this.zoom) + (op === 'in' ? 1 : -1), 0, zooms.length - 1)];
    if (this.zoom <= 1) this.x = this.y = 0;
    this.transform();
    this.wake();
  }
}
function popMenu(b, d) {
  const line = (act, i, label, cl = '') =>
    `<button class="${cl}" data-act="${act}">${icon(i, 16)}${label}</button>`;
  const android = d.os === 'Android';
  menu.dataset.id = d.id;
  menu.innerHTML =
    `<div class="hint">${esc(d.version)}<br>${esc(d.serial || d.avd)}</div>` +
    line(
      'focus',
      focusID === d.id ? 'shrink' : 'expand',
      focusID === d.id ? tr('返回总览') : tr('单独查看'),
    ) +
    line('reset', 'refresh', tr('适应窗口')) +
    (d.agent ? line('take', 'locked', tr('接管设备 · 撤销授权')) : '') +
    (tiles.get(d.id)?.input.enabled()
      ? line('home', 'home', tr('主屏幕')) +
        (android ? line('back', 'back', tr('返回')) : line('paste', 'paste', tr('粘贴设备剪贴板')))
      : '') +
    '<hr>' +
    (d.recording
      ? line('finish', 'finish', tr('停止录屏'))
      : d.state === 'on'
        ? line('stop', 'power', tr('关闭模拟器'), 'destructive')
        : `<p class="hint">${tr('设备状态切换中…')}</p>`);
  menu.hidden = false;
  const rect = b.getBoundingClientRect();
  menu.style.left = Math.min(innerWidth - menu.offsetWidth - 10, rect.right - 45) + 'px';
  menu.style.top = Math.min(innerHeight - menu.offsetHeight - 10, rect.bottom + 6) + 'px';
}
function modal(type, title, body) {
  for (const t of tiles.values()) t.input.suspend();
  dialogType = type;
  dialog.classList.toggle('settings', type === 'settings' || type === 'manage' || type === 'lab');
  dialog.classList.toggle('manager', type === 'manage');
  dialog.setAttribute('aria-label', title);
  dialog.innerHTML = `<h2>${title}${btn('cancel', 'x', tr('关闭'), '', 15)}</h2>${body}`;
  if (!dialog.open) dialog.showModal();
}
function cancel() {
  if (dialog.getAttribute('aria-busy') === 'true') return;
  if (dialogType === 'lab') closeLab();
  dialog.close();
  dialogType = '';
}
async function loadHealth() {
  const el = $('#resourceStats');
  if (!el || el.loading || performance.now() < (el.retry || 0)) return;
  el.loading = true;
  try {
    const d = await (await request('diagnostics')).json();
    el.metrics = d;
    const mem = d.freeMiB ? (d.freeMiB / 1024).toFixed(1) + ' GiB' : tr('未知');
    el.textContent = tr('{0} · 可用内存估算 {1}{2}{3} · 画面源 {4} · 启动队列 {5} · 自动化 {6}/{7}，等待 {8}{9}', d.warning ? tr('正在降载') : tr('正常'), mem, d.rssMiB != null ? tr(' · 进程 {0} MiB', d.rssMiB) : '', d.hostSwapMiB != null ? tr(' · 系统交换 {0} MiB', d.hostSwapMiB) : '', d.feeds, d.boot, d.active, d.limit, d.waiting, d.benchmark ? tr(' · 压测中') : '');
    const c = d.capture;
    if (c) el.textContent += tr(' · 本次运行：采集 {0}，复用 {1}，取消 {2}，失败 {3}', c.reads, c.cached + c.joined, c.canceled, c.failed);
    const burst = d.lastBurst;
    if (burst && (burst.frames || burst.unchanged || burst.late)) {
      el.textContent += tr(' · 最近连续取帧：发送 {0} 帧（{1} KiB），跳过重复 {2}，延迟 {3} 次', burst.frames, Math.ceil(burst.bytes / 1024), burst.unchanged, burst.late);
    }
  } catch {
    el.metrics = undefined;
    el.textContent = tr('资源状态暂不可用，将自动重试。');
  } finally {
    el.loading = false;
    el.retry = performance.now() + 1500;
  }
}
let activeRun, lastRun;
let comparison = new PreviewComparison(), comparisonNote = '';
const roundOptions = () => ({
  targetFPS: prefs.fps, equal: prefs.equal, quality: samplingQuality || prefs.quality,
  layout: prefs.layout, wall: wallMode, burst: prefs.burst,
});
const roundContext = (items) => {
  const { quality, ...options } = roundOptions();
  return JSON.stringify([options, devicePixelRatio, prefs.sensitivity, innerWidth, innerHeight,
    items.map((t) => [t.d.id, t.d.session, t.mode, t.width, t.height, t.pw, t.ph, t.zoom])]);
};
function overrideQuality(value) {
  samplingQuality = value;
  for (const t of tiles.values()) {
    t.step = t.latency = t.adjustAt = 0;
    if (!t.thumbnail()) t.wake();
  }
}
const runTiles = () => [...tiles.values()].filter((t) =>
  t.canPreview() && t.ready && !t.stale && !t.thumbnail());
async function runHealth() {
  const controller = new AbortController();
  const timeout = setTimeout(() => controller.abort(), 1500);
  try {
    return await (await request('diagnostics', null, controller.signal)).json();
  } catch {
    return null;
  } finally {
    clearTimeout(timeout);
  }
}
function showRound() {
  const b = $('#run-start');
  if (!b) return;
  b.disabled = !!activeRun || !runTiles().length;
  b.textContent = activeRun ? tr('采样中…') : tr('采样 15 秒');
  $('#run-copy').hidden = !lastRun;
  const next = comparison.next;
  const ab = $('#run-ab');
  ab.disabled = b.disabled || previewBackground;
  ab.hidden = !next;
  ab.textContent = comparison.rows.length ? tr('继续 {0}（{1}/10）', next === 'auto' ? tr('A · 自动') : tr('B · 轻量'), comparison.rows.length) : tr('开始 A/B 对照');
  $('#ab-reset').hidden = !!activeRun || !comparison.rows.length;
  $('#ab-copy').hidden = !!next;
  const info = $('#ab-summary');
  if (!next) {
    const { auto, light } = comparison.report();
    const show = ({ median, min, max }) => tr('{0}（{1}–{2}）', median, min, max);
    info.textContent = tr('完成 10 轮 · 手势 P95 中位数（范围）：自动 {0} ms，轻量 {1} ms。仅比较本次手动操作。', show(auto.gestureP95), show(light.gestureP95));
  } else info.textContent = tr(comparisonNote) || tr('自动与轻量交替各 5 轮。每轮预热 2 秒，再以相同节奏滑动 15 秒，结束后恢复原画质。');
  const el = $('#run-summary');
  if (activeRun) el.textContent = tr('请关闭偏好设置，在同一台设备上连续滑动。');
  else if (!lastRun) el.textContent = b.disabled ? tr('请先打开一台可交互的实时预览。') :
    tr('采样时请在同一台设备滑动至少 5 次。只记录本轮性能数据，不记录画面或操作内容。');
  else {
    const { assessment: a, devices } = lastRun;
    const name = { insufficient: tr('样本不足'), limited: tr('结果受限'), sampled: tr('样本已收集') }[a.status];
    const touched = devices.find((d) => d.gestureToDrawMs.count) || devices[0];
    el.textContent = tr('上轮 {0} 秒 · {1} · {2} 绘制 {3} 帧，手势 {4} 次 · 手势 P50 / P95 / P99：{5} ms。{6}', (lastRun.durationMs / 1000).toFixed(1), name, touched.os, touched.pipelineMs.count, touched.gestureToDrawMs.count, touched.gestureToDrawMs.p50p95p99, a.reasons.map((reason) => tr(reason)).join(' '));
  }
}
async function startRound(compare = false) {
  if (activeRun || (compare && (!comparison.next || previewBackground))) return;
  const run = (activeRun = { compare, hosts: [] });
  showRound();
  run.hosts.push(await runHealth());
  if (activeRun !== run) return;
  run.tiles = runTiles();
  if (!run.tiles.length || !dialog.open || dialogType !== 'settings' || (compare && previewBackground)) {
    activeRun = null;
    showRound();
    return;
  }
  cancel();
  const stop = $('#run-stop');
  if (compare) {
    comparisonNote = '';
    overrideQuality(comparison.next);
    run.context = roundContext(run.tiles);
  }
  run.options = roundOptions();
  const readyAt = performance.now() + (compare ? 2000 : 0);
  stop.hidden = false;
  stop.onclick = () => endRound(run, true);
  const tick = () => {
    const now = performance.now();
    const current = runTiles();
    if (document.hidden || current.length !== run.tiles.length ||
        current.some((t) => !run.tiles.includes(t)) ||
        JSON.stringify(run.options) !== JSON.stringify(roundOptions()))
      run.changed = true;
    if (compare && (run.changed || previewBackground || roundContext(current) !== run.context))
      return endRound(run, true);
    if (snapshot.conserve) run.pressure = true;
    const prefix = compare ? comparison.next === 'auto' ? 'A · ' : 'B · ' : '';
    if (now < readyAt) {
      stop.textContent = tr('{0}预热 {1}s · 取消', prefix, Math.ceil((readyAt - now) / 1000));
      return;
    }
    if (run.start == null) {
      run.start = now;
      for (const t of run.tiles) t.round = new PreviewRound(t, now);
    }
    const elapsed = now - run.start;
    if (elapsed >= 15000) return endRound(run, elapsed > 15500);
    stop.textContent = tr('{0}结束采样 · {1}s', prefix, Math.ceil((15000 - elapsed) / 1000));
  };
  run.tick = setInterval(tick, 250);
  run.health = setInterval(() => {
    const i = run.hosts.push(null) - 1;
    runHealth().then((d) => { run.hosts[i] = d; });
  }, 4000);
  tick();
}
async function endRound(run, early) {
  if (activeRun !== run || run.ending) return;
  run.ending = true;
  clearInterval(run.tick);
  clearInterval(run.health);
  const stop = $('#run-stop');
  stop.hidden = true;
  stop.onclick = null;
  if (run.compare) overrideQuality(undefined);
  if (run.start == null) {
    activeRun = null;
    comparisonNote = '预热已中止，请保持当前窗口在前台、布局不变再试。';
    showRound();
    notify(tr('预热已中止，已恢复原画质。'));
    return;
  }
  const durationMs = Math.round(performance.now() - run.start);
  const devices = run.tiles.map((t) => {
    const report = t.round.finish(t);
    t.round = null;
    return report;
  });
  run.hosts.push(await runHealth());
  if (activeRun !== run) return;
  const assessment = reviewRound(devices, run.hosts, early || run.changed);
  if (run.pressure && !run.hosts.some((d) => d?.warning)) {
    assessment.reasons.push('采样中触发降载，请降低负载后重测。');
    if (assessment.status === 'sampled') assessment.status = 'limited';
  }
  lastRun = {
    type: 'simdeck-preview-round-v1', time: new Date().toISOString(), durationMs,
    ...run.options, hosts: run.hosts, devices, assessment,
  };
  if (run.compare) comparisonNote = comparison.add(lastRun, run.context);
  activeRun = null;
  showRound();
  if (run.compare)
    return notify(tr(comparisonNote) || tr('已收集 {0}/10 轮，回到「预览性能」{1}', comparison.rows.length, comparison.next ? tr('继续对照。') : tr('查看报告。')));
  notify(tr('采样结束，可在「偏好设置 → 预览性能」查看本轮结果。'));
}

function refreshStats() {
  const box = $('#previewStats');
  if (!box || box.closest('[hidden]')) return;
  loadHealth();
  showRound();
  const html =
    [...tiles.values()]
      .map((t) => {
        const value = paused
          ? tr('已暂停')
          : !t.canPreview()
            ? tr('未显示')
            : t.error
              ? tr('重试中')
              : t.stale || !t.ready || t.fps == null
                ? tr('连接中')
                : t.fps + ' fps';
        return `<div class="stat" title="${tr('排队 / 取帧 / 解码 / 上屏（毫秒）：{0} · 连续取帧 {1} 次，跳过 {2} 帧 · 失败 {3} / {4} · 回退 {5} · 连续绘制间隔 P95 {6} ms · 手势到绘制 P50 / P95 {7} ms', t.timing || '—', t.bursts, t.dropped, t.failures, t.attempts, t.fallbacks, percentiles(t.intervals, [0.95]), percentiles(t.gestures))}"><span title="${esc(t.d.name)}">${esc(t.d.name)}</span><small>${t.thumbnail() ? tr('缩略图') : channels[t.mode] || t.d.os} · ${percentiles(t.samples, [0.5, 0.95, 0.99])} ms</small><b>${value}</b></div>`;
      })
      .join('') || `<div class="hint">${tr('启动模拟器后，在这里查看各设备的实时帧率。')}</div>`;
  const visible = [...tiles.values()].filter((t) => t.canPreview() && !t.stale);
  const tip = $('#compatTip');
  const hints = [];
  if (snapshot.conserve)
    hints.push(tr('系统内存紧张，已降低缩略图刷新频率；自动化任务最多 2 台并行。'));
  const ceiling = Math.min(10, prefs.fps);
  if (visible.some((t) => t.mode === 'adb'))
    hints.push(
      tr('Android 使用 ADB，最高 {0} fps，松开鼠标后执行拖动。请核对 Emulator 版本，尝试使用默认端口重新启动此模拟器。', ceiling),
    );
  if (visible.some((t) => t.mode === 'simctl'))
    hints.push(tr('iOS 使用截屏兼容模式，最高 {0} fps。', ceiling));
  const hint = hints.join(' ');
  if (tip.textContent !== hint) tip.textContent = hint;
  const plan = $('[data-pref="equal"]').closest('.pref').querySelector('.hint');
  const description = wallMode
    ? tr('设备墙运行中，此项只在多屏实时模式下生效。')
    : prefs.equal
      ? tr('各屏平分目标帧率预算，适合对比动画；静止画面仍会自动降频。')
      : prefs.fps === 60
        ? tr('优先刷新操作中的设备，其他屏按可见数量分配帧率。停手后恢复均衡。')
        : tr('双屏均按所选帧率刷新。流畅档或多开时优先刷新操作中的设备。');
  if (plan.textContent !== description) plan.textContent = description;
  if (box.rendered !== html) {
    box.rendered = html;
    box.innerHTML = html;
  }
}
function showPrefs(section) {
  for (const b of $$('.prefs-tabs button')) {
    const selected = b.dataset.section === section;
    b.classList.toggle('picked', selected);
    b.setAttribute('aria-pressed', String(selected));
  }
  for (const p of $$('.prefs-page')) p.hidden = p.id !== section;
  $('.prefs-body').scrollTop = 0;
  $('[data-act="defaults"]').hidden = section !== 'performance';
  refreshStats();
}
function setPreference(key, value) {
  if (key === 'language') {
    if (!['auto', 'en', 'zh-CN'].includes(value)) return;
    prefs.language = value;
    refreshLanguage();
    render();
    settings('general', true);
    $('[data-pref="language"]').focus({ preventScroll: true });
    savePrefs();
    return;
  }
  if (key) prefs[key] = value;
  else {
    Object.assign(prefs, previewDefaults);
    for (const el of $$('[data-pref]')) {
      const v = prefs[el.dataset.pref];
      if (el.type === 'checkbox') el.checked = v;
      else el.value = v;
    }
  }
  savePrefs();
  if (!key || key === 'tablets' || key === 'wall' || key === 'background') render();
  for (const t of tiles.values()) {
    if (!key || ['quality', 'fps', 'equal', 'wall', 'burst'].includes(key)) {
      if (!key || key === 'quality' || key === 'fps') {
        t.step = 0;
        t.latency = 0;
        t.adjustAt = 0;
      }
      t.wake();
    }
    t.measure(performance.now());
  }
  refreshStats();
}
function settings(section = 'performance', translate = false) {
  if (dialog.open && !(translate && dialogType === 'settings')) return;
  menu.hidden = true;
  const line = (key, name, desc, options) => {
    const input = options
      ? `<select data-pref="${key}" aria-label="${name}">${options.map(([v, label]) => `<option value="${v}" ${String(prefs[key]) === String(v) ? 'selected' : ''}>${label}</option>`).join('')}</select>`
      : `<input type="checkbox" role="switch" data-pref="${key}" aria-label="${name}" ${prefs[key] ? 'checked' : ''}>`;
    return `<label class="pref"><span>${name}<span class="hint">${desc}</span></span>${input}</label>`;
  };
  const path = (name, value) =>
    `<p>${name}<br><span class="path">${esc(value || tr('未找到'))}</span></p>`;
  const warn = snapshot.warnings || [];
  modal(
    'settings',
    tr('偏好设置'),
    `
  <div class="segment prefs-tabs" role="group" aria-label="${tr('设置分类')}">
   <button data-section="performance">${tr('预览性能')}</button>
   <button data-section="general">${tr('操作与通用')}</button>
   <button data-section="storage">${tr('保存位置')}</button>
   <button data-section="connection">${tr('连接与帮助{0}', warn.length ? ' · ' + warn.length : '')}</button>
  </div>
  <div class="prefs-body">
    <section class="prefs-page" id="performance">
     ${line('fps', tr('目标帧率'), tr('画面静止时自动降频，暂停预览不影响录屏。'), [
       [60, tr('流畅 · 60 fps')],
       [30, tr('均衡 · 30 fps')],
       [2, tr('节能 · 2 fps')],
     ])}
     ${line(
       'wall',
       tr('智能设备墙'),
       tr('自动模式下内存紧张时 3 台起启用。仅主屏实时取帧，其他屏轮询。首次点击缩略图只切换主屏，不发送触摸。'),
       [
         ['auto', tr('自动 · 5 台起')],
         ['always', tr('多机始终开启')],
         ['never', tr('关闭 · 全部实时')],
       ],
     )}
     ${line('equal', tr('多屏调度'), tr('优先刷新操作中的设备，另一屏最高 30 fps，停手后自动恢复。'), [
       [false, tr('操作优先')],
       [true, tr('各屏均衡')],
     ])}
     ${line('quality', tr('预览画质'), tr('自动根据窗口大小和负载调整，不影响截屏和录屏清晰度。'), [
       ['auto', tr('自动')],
       ['sharp', tr('高清')],
       ['light', tr('低负载')],
     ])}
     ${line('burst', tr('连续取帧 · 实验功能'), tr('仅用于操作优先、60 fps 和快速通道。每次最多 0.5 秒，内存紧张或传输异常时自动回退。'))}
     ${line('meter', tr('在设备标题显示帧率'), tr('操作时也能查看每台设备的预览表现。'))}
     ${line('background', tr('后台预览'), tr('切到其他窗口时降低负载，返回即恢复。隐藏时停止预览，不影响录屏或测试。'), [
       ['auto', tr('智能节能')],
       ['pause', tr('暂停预览')],
       ['full', tr('保持原帧率')],
     ])}
     <div class="stat-box"><strong>${tr('资源与预览')}</strong> <button class="link" id="copy-perf">${tr('复制匿名指标')}</button><div class="hint" id="resourceStats">${tr('正在获取资源状态…')}</div><div id="previewStats"></div><div id="compatTip"></div>
      <div class="hint" id="perf-review" role="status"></div>
      <div class="hint">${tr('最近 120 次绘制的排队至画布耗时估算（P50 / P95 / P99），悬停查看分项。手势延迟指发送至下一次新画面绘制，不代表物理屏响应。复制不含设备名称或标识。')}</div>
     </div>
      <div class="stat-box"><strong>${tr('滑动响应采样')}</strong>
       <button id="run-start" class="link">${tr('采样 15 秒')}</button>
       <button id="run-copy" class="link" hidden>${tr('复制上轮报告')}</button>
       <div id="run-summary" class="hint" role="status"></div>
       <button id="run-ab" class="link">${tr('开始 A/B 对照')}</button>
       <button id="ab-copy" class="link" hidden>${tr('复制对照报告')}</button>
       <button id="ab-reset" class="link" hidden>${tr('重置对照')}</button>
       <div id="ab-summary" class="hint" role="status"></div>
      </div>
    </section>
    <section class="prefs-page" id="general" hidden>
      ${line('language', tr('界面语言'), tr('自动跟随系统或浏览器的首选语言。'), [
        ['auto', tr('跟随系统')],
        ['zh-CN', '简体中文'],
        ['en', 'English'],
      ])}
      ${line('hoverScroll', tr('悬停时控制滚动'), tr('关闭时，先点击设备画面或键盘按钮再滚动，避免误触。'))}
      ${line('sensitivity', tr('滚动灵敏度'), tr('仅影响鼠标滚轮和触控板，不改变按住拖动的距离。'), [
        [65, tr('精细')],
        [100, tr('标准')],
        [140, tr('快速')],
      ])}
      ${mac ? line('tablets', tr('显示 iPad'), tr('已运行的 iPad 始终可见。')) : ''}
      ${line('headless', tr('在后台启动 Android'), tr('之后从这里启动的 Android 模拟器不再弹出独立窗口。'))}
      ${line('hostGPU', tr('使用主机 GPU 启动 Android'), tr('仅影响之后从这里启动的设备，不修改 AVD 文件。黑屏或异常时请关闭后重启该设备。'))}
      <button class="link" data-section="storage">${tr('{0}设置截屏与录屏位置…', icon('folder', 16))}</button>
    </section>
    <section class="prefs-page" id="storage" hidden>${storagePage()}</section>
    <section class="prefs-page" id="connection" hidden>
      ${studio ? `<h3>${tr('本机工作台')}</h3><p>${tr('约 60 分钟无操作会自动退出管理会话。回到 Studio 终端按回车重新登录。退出后服务、录屏及已授权的访客和 Agent 仍会运行。停止服务请在终端按 Ctrl+C。')}</p><button class="link" data-act="logout">${tr('退出管理会话')}</button>` : ''}
      <h3>${tr('开发工具')}</h3><button class="link" data-act="manage">${tr('{0}导入或创建模拟器…', icon('plus', 16))}</button>
      ${warn.map((w) => `<p class="issue">${esc(locale.message(w))}</p>`).join('')}
      ${mac ? path('Xcode · simctl', snapshot.tools.sim) : ''}
      ${path('Android · adb', snapshot.tools.adb)}${path('Android Emulator', snapshot.tools.emulator)}
      <h3>${tr('手势与键盘')}</h3>
      <p>${tr('点按、长按或拖动设备画面。Android 实时模式支持跟手拖动；兼容模式通过 ADB 在松开后执行。点「…」可返回。')}</p>
      <p>${tr('顶部锁形按钮可停用全部设备输入。按住 {0} 滚动缩放，放大后按住 {1} 拖动画面平移。', mac ? '⌘' : 'Ctrl', mac ? 'Option' : 'Alt')}</p>
      <p>${tr('蓝色键盘表示当前输入设备。按 Esc 退出，切换窗口会自动断开键盘。支持英文、数字、标点和方向键；中文请用设备输入法。')}</p>
      ${mac ? `<p>${tr('iOS 显示「仅预览」时，可重试控制或在 Apple Simulator 中操作。「粘贴设备剪贴板」仅发送设备粘贴按键。')}</p>` : ''}
    </section>
  </div>
  <div class="dialog-actions"><span class="hint">${tr('SimDeck{0} 3.5 预览版 · 自动保存', studio ? ' Studio' : '')}</span><button class="link" data-act="defaults">${tr('恢复预览默认值')}</button><button class="primary" data-act="cancel">${tr('完成')}</button></div>`,
  );
  $('#run-start').onclick = () => startRound();
  $('#run-ab').onclick = () => startRound(true);
  $('#ab-reset').onclick = () => {
    comparison = new PreviewComparison();
    comparisonNote = '';
    showRound();
  };
  $('#run-copy').onclick = $('#ab-copy').onclick = async (e) => {
    try {
      const report = e.currentTarget.id === 'ab-copy' ? comparison.report() : lastRun;
      await navigator.clipboard.writeText(JSON.stringify(report, null, 2));
      notify(tr('已复制匿名报告'));
    } catch {
      notify(tr('剪贴板不可用'));
    }
  };
  $('#copy-perf').onclick = async (e) => {
    const b = e.currentTarget;
    const metrics = {
      time: new Date().toISOString(),
      host: $('#resourceStats').metrics,
      targetFPS: prefs.fps,
      devices: [...tiles.values()].map((t) => t.metrics()),
    };
    const review = assessPreviewMetrics(metrics.host, metrics.devices);
    metrics.assessment = review;
    const labels = {
      insufficient: tr('滑动样本不足'),
      limited: tr('滑动样本受限'),
      sampled: tr('已有滑动样本，请分轮对照，不代表帧率达标'),
    };
    $('#perf-review').textContent = [labels[review.status], ...review.reasons.map((reason) => tr(reason))].join(' · ');
    try {
      await navigator.clipboard.writeText(JSON.stringify(metrics, null, 2));
      b.textContent = tr('已复制');
    } catch {
      b.textContent = tr('剪贴板不可用');
    }
    setTimeout(() => {
      b.textContent = tr('复制匿名指标');
    }, 1800);
  };
  showPrefs(section);
}

function launch() {
  launchSet = new Set();
  modal(
    'launch',
    tr('启动设备'),
    `<label class="search">${icon('search')}<input id="launch-query" type="search" placeholder="${tr('搜索名称或系统版本')}" spellcheck="false"></label>
  <div class="launch-list"></div><div class="hint" id="launch-estimate" role="status" hidden title="${tr('按 AVD 内存配置估算；iOS 或配置未知按每台 2 GiB，并按运行和待启动数量为系统另留 1–4 GiB。不代表实际占用或并发上限。')}"></div><button class="link" data-act="manage">${tr('{0}导入或创建模拟器…', icon('plus', 15))}</button>
  <div class="dialog-actions"><span class="hint" id="launch-count"></span><button class="secondary" data-act="cancel">${tr('取消')}</button><button class="primary" data-act="launch-go">${tr('启动')}</button></div>`,
  );
  $('#launch-query').addEventListener('input', drawLaunch);
  $('#launch-query').focus();
  drawLaunch();
}
let estimateTimer,
  estimateSequence = 0;
function estimateLaunch() {
  const text = $('#launch-estimate'),
    seq = ++estimateSequence;
  clearTimeout(estimateTimer);
  text.hidden = !launchSet.size;
  if (text.hidden) return;
  if (launchSet.size > 64) {
    text.textContent = tr('一次最多提交 64 台');
    return;
  }
  text.textContent = tr('正在估算内存…');
  const targets = [...launchSet].map((id) => ({ id }));
  const gib = (n) => (n / 1024).toFixed(1) + ' GiB';
  estimateTimer = setTimeout(async () => {
    if (!text.isConnected || !dialog.open) return;
    try {
      const { free, need, reserve, warning, queued } = await labRequest('capacity', { targets });
      if (seq !== estimateSequence || !text.isConnected) return;
      const wait = warning || (free > 0 && free < need);
      text.classList.toggle('issue', wait);
      text.textContent =
        tr('本批估算 {0}（含 {1} 预留）{2}{3}{4}', gib(need), gib(reserve), free ? tr(' · 当前可用约 {0}', gib(free)) : tr(' · 可用内存未知'), queued ? tr(' · 未计入队列中的 {0} 台', queued) : '', wait ? tr('。内存紧张时会暂停后续启动。') : tr('。按启动时的实际余量逐台检查。'));
    } catch (e) {
      if (seq === estimateSequence) text.textContent = e.message;
    }
  }, 180);
}
function drawLaunch() {
  const rows = devices().filter(
    (d) => !d.queue && d.state === 'off' && match(d, $('#launch-query').value),
  );
  $('.launch-list').innerHTML =
    rows.map((d) => rowHTML(d, true)).join('') || `<p class="no-results">${tr('没有可启动的匹配设备')}</p>`;
  $('#launch-count').textContent = tr('已选择 {0} 台设备', launchSet.size);
  $('[data-act="launch-go"]').disabled = !launchSet.size || launchSet.size > 64;
  estimateLaunch();
}
function toggle(set, id) {
  if (set.has(id)) set.delete(id);
  else set.add(id);
}
function focusTile(id) {
  focusID = focusID === id ? '' : id;
  render();
  canvas.scrollTo(0, 0);
}
function selectMode(on) {
  multi = on;
  checked.clear();
  inventory();
}
function batch(op, ids) {
  selectMode(false);
  if (op === 'start') {
    focusID = '';
    const targets = ids.filter((id) => !pending.has(id) && !dev(id)?.queue);
    if (!targets.length) return;
    for (const id of targets) pending.add(id);
    render();
    request('action', { op, ids: targets, headless: prefs.headless, hostGPU: prefs.hostGPU })
      .then(() => {
        if (targets.length > 1) notify(tr('已提交 {0} 台设备，将逐台确认系统就绪', targets.length));
      })
      .catch((e) => notify(e.message, 5500))
      .finally(async () => {
        for (const id of targets) pending.delete(id);
        await poll(true);
        render();
      });
    return;
  }
  for (const { id, session } of ids) perform(op, id, undefined, session);
  render();
}
function confirmStop(ids) {
  const ds = ids.map(dev).filter((d) => d?.state === 'on');
  if (!ds.length) return;
  const recording = ds.filter((d) => d.recording);
  if (recording.length) {
    notify(tr('请先停止录屏：{0}', recording.map((d) => d.name).join('、')));
    return;
  }
  toStop = ds.map(({ id, session }) => ({ id, session }));
  modal(
    'stop',
    tr('关闭模拟器？'),
    `<p>${tr('将关闭 {0} 台设备，正在运行的调试会话也会断开。', ds.length)}</p>
  <p class="hint">${ds.map((d) => esc(d.name + ' · ' + d.version)).join('<br>')}</p>
  <div class="dialog-actions"><button class="secondary" data-act="cancel">${tr('取消')}</button><button class="danger" data-act="stop-go">${tr('关闭 {0} 台', ds.length)}</button></div>`,
  );
  $('.dialog-actions .secondary').focus();
}
$('#query').addEventListener('input', inventory);
dialog.addEventListener('change', (e) => {
  if (e.target.id === 'groupFiles') return changeStorage('group', '', e.target.value);
  const k = e.target.dataset.pref;
  if (!k) return;
  const value = e.target.value;
  setPreference(
    k,
    e.target.type === 'checkbox'
      ? e.target.checked
      : k === 'language' || k === 'quality' || k === 'wall' || k === 'background'
        ? value
        : k === 'equal'
          ? value === 'true'
          : Number(value),
  );
});
dialog.addEventListener('cancel', (e) => {
  e.preventDefault();
  cancel();
});
dialog.addEventListener('close', () => {
  if (dialog.open) return;
  closeLab();
  dialogType = '';
});
dialog.addEventListener('click', (e) => {
  if (e.target !== dialog) return;
  const r = dialog.getBoundingClientRect();
  if (e.clientX < r.left || e.clientX > r.right || e.clientY < r.top || e.clientY > r.bottom)
    cancel();
});
document.addEventListener(
  'pointerdown',
  (e) => {
    for (const t of tiles.values()) {
      if (
        !t.glass.contains(e.target) &&
        !t.input.kb.contains(e.target) &&
        (document.activeElement === t.glass || t.input.scroll)
      )
        t.input.suspend();
    }
  },
  true,
);
function previewFocus(background) {
  if (background === previewBackground || !token) return;
  previewBackground = background;
  if (activeRun && background) activeRun.changed = true;
  if (prefs.background === 'full') return;
  updateBar();
  for (const t of tiles.values()) {
    t.status();
    if (!background && !t.thumbnail() && prefs.background !== 'pause') t.wake();
  }
}
window.addEventListener('focus', () => previewFocus(false));
window.addEventListener('blur', () => {
  for (const t of tiles.values()) t.input.suspend();
  previewFocus(true);
});
document.addEventListener('visibilitychange', () => {
  if (activeRun && document.hidden) activeRun.changed = true;
  if (activeRun?.compare && activeRun.tick && document.hidden) endRound(activeRun, true);
  if (!document.hidden && token) {
    previewFocus(!document.hasFocus());
    poll();
  }
  for (const t of tiles.values()) t.status();
});
document.addEventListener('mousedown', (e) => {
  if (e.target.closest('.drag') && !e.target.closest('button') && e.button === 0) host('drag');
});
document.addEventListener('click', (e) => {
  const b = e.target.closest('button'),
    row = e.target.closest('.device-row'),
    id = e.target.closest('[data-id]')?.dataset.id;
  const act = b?.dataset.act || (row ? 'choose' : '');
  const d = dev(id),
    tile = tiles.get(id);
  const wasMenu = !menu.hidden && menu.dataset.id === id;
  menu.hidden = true;
  if (!token || b?.disabled) return;
  if (studio && act === 'logout') return studioAuth.logout();
  if (b?.dataset.store) return changeStorage(b.dataset.store, b.dataset.kind);
  if (b?.dataset.createOs) return showManager(b.dataset.createOs);
  if (b?.dataset.section) return showPrefs(b.dataset.section);
  if (b?.dataset.os) {
    platform = b.dataset.os;
    inventory();
    return;
  }
  if (b?.dataset.layout) {
    prefs.layout = b.dataset.layout;
    focusID = '';
    savePrefs();
    render();
    canvas.scrollTo(0, 0);
    return;
  }
  switch (act) {
    case 'lab':
      return showLab();
    case 'take':
      return takeDevice(d);
    case 'sidebar':
      document.body.classList.toggle('sidebar-off');
      break;
    case 'clear-filter':
      showAllDevices();
      break;
    case 'select':
      selectMode(!multi);
      break;
    case 'fold':
      toggle(folded, b.dataset.key);
      inventory();
      break;
    case 'all': {
      const ids = filtered()
        .filter((d) => !d.queue && d.state === (b.dataset.key === 'off' ? 'off' : 'on'))
        .map((d) => d.id);
      const all = ids.every((id) => checked.has(id));
      ids.forEach((id) => (all ? checked.delete(id) : checked.add(id)));
      inventory();
      break;
    }
    case 'choose':
      if (!d || d.queue || pending.has(id) || !['on', 'off'].includes(d.state)) break;
      if (dialog.open && dialogType === 'launch') {
        toggle(launchSet, id);
        drawLaunch();
      } else if (multi) {
        toggle(checked, id);
        inventory();
      } else if (d.state === 'on') focusTile(id);
      else batch('start', [id]);
      break;
    case 'batch-start':
      batch(
        'start',
        [...checked].filter((id) => dev(id)?.state === 'off'),
      );
      break;
    case 'batch-stop':
      confirmStop([...checked]);
      break;
    case 'refresh':
      b.classList.add('busy');
      perform('refresh');
      setTimeout(() => b.classList.remove('busy'), 820);
      break;
    case 'defaults':
      setPreference();
      break;
    case 'settings':
      settings(b.closest('#warning,#empty') ? 'connection' : 'performance');
      break;
    case 'folder':
      openCaptures(b);
      break;
    case 'save-settings':
      settings('storage');
      break;
    case 'manage':
      showManager();
      break;
    case 'scan-now':
      showManager('scan-now');
      break;
    case 'manage-create':
      showManager('create');
      break;
    case 'reload':
      showManager($('[data-create-os].picked').dataset.createOs);
      break;
    case 'import':
      manageOp('scan');
      break;
    case 'create':
      manageOp('create');
      break;
    case 'start-new':
      if (d?.state === 'off') {
        cancel();
        batch('start', [id]);
      } else {
        cancel();
        notify(tr('设备状态已变化，请在侧栏确认。'));
      }
      break;
    case 'tablets':
      if (dialog.open) cancel();
      setPreference('tablets', true);
      showAllDevices();
      break;
    case 'launch':
      if (!devices().length) return showManager();
      launch();
      break;
    case 'launch-go':
      cancel();
      batch(
        'start',
        [...launchSet].filter((id) => dev(id)?.state === 'off'),
      );
      break;
    case 'cancel':
      cancel();
      break;
    case 'lock':
      return lockInput(b);
    case 'pause':
      paused = !paused;
      render();
      break;
    case 'more':
      if (d && !wasMenu) popMenu(b, d);
      break;
    case 'focus':
      focusTile(id);
      break;
    case 'cancelStart':
      perform('cancelStart', id);
      break;
    case 'start':
      batch('start', [id]);
      break;
    case 'stop':
      confirmStop([id]);
      break;
    case 'stop-go':
      cancel();
      batch('stop', toStop);
      break;
    case 'in':
    case 'out':
    case 'reset':
      tile?.changeZoom(act);
      break;
    case 'reconnect':
      tile?.input.connect();
      break;
    case 'keyboard':
      tile?.input.toggle();
      break;
    case 'paste':
    case 'back':
    case 'home':
      tile?.input.nav(act);
      break;
    case 'shot':
    case 'record':
    case 'finish':
      if (!d) break;
      perform(act, id);
      tile?.update(d);
      break;
  }
});
window.addEventListener('resize', () => {
  menu.hidden = true;
});
document.addEventListener('keydown', (e) => {
  if (!token || dialog.open) return;
  if (e.key === 'Escape') {
    if (!menu.hidden) menu.hidden = true;
    else if (multi) selectMode(false);
    else if (focusID) focusTile(focusID);
  }
  if (e.metaKey || e.ctrlKey) {
    if (e.key === ',') {
      e.preventDefault();
      settings();
    }
    if (e.key === 'f') {
      e.preventDefault();
      document.body.classList.remove('sidebar-off');
      $('#query').focus();
    }
    if (e.key === 'r') {
      e.preventDefault();
      perform('refresh');
    }
    if (e.key === 'b') {
      e.preventDefault();
      document.body.classList.toggle('sidebar-off');
    }
    if (focusID && ['+', '=', '-', '0'].includes(e.key)) {
      e.preventDefault();
      tiles.get(focusID)?.changeZoom(e.key === '-' ? 'out' : e.key === '0' ? 'reset' : 'in');
    }
  }
});
async function startClient() {
  if (studio) {
    token = await studioAuth.login();
    if (!token) return;
    studioAuth.track();
    try {
      applyPreferences(await (await request('preferences')).json());
    } catch (e) {
      notify(e.message);
    }
    document.documentElement.classList.remove('connecting');
  } else {
    host('preferences');
    if (window.loadDeckPreferences)
      window
        .loadDeckPreferences()
        .then(applyPreferences)
        .catch(() => {});
  }
  poll();
  timers.push(setInterval(poll, 1200));
  timers.push(
    setInterval(() => {
      if (document.hidden) return;
      for (const t of tiles.values()) t.measure(performance.now());
      if (dialog.open && dialogType === 'settings') refreshStats();
    }, 1000),
  );
  timers.push(
    setInterval(() => {
      for (const tile of tiles.values()) if (tile.d.recording) tile.clock();
    }, 450),
  );
}
startClient();
