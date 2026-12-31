'use strict';
// Desktop uses its own process-bound WebView secret. Viewer never loads this file.
const studio = location.pathname === '/studio/';
const studioAuth = (() => {
  if (!studio) return null;
  const keyName = 'simdeck.studio.session';
  let ticket = location.hash.slice(1);
  if (location.hash || location.search) history.replaceState(null, '', '/studio/');
  // Pasting a fresh link into this very tab may navigate only the fragment.
  // Restart the document to discard the previous workspace before redeeming it.
  addEventListener('hashchange', () => {
    if (location.hash) location.reload();
  });
  document.documentElement.classList.add('studio', 'connecting');
  let ended = false;
  // No periodic keepalive: a visible but unattended screen must expire.
  let nextActivity = 0;
  function activity(event) {
    if (!event.isTrusted || ended || !token || document.hidden || Date.now() < nextActivity) return;
    nextActivity = Date.now() + 15000;
    request('activity', {}).catch(() => { nextActivity = 0; });
  }
  function track() {
    for (const type of ['pointerdown', 'wheel', 'keydown'])
      document.addEventListener(type, activity, { capture: true, passive: true });
  }
  function forget() {
    try {
      sessionStorage.removeItem(keyName);
    } catch {}
  }
  function gate(message) {
    document.documentElement.classList.remove('connecting');
    document.body.innerHTML = `<section class="studio-gate" role="status">
      <div class="studio-mark">${icon('phones', 28)}SimDeck Studio</div>
      <h1></h1><p>${tr('在运行 Studio 的终端按回车，使用新链接打开工作台。每个链接仅限一次，2 分钟内有效。')}</p>
      <p>${tr('如果已关闭服务，请重新运行')} <code>simdeck studio</code>${tr('。无需安装桌面版。')}</p>
      <small>${tr('仅限本机 · 请勿分享管理链接')}</small></section>`;
    document.querySelector('.studio-gate h1').textContent = message;
  }
  function disconnect() {
    if (ended) return;
    ended = true;
    forget();
    // Tear down captures, stale DOM and timers together, including on session rotation.
    location.replace('/studio/');
  }
  function offline() {
    if (ended) return;
    ended = true;
    forget();
    stopClient();
    gate(tr('本机 Studio 服务已断开'));
  }
  async function login() {
    if (!ticket) {
      let saved;
      try {
        saved = sessionStorage.getItem(keyName);
      } catch {}
      if (!saved) gate(tr('需要新的管理链接'));
      return saved;
    }
    forget();
    try {
      const link = ticket;
      ticket = '';
      const response = await fetch('/studio/session', {
        method: 'POST',
        headers: { 'X-SimDeck-Ticket': link },
        redirect: 'error',
        credentials: 'omit',
      });
      if (!response.ok) {
        gate(tr('链接已使用或已过期'));
        return;
      }
      const { key } = await response.json();
      try {
        sessionStorage.setItem(keyName, key);
      } catch {
        notify(tr('浏览器禁止会话存储，刷新后需重新打开工作台。'));
      }
      return key;
    } catch {
      gate(tr('未能连接本机服务'));
    }
  }
  // Serialize successive edits; keep only the latest pending settings.
  let pending,
    saving = false;
  async function save(value) {
    pending = { ...value };
    if (saving) return;
    saving = true;
    while (pending && !ended) {
      const next = pending;
      pending = null;
      try {
        await request('preferences', next);
      } catch {
        notify(tr('未能保存 Studio 偏好设置'));
      }
    }
    saving = false;
  }
  async function logout() {
    try {
      await request('logout', {});
      disconnect();
    } catch {
      notify(tr('退出失败，请检查服务或在终端停止 Studio'));
    }
  }
  return { login, save, disconnect, logout, offline, track };
})();
