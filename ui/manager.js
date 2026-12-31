'use strict';

function storagePage(message = '', failed = false) {
  const v = snapshot.storage || {};
  const row = (kind, title, format) => `<div class="save-row">
    <div class="save-title">${icon(kind === 'shot' ? 'camera' : 'record', 18)}<b>${title}</b><small>${format}</small>
    <button class="link" data-store="reset" data-kind="${kind}" ${v[kind] ? '' : 'disabled'} aria-label="恢复默认${title}目录">恢复默认</button></div>
    <div class="path">${esc(v[kind] || snapshot.folder || '正在读取…')}</div>
    <div class="save-actions">
    <button ${studio ? 'hidden' : ''} class="secondary" data-store="pick" data-kind="${kind}" aria-label="更改${title}位置">更改位置…</button>
    <button class="link" data-store="open" data-kind="${kind}" aria-label="打开${title}文件夹">${icon('folder', 15)}打开文件夹</button>
    ${kind === 'video' && (v.shot || snapshot.folder) !== (v.video || snapshot.folder) ? '<button class="link" data-store="same" data-kind="video">使用截屏目录</button>' : ''}</div></div>`;
  return (
    (studio
      ? '<p class="hint">文件保存在运行 Studio 的电脑上。要更改根目录，启动时将 SIMDECK_CAPTURES 设为本机绝对路径。</p>'
      : '') +
    row('shot', '截屏', 'PNG') +
    row('video', '录屏', mac ? 'MOV / MP4' : 'MP4') +
    `
    <label class="pref">自动分文件夹<select aria-label="自动分文件夹" id="groupFiles">
    ${[
      ['', '不分组'],
      ['date', '按日期'],
      ['device', '按设备名称'],
    ]
      .map(
        ([k, vv]) =>
          `<option value="${k}" ${(v.group || '') === k ? 'selected' : ''}>${vv}</option>`,
      )
      .join('')}</select></label>
    <div id="storageNote" class="hint ${failed ? 'issue' : ''}" role="status">${esc(message || '仅影响之后的截屏和录屏。已有文件不移动，进行中的录屏保留原路径。')}</div>`
  );
}
async function changeStorage(op, kind, group) {
  const section = $('#storage');
  const visible = dialog.open && dialogType === 'settings' && section && !section.hidden;
  if (visible) {
    section.querySelectorAll('button,select').forEach((b) => (b.disabled = true));
    $('#storageNote').textContent = op === 'pick' ? '请在系统窗口中选择文件夹…' : '正在处理…';
  }
  let message = '',
    failed = false;
  const before = JSON.stringify(snapshot.storage);
  try {
    const value = await (await request('storage', { op, kind, group })).json();
    snapshot.storage = value;
    if (JSON.stringify(value) !== before) message = '已保存。更改从下一次截屏或录屏开始生效。';
  } catch (e) {
    message = e.message;
    failed = true;
  }
  if (visible && dialog.open && section.isConnected) {
    section.innerHTML = storagePage(message, failed);
    if (failed) $('#storageNote').scrollIntoView({ block: 'nearest' });
    else
      section
        .querySelector(op === 'group' ? 'select' : `[data-store="pick"][data-kind="${kind}"]`)
        ?.focus({ preventScroll: true });
  } else if (message) notify(message);
}
function openCaptures(b) {
  const v = snapshot.storage || {};
  if ((v.shot || snapshot.folder) === (v.video || snapshot.folder))
    return changeStorage('open', 'shot');
  delete menu.dataset.id;
  menu.innerHTML = `<button data-store="open" data-kind="shot">${icon('camera', 16)}打开截屏文件夹</button>
  <button data-store="open" data-kind="video">${icon('record', 16)}打开录屏文件夹</button>
  <hr><button data-act="save-settings">${icon('settings', 16)}保存位置…</button>`;
  menu.hidden = false;
  const r = b.getBoundingClientRect();
  menu.style.left = Math.min(innerWidth - menu.offsetWidth - 10, r.right - 45) + 'px';
  menu.style.top = r.bottom + 6 + 'px';
}

