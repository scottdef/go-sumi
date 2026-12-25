// sumi.js — the workbench UI: tree, editor, If-Match saves, rename, trash, live preview, tag line.
// Plain JS, no framework, no build step. Budget: 600 lines (ui_test.go).
'use strict';

const BIG = 4 << 20; // above this a file opens read-only
const SNIFF = 8 << 10; // bytes checked for NUL before decoding as text

const $ = (sel) => document.querySelector(sel);
function el(tag, props, ...kids) {
  const e = Object.assign(document.createElement(tag), props || {});
  e.append(...kids);
  return e;
}

const ui = {}; // elements, filled in by init
const st = {
  path: null, // open file, tree-relative
  etag: null, // ETag of what is in the editor
  disk: null, // ETag the server reported on a 412
  ro: false,
  crlf: false, // file used CRLF: the textarea only gives back LF
  base: '', // text as loaded or last saved
  sel: '.', // selected tree node
  selType: 'd',
};
const pv = { origin: '', sid: '', path: null, md: false, console: false }; // the preview frame (§5.4)

// ---- server

function req(method, url, body, headers) {
  headers = Object.assign({}, headers);
  if (method !== 'GET' && method !== 'HEAD') headers['X-Sumi'] = '1'; // guard.Wrap
  return fetch(url, { method, body, headers, credentials: 'same-origin', cache: 'no-store' });
}

const encPath = (p) => p.split('/').map(encodeURIComponent).join('/');
const fileURL = (p) => '/f/' + encPath(p);
const join = (dir, name) => (dir === '.' ? name : dir + '/' + name);
const dirOf = (p) => (p.includes('/') ? p.slice(0, p.lastIndexOf('/')) : '.');
const baseOf = (p) => p.slice(p.lastIndexOf('/') + 1);

async function check(r) {
  if (!r.ok) throw new Error(r.status + ' ' + (await r.text()).trim());
  return r;
}

const ls = async (dir) => (await check(await req('GET', '/api/ls?json=1&p=' + encodeURIComponent(dir)))).json();

function post(what, fields) {
  return req('POST', '/api/' + what, new URLSearchParams(fields)).then(check);
}

// ---- status line and the inline question bar

function say(msg, bad) {
  ui.msg.textContent = msg;
  ui.msg.className = bad ? 'bad' : '';
}

function title() {
  const dirty = isDirty();
  ui.file.textContent = st.path ? (dirty ? '● ' : '') + st.path + (st.ro ? ' (read-only)' : '') : 'no file';
  document.title = (dirty ? '● ' : '') + (st.path ? baseOf(st.path) + ' — ' : '') + 'sumi';
}

// ask shows the question bar and resolves to the answer, or null on cancel.
function ask(label, value) {
  return new Promise((resolve) => {
    ui.askLabel.textContent = label;
    ui.askInput.value = value || '';
    ui.ask.hidden = false;
    ui.askInput.focus();
    ui.askInput.select();
    const done = (v) => {
      ui.ask.hidden = true;
      ui.ask.onsubmit = ui.askCancel.onclick = ui.askInput.onkeydown = null;
      resolve(v);
    };
    ui.ask.onsubmit = (e) => { e.preventDefault(); done(ui.askInput.value.trim() || null); };
    ui.askCancel.onclick = () => done(null);
    ui.askInput.onkeydown = (e) => { if (e.key === 'Escape') done(null); };
  });
}

// ---- tree

function sortEntries(es) {
  return es.sort((a, b) => {
    const da = a.type === 'd', db = b.type === 'd';
    return da === db ? a.name.localeCompare(b.name) : da ? -1 : 1;
  });
}

function node(dir, e) {
  const p = join(dir, e.name);
  const li = el('li', { className: 'node t-' + e.type });
  Object.assign(li.dataset, { path: p, type: e.type, size: e.size });
  li.append(el('span', { className: 'label', textContent: e.name, title: p }));
  if (e.type === 'd' || e.type === 'l') li.append(el('ul', { hidden: true }));
  return li;
}

async function fill(ul, dir) {
  const es = sortEntries(await ls(dir));
  ul.replaceChildren(...es.map((e) => node(dir, e)));
  ul.dataset.loaded = '1';
}

function findNode(p) {
  for (const li of ui.tree.querySelectorAll('li.node')) if (li.dataset.path === p) return li;
  return null;
}

