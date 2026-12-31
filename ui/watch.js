'use strict';
(() => {
  const $ = (id) => document.getElementById(id),
    screen = $('screen'),
    desk = $('desk'),
    panel = $('panel');
  locale.bind();
  for (const el of document.querySelectorAll('[data-icon]'))
    el.insertAdjacentHTML('afterbegin', icon(el.dataset.icon));
  const target = (t) => ({ id: t.id, session: t.session });
  const clock = () => performance.now();
  let key = '',
    epoch = 0,
    expires = 0,
    online = false,
    pressure = false,
    paused = false,
    stageVisible = true,
    signature = '',
    items = [],
    main = null;
  let heartbeat,
    heartbeatTimer,
    paintTimer,
    wallAt = 0,
    retries = 0,
    noticeTimer,
    check,
    arm,
    gesture,
    down,
    manual = false;
  let painted = 0,
    measured = 0;

  // Viewer is intentionally storage-free. Keep the current grant and canvases
  // alive when switching languages, including while a preview is paused.
  $('language').onchange = () => {
    locale.apply($('language').value);
    $('join').textContent = $('join').disabled ? tr('连接中…') : tr('连接设备');
    if (loginNotice) loginMessage(loginNotice, $('msg').classList.contains('error'));
    if (desk.hidden) return;
    $('status').textContent = online ? tr('已连接') : tr('重连中');
    $('mode').title = desk.classList.contains('focus') ? tr('显示设备列表') : tr('专注模式 · 隐藏设备列表');
    delete $('pause').dataset.paused;
    if (!main) {
      $('name').textContent = tr('未选择设备');
      $('version').textContent = tr('请调整筛选条件');
    }
    for (const t of items) {
      t.button.querySelector('.flag').textContent = tr('主屏');
      if (t.note.textContent)
        t.note.textContent = !online ? tr('等待连接') : !t.screen ? tr('仅控件')
          : t.failures ? tr('重试中') : tr('等待画面');
    }
    $('rate').textContent = '';
    update();
  };

  function notify(message) {
    clearTimeout(noticeTimer);
    $('toast').hidden = !message;
    $('toast').textContent = message;
    if (message) noticeTimer = setTimeout(() => notify(''), 3600);
  }
  let loginNotice;
  function loginMessage(note, error = false) {
    loginNotice = note;
    $('msg').textContent = tr(note);
    $('msg').classList.toggle('error', error);
  }
  // Never persist credentials or send them in a URL. Consume the response
  // inside the request timeout so a stalled body cannot pin a scheduler slot.
  async function api(op, body, controller, timeout = 10500) {
    const initial = epoch;
    const timer = setTimeout(() => controller.abort('timeout'), timeout);
    try {
      const res = await fetch('/web/' + op, {
        method: 'POST',
        credentials: 'omit',
        redirect: 'error',
        cache: 'no-store',
        signal: controller.signal,
        headers: { 'Content-Type': 'application/json', Authorization: 'Bearer ' + key },
        body: JSON.stringify(body),
      });
      if (initial !== epoch) throw new Error('obsolete');
      if (res.status === 401) {
        disconnect('密钥无效、已到期或已被撤销，请在管理端重新授权。', true);
        throw new Error('unauthorized');
      }
      if (!res.ok) throw Object.assign(new Error(op), { status: res.status });
      if (op === 'frame' || op === 'arm') {
        return {
          tag: res.headers.get('X-Frame-Tag'),
          cursor: res.headers.get('X-Cursor'),
          skipped: res.headers.has('X-Skipped'),
          mode: res.headers.get('X-Preview'),
          blob: res.status === 204 ? null : await res.blob(),
        };
      }
      return await res.json();
    } finally {
      clearTimeout(timer);
    }
  }
  function clearCanvas(c) {
    c.hidden = true;
    c.width = 0;
    c.height = 0;
  }
  function stopFrame(t) {
    t.controller?.abort();
    t.controller = null;
    t.pending = '';
  }
  function suspend() {
    online = false;
    clearTimeout(paintTimer);
    cancelArm();
    closeChecks();
    gesture?.abort();
    gesture = null;
    for (const t of items) {
      stopFrame(t);
      clearCanvas(t.thumb);
      t.tag = '';
      t.due = 0;
      t.still = 0;
      t.note.textContent = tr('等待连接');
    }
    manual = false;
    clearCanvas(screen);
    $('status').classList.add('wait');
    $('status').textContent = tr('重连中');
    update();
  }
  function disconnect(note = '已断开。如需撤销密钥，请在管理端点「撤销全部」。', error = false) {
    epoch++;
    key = '';
    expires = 0;
    clearTimeout(heartbeatTimer);
    heartbeat?.abort();
    heartbeat = null;
    suspend();
    notify('');
    intersection?.disconnect();
    items = [];
    main = null;
    signature = '';
    paused = false;
    retries = 0;
    $('devices').replaceChildren();
    $('query').value = '';
    $('key').value = '';
    $('name').textContent = $('version').textContent = $('scope').textContent = '';
    $('connected').hidden = desk.hidden = true;
    $('offline').hidden = $('login').hidden = $('join').disabled = false;
    $('join').textContent = tr('连接设备');
    desk.classList.remove('focus');
    $('mode').setAttribute('aria-pressed', 'false');
    $('mode').innerHTML = icon('expand');
    $('mode').title = tr('专注模式 · 隐藏设备列表');
    loginMessage(note, error);
  }
  function syncSoon(delay) {
    clearTimeout(heartbeatTimer);
    if (!key || document.hidden) return;
    heartbeatTimer = setTimeout(sync, delay);
  }
  async function sync() {
    if (!key || heartbeat || document.hidden) return;
    const ctrl = (heartbeat = new AbortController());
    try {
      const data = await api('sessions', {}, ctrl, 4500);
      if (ctrl !== heartbeat) return;
      if (!data.devices.length) {
        disconnect('没有可连接的设备，请在管理端重新选择。');
        return;
      }
      const recovering = !online;
      retries = 0;
      online = true;
      pressure = data.conserve;
      expires = data.expires;
      $('offline').hidden = $('login').hidden = true;
      $('connected').hidden = desk.hidden = false;
      $('status').textContent = tr('已连接');
      $('status').classList.remove('wait');
      const next = JSON.stringify(
        data.devices.map((d) => [
          d.id,
          d.session,
          d.name,
          d.version,
          d.screen,
          d.tap,
          d.inspect_allowed,
        ]),
      );
      if (signature !== next) {
        signature = next;
        rebuild(data.devices, data.swipe);
      }
      if (recovering) {
        for (const t of items) t.note.textContent = t.screen ? tr('等待画面') : tr('仅控件');
        resetMeter();
      }
      update();
      tick();
      schedule();
      if (recovering && paused) requestOne();
    } catch {
      if (ctrl !== heartbeat) return;
      if (!expires) {
        disconnect('暂时无法连接，请确认管理端仍在运行，并使用当前浏览器地址。', true);
        return;
      }
      retries++;
      suspend();
    } finally {
      if (ctrl === heartbeat) {
        heartbeat = null;
        syncSoon(online ? 2500 : Math.min(8000, 800 * 2 ** Math.min(4, retries - 1)));
      }
    }
  }
  $('auth').onsubmit = (e) => {
    e.preventDefault();
    if (key) return;
    const input = $('key').value.trim();
    if (!/^[a-f0-9]{64}$/.test(input)) {
      loginMessage('请粘贴完整的临时密钥，不需要添加 Bearer。', true);
      return;
    }
    key = input;
    $('key').value = '';
    $('join').disabled = true;
    $('join').textContent = tr('连接中…');
    loginMessage('正在核对授权设备…');
    sync();
  };
  $('exit').onclick = () => disconnect();
  document.addEventListener('visibilitychange', () => {
    if (!key) return;
    if (document.hidden) {
      heartbeat?.abort();
      heartbeat = null;
      clearTimeout(heartbeatTimer);
      suspend();
    } else sync();
  });
  window.addEventListener('pagehide', () => disconnect());
  const intersection =
    typeof IntersectionObserver === 'undefined'
      ? null
      : new IntersectionObserver((entries) => {
          for (const entry of entries) {
            const t = items.find((t) => t.button === entry.target);
            if (!t) continue;
            t.visible = entry.isIntersecting;
            if (!t.visible && !t.focus) releaseTile(t);
            if (t.focus && t.visible && !screen.hidden) {
              render(t.thumb, screen, 320);
              t.note.textContent = '';
            }
          }
          schedule();
        });
  if (intersection) {
    // On narrow screens the viewer can scroll completely out of sight.
    // Keep a still preview for return, but do not keep the focus lane busy.
    const stageObserver = new IntersectionObserver((entries) => {
      stageVisible = entries[entries.length - 1].isIntersecting;
      if (!online || !main) return;
      if (!stageVisible) {
        cancelArm(false);
        if (!manual) stopFrame(main);
      }
      main.due = main.still = 0;
      resetMeter();
      update();
      schedule();
    });
    stageObserver.observe($('stage'));
  }
  function releaseTile(t) {
    stopFrame(t);
    clearCanvas(t.thumb);
    t.tag = '';
    t.due = 0;
    t.still = 0;
    t.note.textContent = t.screen ? tr('等待画面') : tr('仅控件');
  }
  function rebuild(devices, swipe) {
    const selected = main?.id;
    closeChecks();
    cancelArm(false);
    for (const t of items) stopFrame(t);
    intersection?.disconnect();
    $('devices').replaceChildren();
    main = null;
    const byName = new Intl.Collator(locale.language, { numeric: true });
    // The server's deterministic ID order breaks ties for duplicate names.
    devices.sort((a, b) => byName.compare(a.name, b.name));
    items = devices.map((d) => {
      const button = document.createElement('button');
      button.className = 'tile';
      button.innerHTML =
        `<span class="thumb"><canvas width="0" height="0" hidden></canvas><em></em><span class="flag" hidden>${tr('主屏')}</span></span><b></b><small></small>`;
      button.querySelector('b').textContent = d.name;
      button.querySelector('small').textContent = [d.os, d.version].filter(Boolean).join(' · ');
      button.title = d.name + ' · ' + d.id;
      button.setAttribute('aria-label', button.title);
      const t = {
        ...d,
        swipe,
        button,
        thumb: button.querySelector('canvas'),
        note: button.querySelector('em'),
        android: d.os === 'Android',
        started: -1,
        due: 0,
        still: 0,
        failures: 0,
        tag: '',
        mode: '',
        visible: !intersection,
        pending: '',
        lastThumb: 0,
      };
      button.onclick = () => {
        choose(t);
        if (matchMedia('(max-width:760px)').matches) $('viewer').scrollIntoView({ block: 'start' });
      };
      $('devices').append(button);
      intersection?.observe(button);
      return t;
    });
    filter(selected);
  }
  const filtered = () => items.filter((t) => !t.button.hidden);
  function filter(selected) {
    const q = $('query').value.trim().toLowerCase();
    for (const t of items) {
      t.button.hidden = ![t.name, t.os, t.version, t.id].some((v) =>
        String(v || '')
          .toLowerCase()
          .includes(q),
      );
      if (t.button.hidden && !t.focus) releaseTile(t);
    }
    const list = filtered();
    $('count').textContent = q ? list.length + '/' + items.length : items.length;
    $('empty').hidden = !!list.length;
    choose(list.find((t) => t.id === selected) || list[0] || null);
  }
  $('query').oninput = () => filter(main?.id);
  function choose(t) {
    if (t !== main || !main) {
      cancelArm(false);
      notify('');
      manual = false;
      if (main) {
        main.focus = false;
        stopFrame(main);
        main.due = 0;
        main.still = 0;
        if (main.button.hidden || !main.visible) releaseTile(main);
      }
      main = t;
      clearCanvas(screen);
      resetMeter();
      if (t) {
        stopFrame(t);
        t.focus = true;
        t.tag = '';
        t.still = t.due = t.failures = 0;
        if (paused && t.screen) manual = true;
      }
    }
    for (const v of items) {
      v.button.setAttribute('aria-pressed', String(v === main));
      v.button.querySelector('.flag').hidden = v !== main;
    }
    $('os').innerHTML = icon(t ? (t.android ? 'android' : 'apple') : 'phones', 22);
    $('name').textContent = t ? t.name : tr('未选择设备');
    $('version').textContent = t ? [t.os, t.version].filter(Boolean).join(' · ') : tr('请调整筛选条件');
    update();
    schedule();
  }
  function update() {
    const view = online && !!main?.screen,
      busy = !!(arm || gesture);
    $('pause').disabled = !view || busy;
    if ($('pause').dataset.paused !== String(paused)) {
      $('pause').dataset.paused = String(paused);
      $('pause').innerHTML = icon(paused ? 'play' : 'pause') + (paused ? tr('继续') : tr('暂停'));
    }
    $('refresh').disabled = !view || busy || manual;
    $('save').disabled = !view || screen.hidden;
    $('checks').disabled = !main || !online || busy;
    $('arm').hidden = !main?.tap;
    $('arm').disabled = !view || !!gesture || (!arm && screen.hidden);
    $('arm').textContent = arm ? tr('取消操作') : main?.swipe ? tr('单次触控') : tr('单次点按');
    $('arm').setAttribute('aria-pressed', String(!!arm));
    $('rights').textContent = !main
      ? ''
      : main.tap
        ? tr('逐次确认')
        : main.screen
          ? tr('只读预览')
          : tr('仅控件检查');
    $('policy').textContent = !view ? '' : pressure ? tr('节能调度') : tr('自动调度');
    $('hint').textContent = !online
      ? tr('正在重新验证连接…')
      : !main
        ? tr('没有匹配的设备')
        : !view
          ? tr('未授权画面，可在设备列表中运行控件检查')
          : !screen.hidden
            ? ''
            : main.failures
              ? tr('暂时无法获取画面，正在重试…')
              : tr('正在获取画面…');
    $('hint').hidden = !screen.hidden;
    status();
  }
  function status() {
    const freeze = arm?.cursor;
    $('state').textContent = !online
      ? tr('已停止预览')
      : !main?.screen
        ? ''
        : gesture
          ? tr('正在提交操作…')
          : arm
            ? freeze
              ? tr('画面已冻结 · {0} 秒', Math.max(0, Math.ceil((arm.until - clock()) / 1000)))
              : tr('正在核对画面…')
            : manual
              ? tr('正在刷新…')
              : paused
                ? tr('预览已暂停')
                : main.failures
                  ? tr('正在重试…')
                  : screen.hidden
                    ? tr('等待首帧')
                    : main.still >= 3
                      ? tr('画面静止')
                      : tr('实时预览');
  }
  function resetMeter() {
    painted = 0;
    measured = clock();
    $('rate').textContent = '';
  }
  function tick() {
    if (!key || !expires) return;
    const n = Math.ceil((expires - Date.now()) / 1000);
    if (n <= 0) {
      disconnect('临时密钥已到期，请在管理端重新授权。');
      return;
    }
    $('remaining').textContent = Math.floor(n / 60) + ':' + String(n % 60).padStart(2, '0');
    if (arm?.cursor && clock() >= arm.until) {
      cancelArm();
      notify(tr('操作已过期，请重新确认。'));
    }
    if (clock() - measured >= 1000) {
      const rate = Math.round((painted * 1000) / (clock() - measured));
      $('rate').textContent =
        online && main?.screen && !screen.hidden && !arm && !paused
          ? tr('{0} 帧/秒 · {1} × {2}', rate, screen.width, screen.height)
          : '';
      painted = 0;
      measured = clock();
    }
    status();
  }
  setInterval(tick, 1000);
  function schedule() {
    clearTimeout(paintTimer);
    if (!online || document.hidden || !main?.screen || (paused && !manual)) return;
    const now = clock();
    let next = Infinity;
    if ((stageVisible || manual) && !arm && !gesture && !main.pending) {
      if (main.due <= now) load(main);
      else next = main.due;
    }
    if (!paused && !desk.classList.contains('focus')) {
      const tiles = filtered();
      const t = WatchPlan.pick(tiles, now, wallAt, pressure);
      if (t) {
        wallAt = now + (pressure ? 255 : 128);
        load(t);
      }
      if (tiles.filter((t) => t.pending === 'wall').length < (pressure ? 1 : 2)) {
        for (const v of tiles)
          if (!v.focus && v.visible && !v.pending) next = Math.min(next, Math.max(wallAt, v.due));
      }
    }
    if (isFinite(next)) paintTimer = setTimeout(schedule, Math.max(2, next - clock()));
  }
  async function decode(blob, valid, draw) {
    let source, url;
    try {
      if (window.createImageBitmap) source = await createImageBitmap(blob);
      else {
        source = new Image();
        url = URL.createObjectURL(blob);
        source.src = url;
        await source.decode();
      }
      if (valid()) draw(source);
    } finally {
      source?.close?.();
      if (url) URL.revokeObjectURL(url);
    }
  }
  function render(c, source, maxEdge) {
    const scale = Math.min(1, maxEdge / Math.max(source.width, source.height));
    const w = Math.max(1, Math.round(source.width * scale)),
      h = Math.max(1, Math.round(source.height * scale));
    if (c.width !== w || c.height !== h) {
      c.width = w;
      c.height = h;
    }
    c.getContext('2d', { alpha: false }).drawImage(source, 0, 0, w, h);
    c.hidden = false;
  }
  function draw(t, source) {
    if (t.focus) {
      render(screen, source, Infinity);
      painted++;
    }
    if (t.visible && (!t.focus || t.thumb.hidden || clock() - t.lastThumb >= 300)) {
      render(t.thumb, source, 320);
      t.lastThumb = clock();
    }
    if (t.note.textContent) t.note.textContent = '';
  }
  async function load(t) {
    const ctrl = (t.controller = new AbortController());
    const valid = () => online && ctrl === t.controller;
    t.pending = t.focus ? 'focus' : 'wall';
    t.started = clock();
    const refresh = t.focus && manual;
    const first = t.focus && screen.hidden;
    try {
      const res = await api(
        'frame',
        { ...target(t), focus: !!t.focus, after: refresh ? '' : t.tag },
        ctrl,
      );
      if (!valid()) return;
      t.skipped = res.skipped;
      if (!res.skipped) {
        if (res.blob) {
          await decode(res.blob, valid, (source) => draw(t, source));
          if (!valid()) return;
          t.still = 0;
        } else t.still++;
        t.mode = res.mode;
        t.tag = res.tag;
        t.failures = 0;
        if (refresh) manual = false;
        if (t.focus && (first || refresh)) update();
      }
    } catch (e) {
      if (!valid()) return;
      t.failures++;
      t.tag = '';
      t.note.textContent = tr('重试中');
      clearCanvas(t.thumb);
      if (t.focus) {
        manual = false;
        clearCanvas(screen);
        update();
      }
      if (e.status === 409) syncSoon(50);
      else if (!e.status && t.focus) syncSoon(200);
    } finally {
      if (valid()) {
        t.pending = '';
        t.controller = null;
        const gap = WatchPlan.interval(t, pressure);
        t.due = (t.failures || t.skipped ? clock() : t.started) + gap;
        schedule();
      }
    }
  }
  function requestOne() {
    if (!main?.screen || arm || gesture || !online) return;
    stopFrame(main);
    manual = true;
    main.due = main.still = main.failures = 0;
    update();
    schedule();
  }
  $('refresh').onclick = requestOne;
  $('pause').onclick = () => {
    paused = !paused;
    manual = false;
    for (const t of items) {
      stopFrame(t);
      t.due = t.still = 0;
    }
    resetMeter();
    update();
    schedule();
  };
  $('mode').onclick = () => {
    const focus = desk.classList.toggle('focus');
    if (focus) for (const t of items) if (!t.focus) releaseTile(t);
    $('mode').setAttribute('aria-pressed', String(focus));
    $('mode').innerHTML = icon(focus ? 'shrink' : 'expand');
    $('mode').title = focus ? tr('显示设备列表') : tr('专注模式 · 隐藏设备列表');
    schedule();
  };
  $('save').onclick = () => {
    if (screen.hidden || !online) return;
    const current = main;
    screen.toBlob((blob) => {
      if (!online || current !== main) return;
      if (!blob) {
        notify(tr('无法导出当前画面'));
        return;
      }
      const a = document.createElement('a');
      a.href = URL.createObjectURL(blob);
      a.download = 'SimDeck-' + current.os + '-' + Date.now() + '.png';
      a.click();
      setTimeout(() => URL.revokeObjectURL(a.href), 2000);
    }, 'image/png');
  };

  // Freeze a newly verified frame, not a cached wall thumbnail. One pointer
  // release, one intent, one request. Neither aborts nor reconnects replay it.
  function cancelArm(resume = true) {
    if (!arm) return;
    arm.ctrl.abort();
    notify('');
    arm = null;
    down = null;
    screen.classList.remove('live');
    if (main) main.due = 0;
    if (!resume) return;
    update();
    schedule();
  }
  $('arm').onclick = async () => {
    if (arm) {
      cancelArm();
      return;
    }
    const t = main;
    if (!t?.tap || gesture || !online || !stageVisible) return;
    manual = false;
    stopFrame(t);
    const op = (arm = { ctrl: new AbortController() });
    update();
    try {
      const res = await api('arm', target(t), op.ctrl);
      if (arm !== op) return;
      if (!res.cursor) throw new Error();
      await decode(
        res.blob,
        () => arm === op,
        (source) => draw(t, source),
      );
      if (arm !== op) return;
      t.tag = res.tag;
      op.cursor = res.cursor;
      op.until = clock() + 14000;
      screen.classList.add('live');
      update();
      notify(t.swipe ? tr('请在主屏点按或滑动一次，Esc 取消') : tr('请在主屏点按一次，Esc 取消'));
    } catch {
      if (arm === op) {
        cancelArm();
        notify(tr('无法确认画面，请重新尝试。'));
      }
    }
  };
  function point(e) {
    return WatchPlan.point(
      e.clientX,
      e.clientY,
      screen.getBoundingClientRect(),
      screen.width,
      screen.height,
    );
  }
  screen.onpointerdown = (e) => {
    if (!arm?.cursor || !e.isPrimary || e.button !== 0 || down) return;
    const start = point(e);
    if (!start) return;
    e.preventDefault();
    screen.setPointerCapture(e.pointerId);
    down = { start, x: e.clientX, y: e.clientY, id: e.pointerId, at: clock(), moved: false };
  };
  screen.onpointermove = (e) => {
    if (down?.id === e.pointerId && Math.hypot(e.clientX - down.x, e.clientY - down.y) > 6)
      down.moved = true;
  };
  screen.onpointercancel = screen.onlostpointercapture = (e) => {
    if (down?.id === e.pointerId) cancelArm();
  };
  screen.onpointerup = async (e) => {
    if (!arm?.cursor || e.pointerId !== down?.id) return;
    const end = point(e),
      elapsed = clock() - down.at;
    const drag = down.moved || Math.hypot(e.clientX - down.x, e.clientY - down.y) > 6;
    if (!end || clock() >= arm.until || (drag && !main.swipe) || elapsed > 3000) {
      cancelArm();
      notify(tr('手势无效或未授权，本次未发送。'));
      return;
    }
    const points = drag ? [...down.start, ...end, Math.max(75, Math.round(elapsed))] : down.start;
    const t = main,
      cursor = arm.cursor,
      ctrl = (gesture = new AbortController());
    cancelArm();
    notify('');
    try {
      await api('gesture', { ...target(t), points, cursor }, ctrl, 13500);
      if (ctrl === gesture && main === t) notify(tr('操作已发送'));
    } catch {
      if (ctrl === gesture) notify(tr('操作未确认，请核对设备状态。不会自动重发。'));
    } finally {
      if (ctrl === gesture) {
        gesture = null;
        update();
        if (t === main) requestOne();
        else schedule();
      }
    }
  };
  window.addEventListener('keydown', (e) => {
    if (!online || panel.open || e.ctrlKey || e.altKey || e.metaKey) return;
    if (e.key === 'Escape' && arm) {
      cancelArm();
      return;
    }
    if (e.target.tagName === 'INPUT' || arm || gesture) return;
    if (e.key === 'ArrowRight' || e.key === 'ArrowLeft') {
      const list = filtered(),
        i = list.indexOf(main) + (e.key === 'ArrowRight' ? 1 : -1);
      if (list[i]) {
        e.preventDefault();
        choose(list[i]);
        if (!desk.classList.contains('focus')) list[i].button.scrollIntoView({ block: 'nearest' });
      }
    }
  });

  function closeChecks() {
    check?.abort();
    check = null;
    if (panel.open) panel.close();
    $('assertion').value = '';
    $('rows').replaceChildren();
    $('summary').textContent = '';
  }
  $('close').onclick = closeChecks;
  panel.oncancel = (e) => {
    e.preventDefault();
    closeChecks();
  };
  $('checks').onclick = () => {
    $('scope').textContent = tr('检查当前列表中的 {0} 台设备，不发送任何触控。', filtered().length);
    $('kind').options[0].disabled = !main.screen;
    $('kind').options[1].disabled = !main.inspect_allowed;
    $('kind').value = main.screen ? 'screen' : 'text';
    $('kind').disabled = false;
    $('assertion').disabled = false;
    $('kind').onchange();
    $('run').textContent = tr('运行检查');
    panel.showModal();
  };
  $('kind').onchange = () => {
    $('assertion').hidden = $('kind').value !== 'text';
    $('rows').replaceChildren();
    $('summary').textContent = '';
  };
  $('run').onclick = async () => {
    if (check) {
      check.abort();
      return;
    }
    const text = $('assertion').hidden ? '' : $('assertion').value.trim(),
      targets = filtered().map(target);
    const summary = $('summary');
    $('rows').replaceChildren();
    summary.classList.remove('error');
    if (!$('assertion').hidden && (!text || new TextEncoder().encode(text).length > 512)) {
      summary.textContent = tr('请输入要匹配的内容，最多 512 字节。');
      $('assertion').focus();
      return;
    }
    const ctrl = (check = new AbortController());
    $('kind').disabled = $('assertion').disabled = true;
    $('run').textContent = tr('取消检查');
    summary.textContent = tr('正在检查 {0} 台设备…', targets.length);
    try {
      const rows = await api('check', { text, targets }, ctrl, 95000);
      if (ctrl !== check) return;
      summary.textContent = tr('通过 {0} / {1}', rows.filter((r) => r.ok).length, rows.length);
      for (const r of rows) {
        const div = document.createElement('div');
        div.className = 'result' + (r.ok ? '' : ' fail');
        div.innerHTML =
          '<div>' +
          esc(r.name || r.id) +
          '<small>' +
          esc(locale.message(r.detail)) +
          '</small></div><span>' +
          esc(r.ms) +
          ' ms</span><strong>' +
          (r.ok ? tr('通过') : tr('失败')) +
          '</strong>';
        $('rows').append(div);
      }
    } catch (e) {
      if (ctrl !== check) return;
      summary.textContent = ctrl.signal.aborted
        ? ctrl.signal.reason === 'timeout'
          ? tr('检查超时')
          : tr('检查已取消')
        : e.status === 429
          ? tr('另一个页面正在检查，请稍后再试。')
          : tr('设备授权或状态已变化，请核对后重试。');
      summary.classList.add('error');
    } finally {
      if (ctrl === check) {
        check = null;
        $('run').textContent = tr('运行检查');
        $('kind').disabled = $('assertion').disabled = false;
      }
    }
  };
})();