function noDevices() {
  if (snapshot.devices.some((d) => d.tablet))
    return `<h2>已找到 iPad 模拟器</h2><p>关机的 iPad 当前已隐藏。打开后即可从侧栏启动。</p><div class="quick-actions"><button class="primary" data-act="tablets">显示 iPad</button><button class="secondary" data-act="manage">添加模拟器</button></div>`;
  const tools = snapshot.tools;
  const installed = tools.sim || (tools.emulator && tools.adb);
  return `<h2>${installed ? '还没有可用的模拟器' : '先连接开发工具'}</h2>
 <p>${installed ? '已有设备？扫描本机即可加入列表。也可以用本机已安装的系统镜像创建第一台设备。' : '请先安装并配置 ' + (mac ? 'Xcode 或 ' : '') + 'Android Studio，再扫描本机。下方提供分步安装指引。'}</p>
 <div class="quick-actions"><button class="primary" data-act="scan-now">${icon('refresh', 16)}一键导入</button>
 <button class="secondary" data-act="manage-create">${icon('plus', 16)}创建模拟器</button></div>
 <button class="link" data-act="manage">查看安装与导入指引</button>`;
}
function showAllDevices() {
  platform = 'all';
  $('#query').value = '';
  folded.clear();
  document.body.classList.remove('sidebar-off');
  multi = false;
  checked.clear();
  inventory();
}
function setupGuide(os) {
  const ios = os === 'iOS';
  const count = snapshot.devices.filter((d) => d.os === os).length;
  const tools = snapshot.tools;
  const ready = ios ? tools.sim : tools.adb && tools.emulator;
  return `<div class="guide"><div class="save-title">${icon(ios ? 'phones' : 'grid', 18)}<b>${os}</b><span class="badge ${ready ? '' : 'missing'}">${ready ? (count ? count + ' 台已接入' : '已检测到工具') : '工具未就绪'}</span></div>
 <p>${ios ? '安装并打开 Xcode，在 Settings → Components 下载 iOS 运行时。在 Locations 中选择 Command Line Tools。' : '打开 Android Studio → SDK Manager，安装 Platform-Tools、Emulator、Command-line Tools 和对应架构的系统镜像。'}</p>
 <span class="hint">${ios ? '也可在 Xcode → Window → Devices and Simulators 中创建。' : '也可在 Android Studio → Device Manager 中创建 AVD。'}</span></div>`;
}
function showManager(tab = 'scan') {
  const firstOS =
    tab === 'Android' || tab === 'iOS'
      ? tab
      : mac && (snapshot.tools.sim || !snapshot.tools.emulator)
        ? 'iOS'
        : 'Android';
  const scan = tab === 'scan' || tab === 'scan-now';
  modal(
    'manage',
    '添加模拟器',
    `<div class="segment prefs-tabs" aria-label="添加方式">
 <button data-act="manage" class="${scan ? 'picked' : ''}" aria-pressed="${scan}">导入本机设备</button>
 <button data-act="manage-create" class="${scan ? '' : 'picked'}" aria-pressed="${!scan}">创建模拟器</button></div>
 <div class="prefs-body" id="manageBody">${
   scan
     ? `<p>自动同步本机可用的模拟器。重新扫描不会复制镜像、覆盖数据或启动设备。</p>${mac ? setupGuide('iOS') : ''}${setupGuide('Android')}`
     : `<div class="form-row"><b>平台</b><div class="segment">${(mac ? ['iOS', 'Android'] : ['Android']).map((os) => `<button data-create-os="${os}" class="${firstOS === os ? 'picked' : ''}" aria-pressed="${firstOS === os}">${os}</button>`).join('')}</div></div>
 <div id="createFields"></div>`
 }
 <div role="status" id="manageNote"></div></div>
 <div class="dialog-actions"><button class="link" data-act="reload" ${scan ? 'hidden' : ''}>重新加载</button><span class="hint"></span>
 <button class="secondary" data-act="cancel">关闭</button>
 <button class="primary" data-act="${scan ? 'import' : 'create'}" ${scan ? '' : 'disabled'}>${scan ? '一键导入' : '创建'}</button></div>`,
  );
  if (!scan) loadCatalog(firstOS);
  else if (tab === 'scan-now') manageOp('scan');
}
function managerNote(message, failed = false) {
  const el = $('#manageNote');
  el.classList.toggle('issue', failed);
  el.textContent = message;
  if (message) el.scrollIntoView({ block: 'nearest' });
}
function busyManager(on) {
  dialog.setAttribute('aria-busy', String(on));
  for (const el of dialog.querySelectorAll('button,select,input')) {
    if (on) {
      el.dataset.wasDisabled = String(el.disabled);
      el.disabled = true;
    } else if (el.dataset.wasDisabled) {
      el.disabled = el.dataset.wasDisabled === 'true';
      delete el.dataset.wasDisabled;
    }
  }
}
async function loadCatalog(os) {
  const box = $('#createFields');
  box.innerHTML =
    '<p class="loading-line"><span class="loader tiny"></span>正在读取本机系统和机型…</p>';
  managerNote('');
  busyManager(true);
  try {
    const images = await (await request('manage', { op: 'catalog', os })).json();
    const options = (items) =>
      items.map((x) => `<option value="${esc(x.id)}">${esc(x.name)}</option>`).join('');
    box.innerHTML = `<label class="form-row">系统镜像<select id="imageId">${options(images)}</select></label>
    <label class="form-row">设备型号<select id="modelId"></select></label>
    <label class="form-row">设备名称<input type="text" id="newName" maxlength="48" spellcheck="false" placeholder="${os === 'iOS' ? '例如：iPhone 测试机' : '例如：Pixel_9_QA'}"></label>
    <div class="hint form-help">${os === 'iOS' ? '可用中英文、数字、空格、点、横线和下划线。' : 'AVD 名称仅可用英文、数字、点、横线和下划线。'}最多 48 个字符。</div>
    ${os === 'Android' ? ' <label class="pref"><span>加入独立测试池 · 实验性<span class="hint">新建专用模板，每次无窗口冷启动，不保存快照。关机丢弃本轮应用和数据，模板文件保留。每个模板限一个实例。</span></span><input type="checkbox" role="switch" id="newPool"></label>' : ''}
    <div class="guide"><b>仅使用已安装的镜像</b><p>普通设备也会出现在 ${os === 'iOS' ? 'Xcode' : 'Android Studio'} 中。创建后可选择启动，不会自动下载或覆盖已有设备。</p></div>`;
    const image = $('#imageId'),
      model = $('#modelId'),
      name = $('#newName');
    function models() {
      model.innerHTML = options(images[image.selectedIndex].models);
      suggest();
    }
    function suggest() {
      if (name.dataset.edited) return;
      const label = model.selectedOptions[0].textContent;
      let base =
        os === 'iOS'
          ? label + ' QA'
          : label.replace(/[^a-zA-Z0-9]+/g, '_') +
            '_API_' +
            image.selectedOptions[0].textContent.split(' ')[1].replace(/[^0-9.]/g, '');
      base = base.slice(0, 40);
      let n = base;
      for (
        let i = 2;
        snapshot.devices.some(
          (d) => d.os === os && (d.avd || d.name).toLowerCase() === n.toLowerCase(),
        );
        i++
      )
        n = base + '_' + i;
      name.value = n;
    }
    image.onchange = models;
    model.onchange = suggest;
    name.oninput = () => {
      name.dataset.edited = 'yes';
      managerNote('');
    };
    models();
    busyManager(false);
    $('[data-act="create"]').disabled = false;
  } catch (e) {
    box.innerHTML = setupGuide(os);
    busyManager(false);
    managerNote(e.message, true);
  }
}
async function manageOp(op) {
  const create = op === 'create';
  const data = { op };
  const os = $('[data-create-os].picked')?.dataset.createOs;
  if (create) {
    const name = $('#newName').value.trim();
    if (
      !(os === 'iOS' ? /^[\p{L}\p{N}][\p{L}\p{N} ._-]*$/u : /^[a-zA-Z0-9][a-zA-Z0-9_.-]*$/).test(
        name,
      ) ||
      name.endsWith('.')
    ) {
      managerNote('请检查设备名称，以文字或数字开头，末尾不能是句点。', true);
      $('#newName').focus();
      return;
    }
    if (
      snapshot.devices.some(
        (d) => d.os === os && [d.avd, d.name].some((n) => n?.toLowerCase() === name.toLowerCase()),
      )
    ) {
      managerNote('此名称已在列表中，请换一个名称。', true);
      $('#newName').select();
      return;
    }
    Object.assign(data, {
      os,
      name,
      pool: !!$('#newPool')?.checked,
      image: $('#imageId').value,
      model: $('#modelId').value,
    });
  }
  busyManager(true);
  managerNote(create ? '正在创建设备，请稍候…' : '正在扫描本机开发工具与模拟器…');
  try {
    const result = await (await request('manage', data)).json();
    await poll(true);
    busyManager(false);
    showAllDevices();
    if (create) {
      if (result.tablet && !prefs.tablets) setPreference('tablets', true);
      const d = dev(result.created);
      const found = d?.state === 'off';
      modal(
        'created',
        found ? (data.pool ? '测试模板已创建' : '模拟器已创建') : '已提交创建请求',
        `<p>${esc(data.name)} · ${esc(d?.version || os)}</p><p>${found ? '已加入设备列表。现在启动，或稍后从侧栏启动。' : '请重新扫描确认设备状态，勿重复创建。'}</p>
     ${found && os === 'Android' ? `<label class="pref"><span>使用主机 GPU 启动 Android<span class="hint">建议渲染卡顿时尝试。对之后启动的 Android 设备生效，可在偏好设置中关闭。</span></span><input type="checkbox" role="switch" data-pref="hostGPU" ${prefs.hostGPU ? 'checked' : ''}></label>` : ''}
     <div class="dialog-actions"><button class="secondary" data-act="cancel">完成</button>${found ? `<button class="primary" data-act="start-new" data-id="${esc(result.created)}">立即启动</button>` : '<button class="primary" data-act="scan-now">重新扫描</button>'}</div>`,
      );
    } else {
      showManager();
      const total = result.ios + result.android;
      const msg = total
        ? `列表共 ${total} 台 · 新增 ${result.added} 台 · 已在列表 ${total - result.added} 台`
        : '未发现可用设备，请按上方指引安装或选择「创建模拟器」。';
      managerNote(msg);
      const note = $('#manageNote');
      if (result.warnings?.length) {
        const p = document.createElement('p');
        p.className = 'issue';
        p.textContent =
          result.warnings.join('；') + (total ? '。未能更新的平台可能显示上次扫描结果。' : '');
        note.append(p);
      }
      if (devices().length < snapshot.devices.length)
        note.insertAdjacentHTML(
          'beforeend',
          '<button class="link" data-act="tablets">显示已隐藏的 iPad</button>',
        );
      note.scrollIntoView({ block: 'nearest' });
    }
  } catch (e) {
    busyManager(false);
    managerNote(e.message, true);
  }
}