// refresh reloads one directory's listing, keeping its open subdirectories open.
async function refresh(dir) {
  const ul = dir === '.' ? ui.tree : findNode(dir)?.querySelector(':scope > ul');
  if (!ul || !ul.dataset.loaded) return;
  const open = [...ul.querySelectorAll('li.open')].map((li) => li.dataset.path);
  await fill(ul, dir);
  for (const p of open) {
    const li = findNode(p);
    if (li) await expand(li);
  }
  mark();
}

async function expand(li) {
  const ul = li.querySelector(':scope > ul');
  if (!ul.dataset.loaded) await fill(ul, li.dataset.path);
  ul.hidden = false;
  li.classList.add('open');
}

function select(li) {
  st.sel = li ? li.dataset.path : '.';
  st.selType = li ? li.dataset.type : 'd';
  mark();
}

function mark() {
  for (const li of ui.tree.querySelectorAll('li.node')) {
    li.classList.toggle('sel', li.dataset.path === st.sel);
    li.classList.toggle('cur', li.dataset.path === st.path);
  }
}

async function treeClick(e) {
  const label = e.target.closest('.label');
  if (!label) return select(null);
  const li = label.parentElement;
  select(li);
  try {
    if (li.dataset.type === 'd' || li.dataset.type === 'l') {
      if (li.classList.contains('open')) {
        li.classList.remove('open');
        li.querySelector(':scope > ul').hidden = true;
        return;
      }
      try {
        return await expand(li);
      } catch (err) {
        if (li.dataset.type === 'd') throw err;
        li.querySelector(':scope > ul').remove(); // a symlink to a file
        li.dataset.type = 'f';
      }
    }
    if (li.dataset.type === 'f') await open(li.dataset.path, +li.dataset.size);
  } catch (err) {
    say(err.message, true);
  }
}

// ---- opening files

function isDirty() {
  return !!st.path && !st.ro && ui.text.value !== st.base;
}

const looksBinary = (bytes) => bytes.subarray(0, SNIFF).includes(0);

async function open(p, size) {
  if (isDirty() && p !== st.path && (await ask('Discard unsaved changes to ' + st.path + '? Type yes:', '')) !== 'yes') return;
  if (!size) size = +(await check(await req('HEAD', fileURL(p)))).headers.get('Content-Length') || 0;
  const big = size > BIG;
  const r = await check(await req('GET', fileURL(p), undefined, big ? { Range: 'bytes=0-' + (BIG - 1) } : undefined));
  const bytes = new Uint8Array(await r.arrayBuffer());
  let text = null, note = '';
  if (!looksBinary(bytes)) {
    try {
      text = new TextDecoder('utf-8', { fatal: !big }).decode(bytes);
    } catch { /* not UTF-8: show hex */ }
  }
  if (text === null) {
    text = await (await check(await req('GET', '/api/hex?p=' + encodeURIComponent(p)))).text();
    note = 'binary file: hex view of the first 64 KiB';
    st.ro = true;
    ui.text.classList.add('hex');
  } else {
    st.ro = big; // under -ro the server refuses the save itself
    ui.text.classList.remove('hex');
    if (big) note = (size / (1 << 20)).toFixed(1) + ' MiB file: read-only, showing the first 4 MiB';
  }
  st.crlf = text.includes('\r\n');
  st.path = p;
  st.etag = r.headers.get('ETag');
  ui.text.value = text;
  st.base = ui.text.value; // after the textarea's own line-break normalization
  ui.text.readOnly = st.ro;
  ui.text.scrollTop = 0;
  ui.notice.textContent = note;
  ui.notice.hidden = !note;
  hideConflict();
  gutter();
  title();
  mark();
  history.replaceState(null, '', '#' + encodeURIComponent(p));
  showPreview(p);
  say('opened ' + p);
  ui.text.focus();
}

// ---- editor

function gutter() {
  const n = ui.text.value.split('\n').length;
  if (+ui.gutter.dataset.n !== n) {
    ui.gutter.textContent = Array.from({ length: n }, (_, i) => i + 1).join('\n') + '\n';
    ui.gutter.dataset.n = n;
  }
  ui.gutter.scrollTop = ui.text.scrollTop;
}

