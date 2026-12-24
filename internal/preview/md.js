// md.js: scroll sync. The UI posts {sumiLine: n} as its editor scrolls; the
// block that starts at or before line n scrolls to the top. Only messages
// from the UI origin count.
'use strict';
(() => {
  const ui = document.currentScript.dataset.ui;
  addEventListener('message', (e) => {
    if (e.origin !== ui || !e.data || typeof e.data.sumiLine !== 'number') return;
    let best = null;
    for (const el of document.querySelectorAll('[data-line]')) {
      if (+el.dataset.line > e.data.sumiLine) break;
      best = el;
    }
    if (best) best.scrollIntoView({ block: 'start' });
    else scrollTo(0, 0);
  });
})();
