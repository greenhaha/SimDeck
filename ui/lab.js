'use strict';
let labCancel;
async function labRequest(op, data = {}, signal) {
  return (await request('lab', { op, ...data }, signal)).json();
}
async function lockInput(button) {
  button.disabled = true;
  const lock = !prefs.locked;
  try {
    await labRequest(lock ? 'lock' : 'unlock');
    prefs.locked = lock;
    savePrefs();
    render();
    await poll(true);
    notify(lock ? tr('已锁定设备输入并撤销可点击授权') : tr('已解锁设备输入'), 2300);
  } catch (e) {
    notify(tr('切换输入锁失败：{0}', e.message));
  } finally {
    button.disabled = false;
  }
}
async function takeDevice(d) {
  if (!d) return;
  try {
    await labRequest('take', { targets: [{ id: d.id, session: d.session }] });
    await poll(true);
    notify(tr('已撤销此设备的 Web 和 Agent 授权'));
  } catch (e) {
    notify(e.message);
  }
}
function closeLab() {
  dropPhoto();
  labCancel?.abort();
  labCancel = null;
  if ($('#lab-body')) dialog.replaceChildren();
}
function syncLab() {
  const ds = snapshot.devices.filter((d) => d.agent);
  const tasks = snapshot.tasks || [];
  const label = tasks.length ? tr('{0} 个独立任务', tasks.length) : ds.length ? tr('{0} 台 · {1}', ds.length, locale.message(ds[0].agent)) : '';
  const count = $('#lab-count');
  if (
    recordingSteps &&
    (prefs.locked || dev(recordingSteps.id)?.session !== recordingSteps.session)
  ) {
    recordingSteps = null;
    notify(tr('设备切换或输入已锁定，已停止记录'));
  }
  count.textContent = recordingSteps ? tr('停止记录 · {0} 步', recordingSteps.steps.length) : label;
  count.closest('button').classList.toggle('active', !!label || !!recordingSteps);
  if (dialogType !== 'lab' || !dialog.open) return;
  const list = $('#lab-tasks');
  const version = JSON.stringify(tasks);
  if (list.dataset.version !== version) {
    list.dataset.version = version;
    list.innerHTML = tasks.map(({task, device, expires, write}) =>
      `<div class="lab-line"><span>${esc(dev(device)?.name || tr('设备'))} · ${esc(task)}<br>
      ${tr('{0} · {1} 到期', esc(locale.message(dev(device)?.agent) || (write ? tr('允许点按') : tr('只读'))), new Date(expires).toLocaleTimeString(locale.language))}</span>
      <button class="link issue" data-revoke-task="${esc(task)}" aria-label="${tr('撤销任务 {0}', esc(task))}">${tr('撤销')}</button></div>`).join('');
  }
  $('#lab-auth').textContent = tasks.length ? label : label
    ? tr('{0} · {1} 到期', label, new Date(snapshot.expires).toLocaleTimeString(locale.language))
    : tr('未授权');
  $('#lab-revoke').hidden = !label;
  const secret = $('#lab-secret');
  if (
    dialog.getAttribute('aria-busy') !== 'true' &&
    (!label || (secret.dataset.task
      ? !tasks.some((t) => t.task === secret.dataset.task && t.expires === +secret.dataset.until)
      : +secret.dataset.until !== snapshot.expires))
  ) {
    secret.hidden = true;
    $('#lab-key').value = '';
  }
}
async function copyLab(input, b) {
  const value = input.value;
  try {
    await navigator.clipboard.writeText(value);
    if (b.isConnected) {
      const old = b.textContent;
      b.textContent = tr('已复制');
      setTimeout(() => (b.textContent = old), 1600);
    }
  } catch {
    if (!input.isConnected) return;
    if (input.type === 'password') input.type = 'text';
    input.focus();
    input.select();
    $('#lab-info').textContent = tr('已选中，请按 {0} + C 复制', mac ? '⌘' : 'Ctrl');
  }
}
function showLab() {
  if (dialog.open) return;
  const recorded = recordingSteps;
  recordingSteps = null;
  const templates = snapshot.devices.filter((d) => d.pool);
  const ds = running().filter((d) => d.state === 'on' && d.session && !d.queue);
  const preselect = ds.filter((d) =>
    recorded ? recorded.id === d.id : checked.has(d.id) || focusID === d.id,
  );
  const row = (id, label, value = '') =>
    `<label class="lab-line"><span>${label}</span><input id="${id}" type="${value ? 'text' : 'password'}" autocomplete="off" spellcheck="false" readonly value="${esc(value)}"><button type="button" data-copy="${id}" class="link">${tr('复制')}</button></label>`;
  modal(
    'lab',
    tr('测试与 Agent'),
    `
  <div class="segment prefs-tabs"><button class="picked" data-lab-tab="run" aria-pressed="true">${tr('批量检查')}</button><button data-lab-tab="script" aria-pressed="false">${tr('脚本')}</button><button data-lab-tab="reports" aria-pressed="false">${tr('报告')}</button><button data-lab-tab="pool" aria-pressed="false">${tr('测试池')}</button><button data-lab-tab="grant" aria-pressed="false">${tr('本机连接')}</button></div>
  <div class="prefs-body" id="lab-body">
    <div id="lab-picker"><div class="lab-line"><b id="lab-selected"></b><button class="link" id="lab-all" ${ds.length ? '' : 'hidden'}>${tr('全选')}</button></div>
    <div class="lab-list">${ds.length ? ds.map((d, i) => `<label><input type="checkbox" data-target="${i}" ${(preselect.length ? preselect.includes(d) : ds.length === 1) ? 'checked' : ''}><span>${esc(d.name)}</span><small>${esc(pretty(d))}</small></label>`).join('') : `<div class="hint">${tr('请先启动模拟器，待系统就绪后再打开测试中心。')}</div>`}</div>
    </div><section id="lab-run">
    <div class="lab-line"><b>${tr('检查内容')}</b><select id="lab-kind" aria-label="${tr('检查内容')}"><option value="frame">${tr('画面可读性')}</option><option value="benchmark">${tr('采集压测 · 10 轮')}</option><option value="probe">${tr('检测控件能力')}</option><option value="text">${tr('查找控件')}</option></select></div>
    <input type="text" id="lab-text" aria-label="${tr('查找控件')}" hidden maxlength="256" placeholder="${tr('精确匹配文字、无障碍标签或资源 ID')}">
    <p class="hint" id="lab-hint">${tr('检查每台设备能否返回可识别的画面，不会点击。最多 4 台并行。')}</p>
    <div id="lab-results"></div>
    <div id="lab-report" hidden><div class="lab-line"><b>${tr('测试报告')}</b><button class="link" data-copy="lab-json">${tr('复制 JSON')}</button></div><textarea readonly aria-label="${tr('测试报告 JSON')}" id="lab-json"></textarea></div>
    </section>
    <section id="lab-script" hidden>
    <div class="lab-line"><b>${tr('操作步骤')}</b><button class="link" id="lab-record">${tr('记录手势')}</button><button class="link" data-copy="lab-steps">${tr('复制 JSON')}</button></div>
    <textarea id="lab-steps" aria-label="${tr('脚本步骤 JSON')}" spellcheck="false" maxlength="12288"></textarea>
    <p class="hint" id="lab-guide"></p>
    <details><summary>${tr('脚本格式与限制')}</summary>
    <p class="hint">${tr('最多 40 步。{"op":"frame"} 检查画面；{"op":"expect","text":"设置"} 精确匹配控件；{"op":"wait_for","text":"设置","ms":5000} 最多等 5 秒，出现即继续；{"op":"wait","ms":500} 等待 50–10000 毫秒，总计不超过 30 秒；{"op":"tap","point":[5000,5000]} 点击画面中心，两轴范围 0–9999。草稿只在本窗口保留。')}</p>
    <p class="hint">${tr('{"op":"swipe","point":[5000,8000,5000,2000],"ms":350} 向上滑动，75–3000 毫秒，计入 30 秒预算。点按和滑动可加 "page":"设置" 校验当前页面。')}</p>
    <p class="hint">${tr('{"op":"tap_element","page":"设置","text":"显示"} 要求页面标志和目标均唯一，精确匹配文字、标签或资源 ID。控件不可读、匹配歧义或坐标不确定时停止。')}</p></details>
    <label class="lab-line"><input id="lab-permit" type="checkbox" ${prefs.locked ? 'disabled' : ''}>${tr('允许本次脚本点按或滑动所选设备 · {0}', prefs.locked ? tr('请先解锁输入') : tr('可能改变数据，请核对起始画面'))}</label>
    <label class="lab-line"><input id="lab-evidence" type="checkbox">${tr('保留失败画面 · 可能包含隐私，仅存于内存')}</label>
    </section>
    <section id="lab-reports" hidden>
    <div id="lab-recovery"></div><hr>
    <div class="lab-line"><b>${tr('最近 12 次 · 退出后清空')}</b><button class="link issue" id="lab-clear">${tr('清空报告')}</button></div>
    <select id="lab-history" aria-label="${tr('选择报告')}"></select>
    <div id="lab-rows"></div>
    <img hidden id="lab-photo" alt="${tr('失败时的设备画面')}">
    <div id="lab-export" hidden><div class="lab-line"><b>${tr('不含图片')}</b><button class="link" data-copy="lab-data">${tr('复制 JSON')}</button></div>
    <textarea id="lab-data" aria-label="${tr('报告内容')}" readonly></textarea></div>
    </section>
    <section id="lab-pool" hidden>
    <div class="lab-line"><b>${tr('定时关机')}</b><select id="lab-duration" aria-label="${tr('租期')}"><option value="15">${tr('15 分钟')}</option><option value="30">${tr('30 分钟')}</option><option value="60">${tr('1 小时')}</option><option value="0">${tr('取消定时')}</option></select></div>
    <p class="hint" id="lab-deadline"></p><p class="hint">${tr('仅对上方选中的在线 Android 独立实例生效。退出即取消；开启「报告 → 本机恢复」后，下次启动可手动恢复未到期定时。到期时若仍在录屏则跳过。关机不删除模板。')}</p>
    <hr><div class="lab-line"><b>${tr('新建同配置实例')}</b><select id="lab-template" aria-label="${tr('模板')}">${templates.map((d, i) => `<option value="${i}">${esc(d.name)}</option>`).join('')}</select></div>
    <label class="lab-line"><input type="text" id="lab-name" placeholder="${tr('新实例名称')}" aria-label="${tr('新实例名称')}" maxlength="60"><button id="lab-replica" class="link">${tr('创建副本')}</button></label>
    <p class="hint">${templates.length ? tr('只复用机型与镜像，不复制应用或数据。新实例默认关机。') : tr('请先在设备管理中新建 Android 独立测试池实例。')}</p>
    </section>
    <section id="lab-grant" hidden>
      <div class="lab-line"><b>${tr('本机 MCP 与访客')}</b><button class="secondary" id="open-web">${tr('打开访客视图')}</button><select id="lab-ttl" aria-label="${tr('密钥有效期')}"><option value="1">${tr('1 分钟')}</option><option value="5">${tr('5 分钟')}</option><option value="15" selected>${tr('15 分钟')}</option></select></div>
      <label class="lab-line"><input id="lab-isolated" type="checkbox">${tr('独立 Agent 任务 · 每台一个密钥，仅限 MCP')}</label>
      ${row('lab-url', 'MCP', location.origin + '/mcp')}${row('lab-web', tr('浏览器'), location.origin + '/watch.html')}
      <p class="hint" id="lab-shared-guide">${tr('访客和 MCP 共用同一密钥及设备范围。请仅授权可信客户端，新密钥会替换旧授权。开启点按后，本机其他 SimDeck 窗口不能同时控制这些设备。')}</p>
      <p class="hint" id="lab-task-guide" hidden>${tr('只选一台，可同时分配 8 台。只读最长 5 分钟，允许点按限 1 分钟。每次仅显示新密钥，请及时复制。切换授权类型前请先撤销旧授权。')}</p>
      <label class="lab-line"><input type="checkbox" id="lab-screen" checked>${tr('读取画面 · 浏览器查看和点按需要此权限')}</label>
      <label class="lab-line"><input type="checkbox" id="lab-tree">${tr('读取控件 · 允许提取文字与执行控件断言')}</label>
      <label class="lab-line"><input type="checkbox" id="lab-write" ${prefs.locked ? 'disabled' : ''}>${tr('允许逐次点按 · {0}', prefs.locked ? tr('请先解锁输入') : tr('可能改变数据，人工操作将接管该设备'))}</label>
      <label class="lab-line"><input type="checkbox" id="lab-swipe" disabled>${tr('同时允许网页逐次滑动 · 需先允许点按')}</label>
      <div id="lab-secret" hidden><b id="lab-task-id"></b>${row('lab-key', tr('密钥'))}<div class="hint">${tr('仅显示一次，关闭后不可找回。MCP 请求头：Authorization: Bearer &lt;密钥&gt;')}</div></div>
      <div id="lab-tasks"></div>
      <button type="button" class="link" id="lab-audit-refresh">${tr('查看任务记录')}</button>
      <div id="lab-audit" class="receipt-list" hidden></div>
    </section>
    <div role="status" id="lab-info"></div>
  </div>
  <div class="dialog-actions"><span class="hint" id="lab-auth"></span><button class="link issue" id="lab-revoke" hidden>${tr('撤销全部')}</button><button class="secondary" data-act="cancel" id="lab-exit">${tr('完成')}</button><button class="primary" id="lab-go">${tr('运行检查')}</button></div>`,
  );
  const root = $('#lab-body'),
    picks = $$('[data-target]'),
    go = $('#lab-go'),
    info = $('#lab-info'),
    kind = $('#lab-kind'),
    search = $('#lab-text');
  let mode = 'run',
    busy = false;
  const selection = () => picks.filter((p) => p.checked).map((p) => ds[+p.dataset.target]);
  const editor = $('#lab-steps'),
    permit = $('#lab-permit'),
    evidence = $('#lab-evidence');
  editor.value = scriptDraft;
  editor.oninput = () => {
    scriptDraft = editor.value;
    permit.checked = false;
  };
  const resetPermission = () => {
    $('#lab-write').checked = false;
    permit.checked = false;
    evidence.checked = false;
  };
  picks.forEach((p) => (p.onchange = resetPermission));
  $('#lab-record').onclick = () => {
    const [d] = selection();
    if (busy || !d || selection().length !== 1 || prefs.locked) return;
    recordingSteps = {
      id: d.id,
      session: d.session,
      steps: [],
      elapsed: 0,
      since: performance.now(),
    };
    cancel();
    syncLab();
    notify(
      tr('仅记录 {0} 的短点按与直线滑动。再次打开测试中心停止，首次记录会覆盖草稿。', d.name),
      5500,
    );
  };
  const history = $('#lab-history');
  let reports = [],
    reportEpoch = 0;
  function drawReport() {
    dropPhoto();
    const r = reports[history.selectedIndex];
    $('#lab-export').hidden = !r;
    $('#lab-clear').disabled = !r;
    history.hidden = !r;
    const rows = $('#lab-rows');
    rows.replaceChildren();
    if (!r) {
      $('#lab-data').value = '';
      rows.textContent = tr('还没有报告。运行批量检查或脚本后在此查看。');
      return;
    }
    $('#lab-data').value = JSON.stringify(r, null, 2);
    r.results.forEach((row) => {
      const line = document.createElement('div');
      line.className = 'lab-result';
      line.innerHTML = `<strong class="${row.ok ? '' : 'issue'}">${row.ok ? tr('通过') : tr('失败')}</strong><div>${esc(row.name || row.id)}<small>${esc(locale.message(row.detail))}</small></div><small>${row.ms} ms</small>`;
      if (row.photo) {
        const b = document.createElement('button');
        b.className = 'link';
        b.textContent = tr('看图');
        b.onclick = async () => {
          dropPhoto();
          const ticket = photoEpoch;
          try {
            const blob = await (
              await request('evidence?key=' + encodeURIComponent(row.photo))
            ).blob();
            if (ticket !== photoEpoch || !b.isConnected) return;
            const img = $('#lab-photo');
            img.src = photoURL = URL.createObjectURL(blob);
            img.hidden = false;
            img.scrollIntoView({ block: 'nearest' });
          } catch {
            if (b.isConnected) info.textContent = tr('图片已过期');
          }
        };
        line.append(b);
      }
      rows.append(line);
    });
  }
  async function loadReports(clear = false) {
    const epoch = ++reportEpoch;
    try {
      const items = await labRequest(clear ? 'clearReports' : 'reports');
      if (!root.isConnected || epoch !== reportEpoch) return;
      reports = items;
      history.replaceChildren(
        ...reports.map(
          (r, i) =>
            new Option(
              tr('{0} · {1} · 通过 {2}/{3}', new Date(r.time).toLocaleString(locale.language), locale.message(r.origin), r.results.filter((v) => v.ok).length, r.results.length),
              i,
            ),
        ),
      );
      drawReport();
    } catch (e) {
      if (root.isConnected) info.textContent = e.message;
    }
  }

  let recoveryEpoch = 0;
  async function loadRecovery(op = 'history', args = {}) {
    const epoch = ++recoveryEpoch,
      box = $('#lab-recovery');
    const change = op !== 'history';
    if (change) {
      busy = true;
      update();
      if (op === 'resumeCheck') {
        labCancel = new AbortController();
        $('#lab-exit').textContent = tr('取消检查');
        info.textContent = tr('正在核对原设备并重新检查画面…');
      } else {
        dialog.setAttribute('aria-busy', 'true');
        info.textContent = tr('正在更新本机恢复记录…');
      }
    }
    try {
      const v = await labRequest(op, args, op === 'resumeCheck' ? labCancel.signal : undefined);
      if (!root.isConnected || epoch !== recoveryEpoch) return;
      box.replaceChildren();
      const line = (label) => {
        const row = document.createElement('div');
        row.className = 'lab-line';
        const title = document.createElement('span');
        title.textContent = label;
        row.append(title);
        box.append(row);
        return row;
      };
      function button(row, label, action, data = {}, confirm = false) {
        const b = document.createElement('button');
        b.className = 'link';
        b.type = 'button';
        b.textContent = label;
        let timer;
        b.onclick = () => {
          if (busy) return;
          if (confirm && !timer) {
            b.textContent = tr('确认{0}', label);
            timer = setTimeout(() => {
              timer = null;
              b.textContent = label;
            }, 4000);
            return;
          }
          clearTimeout(timer);
          timer = null;
          b.textContent = label;
          loadRecovery(action, data);
        };
        row.append(b);
        return b;
      }
      const head = line(
        tr('本机恢复 · {0}', v.unavailable ? tr('不可用') : v.enabled ? tr('已开启') : tr('未开启')),
      );
      if (v.enabled) button(head, tr('关闭并删除'), 'eraseHistory', {}, true).classList.add('issue');
      else if (!v.unavailable) button(head, tr('开启'), 'enableHistory');
      const note = document.createElement('p');
      note.className = 'hint';
      box.append(note);
      note.textContent = v.unavailable
        ? tr('请退出其他 SimDeck。若仍失败，请退出后备份并移走配置目录下的 recovery-v1.sqlite 及同名附属文件。未覆盖原库。')
        : tr('仅保留最近 100 条检查与脚本摘要、设备匹配指纹和定时提示。不保存脚本、画面、控件或密钥。重启后不会自动输入或关机。');
      if (v.enabled) {
        for (const h of v.leases) {
          const data = { key: h.slot, deadline: h.until };
          const row = line(
            (h.name || h.slot) +
              ' · ' +
              new Date(h.until).toLocaleString(locale.language) +
              (h.match ? tr(' 到期') : tr(' · 已过期或无法核对')),
          );
          if (h.match)
            button(row, tr('恢复定时关机'), 'resumeLease', { ...data, targets: [h.match] }, true);
          button(row, tr('忽略'), 'forgetLease', data, true);
        }
        const jobs = document.createElement('details');
        const summary = document.createElement('summary');
        const n = v.jobs.filter((j) => j.state === 'interrupted').length;
        summary.textContent =
          tr('本机摘要 {0} 条{1}', v.jobs.length, n ? tr(' · {0} 条中断', n) : '');
        jobs.open = !!n;
        jobs.append(summary);
        const list = document.createElement('div');
        list.className = 'receipt-list';
        jobs.append(list);
        box.append(jobs);
        for (const r of v.jobs) {
          const state =
            {
              done: tr('通过 {0}/{1} · {2} ms', r.passed, r.total, r.ms),
              interrupted: tr('已中断'),
              running: tr('执行中'),
              replaced: tr('已重新提交'),
            }[r.state] || tr('未知');
          const row = line(new Date(r.started).toLocaleString(locale.language) + ' · ' + locale.message(r.kind) + ' · ' + state);
          if (r.kind === '画面检查' && r.state === 'interrupted') {
            const targets = selection().map(({ id, session }) => ({ id, session }));
            button(
              row,
              tr('重新检查 {0} 台', targets.length),
              'resumeCheck',
              { key: r.key, targets },
              true,
            ).disabled = !targets.length;
          }
          list.append(row);
        }
        if (n) note.textContent += tr(' 只可重跑画面检查。请在「批量检查」勾选原设备后返回。');
      }
      if (change) {
        info.textContent = {
          enableHistory: tr('已开启，从下一次任务或定时开始记录'),
          eraseHistory: tr('本机摘要和定时提示已删除，当前定时未变'),
          resumeLease: tr('已恢复原定时关机'),
          forgetLease: tr('已移除提示，未操作设备'),
          resumeCheck: tr('已重新运行，请查看报告'),
        }[op];
        if (op === 'resumeCheck') await loadReports();
        if (op === 'resumeLease') {
          await poll(true);
          for (const d of ds) d.lease = dev(d.id)?.lease;
        }
      }
    } catch (e) {
      if (root.isConnected && epoch === recoveryEpoch) {
        info.textContent = e.message;
        if (!change) box.textContent = tr('无法加载本机恢复记录');
      }
    } finally {
      if (change && root.isConnected) {
        if (op === 'resumeCheck') {
          labCancel = null;
          $('#lab-exit').textContent = tr('完成');
        }
        busy = false;
        dialog.removeAttribute('aria-busy');
        syncLab();
        update();
        info.scrollIntoView({ block: 'nearest' });
      }
    }
  }
  history.onchange = drawReport;
  $('#lab-clear').onclick = () => {
    const b = $('#lab-clear');
    if (b.dataset.confirm === 'true') {
      delete b.dataset.confirm;
      b.textContent = tr('清空报告');
      loadReports(true);
    } else {
      b.dataset.confirm = 'true';
      b.textContent = tr('确认清空');
      setTimeout(() => {
        delete b.dataset.confirm;
        b.textContent = tr('清空报告');
      }, 3500);
    }
  };
  $('#lab-replica').onclick = () => submit('replica');
  function update() {
    const n = selection().length;
    $('#lab-selected').textContent = tr('已选 {0} / {1} 台', n, ds.length);
    $('#lab-all').textContent = n === ds.length ? tr('清空') : tr('全选');
    search.hidden = kind.value !== 'text';
    const screen = $('#lab-screen').checked;
    if (!screen) $('#lab-write').checked = false;
    $('#lab-write').disabled = busy || !screen || prefs.locked;
    const isolated = $('#lab-isolated').checked;
    const ttl = $('#lab-ttl');
    ttl.options[2].disabled = isolated;
    ttl.options[1].disabled = isolated && $('#lab-write').checked;
    if (ttl.selectedOptions[0]?.disabled) ttl.value = '1';
    $('#lab-web').closest('label').hidden = isolated;
    $('#open-web').hidden = isolated;
    $('#lab-shared-guide').hidden = isolated;
    $('#lab-task-guide').hidden = !isolated;
    $('#lab-swipe').closest('label').hidden = isolated;
    if (isolated || !$('#lab-write').checked) $('#lab-swipe').checked = false;
    $('#lab-swipe').disabled = isolated || busy || prefs.locked || !$('#lab-write').checked;
    const benchmark = kind.value === 'benchmark';
    $('#lab-hint').textContent = benchmark
      ? tr('最多 12 台，每轮间隔至少 0.5 秒。统计排队、取帧及尺寸解析，不含界面绘制。仅检查已启动设备；内存紧张时中止。')
      : kind.value === 'probe'
        ? tr('实际读取当前页面，不保存控件内容。检测结果有效 60 秒；iOS 需本机 idb。')
        : search.hidden
          ? tr('检查每台设备能否返回可识别的画面，不会点击。最多 4 台并行。')
          : tr('精确查找当前界面。Android 使用 UI Automator，iOS 需先配置本机 idb。');
    const pool = selection().every((d) => d.pool);
    $('#lab-deadline').textContent =
      !n || !pool
        ? tr('请选择在线的独立池实例。')
        : selection()
            .map(
              (d) =>
                d.name +
                ' · ' +
                (d.lease ? tr('{0} 关机', new Date(d.lease).toLocaleTimeString(locale.language)) : tr('未定时')),
            )
            .join(tr('，'));
    $('#lab-record').disabled = busy || n !== 1 || prefs.locked;
    $('#lab-guide').textContent = prefs.locked
      ? tr('解锁输入后可记录手势。')
      : tr('选一台记录短点按和直线滑动。首次记录覆盖草稿，不含键盘与长按。跨布局请换用控件定位。');
    $('#lab-replica').disabled = busy || !templates.length || !$('#lab-name').value.trim();
    go.hidden = mode === 'reports';
    go.disabled =
      (mode === 'pool' && !pool) ||
      (mode === 'grant' && isolated && n !== 1) ||
      (mode === 'grant' && !screen && !$('#lab-tree').checked) ||
      busy ||
      !n ||
      n > 32 ||
      (mode === 'run' && benchmark && n > 12) ||
      (mode === 'run' && !search.hidden && !search.value.trim());
    const actionLabel = busy
      ? tr('处理中…')
      : { run: tr('运行检查'), grant: isolated ? tr('创建独立任务') : tr('生成密钥'), script: tr('运行脚本'), pool: tr('应用定时') }[mode] || '';
    // In WebKit replacing the button text between mousedown and mouseup
    // (e.g. when the search input commits on blur) cancels the click.
    if (go.textContent !== actionLabel) go.textContent = actionLabel;
    if (mode === 'run' && benchmark && n > 12) info.textContent = tr('压测最多选择 12 台');
    else if (n > 32) info.textContent = tr('一次最多选择 32 台');
    else if (!busy && [tr('一次最多选择 32 台'), tr('压测最多选择 12 台')].includes(info.textContent))
      info.textContent = '';
  }
  function clearCheck() {
    $('#lab-results').replaceChildren();
    $('#lab-report').hidden = true;
    $('#lab-json').value = '';
    if (mode === 'run' && !busy) info.textContent = '';
  }
  search.oninput = () => {
    clearCheck();
    update();
  };
  $('#lab-name').oninput = update;
  root.onchange = (e) => {
    if (e.target === $('#lab-isolated')) {
      resetPermission();
      $('#lab-ttl').value = e.target.checked ? '1' : '15';
    }
    if (e.target === kind || picks.includes(e.target)) clearCheck();
    if (mode === 'grant' && !busy && !$('#lab-secret').hidden)
      info.textContent = tr('选择已更改。当前密钥的权限未变，生成新密钥后生效。');
    update();
  };
  $('#lab-all').onclick = () => {
    resetPermission();
    clearCheck();
    if (mode === 'grant' && !$('#lab-secret').hidden)
      info.textContent = tr('当前密钥的授权设备未变，生成新密钥后生效。');
    const all = selection().length !== ds.length;
    picks.forEach((p) => (p.checked = all));
    update();
  };
  for (const tab of $$('[data-lab-tab]'))
    tab.onclick = () => {
      if (busy) return;
      mode = tab.dataset.labTab;
      for (const t of $$('[data-lab-tab]')) {
        t.classList.toggle('picked', t === tab);
        t.setAttribute('aria-pressed', String(t === tab));
      }
      dropPhoto();
      resetPermission();
      $('#lab-picker').hidden = mode === 'reports';
      for (const k of ['script', 'run', 'reports', 'pool']) $('#lab-' + k).hidden = mode !== k;
      if (mode === 'reports') {
        loadReports();
        loadRecovery();
      }
      root.scrollTop = 0;
      $('#lab-grant').hidden = mode !== 'grant';
      info.textContent = '';
      update();
    };
  $('#open-web').onclick = async () => {
    try {
      if (studio) {
        window.open('/watch.html', '_blank', 'noopener,noreferrer');
        info.textContent = tr('请在访客页粘贴临时密钥；如未打开，请复制访客地址。');
        return;
      }
      await request('open-web', {});
      info.textContent = tr('已请求打开默认浏览器，请复制临时密钥并在网页中粘贴。');
    } catch {
      info.textContent = tr('未能打开浏览器，请复制上面的浏览器地址手动打开。');
    }
  };
  for (const b of $$('[data-copy]'))
    b.onclick = () => copyLab(document.getElementById(b.dataset.copy), b);
  // Do not put fast-changing counters on the device inventory. One request
  // at a time, tied to this dialog and canceled as soon as the run ends.
  function trackBenchmark(signal) {
    const requestStop = new AbortController();
    let timer;
    const stop = () => {
      clearTimeout(timer);
      requestStop.abort();
      signal.removeEventListener('abort', stop);
    };
    async function tick() {
      try {
        const response = await request('diagnostics', null, requestStop.signal);
        const d = await response.json();
        if (d.round && !requestStop.signal.aborted && root.isConnected)
          info.textContent = tr('正在采集 · 第 {0} / {1} 轮 · 可随时取消', d.round, d.rounds);
      } catch {
        // Status is optional; the original request owns the result or error.
      }
      if (!requestStop.signal.aborted) timer = setTimeout(tick, 600);
    }
    signal.addEventListener('abort', stop, { once: true });
    timer = setTimeout(tick, 400);
    return stop;
  }
  $('#lab-tasks').onclick = (e) => {
    const task = e.target.closest('[data-revoke-task]')?.dataset.revokeTask;
    if (task && !busy) submit('revokeTask', task);
  };
  $('#lab-audit-refresh').onclick = async (e) => {
    const button = e.currentTarget, list = $('#lab-audit');
    button.disabled = true;
    try {
      const rows = await labRequest('taskAudit');
      list.replaceChildren(...rows.reverse().map((r) => {
        const line = document.createElement('div');
        line.textContent = `${new Date(r.at).toLocaleTimeString(locale.language)} · ${r.task} · ${locale.message(r.event)}`;
        return line;
      }));
      if (!rows.length) list.textContent = tr('当前进程暂无独立任务记录');
      list.hidden = false;
      list.scrollTop = 0;
      list.scrollIntoView({block: 'nearest'});
      button.textContent = tr('刷新任务记录 · 最近 32 条，退出清空');
    } catch (error) { info.textContent = error.message; }
    finally { button.disabled = false; }
  };
  async function submit(op, task) {
    const selected = selection(),
      targets = selected.map(({ id, session }) => ({ id, session }));
    const text = op === 'run' && kind.value === 'text' ? search.value.trim() : '';
    if (busy) return;
    const extra = op === 'revokeTask' ? {key: task} : {};
    if (op === 'grant') {
      extra.isolated = $('#lab-isolated').checked;
      extra.scopes = [];
      extra.webSwipe = $('#lab-swipe').checked && $('#lab-write').checked && !prefs.locked;
      if ($('#lab-screen').checked) extra.scopes.push('screen');
      if ($('#lab-tree').checked) extra.scopes.push('inspect');
      if (!extra.scopes.length) return;
    }
    const benchmark = op === 'run' && kind.value === 'benchmark';
    const probe = op === 'run' && kind.value === 'probe';
    if (op === 'script') {
      extra.source = editor.value;
      let steps;
      try {
        steps = JSON.parse(extra.source);
      } catch {
        info.textContent = tr('脚本不是有效的 JSON 数组');
        editor.focus();
        return;
      }
      if (!Array.isArray(steps)) {
        info.textContent = tr('请使用 JSON 数组');
        return;
      }
      if (steps.some((s) => ['tap', 'tap_element', 'swipe'].includes(s?.op)) && !permit.checked) {
        info.textContent = tr('请先勾选允许本次脚本点按或滑动');
        permit.focus();
        return;
      }
      extra.evidence = evidence.checked;
    }
    if (op === 'grant') extra.minutes = Number($('#lab-ttl').value);
    if (op === 'pool') extra.minutes = Number($('#lab-duration').value);
    const write =
      op === 'script'
        ? permit.checked && !prefs.locked
        : op === 'grant' && !prefs.locked && $('#lab-write').checked;
    const mutate = !['run', 'script'].includes(op);
    permit.checked = false;
    if (mutate) dialog.setAttribute('aria-busy', 'true');
    else {
      labCancel = new AbortController();
      clearCheck();
      $('#lab-exit').textContent = tr('取消检查');
    }
    busy = true;
    update();
    for (const field of root.querySelectorAll('input:not([readonly]),select,#lab-all,#lab-steps'))
      if (!field.disabled) {
        field.disabled = true;
        field.dataset.busy = '1';
      }
    info.textContent =
      op === 'replica'
        ? tr('正在创建独立实例…')
        : op === 'pool'
          ? tr('正在应用定时…')
          : mutate
            ? tr('正在更新授权…')
            : tr('正在检查 {0} 台设备…', targets.length);
    const stopProgress = benchmark ? trackBenchmark(labCancel.signal) : null;
    try {
      const data =
        op === 'replica'
          ? await (
              await request('manage', {
                op: 'replica',
                source: templates[$('#lab-template').selectedIndex].id,
                name: $('#lab-name').value.trim(),
              })
            ).json()
          : await labRequest(
              op === 'pool' ? 'lease' : benchmark ? 'benchmark' : probe ? 'probe' : op,
              { targets, text, write, ...extra },
              mutate ? undefined : labCancel.signal,
            );
      if (!root.isConnected) return;
      if (op === 'script') {
        busy = false;
        $('[data-lab-tab="reports"]').click();
        info.textContent =
          tr('运行结束 · 通过 {0} / {1}', data.results.filter((r) => r.ok).length, data.results.length);
      } else if (op === 'replica' || op === 'pool') {
        await poll(true);
        if (op === 'replica') $('#lab-name').value = '';
        for (const d of selected) d.lease = dev(d.id)?.lease;
        info.textContent =
          op === 'replica' ? tr('已创建独立实例，请在已关机列表中启动。') : tr('定时已更新');
        info.scrollIntoView({ block: 'nearest' });
      } else if (op === 'run') {
        info.textContent = '';
        $('#lab-results').innerHTML =
          `<b>${tr('通过 {0} / {1}', data.filter((r) => r.ok).length, data.length)}</b>` +
          data
            .map(
              (r) =>
                `<div class="lab-result"><strong class="${r.ok ? '' : 'issue'}">${r.ok ? tr('通过') : tr('失败')}</strong><div>${esc(r.name || r.id)}<small>${esc(locale.message(r.detail))}</small></div><small>${r.ms} ms</small></div>`,
            )
            .join('');
        $('#lab-json').value = JSON.stringify(
          {
            time: new Date().toISOString(),
            check: benchmark ? 'benchmark' : probe ? 'probe' : text ? 'node' : 'frame',
            text,
            results: data,
          },
          null,
          2,
        );
        $('#lab-report').hidden = false;
        $('#lab-results').scrollIntoView({ block: 'nearest' });
      } else {
        if (op === 'grant') {
          const secret = $('#lab-secret');
          secret.dataset.task = data.task || '';
          $('#lab-task-id').textContent = data.task ? tr('任务 {0}', data.task) : '';
          secret.dataset.until = data.expires;
          const key = $('#lab-key');
          key.type = 'password';
          key.value = data.token;
          secret.hidden = false;
          $('#lab-write').checked = false;
        }
        info.textContent =
          op === 'grant'
            ? tr('已授权 {0} 台 · {1}', targets.length, extra.scopes
                .map((s) => (s === 'screen' ? tr('画面') : tr('控件')))
                .concat(write ? [tr('点按')] : [])
                .concat(extra.webSwipe ? [tr('网页滑动')] : [])
                .join(tr('、')))
            : op === 'revokeTask' ? tr('已撤销独立任务 {0}', task) : tr('已撤销全部授权');
        await poll(true);
        info.scrollIntoView({ block: 'nearest' });
      }
    } catch (e) {
      if (root.isConnected) {
        info.textContent = e.message;
        info.scrollIntoView({ block: 'nearest' });
      }
    } finally {
      stopProgress?.();
      if (root.isConnected) {
        for (const f of root.querySelectorAll('[data-busy]')) {
          delete f.dataset.busy;
          f.disabled = false;
        }
        if (mutate) {
          dialog.removeAttribute('aria-busy');
          syncLab();
        }
        labCancel = null;
        $('#lab-exit').textContent = tr('完成');
        busy = false;
        update();
      }
    }
  }
  go.onclick = () => submit(mode);
  $('#lab-revoke').onclick = async () => {
    if (busy) {
      if (!labCancel) return;
      labCancel?.abort();
      try {
        await labRequest('revoke');
        await poll(true);
      } catch (e) {
        info.textContent = e.message;
      }
    } else await submit('revoke');
  };
  syncLab();
  update();
  if (recorded) $('[data-lab-tab="script"]').click();
}