// indentLines adds or removes one level of indent on every line the
// selection [s, e) touches. It returns the new text and selection.
function indentLines(v, s, e, out) {
  const ls = v.lastIndexOf('\n', s - 1) + 1;
  let le = v.indexOf('\n', e > s && v[e - 1] === '\n' ? e - 1 : e); // a selection ending at a line start excludes that line
  if (le < 0) le = v.length;
  const block = v.slice(ls, le).split('\n').map((line) => {
    if (!out) return '\t' + line;
    if (line.startsWith('\t')) return line.slice(1);
    return line.replace(/^ {1,4}/, '');
  }).join('\n');
  return { text: v.slice(0, ls) + block + v.slice(le), s: ls, e: ls + block.length };
}

function onKey(e) {
  const ta = ui.text;
  if (e.key === 'Tab' && !e.ctrlKey && !e.altKey && !e.metaKey && !ta.readOnly) {
    e.preventDefault();
    const { selectionStart: s, selectionEnd: end, value: v } = ta;
    if (!e.shiftKey && s === end) {
      ta.setRangeText('\t', s, end, 'end');
    } else {
      const r = indentLines(v, s, end, e.shiftKey);
      ta.value = r.text;
      ta.setSelectionRange(r.s, r.e);
    }
    edited();
  }
}

function edited() {
  gutter();
  title();
}

// ---- saving and conflicts

async function save(etag) {
  if (!st.path) return;
  if (st.ro) return say('read-only', true);
  let body = ui.text.value;
  if (st.crlf) body = body.replace(/\n/g, '\r\n');
  const r = await req('PUT', fileURL(st.path), body, { 'If-Match': etag || st.etag, 'Content-Type': 'application/octet-stream' });
  if (r.status === 412) {
    st.disk = r.headers.get('ETag');
    return showConflict();
  }
  if (!r.ok) return say('save failed: ' + r.status + ' ' + (await r.text()).trim(), true);
  st.etag = r.headers.get('ETag');
  st.base = ui.text.value;
  hideConflict();
  if (r.headers.get('X-Sumi-Gofmt')) await reopen();
  title();
  say((r.headers.get('X-Sumi-Gofmt') ? 'saved and gofmt\'d ' : 'saved ') + st.path); // the watcher refreshes the tree
}

function showConflict() {
  ui.conflict.hidden = false;
  say('not saved: the file changed on disk', true);
}

function hideConflict() {
  ui.conflict.hidden = true;
  ui.diff.hidden = true;
}

async function conflictAction(e) {
  const act = e.target.dataset.act;
  try {
    if (act === 'reload') {
      st.base = ui.text.value; // the user chose to drop the edits
      await open(st.path, 0);
    } else if (act === 'overwrite') {
      await save(st.disk);
    } else if (act === 'diff') {
      const r = await check(await req('GET', fileURL(st.path)));
      const disk = (await r.text()).replace(/\r\n/g, '\n');
      ui.diffText.textContent = lineDiff(disk.split('\n'), ui.text.value.split('\n')) || '(no differences)';
      ui.diff.hidden = false;
    } else if (act === 'close-diff') {
      ui.diff.hidden = true;
    }
  } catch (err) {
    say(err.message, true);
  }
}

// lineDiff is a plain LCS diff, disk (-) against editor (+), with the
// common prefix and suffix trimmed first so typical edits stay cheap.
function lineDiff(a, b) {
  let p = 0;
  while (p < a.length && p < b.length && a[p] === b[p]) p++;
  let s = 0;
  while (s < a.length - p && s < b.length - p && a[a.length - 1 - s] === b[b.length - 1 - s]) s++;
  const A = a.slice(p, a.length - s), B = b.slice(p, b.length - s);
  if (A.length * B.length > 4e6) return '(too many changed lines to diff: ' + A.length + ' vs ' + B.length + ')';
  const n = A.length, m = B.length, w = m + 1;
  const L = new Uint32Array((n + 1) * w);
  for (let i = n - 1; i >= 0; i--) {
    for (let j = m - 1; j >= 0; j--) {
      L[i * w + j] = A[i] === B[j] ? L[(i + 1) * w + j + 1] + 1 : Math.max(L[(i + 1) * w + j], L[i * w + j + 1]);
    }
  }
  const out = [];
  if (p > 0) out.push('@@ line ' + (p + 1));
  let i = 0, j = 0;
  while (i < n || j < m) {
    if (i < n && j < m && A[i] === B[j]) { out.push('  ' + A[i]); i++; j++; }
    else if (i < n && (j === m || L[(i + 1) * w + j] >= L[i * w + j + 1])) out.push('- ' + A[i++]);
    else out.push('+ ' + B[j++]);
  }
  return out.some((l) => l[0] !== ' ' && l[0] !== '@') ? out.join('\n') : '';
}

