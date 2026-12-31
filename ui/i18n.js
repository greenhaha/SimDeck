'use strict';
// Chinese source messages double as stable fallbacks. Only format trusted templates,
// never translate individual words inside device names, user input or JSON.
const locale = (() => {
  function resolve(choice, preferred = navigator.languages?.[0] || navigator.language) {
    if (choice === 'en' || choice === 'zh-CN') return choice;
    return /^zh(?:[-_]|$)/i.test(preferred) ? 'zh-CN' : 'en';
  }

  const known = (source) => Object.prototype.hasOwnProperty.call(english, source);
  let language = resolve('auto');
  const bindings = [];
  function translate(source, ...args) {
    const pattern = language === 'en' && known(source) ? english[source] : source;
    return args.length ? pattern.replace(/\{(\d+)\}/g, (_, i) => args[i]) : pattern;
  }

  // Existing Go reports and API responses have Chinese display strings. Adapt
  // those fields at the UI boundary only. Never edit the stored report, a
  // device name, a path, tool output, or an arbitrary substring of a message.
  function message(text, depth = 0) {
    if (language !== 'en' || typeof text !== 'string' || depth > 5) return text;
    if (known(text)) return translate(text);
    const nested = (value) => message(value, depth + 1);
    let m;
    if ((m = /^(.+) · (\d+) 次 · P50 (\d+) ms · 最慢 (\d+) ms$/.exec(text)))
      return translate('{0} · {1} 次 · P50 {2} ms · 最慢 {3} ms', nested(m[1]), m[2], m[3], m[4]);
    if ((m = /^画面可读 · (\d+) × (\d+) · (.+)$/.exec(text)))
      return translate('画面可读 · {0} × {1} · {2}', m[1], m[2], m[3]);
    if ((m = /^控件可读 · (\d+) 个节点 · 仅缓存状态 60 秒$/.exec(text)))
      return translate('控件可读 · {0} 个节点 · 仅缓存状态 60 秒', m[1]);
    if ((m = /^(\d+) 步全部通过$/.exec(text))) return translate('{0} 步全部通过', m[1]);
    if ((m = /^等待内存 · 需约 (\d+\.\d) GiB$/.exec(text)))
      return translate('等待内存 · 需约 {0} GiB', m[1]);
    if ((m = /^(.+) 响应超时或已取消$/.exec(text)))
      return translate('{0} 响应超时或已取消', m[1]);
    if ((m = /^第 (\d+) 轮 · (.+?) · (.+)$/.exec(text)))
      return translate('第 {0} 轮 · {1} · {2}', m[1], m[2], nested(m[3]));
    if ((m = /^(.+)( · 勿自动重试| · 截图空间已满，可清空历史| · 已返回| · 未完成|、网页滑动)$/.exec(text)))
      return nested(m[1]) + translate(m[2]);
    if ((m = /^第 (\d+) 步 · (\w+)：(.+?)(（未能保留失败画面）)?$/.exec(text)))
      return translate('第 {0} 步 · {1}：{2}{3}', m[1], m[2], nested(m[3]), translate(m[4] || ''));
    if ((m = /^第 (\d+) 步格式错误：(.+)$/.exec(text)))
      return translate('第 {0} 步格式错误：{1}', m[1], nested(m[2]));
    if ((m = /^页面前置检查：(.+)$/.exec(text))) return translate('页面前置检查：{0}', nested(m[1]));
    if ((m = /^(.+)(：操作超时，请检查模拟器状态|：设备状态变化，已跳过| 正在录屏，已取消到期关机| 租期结束，已提交关机)$/.exec(text)))
      return m[1] + translate(m[2]);
    if ((m = /^(.+) 到期关机失败：(.+)$/.exec(text)))
      return m[1] + translate(' 到期关机失败：') + nested(m[2]);
    if ((m = /^(.+) 启动失败：(.+)(，请检查 AVD 配置和资源；如已启用主机 GPU，可关闭后重试)$/.exec(text)))
      return m[1] + translate(' 启动失败：') + m[2] + translate(m[3]);
    if ((m = /^(无法启动 Android 录屏：|录屏未正常完成。|录屏已保存：|保存目录不可用，请连接磁盘或重新选择文件夹：|分组路径不是有效文件夹：)([\s\S]+)$/.exec(text)))
      return translate(m[1]) + m[2];
    if ((m = /^(.+) 设备临时路径：(.+)$/.exec(text)))
      return nested(m[1]) + translate(' 设备临时路径：') + m[2];
    if ((m = /^(avdmanager 执行失败，请检查 SDK、Java 和磁盘空间：|目录不可写，请检查权限或磁盘空间：)([\s\S]+)$/.exec(text)))
      return translate(m[1] + '{0}', m[2]);
    return text;
  }

  function apply(choice) {
    language = resolve(choice);
    document.documentElement.lang = language;
    for (const render of bindings) render();
  }

  // Bind only the shipped HTML, before any user or device data arrives. Nothing
  // observes the DOM, runs on animation frames, or walks newly inserted content.
  function bind() {
    const walker = document.createTreeWalker(document, NodeFilter.SHOW_ELEMENT | NodeFilter.SHOW_TEXT);
    while (walker.nextNode()) {
      const node = walker.currentNode;
      if (node.nodeType === Node.TEXT_NODE) {
        const text = node.data.trim();
        if (known(text)) {
          const raw = node.data;
          bindings.push(() => {
            node.data = raw.replace(text, () => translate(text));
          });
        }
        continue;
      }
      for (const name of ['title', 'placeholder', 'aria-label', 'alt']) {
        const value = node.getAttribute(name);
        if (value && known(value))
          bindings.push(() => node.setAttribute(name, translate(value)));
      }
    }
    apply('auto');
  }

  return { resolve, bind, apply, translate, message, get language() { return language; } };
})();
const tr = locale.translate;