let recordingSteps,
  scriptDraft = '[\n  {"op":"frame"}\n]',
  photoURL,
  photoEpoch = 0;
function dropPhoto() {
  photoEpoch++;
  if (photoURL) URL.revokeObjectURL(photoURL);
  photoURL = null;
  const img = $('#lab-photo');
  if (img) {
    img.hidden = true;
    img.removeAttribute('src');
  }
}
function recordStep(input, item) {
  const r = recordingSteps;
  if (!r || r.id !== item.id || r.session !== item.session) return;
  const { op, points, at } = item;
  if (op === 'release') {
    r.start = null;
    return;
  }
  if (!['tap', 'down', 'move', 'up', 'swipe'].includes(op) || !points || at < r.since) return;
  const norm = (xs) =>
    xs.map((x, i) =>
      clamp(
        Math.round(
          (x * 9999) / (input.ios ? 1000000 : (i % 2 ? input.t.height : input.t.width) - 1),
        ),
        0,
        9999,
      ),
    );
  const point = norm(points.slice(0, 2));
  if (point.length !== 2 || !point.every(Number.isFinite)) return;
  let step = { op: 'tap', point },
    begin = at,
    end = at;
  if (op === 'down') {
    r.start = { point, at };
    return;
  }
  if (op === 'swipe') {
    if (points.length !== 5 || !points.every(Number.isFinite)) return;
    const ms = Math.round(points[4]);
    step = { op, point: norm(points.slice(0, 4)), ms };
    begin = at - ms;
  } else if (op !== 'tap') {
    const s = r.start;
    if (!s) return;
    const dragged = point.some((v, i) => Math.abs(s.point[i] - v) > 95);
    s.moved ||= dragged;
    if (op === 'move') return;
    r.start = null;
    begin = s.at;
    if (dragged)
      step = {
        op: 'swipe',
        point: [...s.point, ...point],
        ms: Math.max(75, Math.round(at - begin)),
      };
    else if (s.moved || at - begin > 420) return;
  }
  if (r.steps.length >= 40) return;
  const duration = step.ms || 0;
  if (step.op === 'swipe') {
    const [x, y, a, b] = step.point;
    if ((x === a && y === b) || duration < 75 || duration > 3000 || duration + r.elapsed > 30000) {
      notify(tr('本次滑动超出脚本范围，未记录'));
      return;
    }
  }
  const ms = Math.min(10000, Math.round(begin - r.last), 30000 - r.elapsed - duration);
  if (r.steps.length < 39 && ms >= 50) {
    r.elapsed += ms;
    r.steps.push({ op: 'wait', ms });
  }
  r.elapsed += duration;
  r.last = end;
  r.steps.push(step);
  scriptDraft = '[\n  ' + r.steps.map((v) => JSON.stringify(v)).join(',\n  ') + '\n]';
  syncLab();
  if (r.steps.length === 40) notify(tr('已达到 40 步上限，请打开测试中心查看脚本'));
}