// ---- tree actions

function targetDir() {
  return st.selType === 'd' ? st.sel : dirOf(st.sel);
}

async function action(e) {
  const act = e.target.dataset.act;
  if (!act) return;
  try {
    if (act === 'new-file' || act === 'new-dir') {
      const dir = targetDir();
      const name = await ask(act === 'new-file' ? 'New file in ' + dir + '/' : 'New folder in ' + dir + '/', '');
      if (!name) return;
      const p = join(dir, name);
      if (act === 'new-dir') {
        await post('mkdir', { p });
      } else {
        await check(await req('PUT', fileURL(p), '', { 'If-None-Match': '*' }));
      }
      await refresh(dirOf(p));
      if (act === 'new-file') await open(p, 0);
    } else if (act === 'rename') {
      if (st.sel === '.') return say('select something to rename', true);
      const to = await ask('Rename ' + st.sel + ' to', st.sel);
      if (!to || to === st.sel) return;
      await post('mv', { from: st.sel, to });
      if (st.path === st.sel) st.path = to;
      else if (st.path && st.path.startsWith(st.sel + '/')) st.path = to + st.path.slice(st.sel.length);
      st.sel = to; // the watcher refreshes both directories
      title();
    } else if (act === 'trash') {
      if (st.sel === '.') return say('select something to trash', true);
      const r = await post('trash', { p: st.sel });
      const where = (await r.text()).trim();
      if (st.path === st.sel || (st.path && st.path.startsWith(st.sel + '/'))) closeFile();
      st.sel = dirOf(st.sel);
      st.selType = 'd';
      await refresh('.'); // .sumi-trash is not watched: show it now
      say('moved to ' + where);
    } else if (act === 'refresh') {
      await refresh('.');
    }
  } catch (err) {
    say(err.message, true);
  }
}

function closeFile() {
  st.path = st.etag = null;
  st.ro = false;
  st.base = ui.text.value = '';
  ui.notice.hidden = true;
  hideConflict();
  gutter();
  title();
  history.replaceState(null, '', location.pathname);
}

// ---- preview and live reload: the frame is the read-only preview origin;
// the server tells us when a file the frame's page loaded has changed.

const MD = /\.(md|markdown)$/i;
// An index.html is framed as its directory: asking for the file itself costs a redirect.
const previewURL = (p, sid) => pv.origin + '/' + encPath(p).replace(/(^|\/)index\.html$/, '$1') + (MD.test(p) ? '?render' : '') + (sid ? (MD.test(p) ? '&' : '?') + '_sumi=' + sid : '') +
  (sid && pv.console && !MD.test(p) ? '&sumi-console' : ''); // the opt-in console bridge (T3.3)

// showPreview follows .md and .html files; any other file keeps the page
// that may be loading it in view.
function showPreview(p, force) {
  if (!pv.origin || p === pv.path || (!force && !/\.(md|markdown|html?)$/i.test(p))) return;
  pv.path = p;
  pv.md = MD.test(p);
  ui.pvPath.textContent = p;
  ui.pvOpen.href = previewURL(p);
  ui.pvOpen.hidden = false;
  ui.pv.src = previewURL(p, pv.sid);
}

function reloadPreview() {
  if (pv.path) ui.pv.src = previewURL(pv.path, pv.sid); // a fresh navigation restarts the loaded set
}

// syncScroll posts the editor's top line to a Markdown preview of the same file.
let syncQueued = false;
function syncScroll() {
  if (!pv.md || pv.path !== st.path || syncQueued) return;
  syncQueued = true;
  requestAnimationFrame(() => {
    syncQueued = false;
    const lh = parseFloat(getComputedStyle(ui.text).lineHeight) || 19.5;
    if (ui.pv.contentWindow) ui.pv.contentWindow.postMessage({ sumiLine: Math.floor(ui.text.scrollTop / lh) + 1 }, pv.origin);
  });
}

// reopen loads the open file again, keeping the scroll and the caret.
async function reopen() {
  const top = ui.text.scrollTop, pos = ui.text.selectionStart;
  st.base = ui.text.value;
  await open(st.path, 0);
  ui.text.scrollTop = top;
  ui.text.selectionStart = ui.text.selectionEnd = Math.min(pos, ui.text.value.length);
}

