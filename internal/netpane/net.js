// net.js — the Network pane's page: link presets, tunnel start and stop,
// and the live meters, which arrive over SSE as "net" events.
'use strict';
const $ = (s) => document.querySelector(s);

// rate is Mbit/s between two meter readings (bytes at ms).
const rate = (b0, t0, b1, t1) => (t1 > t0 ? ((b1 - b0) * 8) / ((t1 - t0) * 1000) : 0);
// The hub Go-quotes data holding spaces; Go's quoting of printable ASCII is JSON's.
const unquote = (s) => (s[0] === '"' ? JSON.parse(s) : s);
const fmt = (mbit) => (mbit >= 10 ? mbit.toFixed(0) : mbit.toFixed(2)) + ' Mbit/s';

// A preset fills its form's rate and latency; editing either goes back to custom.
function presets(form) {
  const sel = form.querySelector('.profile');
  const match = () => [...sel.options].find((o) => o.dataset.mbit === form.mbit.value && o.dataset.latency === form.latency.value);
  sel.value = (match() || sel.options[sel.options.length - 1]).value;
  sel.addEventListener('change', () => {
    const o = sel.selectedOptions[0];
    if (o.dataset.mbit) [form.mbit.value, form.latency.value] = [o.dataset.mbit, o.dataset.latency];
  });
  for (const f of [form.mbit, form.latency]) f.addEventListener('input', () => { const m = match(); sel.value = m ? m.value : ''; });
}

function post(path, fields) {
  return fetch(path, { method: 'POST', headers: { 'X-Sumi': '1' }, body: new URLSearchParams(fields) }); // guard.Wrap wants X-Sumi
}

async function start(e) {
  e.preventDefault();
  const r = await post('/net/tunnel', new FormData(e.target));
  if (r.ok) return location.reload();
  $('#tun-msg').textContent = (await r.text()).trim();
  $('#tun-msg').hidden = false;
}

async function stop(e) {
  const id = e.target.dataset.stop;
  if (!id) return;
  const r = await post('/net/tunnel/stop', { id });
  if (r.ok || r.status === 404) location.reload();
}

// Live meters: per tunnel, the last reading and an up and a down series.
const last = {}, series = {}, MAX_POINTS = 600;
function onMeter(data) {
  const [id, ms, up, down] = unquote(data).split(' ').map(Number), row = document.querySelector(`tr[data-id="${id}"]`);
  if (!row) return;
  const p = last[id] || { ms: 0, up: 0, down: 0 };
  const u = rate(p.up, p.ms, up, ms), d = rate(p.down, p.ms, down, ms);
  last[id] = { ms, up, down };
  row.querySelector('.up').textContent = fmt(u);
  row.querySelector('.down').textContent = fmt(d);
  const el = document.getElementById('live'), chart = el && window.echarts && echarts.getInstanceByDom(el);
  if (!chart) return;
  for (const [dir, v] of [['down', d], ['up', u]]) {
    const s = (series[id + dir] ||= { name: `#${id} ${dir}`, type: 'line', step: 'end', showSymbol: false, data: [] });
    s.data.push([ms / 1000, v]);
    if (s.data.length > MAX_POINTS) s.data.shift();
  }
  chart.setOption({ legend: { show: true, bottom: 0 }, series: Object.values(series) });
}

if (typeof document !== 'undefined' && document.body) {
  for (const f of document.querySelectorAll('form.link')) presets(f);
  $('#tun').addEventListener('submit', (e) => start(e).catch((err) => { $('#tun-msg').textContent = err.message; $('#tun-msg').hidden = false; }));
  document.addEventListener('click', (e) => stop(e).catch(() => {}));
  if ($('#tunnels')) new EventSource('/events').addEventListener('net', (e) => onMeter(e.data));
}
if (typeof module !== 'undefined') module.exports = { rate, fmt, unquote };
