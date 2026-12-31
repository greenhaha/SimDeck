const paths = {
  locked:
    '<rect x="5" y="10" width="14" height="11" rx="2.6"/><path d="M8 10V7a4 4 0 0 1 8 0v3m-4 4v3"/>',
  unlocked:
    '<rect x="5" y="10" width="14" height="11" rx="2.6"/><path d="M8 10V7a4 4 0 0 1 8 0m-4 7v3"/>',
  keyboard:
    '<rect x="1.8" y="5" width="20.4" height="14" rx="3"/><path d="M5.6 9h.2m4 0h.2m4 0h.2m4 0h.2M5.6 12h.2m4 0h.2m4 0h.2m4 0h.2M8 15.4h8"/>',
  paste:
    '<rect x="5" y="4" width="14" height="17" rx="3"/><rect x="9" y="2" width="6" height="4" rx="1"/><path d="M9 11h6m-6 4h4"/>',
  sidebar:
    '<rect x="2.5" y="4" width="19" height="16" rx="3.5"/><path d="M9 4v16M5.8 8h.2m-.2 3h.2m-.2 3h.2"/>',
  multi: '<circle cx="12" cy="12" r="9"/><path d="m8 12 2.7 2.7L16.3 9"/>',
  check: '<path d="m5 12 4.5 4.5L19 7"/>',
  search: '<circle cx="10.5" cy="10.5" r="6.9"/><path d="m15.6 15.6 5 5"/>',
  x: '<path d="m6 6 12 12m0-12L6 18"/>',
  refresh: '<path d="M20 10a8.4 8.4 0 1 0-.9 6M20 4v6h-6"/>',
  settings:
    '<path d="m9.6 4 .7-2h3.4l.7 2 2.1.9 2-.9 2.4 2.5-.9 2 .9 2 2 .7v3.5l-2 .7-.9 2 .9 2-2.4 2.4-2-.9-2.1.9-.7 2h-3.4l-.7-2-2.1-.9-2 .9-2.4-2.4.9-2-.9-2-2-.7v-3.5l2-.7.9-2-.9-2L5.5 4l2 .9z" transform="translate(1 .25) scale(.91)"/><circle cx="12" cy="12" r="3.6"/>',
  grid: '<rect x="3" y="3" width="7.1" height="7.1" rx="1.7"/><rect x="13.9" y="3" width="7.1" height="7.1" rx="1.7"/><rect x="3" y="13.9" width="7.1" height="7.1" rx="1.7"/><rect x="13.9" y="13.9" width="7.1" height="7.1" rx="1.7"/>',
  columns: '<rect x="2.5" y="3.7" width="19" height="16.6" rx="3"/><path d="M9 4v16M15 4v16"/>',
  rows: '<rect x="2.5" y="3.7" width="19" height="16.6" rx="3"/><path d="M3 12h18"/>',
  pause:
    '<rect x="5.6" y="4.2" width="4.4" height="15.6" rx="1.4" fill="currentColor" stroke="none"/><rect x="14" y="4.2" width="4.4" height="15.6" rx="1.4" fill="currentColor" stroke="none"/>',
  play: '<path d="M7 5.4a1.3 1.3 0 0 1 2-1l10.5 6.5a1.3 1.3 0 0 1 0 2.2L9 19.6a1.3 1.3 0 0 1-2-1z" fill="currentColor" stroke="none"/>',
  folder:
    '<path d="M2.2 7V6A2.3 2.3 0 0 1 4.5 3.7h4.1c1.6 0 2.2 2.4 3.8 2.4h7.1A2.3 2.3 0 0 1 21.8 8.4V17a2.7 2.7 0 0 1-2.7 2.7H4.9A2.7 2.7 0 0 1 2.2 17V7.1zm.1 2.5h19.4"/>',
  plus: '<path d="M5 12h14m-7-7v14"/>',
  power: '<path d="M12 2.8V12M6.6 5.6a8.6 8.6 0 1 0 10.8 0"/>',
  down: '<path d="m6 9 6 6 6-6"/>',
  camera:
    '<path d="M3 9a2 2 0 0 1 2-2h2.1c1.3 0 1.7-2.5 3-2.5h3.8c1.3 0 1.7 2.5 3 2.5H19a2 2 0 0 1 2 2v8a2.5 2.5 0 0 1-2.5 2.5h-13A2.5 2.5 0 0 1 3 17Z"/><circle cx="12" cy="13" r="3.8"/>',
  record:
    '<circle cx="12" cy="12" r="9"/><circle cx="12" cy="12" r="5.6" fill="#ff4545" stroke="none"/>',
  finish:
    '<circle cx="12" cy="12" r="9" stroke="#fe4248"/><rect x="8" y="8" width="8" height="8" rx="1.4" fill="#fe4248" stroke="none"/>',
  minusZoom: '<circle cx="10.3" cy="10.3" r="7.3"/><path d="m15.7 15.7 5.1 5.1M7.3 10.3h6"/>',
  plusZoom: '<circle cx="10.3" cy="10.3" r="7.3"/><path d="m15.7 15.7 5.1 5.1M7.3 10.3h6m-3-3v6"/>',
  expand: '<path d="M14.5 4H20v5.5M20 4l-6.5 6.5m-4 9.5H4v-5.5M4 20l6.5-6.5"/>',
  shrink: '<path d="M20 10h-6V4m0 6 6-6M4 14h6v6m0-6-6 6"/>',
  more: '<g fill="currentColor" stroke="none"><circle cx="5.6" cy="12" r="1.65"/><circle cx="12" cy="12" r="1.65"/><circle cx="18.4" cy="12" r="1.65"/></g>',
  apple:
    '<path fill="currentColor" stroke="none" d="M16.75 1.65c.1 1.45-.42 2.81-1.29 3.88-.88.98-2.25 1.79-3.62 1.65-.17-1.39.5-2.85 1.28-3.7.88-1 2.41-1.76 3.63-1.83ZM20.8 8.9c-3.86 2.42-2.75 7 .66 8.37-1.07 2.48-2.65 5.33-4.72 5.36-1.55.02-2.02-.91-3.94-.91-1.84 0-2.48.9-3.94.94-2.58.06-6.01-5.4-6.01-9.54 0-3.58 2.19-6.1 5.38-6.14 1.59-.03 3.07 1.02 4 1.02.87 0 2.75-1.24 4.63-1.15 1.02.05 2.68.4 3.94 2.05Z"/>',
  android:
    '<path d="m5.8 3.9 2.1 3.7m10.3-3.7-2.1 3.7" stroke-width="1.25"/><path fill="currentColor" stroke="none" fill-rule="evenodd" d="M.7 17.5C1 11 5.7 6.3 12 6.3S23 11 23.3 17.5ZM6.7 12a1.05 1.05 0 1 0 .01 0Zm10.6 0a1.05 1.05 0 1 0 .01 0Z"/>',
  back: '<path d="M19 12H4m7-7-7 7 7 7"/>',
  home: '<path d="M3 11.2 12 3l9 8.2V20h-6v-6H9v6H3z"/>',
  phones:
    '<rect x="2" y="5" width="9.6" height="16.5" rx="2.2"/><path d="M8 5V4a2 2 0 0 1 2-2h9.4A2.6 2.6 0 0 1 22 4.6v12.9a2.6 2.6 0 0 1-2.6 2.6H12M5.5 18.8h2.6m6-13.9h2.7"/>',
  warn: '<circle cx="12" cy="12" r="9.1"/><path d="M12 7v6m0 3.4v.1"/>',
};
function icon(name, size = 18) {
  return (
    '<svg viewBox="0 0 24 24" aria-hidden="true" fill="none" stroke="currentColor" stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round" width="' +
    size +
    '" height="' +
    size +
    '">' +
    paths[name] +
    '</svg>'
  );
}
function esc(s) {
  return String(s ?? '').replace(
    /[&<>"']/g,
    (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' })[c],
  );
}
function btn(act, i, label, cl = '', size = 18) {
  return (
    '<button type="button" class="ico ' +
    cl +
    '" data-act="' +
    act +
    '" aria-label="' +
    esc(label) +
    '" title="' +
    esc(label) +
    '">' +
    icon(i, size) +
    '</button>'
  );
}