// A path in an event is Go-quoted when it holds spaces or control characters.
const unquote = (d) => { try { return d.startsWith('"') ? JSON.parse(d) : d; } catch { return d; } };

const stale = new Set();
let staleTimer = 0;
async function onFS(e) {
  const p = unquote(e.data);
  stale.add(p === '.' ? '.' : dirOf(p));
  clearTimeout(staleTimer);
  staleTimer = setTimeout(() => { for (const d of stale) refresh(d).catch(() => {}); stale.clear(); }, 100);
  if (!st.path || (p !== st.path && p !== '.')) return;
  const etag = (await req('HEAD', fileURL(st.path))).headers.get('ETag');
  if (!etag || etag === st.etag) return; // our own save
  if (isDirty()) {
    st.disk = etag;
    ui.conflict.hidden = false;
    return say('changed on disk while you were editing', true);
  }
  await reopen();
  say('reloaded ' + st.path + ': changed on disk');
}

// ---- tag line (§5.8): commands are text, run by POST /ctl in the open
// file's context. Output that says more than "done" goes to +Errors.

const BUILTIN = /^(get|put|preview|del|new|look|rename|mem|exit|sim|tunnel|help|open|save)$/i;
async function runTag(line) {
  if (!(line = line.trim())) return;
  const r = await req('POST', '/ctl' + (st.path ? '?file=' + encodeURIComponent(st.path) : ''), line + '\n', { 'Content-Type': 'text/plain' });
  const out = await r.text(), word = line.split(/\s/)[0];
  // A shell command's addresses are relative to where it ran; a built-in's to the tree.
  if (out.trim() && (!r.ok || !/^(get|put|preview|open|save)$/i.test(word))) showOut('% ' + line, out, BUILTIN.test(word) ? '.' : dirOf(st.path || '.'));
  say(r.ok ? 'ran ' + line : line + ': failed', !r.ok);
}

function showOut(head, text, base) {
  ui.errText.textContent = head + '\n' + text;
  ui.errors.dataset.base = base;
  ui.errors.hidden = false;
}

// search streams grep hits for a regexp into +Errors (Ctrl-Shift-F).
async function search() {
  const q = await ask('Search the tree (regexp):', st.lastQ || '');
  if (!(st.lastQ = q)) return;
  showOut('% search ' + q, '', '.');
  const rd = (await check(await req('GET', '/api/search?q=' + encodeURIComponent(q)))).body.getReader(), dec = new TextDecoder();
  for (let c; !(c = await rd.read()).done;) ui.errText.textContent += dec.decode(c.value, { stream: true });
}

// clickAddress opens the "path:line" (or bare path) at the start of the
// clicked line of +Errors, as Acme does with addresses.
async function clickAddress() {
  const t = ui.errText.textContent, i = getSelection().anchorOffset, e = t.indexOf('\n', i);
  const m = /^("(?:[^"\\]|\\.)*"|[^\s:]+)(?::(\d+))?/.exec(t.slice(t.lastIndexOf('\n', i - 1) + 1, e < 0 ? t.length : e));
  if (!m || m[1] === '%' || m[1] === '--') return;
  const base = ui.errors.dataset.base || '.';
  await open(base === '.' ? unquote(m[1]) : join(base, unquote(m[1])), 0);
  if (!m[2]) return;
  const at = ui.text.value.split('\n').slice(0, m[2] - 1).join('\n').length + (m[2] > 1 ? 1 : 0);
  ui.text.setSelectionRange(at, at);
  ui.text.scrollTop = (m[2] - 4) * (parseFloat(getComputedStyle(ui.text).lineHeight) || 19.5);
}

// tagWord is the tag's selection, or the word under the caret.
function tagWord() {
  const t = ui.tag, v = t.value;
  if (t.selectionStart !== t.selectionEnd) return v.slice(t.selectionStart, t.selectionEnd);
  let s = t.selectionStart, e = s;
  while (s > 0 && !/\s/.test(v[s - 1])) s--;
  while (e < v.length && !/\s/.test(v[e])) e++;
  return v.slice(s, e);
}

