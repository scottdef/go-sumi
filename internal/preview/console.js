// console.js: the opt-in console bridge (?sumi-console). It forwards
// console.* calls, errors and unhandled rejections to the frame's parent,
// addressed to the UI origin only, and still calls the real console.
'use strict';
(() => {
  const ui = document.currentScript.dataset.ui;
  if (parent === window) return;
  let sent = 0;
  const fmt = (a) => {
    if (typeof a === 'string') return a;
    // Chrome's stack starts with "Error: message"; Firefox's is frames only.
    if (a instanceof Error) return (a.stack && a.stack.includes(a.message) ? a.stack : String(a) + (a.stack ? '\n' + a.stack : '')).trimEnd();
    try { const s = JSON.stringify(a); return s === undefined ? String(a) : s; } catch { return String(a); }
  };
  const send = (level, args) => {
    if (++sent > 1000) return; // a page logging in a loop can't flood the UI
    parent.postMessage({ sumiConsole: { level, text: Array.from(args, fmt).join(' ').slice(0, 2000) } }, ui);
  };
  for (const level of ['log', 'info', 'warn', 'error', 'debug']) {
    const real = console[level];
    console[level] = function (...args) { send(level, args); return real.apply(this, args); };
  }
  addEventListener('error', (e) => send('error', [e.message + (e.filename ? ' (' + e.filename + ':' + e.lineno + ')' : '')]));
  addEventListener('unhandledrejection', (e) => send('error', ['unhandled rejection: ' + fmt(e.reason)]));
})();