// onCtl does what a command asked of the open pages.
function onCtl(e) {
  const d = unquote(e.data), i = d.indexOf(' ');
  const verb = i < 0 ? d : d.slice(0, i), arg = i < 0 ? '' : d.slice(i + 1);
  if (verb === 'open') return open(arg, 0);
  if (verb === 'preview') return showPreview(arg, true);
  if (verb === 'put') return save();
  if (verb === 'get' && st.path) return isDirty() ? say('Get: unsaved changes here; save or use reload', true) : reopen();
  if (verb === 'pane') document.getElementById('netpane').open = true;
}

async function startPreview() {
  const info = await (await check(await req('GET', '/api/info'))).text();
  pv.origin = (/^preview (\S+)$/m.exec(info) || [])[1] || '';
  pv.sid = [...crypto.getRandomValues(new Uint8Array(8))].map((b) => b.toString(16).padStart(2, '0')).join('');
  const es = new EventSource('/events');
  es.addEventListener('fs', (e) => onFS(e).catch((err) => say(err.message, true)));
  es.addEventListener('reload', (e) => { if (e.data === pv.sid) reloadPreview(); });
  es.addEventListener('ctl', (e) => Promise.resolve(onCtl(e)).catch((err) => say(err.message, true)));
  ui.pv.addEventListener('load', syncScroll);
  addEventListener('message', (e) => { // console.* from the previewed page, shown as text only
    const c = e.origin === pv.origin && e.source === ui.pv.contentWindow && e.data && e.data.sumiConsole;
    if (c) { ui.errText.textContent += 'console.' + c.level + ': ' + c.text + '\n'; ui.errors.hidden = false; }
  });
  $('#pv-console').addEventListener('change', (e) => { pv.console = e.target.checked; reloadPreview(); });
  ui.pvReload.addEventListener('click', reloadPreview);
}

// ---- start

async function init() {
  for (const id of ['tree', 'text', 'gutter', 'msg', 'file', 'notice', 'conflict', 'diff', 'ask', 'tools']) ui[id] = document.getElementById(id);
  ui.diffText = $('#diff pre');
  ui.askLabel = $('#ask label');
  ui.askInput = $('#ask input');
  ui.askCancel = $('#ask .cancel');
  for (const [k, id] of [['pv', 'pv'], ['pvPath', 'pv-path'], ['pvOpen', 'pv-open'], ['pvReload', 'pv-reload'], ['tag', 'tag'], ['errors', 'errors']]) ui[k] = document.getElementById(id);
  ui.errText = $('#errors pre');
  const tagRun = () => runTag(tagWord()).catch((err) => say(err.message, true));
  ui.tag.addEventListener('dblclick', () => setTimeout(tagRun));
  ui.tag.addEventListener('keydown', (e) => { if (e.key === 'Enter') { e.preventDefault(); tagRun(); } });
  ui.errors.addEventListener('click', (e) => {
    if (e.target.dataset.act === 'close-errors') ui.errors.hidden = true;
    else if (e.target === ui.errText) clickAddress().catch((err) => say(err.message, true));
  });

  ui.tree.addEventListener('click', treeClick);
  ui.tools.addEventListener('click', action);
  ui.conflict.addEventListener('click', conflictAction);
  ui.diff.addEventListener('click', conflictAction);
  ui.text.addEventListener('input', edited);
  ui.text.addEventListener('scroll', () => { ui.gutter.scrollTop = ui.text.scrollTop; syncScroll(); });
  ui.text.addEventListener('keydown', onKey);
  document.addEventListener('keydown', (e) => {
    const k = (e.ctrlKey || e.metaKey) && e.key.toLowerCase();
    if (k === 's' && !e.shiftKey) { e.preventDefault(); save().catch((err) => say(err.message, true)); }
    if (k === 'f' && e.shiftKey) { e.preventDefault(); search().catch((err) => say(err.message, true)); }
  });
  window.addEventListener('beforeunload', (e) => { if (isDirty()) e.preventDefault(); });

  gutter();
  title();
  try {
    await startPreview();
    await fill(ui.tree, '.');
    const want = decodeURIComponent(location.hash.slice(1));
    if (want) await open(want, 0);
    else say('ready');
  } catch (err) {
    say(err.message, true);
  }
}

if (typeof document !== 'undefined') document.addEventListener('DOMContentLoaded', init);
if (typeof module !== 'undefined') module.exports = { lineDiff, indentLines, sortEntries, join, dirOf, unquote, previewURL, pv };
