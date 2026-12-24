'use strict';

const $ = (sel, el = document) => el.querySelector(sel);
const esc = (s) => String(s ?? '').replace(/[&<>"']/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;' }[c]));

// ATAK team colors.
const TEAM_COLORS = {
  White: '#ffffff', Yellow: '#ffff00', Orange: '#ff7700', Magenta: '#ff00ff', Red: '#ff0000', Maroon: '#7f0000',
  Purple: '#7f007f', 'Dark Blue': '#00007f', Blue: '#0000ff', Cyan: '#00ffff', Teal: '#007f7f', Green: '#00ff00',
  'Dark Green': '#007f00', Brown: '#a0714f',
};

let status = null;
let pollTimer = null;
let map = null;
const markers = new Map();
let fittedOnce = false;

// ---------- API ----------

// A read-only administrator (or a read-only API key) can look but not
// change anything: the console says so before asking the server.
let readOnly = false;
const READ_ONLY_OK = ['api/network/ping', 'api/retention/preview'];

async function api(method, path, body) {
  if (readOnly && method !== 'GET' && method !== 'HEAD' && !READ_ONLY_OK.includes(path) && !path.startsWith('api/me/2fa')) {
    throw new Error(t('You are a read-only administrator: you can look but not change anything.'));
  }
  const opts = { method, headers: { 'X-EdgeTAK': '1' } };
  if (body instanceof FormData) {
    opts.body = body;
  } else if (body !== undefined) {
    opts.headers['Content-Type'] = 'application/json';
    opts.body = JSON.stringify(body);
  }
  const r = await fetch(path, opts);
  if (r.status === 401) {
    showLogin();
    throw new Error('Please sign in');
  }
  if (!r.ok) {
    let msg = r.statusText;
    try { msg = (await r.json()).error || msg; } catch { /* not JSON */ }
    throw new Error(msg);
  }
  if (r.status === 204) return null;
  const ct = r.headers.get('content-type') || '';
  if (ct.includes('json')) return r.json();
  return r;
}

async function download(method, path, body, fallbackName) {
  const r = await api(method, path, body);
  const blob = await r.blob();
  const cd = r.headers.get('content-disposition') || '';
  const m = cd.match(/filename="?([^";]+)"?/);
  const a = document.createElement('a');
  a.href = URL.createObjectURL(blob);
  a.download = m ? m[1] : fallbackName;
  document.body.appendChild(a);
  a.click();
  a.remove();
  setTimeout(() => URL.revokeObjectURL(a.href), 5000);
}

function toast(msg, isError = false) {
  const t = $('#toast');
  t.textContent = msg;
  t.className = 'toast' + (isError ? ' err' : '');
  t.hidden = false;
  clearTimeout(toast.timer);
  toast.timer = setTimeout(() => { t.hidden = true; }, isError ? 6000 : 3000);
}

const guard = (fn) => async (...args) => {
  try { await fn(...args); } catch (e) { toast(e.message, true); }
};

// ---------- formatting ----------

function ago(iso) {
  const s = Math.max(0, (Date.now() - new Date(iso).getTime()) / 1000);
  if (s < 60) return `${Math.floor(s)}s ago`;
  if (s < 3600) return `${Math.floor(s / 60)}m ago`;
  if (s < 86400) return `${Math.floor(s / 3600)}h ago`;
  return `${Math.floor(s / 86400)}d ago`;
}
const date = (iso) => new Date(iso).toLocaleString();
function bytes(n) {
  if (n < 1024) return `${n} B`;
  if (n < 1048576) return `${(n / 1024).toFixed(1)} KB`;
  return `${(n / 1048576).toFixed(1)} MB`;
}
function duration(sec) {
  const d = Math.floor(sec / 86400), h = Math.floor((sec % 86400) / 3600), m = Math.floor((sec % 3600) / 60);
  return d ? `${d}d ${h}h` : h ? `${h}h ${m}m` : `${m}m`;
}
const groupPills = (gs) => (gs && gs.length ? gs : ['__ANON__']).map((g) => `<span class="pill" data-no-i18n>${esc(g)}</span>`).join('');
const emptyRow = (cols, text) => `<tr class="empty"><td colspan="${cols}">${esc(text)}</td></tr>`;

// ---------- auth ----------

// Signing in happens on the shared page at /, which brings admins back here.
function showLogin() {
  clearInterval(pollTimer);
  clearInterval(mapTimer);
  location.replace('/?next=' + encodeURIComponent('/admin/' + location.hash));
}

async function start() {
  try {
    const me = await api('GET', 'api/me');
    $('#me').textContent = me.username;
    readOnly = !!me.read_only;
    document.body.classList.toggle('read-only', readOnly);
    $('#read-only-pill').hidden = !readOnly;
  } catch {
    return;
  }
  $('#shell').hidden = false;
  await refreshStatus();
  selectTab(location.hash.slice(1) || 'dashboard');
  // The map is open by default beside the tabs; on phones it opens on demand.
  setMapVisible(!isNarrow() && prefs.get('map.open', true), false);
  watchEmergencies();
}

// On phones the account buttons fold into the ☰ menu.
$('#who-menu').addEventListener('click', (e) => {
  e.stopPropagation();
  const open = $('#who').classList.toggle('open');
  $('#who-menu').setAttribute('aria-expanded', String(open));
});
document.addEventListener('click', (e) => {
  if (!e.target.closest('#who-items')) {
    $('#who').classList.remove('open');
    $('#who-menu').setAttribute('aria-expanded', 'false');
  }
});

$('#logout').addEventListener('click', async () => {
  await fetch('api/logout', { method: 'POST', headers: { 'X-EdgeTAK': '1' } });
  location.replace('/');
});

// ---------- tabs ----------

const loaders = {
  dashboard: loadDashboard,
  health: loadHealth,
  network: loadNetwork,
  medevac: loadMedevac,
  users: () => Promise.all([loadUsers(), loadLDAP()]),
  events: loadEvents,
  groups: () => Promise.all([loadGroups(), loadProfiles()]),
  signups: loadSignups,
  certs: loadCerts,
  packages: loadPackages,
  plugins: () => Promise.all([loadApps(), loadTakGov()]),
  maps: () => Promise.all([loadDrawings(), loadOfflineMaps()]),
  share: loadShare,
  elevation: loadElevation,
  overlays: loadOverlays,
  missions: loadMissions,
  reports: loadReports,
  video: loadVideo,
  terratak: loadTerraTAK,
  send: loadSend,
  connect: loadConnect,
  help: loadHelp,
  chat: loadChat,
  cot: loadCoT,
  xmpp: loadXMPP,
  mumble: loadMumble,
  meshrelay: loadMeshRelay,
  federation: loadFederation,
  simulator: loadSim,
  webhooks: loadWebhooks,
  apikeys: loadAPIKeys,
  ai: loadAI,
  extensions: loadExtensions,
  audit: () => loadAudit(),
  serverlog: () => { slogLast = ''; return loadServerLog(); },
  settings: () => Promise.all([loadLogo(), loadPlainTCP(), loadUDPInput(), loadLetsEncrypt(), loadMesh(), loadMeshtastic(), loadZeroTier(), loadFRP(), loadFeeds(), loadRetention(), loadEmergencyCard(), loadLostContact(), loadGeofences(), loadLoginGuard(), loadBackups()]),
};

let currentTab = '';
let helpFrom = ''; // the page Help was opened from

// Navigation: sections in the top bar, and the pages of the current section
// in a second row. Each section reopens the page last used in it.
const lastPageIn = {};

// The bars scroll when the window is narrow; keep the selected button in
// view, also when a bar narrows (the Install app button appears).
function showActiveTab() {
  for (const t of [$('#sections'), $('#tabs')]) {
    const b = t.querySelector('button.active');
    if (!b) continue;
    const bar = t.getBoundingClientRect(), r = b.getBoundingClientRect();
    if (r.left < bar.left) t.scrollLeft -= bar.left - r.left;
    else if (r.right > bar.right) t.scrollLeft += r.right - bar.right;
  }
}
new ResizeObserver(showActiveTab).observe($('#tabs'));

// A section shows a dot when one of its other pages has news (an update,
// certificates needing attention).
function markSections() {
  for (const s of $('#sections').children) {
    const pages = [...$('#tabs').querySelectorAll(`[data-section="${s.dataset.section}"]`)];
    s.classList.toggle('has-update', !s.classList.contains('active') && pages.some((p) => p.classList.contains('has-update') || p.querySelector('.tab-badge')));
  }
}

// The Settings page is long: a row of links to its cards, rebuilt each time
// so cards hidden on this server are left out.
function settingsToc() {
  const tab = $('#tab-settings');
  let nav = tab.querySelector(':scope > .page-toc');
  if (!nav) {
    nav = document.createElement('nav');
    nav.className = 'page-toc';
    nav.setAttribute('aria-label', 'Settings');
    tab.prepend(nav);
    nav.addEventListener('click', (e) => {
      const a = e.target.closest('a[data-card]');
      if (!a) return;
      e.preventDefault();
      document.getElementById(a.dataset.card)?.scrollIntoView({ behavior: 'smooth', block: 'start' });
    });
  }
  nav.innerHTML = [...tab.querySelectorAll(':scope > div.card[id]')]
    .filter((c) => !c.hidden && c.querySelector('.card-head h2'))
    .map((c) => `<a href="#" data-card="${esc(c.id)}">${esc(c.querySelector('.card-head h2').textContent)}</a>`).join('');
}

function selectTab(name) {
  if (!loaders[name]) name = 'dashboard';
  if (name === 'help' && currentTab !== 'help') helpFrom = currentTab; // Help opens at that page's topic
  currentTab = name;
  history.replaceState(null, '', '#' + name);
  const section = $(`#tabs [data-tab="${name}"]`).dataset.section;
  lastPageIn[section] = name;
  for (const b of $('#tabs').children) {
    b.classList.toggle('active', b.dataset.tab === name);
    b.hidden = b.dataset.section !== section;
  }
  for (const b of $('#sections').children) b.classList.toggle('active', b.dataset.section === section);
  markSections();
  showActiveTab();
  for (const s of document.querySelectorAll('.tab')) s.hidden = s.id !== 'tab-' + name;
  if (name === 'settings') settingsToc();
  clearInterval(pollTimer);
  guard(loaders[name])();
  if (name === 'dashboard') {
    loadSelfUpdate().catch(() => {});
    loadPluginUpdates().catch(() => {});
    pollTimer = setInterval(guard(loadDashboard), 3000);
  } else if (name === 'health') {
    pollTimer = setInterval(() => loadHealth().catch(() => {}), 10000);
  } else if (name === 'video') {
    pollTimer = setInterval(() => loadVideo().catch(() => {}), 5000); // live streams come and go
  } else if (name === 'send') {
    pollTimer = setInterval(guard(loadSendLive), 5000); // Inbox updates
  } else if (name === 'chat') {
    pollTimer = setInterval(() => loadChat().catch(() => {}), 5000); // new messages
  } else if (name === 'serverlog') {
    pollTimer = setInterval(() => { if ($('#slog-follow').checked) loadServerLog().catch(() => {}); }, 5000);
  } else if (name === 'network') {
    pollTimer = setInterval(() => loadNetwork().catch(() => {}), 5000);
  } else if (name === 'medevac') {
    pollTimer = setInterval(() => loadMedevac().catch(() => {}), 5000);
  } else if (name === 'xmpp') {
    pollTimer = setInterval(() => api('GET', 'api/xmpp').then(renderXMPP).catch(() => {}), 5000); // who is online
  } else if (name === 'mumble') {
    pollTimer = setInterval(() => api('GET', 'api/mumble').then(renderMumble).catch(() => {}), 5000); // who is connected
  } else if (name === 'meshrelay') {
    pollTimer = setInterval(() => api('GET', 'api/meshrelay').then(renderMeshRelay).catch(() => {}), 3000); // download, start, link
  } else if (name === 'simulator') {
    pollTimer = setInterval(() => loadSim().catch(() => {}), 2000);
  } else if (name === 'connect') {
    pollTimer = setInterval(() => api('GET', 'api/enroll-codes').then(renderQRCodes).catch(() => {}), 5000); // codes being scanned
  } else if (name === 'federation') {
    pollTimer = setInterval(() => { if (!$('#fed-dialog').open) loadFederation().catch(() => {}); }, 3000); // live connection state
  }
}
$('#tabs').addEventListener('click', (e) => {
  const b = e.target.closest('button[data-tab]');
  if (!b) return;
  if (isNarrow() && mapVisible()) setMapVisible(false); // the map covers the tabs on phones
  selectTab(b.dataset.tab);
});
$('#sections').addEventListener('click', (e) => {
  const b = e.target.closest('button[data-section]');
  if (!b) return;
  if (isNarrow() && mapVisible()) setMapVisible(false);
  const first = $(`#tabs [data-section="${b.dataset.section}"]`).dataset.tab;
  selectTab(lastPageIn[b.dataset.section] || first);
});

// ---------- dashboard ----------

// A client has a position once it reported SA with a GPS fix (ATAK sends 0,0 without one).
const hasPos = (c) => Number.isFinite(c.lat) && Number.isFinite(c.lon) && !(c.lat === 0 && c.lon === 0);

async function refreshStatus() {
  status = await api('GET', 'api/status');
  $('#server-name').textContent = status.server_name;
  $('#server-version').textContent = status.version;
  showLogo(status.logo);
  document.title = `${status.server_name} Console`;
}

function publicCertText(pc) {
  if (!pc || pc.mode === 'off') return 'off (enrollment uses the EdgeTAK CA)';
  const where = `${(pc.domains || []).join(', ')} on ${(pc.listeners || []).join(', ')}`;
  if (pc.status === 'pending') return `${pc.mode}: pending for ${where}`;
  return `${pc.mode}${pc.staging ? ' (staging)' : ''}: ${pc.issuer}, expires ${new Date(pc.not_after).toLocaleDateString()} (${where})`;
}

async function loadDashboard() {
  const [st, clients] = await Promise.all([api('GET', 'api/status'), api('GET', 'api/clients')]);
  status = st;
  const tiles = [
    ['Connected', clients.length],
    ['With position', clients.filter(hasPos).length],
    ['Users', st.users],
    ['Data packages', st.packages],
    ['Missions', st.missions],
    ['Uptime', duration(st.uptime_seconds)],
    ['Memory', `${st.memory_mb} MB`],
  ];
  $('#stats').innerHTML = tiles.map(([k, v]) => `<div class="stat"><div class="v">${esc(v)}</div><div class="k">${esc(k)}</div></div>`).join('');
  if (Date.now() - certCheckedAt > 60000) dashCertIssues().catch(() => {}); // the dashboard polls every 3 s; certificates change slowly

  const l = st.listeners;
  const info = [
    ['Version', st.version],
    ['Public host', st.public_host],
    ['CoT TCP', l.tcp || 'off'],
    ['CoT TLS', l.tls || 'disabled'],
    ['HTTPS API', l.https || 'disabled'],
    ['Enrollment', l.enroll || 'disabled'],
    ['HTTP API', l.http || 'disabled'],
    ['CA', st.ca_subject],
    ['CA expires', new Date(st.ca_expires).toLocaleDateString()],
    ['Public certificate', publicCertText(st.public_cert)],
  ];
  $('#server-info').innerHTML = info.map(([k, v]) => `<dt>${esc(k)}</dt><dd>${esc(v)}</dd>`).join('');

  const rows = clients.map((c) => {
    const color = TEAM_COLORS[c.team] || '#888';
    const team = c.team ? `<span class="team-dot" style="background:${color}"></span>${esc(c.team)}${c.role ? ' · ' + esc(c.role) : ''}` : '—';
    const pos = hasPos(c) ? `<span class="mono">${c.lat.toFixed(5)}, ${c.lon.toFixed(5)}</span>` : '—';
    const batt = c.battery != null ? `<span class="pill ${c.battery < 20 ? 'bad' : c.battery < 50 ? 'warn' : 'ok'}">${c.battery}%</span>` : '—';
    const transport = `<span class="pill ${c.transport === 'tls' ? 'ok' : 'warn'}">${esc(c.transport.toUpperCase())}</span>`;
    return `<tr${emergencyUIDs.has(c.uid) ? ' class="emergency-row" title="Emergency alert active"' : ''}>
      <td><strong${hasPos(c) ? ` class="callsign-link" data-focus="${esc(c.uid || String(c.id))}" title="Show on the map"` : ''}>${esc(c.callsign || '(no SA yet)')}</strong><div class="muted mono">${esc(c.uid)}</div></td>
      <td>${esc(c.username || 'anonymous')}</td>
      <td>${team}</td>
      <td>${transport}</td>
      <td><span class="pill ${c.format === 'protobuf' ? 'ok' : ''}" title="${c.format === 'protobuf' ? 'TAK protocol v1 (negotiated)' : 'CoT XML (no protocol upgrade)'}">${esc(c.format)}</span></td>
      <td class="mono">${esc(c.remote)}</td>
      <td>${pos}</td>
      <td>${batt}</td>
      <td>${esc([c.platform, c.device].filter(Boolean).join(' · ') || '—')}</td>
      <td class="mono">${c.in} / ${c.out}${c.dropped ? ` <span class="pill bad" title="dropped">${c.dropped}</span>` : ''}</td>
      <td title="${esc(date(c.connected_at))}">${ago(c.connected_at)}</td>
      <td class="actions"><button class="small danger" data-kick="${c.id}">Disconnect</button></td>
    </tr>`;
  });
  $('#clients-table tbody').innerHTML = rows.join('') || emptyRow(12, 'No clients connected');
  $('#clients-updated').textContent = 'updated ' + new Date().toLocaleTimeString();
  updateMap(clients);
}

// ---------- health ----------

let healthMinutes = null; // read from prefs on first load (prefs is defined further down)

function fmtSize(n) {
  if (n == null || n < 0) return '—';
  const u = ['B', 'KB', 'MB', 'GB', 'TB'];
  let i = 0;
  while (n >= 1024 && i < u.length - 1) { n /= 1024; i++; }
  return `${n >= 100 || i === 0 ? Math.round(n) : n.toFixed(1)} ${u[i]}`;
}
function fmtBits(bytesPerSec) {
  if (bytesPerSec == null || bytesPerSec < 0) return '—';
  let v = bytesPerSec * 8;
  const u = ['bit/s', 'kbit/s', 'Mbit/s', 'Gbit/s'];
  let i = 0;
  while (v >= 1000 && i < u.length - 1) { v /= 1000; i++; }
  return `${v >= 100 || i === 0 ? Math.round(v) : v.toFixed(1)} ${u[i]}`;
}
// Whole numbers stay whole; small fractions keep one decimal.
const fmtNum = (v) => (Number.isInteger(v) ? String(v) : v < 10 ? v.toFixed(1) : String(Math.round(v)));
const fmtPct = (v) => (v == null || v < 0 ? '—' : `${fmtNum(v)}%`);
const fmtRate = (v) => (v == null ? '—' : `${fmtNum(v)}/s`);
const fmtTime = (ms) => new Date(ms).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' });
const known = (v) => (v == null || v < 0 ? null : v);

function niceMax(v) {
  if (!(v > 0)) return 1;
  const e = 10 ** Math.floor(Math.log10(v));
  for (const m of [1, 2, 2.5, 5, 10]) if (m * e >= v) return m * e;
  return 10 * e;
}

const svgNS = 'http://www.w3.org/2000/svg';
function svgEl(tag, attrs, parent) {
  const el = document.createElementNS(svgNS, tag);
  for (const [k, v] of Object.entries(attrs)) el.setAttribute(k, v);
  if (parent) parent.appendChild(el);
  return el;
}

// sparkline: a muted trend line with the latest value marked.
function sparkline(values, { w = 120, h = 28 } = {}) {
  const pts = values.map((v, i) => [i, v]).filter(([, v]) => v != null);
  const svg = svgEl('svg', { viewBox: `0 0 ${w} ${h}`, class: 'spark', 'aria-hidden': 'true', preserveAspectRatio: 'none' });
  if (pts.length < 2) return svg;
  const max = Math.max(...pts.map(([, v]) => v)), min = Math.min(...pts.map(([, v]) => v));
  const span = max - min || 1;
  const x = (i) => (i / (values.length - 1)) * (w - 6) + 3;
  const y = (v) => h - 4 - ((v - min) / span) * (h - 8);
  svgEl('polyline', { points: pts.map(([i, v]) => `${x(i)},${y(v)}`).join(' '), fill: 'none', stroke: 'var(--muted)', 'stroke-width': 1.5,
    'stroke-linejoin': 'round', 'stroke-linecap': 'round', 'vector-effect': 'non-scaling-stroke' }, svg);
  const [li, lv] = pts[pts.length - 1];
  svgEl('circle', { cx: x(li), cy: y(lv), r: 3, fill: 'var(--series-1)' }, svg);
  return svg;
}

// lineChart draws series over time with one y axis, a crosshair and tooltip.
function lineChart(box, { times, series, max, fmt }) {
  box.innerHTML = '';
  const have = series.some((s) => s.values.some((v) => v != null));
  if (!have || times.length < 2) {
    box.innerHTML = '<div class="empty">No data yet</div>';
    return;
  }
  const W = Math.max(280, box.clientWidth || 560), H = 170, L = 52, R = 12, T = 10, B = 22;
  const allMax = Math.max(...series.flatMap((s) => s.values.filter((v) => v != null)));
  const yMax = max ?? niceMax(allMax * 1.1);
  const t0 = times[0], t1 = times[times.length - 1];
  const x = (t) => L + ((t - t0) / (t1 - t0 || 1)) * (W - L - R);
  const y = (v) => T + (1 - Math.min(v, yMax) / yMax) * (H - T - B);
  const svg = svgEl('svg', { viewBox: `0 0 ${W} ${H}`, role: 'img' });
  const grid = svgEl('g', { class: 'grid' }, svg);
  const axis = svgEl('g', { class: 'axis' }, svg);
  for (const f of [0, 0.5, 1]) { // recessive: baseline, middle, top
    const gy = y(yMax * f);
    svgEl('line', { x1: L, x2: W - R, y1: gy, y2: gy }, grid);
    svgEl('text', { x: L - 6, y: gy + 4, 'text-anchor': 'end' }, axis).textContent = fmt(yMax * f);
  }
  for (const [f, anchor] of [[0, 'start'], [0.5, 'middle'], [1, 'end']]) {
    const t = t0 + (t1 - t0) * f;
    svgEl('text', { x: x(t), y: H - 6, 'text-anchor': anchor }, axis).textContent = fmtTime(t);
  }
  for (const s of series) {
    let d = '', open = false, area = '', last = null;
    s.values.forEach((v, i) => {
      if (v == null) { open = false; return; }
      d += `${open ? 'L' : 'M'}${x(times[i]).toFixed(1)},${y(v).toFixed(1)}`;
      open = true;
      last = i;
    });
    if (series.length === 1) { // a single series gets a light wash under its line
      const idx = s.values.map((v, i) => (v == null ? null : i)).filter((i) => i != null);
      area = `M${x(times[idx[0]])},${y(0)}` + idx.map((i) => `L${x(times[i])},${y(s.values[i])}`).join('') + `L${x(times[idx[idx.length - 1]])},${y(0)}Z`;
      svgEl('path', { d: area, fill: s.color, opacity: 0.1 }, svg);
    }
    svgEl('path', { d, fill: 'none', stroke: s.color, 'stroke-width': 2, 'stroke-linejoin': 'round', 'stroke-linecap': 'round' }, svg);
    if (last != null) svgEl('circle', { cx: x(times[last]), cy: y(s.values[last]), r: 4, fill: s.color, stroke: 'var(--panel)', 'stroke-width': 2 }, svg);
  }
  // Hover / keyboard layer.
  const cross = svgEl('line', { class: 'crosshair', y1: T, y2: H - B, visibility: 'hidden' }, svg);
  const dots = series.map((s) => svgEl('circle', { r: 4, fill: s.color, stroke: 'var(--panel)', 'stroke-width': 2, visibility: 'hidden' }, svg));
  const hit = svgEl('rect', { x: L, y: T, width: W - L - R, height: H - T - B, fill: 'transparent', tabindex: 0, 'aria-label': 'Chart: use the arrow keys to read values' }, svg);
  box.appendChild(svg);
  const tip = document.createElement('div');
  tip.className = 'tip';
  tip.hidden = true;
  box.appendChild(tip);
  let cur = times.length - 1;
  const show = (i) => {
    cur = Math.max(0, Math.min(times.length - 1, i));
    const cx = x(times[cur]);
    cross.setAttribute('x1', cx); cross.setAttribute('x2', cx); cross.setAttribute('visibility', 'visible');
    tip.replaceChildren();
    const head = document.createElement('div');
    head.className = 't';
    head.textContent = new Date(times[cur]).toLocaleString([], { month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit', second: '2-digit' });
    tip.appendChild(head);
    series.forEach((s, k) => {
      const v = s.values[cur];
      if (v == null) { dots[k].setAttribute('visibility', 'hidden'); } else {
        dots[k].setAttribute('cx', cx); dots[k].setAttribute('cy', y(v)); dots[k].setAttribute('visibility', 'visible');
      }
      const row = document.createElement('div');
      row.className = 'row';
      row.style.setProperty('--key', s.color);
      const strong = document.createElement('strong');
      strong.textContent = v == null ? '—' : fmt(v);
      row.append(strong, document.createTextNode(series.length > 1 ? ` ${s.name}` : ''));
      tip.appendChild(row);
    });
    tip.hidden = false;
    const px = (cx / W) * box.clientWidth;
    tip.style.left = `${Math.min(Math.max(px + 12, 0), box.clientWidth - tip.offsetWidth)}px`;
    tip.style.top = '4px';
    if (px + 12 + tip.offsetWidth > box.clientWidth) tip.style.left = `${Math.max(0, px - tip.offsetWidth - 12)}px`;
  };
  const hide = () => { tip.hidden = true; cross.setAttribute('visibility', 'hidden'); dots.forEach((d) => d.setAttribute('visibility', 'hidden')); };
  hit.addEventListener('pointermove', (e) => {
    const r = svg.getBoundingClientRect();
    const t = t0 + (((e.clientX - r.left) / r.width) * W - L) / (W - L - R) * (t1 - t0);
    let best = 0;
    for (let i = 1; i < times.length; i++) if (Math.abs(times[i] - t) < Math.abs(times[best] - t)) best = i;
    show(best);
  });
  hit.addEventListener('pointerleave', hide);
  hit.addEventListener('focus', () => show(cur));
  hit.addEventListener('blur', hide);
  hit.addEventListener('keydown', (e) => {
    if (e.key === 'ArrowLeft') { show(cur - 1); e.preventDefault(); }
    if (e.key === 'ArrowRight') { show(cur + 1); e.preventDefault(); }
  });
}

function chartCard(title, legend) {
  const card = document.createElement('div');
  card.className = 'card chart-card';
  const h = document.createElement('h2');
  h.textContent = title;
  card.appendChild(h);
  if (legend.length > 1) {
    const lg = document.createElement('div');
    lg.className = 'legend';
    for (const [name, color] of legend) {
      const s = document.createElement('span');
      s.style.setProperty('--key', color);
      s.textContent = name;
      lg.appendChild(s);
    }
    card.appendChild(lg);
  }
  const box = document.createElement('div');
  box.className = 'chart';
  card.appendChild(box);
  return [card, box];
}

const STATUS = {
  critical: ['✖', 'Critical'], warning: ['▲', 'Warning'], info: ['●', 'Note'], ok: ['✓', 'OK'],
};
const statusBadge = (level) => `<span class="status-icon ${level}" aria-hidden="true">${STATUS[level][0]}</span> ${STATUS[level][1]}`;

async function loadHealth() {
  if (healthMinutes == null) {
    healthMinutes = Number(prefs.get('health.minutes', 60)) || 60;
    for (const o of document.querySelectorAll('.segmented button[data-minutes]')) o.classList.toggle('active', Number(o.dataset.minutes) === healthMinutes);
  }
  const [h, devices] = await Promise.all([api('GET', `api/health?minutes=${healthMinutes}`), api('GET', 'api/health/devices')]);
  const S = h.samples || []; // none yet just after a restart
  const last = h.latest || S[S.length - 1] || {};
  const times = S.map((s) => s.t);
  const col = (k) => S.map((s) => known(s[k]));
  $('#health-updated').textContent = `Updated ${new Date().toLocaleTimeString()} · samples every ${h.interval}s`;

  $('#health-issues').innerHTML = h.issues.map((i) => `<div class="issue ${i.level}">${statusBadge(i.level)} <span>${esc(i.text)}</span></div>`).join('');

  const memPct = last.mem_total ? (100 * last.mem_used) / last.mem_total : -1;
  const diskPct = last.disk_total ? (100 * last.disk_used) / last.disk_total : -1;
  const tiles = [
    ['CPU', fmtPct(last.cpu), `EdgeTAK ${fmtPct(last.proc_cpu)}${h.info.cpus ? ` · ${h.info.cpus} cores` : ''}`, col('cpu')],
    ['Memory', last.mem_total ? fmtPct(memPct) : fmtSize(last.proc_rss), last.mem_total ? `${fmtSize(last.mem_used)} of ${fmtSize(last.mem_total)} · EdgeTAK ${fmtSize(last.proc_rss)}` : 'EdgeTAK only', col('mem_used')],
    ['Disk', fmtPct(diskPct), last.disk_total ? `${fmtSize(last.disk_total - last.disk_used)} free` : '', null],
    ...(known(last.temp_c) != null ? [['Temperature', `${Math.round(last.temp_c)} °C`, '', col('temp_c')]] : []),
    ['Network in', fmtBits(last.net_rx), `Out ${fmtBits(last.net_tx)}`, col('net_rx')],
    ['Devices', String(last.clients ?? 0), `${fmtRate(last.cot_in)} messages in`, col('clients')],
  ];
  if (S.some((s) => s.video_in > 0 || s.video_out > 0)) tiles.push(['Video in', fmtBits(last.video_in), `Out ${fmtBits(last.video_out)}`, col('video_in')]);
  $('#health-tiles').replaceChildren(...tiles.map(([k, v, sub, spark]) => {
    const t = document.createElement('div');
    t.className = 'stat';
    t.innerHTML = `<div class="k">${esc(k)}</div><div class="v">${esc(v)}</div><div class="sub">${esc(sub)}</div>`;
    if (spark) t.appendChild(sparkline(spark));
    return t;
  }));

  const c1 = 'var(--series-1)', c2 = 'var(--series-2)';
  const charts = [
    ['CPU', [['System', c1, col('cpu')], ['EdgeTAK', c2, col('proc_cpu')]], 100, fmtPct],
    ['Memory used', [['System', c1, col('mem_used')], ['EdgeTAK', c2, col('proc_rss')]], last.mem_total || null, fmtSize],
    ['Network', [['In', c1, col('net_rx')], ['Out', c2, col('net_tx')]], null, fmtBits],
    ['Connected devices', [['Devices', c1, col('clients')]], null, fmtNum],
    ['CoT messages', [['In', c1, col('cot_in')], ['Out', c2, col('cot_out')]], null, fmtRate],
  ];
  if (S.some((s) => s.video_in > 0 || s.video_out > 0)) charts.push(['Video', [['In', c1, col('video_in')], ['Out', c2, col('video_out')]], null, fmtBits]);
  const grid = $('#health-charts');
  grid.replaceChildren();
  for (const [title, ser, max, fmt] of charts) {
    const shown = ser.filter(([, , v]) => v.some((x) => x != null));
    const [card, box] = chartCard(title, (shown.length ? shown : ser).map(([n, c]) => [n, c]));
    grid.appendChild(card);
    lineChart(box, { times, series: (shown.length ? shown : ser).map(([name, color, values]) => ({ name, color, values })), max, fmt });
  }

  // Table view of the same data (about 24 rows).
  const step = Math.max(1, Math.ceil(S.length / 24));
  const rows = S.filter((_, i) => i % step === 0 || i === S.length - 1).reverse();
  $('#health-table').innerHTML = '<thead><tr><th>Time</th><th>CPU</th><th>EdgeTAK CPU</th><th>Memory</th><th>Network in</th><th>Network out</th><th>Devices</th><th>CoT in</th><th>CoT out</th><th>Temp</th></tr></thead><tbody>' +
    rows.map((s) => `<tr><td>${esc(new Date(s.t).toLocaleTimeString())}</td><td>${fmtPct(s.cpu)}</td><td>${fmtPct(s.proc_cpu)}</td><td>${fmtSize(s.mem_used || s.proc_rss)}</td>` +
      `<td>${fmtBits(s.net_rx)}</td><td>${fmtBits(s.net_tx)}</td><td>${s.clients}</td><td>${fmtRate(s.cot_in)}</td><td>${fmtRate(s.cot_out)}</td>` +
      `<td>${known(s.temp_c) == null ? '—' : Math.round(s.temp_c) + ' °C'}</td></tr>`).join('') + '</tbody>';

  // Devices, worst first.
  const counts = { critical: 0, warning: 0, info: 0, ok: 0 };
  devices.forEach((d) => { counts[d.worst]++; });
  $('#device-summary').textContent = devices.length
    ? [['critical', 'critical'], ['warning', 'warning'], ['ok', 'OK']].filter(([k]) => counts[k] || k === 'ok').map(([k, l]) => `${counts[k] + (k === 'ok' ? counts.info : 0)} ${l}`).join(' · ')
    : '';
  $('#device-health-table tbody').innerHTML = devices.map((d) => {
    const batt = d.battery != null
      ? `<div class="batt"><strong>${d.battery}%</strong><span data-spark="${esc(d.uid)}"></span></div>${d.drain_per_hour > 0 ? `<div class="muted">−${d.drain_per_hour}%/h</div>` : ''}`
      : '<span class="muted">—</span>';
    const pos = d.lat != null && !(d.lat === 0 && d.lon === 0)
      ? `<span class="mono">${d.lat.toFixed(4)}, ${d.lon.toFixed(4)}</span>${d.geo_source ? `<div class="muted">${esc(d.geo_source)}</div>` : ''}` : '<span class="muted">none</span>';
    // Each cell's content sits in one block so it stacks in the phone card layout.
    const cell = (html, attrs = '') => `<td${attrs}><div>${html}</div></td>`;
    return `<tr>
      ${cell(statusBadge(d.worst))}
      ${cell(`<strong>${esc(d.callsign || '(no position yet)')}</strong><div class="muted">${esc(d.username || 'anonymous')}${d.team ? ' · ' + esc(d.team) : ''}</div>
        <div class="muted">${esc([d.platform, d.version, d.device, d.os && 'Android ' + d.os].filter(Boolean).join(' · '))}</div>`)}
      ${cell(batt)}
      ${cell(esc(d.last_seen_ago < 5 ? 'just now' : ago(d.last_seen)), ` title="${esc(date(d.last_seen))}"`)}
      ${cell(pos)}
      ${cell(`<span class="pill ${d.transport === 'tls' ? 'ok' : 'warn'}">${esc(d.transport.toUpperCase())}</span> ${esc(d.format)}<div class="muted mono">${esc(d.remote)}</div><div class="muted">connected ${esc(ago(d.connected_at))}</div>`)}
      ${cell(`<span class="mono">${d.in} / ${d.out}</span>${d.dropped ? `<div class="muted">${d.dropped} dropped</div>` : ''}`)}
      ${cell(d.issues.length ? `<ul>${d.issues.map((i) => `<li><span class="status-icon ${i.level}" aria-hidden="true">${STATUS[i.level][0]}</span> ${esc(i.text)}</li>`).join('')}</ul>` : '<span class="muted">None</span>')}
    </tr>`;
  }).join('') || emptyRow(8, 'No devices connected');
  for (const d of devices) {
    const slot = document.querySelector(`[data-spark="${CSS.escape(d.uid)}"]`);
    if (slot && d.battery_history?.length > 1) slot.appendChild(sparkline(d.battery_history.map((p) => p.pct), { w: 70, h: 20 }));
  }

  const i = h.info;
  $('#health-machine').textContent = `${i.model || i.hostname} · ${i.os}/${i.arch} · ${i.cpus} CPU cores` +
    (i.uptime ? ` · system up ${duration(i.uptime)}` : '') + ` · EdgeTAK ${h.version} up ${duration(h.edgetak_uptime)}`;
}

for (const b of document.querySelectorAll('.segmented button[data-minutes]')) {
  b.addEventListener('click', guard(async () => {
    healthMinutes = Number(b.dataset.minutes);
    prefs.set('health.minutes', healthMinutes);
    for (const o of document.querySelectorAll('.segmented button[data-minutes]')) o.classList.toggle('active', o === b);
    await loadHealth();
  }));
}

// ---------- data retention ----------

const RETENTION_RULES = [
  ['packages_days', 'packages', 'Data packages', 'by upload date; files a mission uses are kept', 'package'],
  ['missions_idle_days', 'missions', 'Missions', 'with no changes for this long', 'mission'],
  ['inbox_days', 'inbox', 'Inbox messages', 'sent to the server contact', 'message'],
  ['requests_days', 'requests', 'Pending sign-up requests', 'rejected when they have waited this long', 'request'],
  ['invites_days', 'invites', 'Old invites', 'used up, expired or revoked', 'invite'],
  ['certs_days', 'certs', 'Expired certificate records', 'after the certificate expired; valid ones are always kept', 'record'],
  ['chat_days', 'chat', 'Chat log', 'messages recorded on the Chat log tab', 'message'],
  ['audit_days', 'audit', 'Audit log', 'whole months older than this are removed', 'month'],
];
let retentionTimer = null;

function plural(n, word) { return `${n} ${word}${Number(n) === 1 ? '' : 's'}`; }

function renderRetentionEffects(pending) {
  for (const [key, kind, , , noun] of RETENTION_RULES) {
    const cell = $(`#retention-rows [data-effect="${key}"]`);
    const days = Number($(`#retention-form [name="${key}"]`).value) || 0;
    const n = pending?.removed?.[kind];
    cell.innerHTML = days === 0 ? '<span class="muted">kept forever</span>'
      : n ? `<span class="status-icon warning" aria-hidden="true">▲</span> ${esc(plural(n, noun))} would be removed now` : '<span class="muted">nothing to remove now</span>';
  }
}

// ---------- backup and restore ----------

function renderBackups(r) {
  const f = $('#backup-form');
  f.auto.checked = r.settings.auto;
  f.keep.value = r.settings.keep;
  f.history.checked = r.settings.history;
  $('#backup-state').innerHTML = r.pending ? '<span class="pill warn">restore waiting for a restart</span>'
    : r.previous ? `<span class="muted">last restore ${esc(date(r.previous))}</span>` : '';
  $('#backup-list tbody').innerHTML = r.backups.map((b) => `<tr>
    <td class="mono">${esc(b.name)}</td><td>${bytes(b.size)}</td><td>${esc(date(b.created))}</td>
    <td class="actions"><a class="button small" href="api/backups/${encodeURIComponent(b.name)}">Download</a>
      <button class="small danger" data-restore-backup="${esc(b.name)}">Restore</button>
      <button class="small" data-del-backup="${esc(b.name)}">Delete</button></td></tr>`).join('')
    || emptyRow(4, r.settings.auto ? 'The first automatic backup is made within an hour' : 'No backups saved on this server');
}

async function loadBackups() {
  renderBackups(await api('GET', 'api/backup'));
}

$('#backup-download').addEventListener('click', () => {
  const q = new URLSearchParams({ history: $('#backup-history').checked ? '1' : '0', recordings: $('#backup-recordings').checked ? '1' : '0', maps: $('#backup-maps').checked ? '1' : '0' });
  location.href = `api/backup/download?${q}`;
});

$('#backup-form').addEventListener('submit', guard(async (e) => {
  e.preventDefault();
  const f = e.target;
  renderBackups(await api('PUT', 'api/backup/settings', { auto: f.auto.checked, keep: Number(f.keep.value) || 7, history: f.history.checked }));
  toast('Backup settings saved');
}));

$('#backup-now').addEventListener('click', guard(async () => {
  $('#backup-now').disabled = true;
  try {
    renderBackups(await api('POST', 'api/backups'));
    toast('Backup saved on the server');
  } finally {
    $('#backup-now').disabled = false;
  }
}));

// After a restore EdgeTAK restarts: wait for it, then reload the console
// (the restored server may have different admin accounts).
async function afterRestore(r) {
  const made = `the backup of ${r.manifest.server_name} from ${date(r.manifest.created)}`;
  if (!r.restarting) {
    $('#restore-state').textContent = `Restoring ${made} when EdgeTAK next starts. Restart EdgeTAK now.`;
    return;
  }
  $('#restore-state').textContent = `Restoring ${made}: EdgeTAK is restarting…`;
  await new Promise((res) => setTimeout(res, 4000));
  for (let i = 0; i < 90; i++) {
    try {
      const res = await fetch('/', { cache: 'no-store' });
      if (res.ok) { location.reload(); return; }
    } catch { /* still restarting */ }
    await new Promise((res) => setTimeout(res, 2000));
  }
  $('#restore-state').textContent = 'EdgeTAK has not come back yet. If it runs without a service manager, start it again.';
}

const confirmRestore = (what) => confirm(`Restore ${what}?

Everything on this server is replaced with the backup and EdgeTAK restarts. Connected devices reconnect by themselves.`);

$('#restore-form').addEventListener('submit', guard(async (e) => {
  e.preventDefault();
  const file = e.target.file.files[0];
  if (!file || !confirmRestore(file.name)) return;
  $('#restore-state').textContent = 'Uploading and checking the backup…';
  const res = await fetch('api/backup/restore', { method: 'POST', headers: { 'X-EdgeTAK': '1', 'Content-Type': 'application/gzip' }, body: file });
  const r = await res.json().catch(() => ({}));
  if (!res.ok) {
    $('#restore-state').textContent = '';
    throw new Error(r.error || `HTTP ${res.status}`);
  }
  await afterRestore(r);
}));

$('#backup-list').addEventListener('click', guard(async (e) => {
  const { restoreBackup, delBackup } = e.target.dataset;
  if (delBackup && confirm(`Delete ${delBackup}?`)) renderBackups(await api('DELETE', `api/backups/${encodeURIComponent(delBackup)}`));
  if (restoreBackup && confirmRestore(restoreBackup)) {
    $('#restore-state').textContent = 'Checking the backup…';
    await afterRestore(await api('POST', `api/backups/${encodeURIComponent(restoreBackup)}/restore`));
  }
}));

async function loadRetention() {
  const r = await api('GET', 'api/retention');
  const rows = $('#retention-rows');
  rows.innerHTML = '<div class="head">Data</div><div class="head">Keep (days)</div><div class="head">Effect</div>' +
    RETENTION_RULES.map(([key, , label, hint]) => `<div class="label"><strong>${esc(label)}</strong><span>${esc(hint)}</span></div>
      <input type="number" min="0" max="3650" step="1" name="${key}" value="${Number(r.settings[key]) || 0}" aria-label="${esc(label)}: days to keep">
      <div class="effect" data-effect="${key}"></div>`).join('') +
    `<div class="label"><strong>Position history</strong><span>set with the map's History button</span></div>
     <div>${esc(r.history.enabled ? plural(fmtNum(r.history.retention_hours / 24), 'day') : 'off')}</div>
     <div class="effect muted">${r.history.enabled ? `kept ${esc(r.history.retention_hours)} hours` : 'not recorded'}</div>` +
    (r.video ? `<div class="label"><strong>Video recordings</strong><span>set on the Video tab</span></div>
     <div>${esc(r.recording.mode === 'off' ? 'off' : r.recording.keep_days ? plural(r.recording.keep_days, 'day') : 'forever')}</div>
     <div class="effect muted">${r.recording.mode === 'off' ? 'not recorded' : 'deleted by the media server'}</div>` : '');
  renderRetentionEffects(r.pending);
  const last = r.last;
  $('#retention-last').textContent = last
    ? `Last run ${new Date(last.at).toLocaleString([], { month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit' })}: ` +
      (Object.values(last.removed).some((n) => n) ? Object.entries(last.removed).filter(([, n]) => n).map(([k, n]) => `${n} ${k}`).join(', ') + ' removed' : 'nothing removed')
    : '';
}

function retentionForm() {
  return Object.fromEntries(RETENTION_RULES.map(([key]) => [key, Number($(`#retention-form [name="${key}"]`).value) || 0]));
}

// Preview as the admin types: what these numbers would remove now.
$('#retention-form').addEventListener('input', () => {
  clearTimeout(retentionTimer);
  retentionTimer = setTimeout(guard(async () => {
    renderRetentionEffects(await api('POST', 'api/retention/preview', retentionForm()));
  }), 400);
});

$('#retention-form').addEventListener('submit', guard(async (e) => {
  e.preventDefault();
  const set = retentionForm();
  const preview = await api('POST', 'api/retention/preview', set);
  const total = Object.values(preview.removed).reduce((a, b) => a + b, 0);
  if (total && !confirm(`Save these rules? ${total} item(s) will be removed at the next hourly run (or press Run now). This cannot be undone.`)) return;
  await api('PUT', 'api/retention', set);
  toast('Retention rules saved');
  loadRetention();
}));

$('#retention-run').addEventListener('click', guard(async () => {
  const r = await api('GET', 'api/retention');
  const total = Object.values(r.pending.removed).reduce((a, b) => a + b, 0);
  if (!total) { toast('Nothing to remove with the saved rules'); return; }
  if (!confirm(`Remove ${total} item(s) now with the saved rules? This cannot be undone.`)) return;
  const res = await api('POST', 'api/retention/run');
  toast(res.errors?.length ? `Done with errors: ${res.errors.join('; ')}` : `Removed ${Object.values(res.removed).reduce((a, b) => a + b, 0)} item(s)`, !!res.errors?.length);
  loadRetention();
}));

// ---------- plugin updates from tak.gov ----------

let pluginUpd = null;

async function loadPluginUpdates() {
  pluginUpd = await api('GET', 'api/takgov/updates');
  renderPluginUpdates();
  if (pluginUpd.linked && !pluginUpd.checked && !pluginUpd.checking) { // first visit since the server started
    pluginUpd = await api('POST', 'api/takgov/updates/check');
    renderPluginUpdates();
  }
}

function renderPluginUpdates() {
  const u = pluginUpd;
  if (!u) return;
  $('#plugin-upd-card').hidden = !u.linked;
  $('#tabs button[data-tab="dashboard"]').classList.toggle('has-update', !!(selfUpd?.available && selfUpd?.update_available) || !!u.updates.length);
  markSections();
  if (!u.linked) return;
  const f = $('#plugin-upd-form');
  const versions = [...new Set([...TAKGOV_VERSIONS, u.product_version].filter(takgovVersionOK))]
    .sort((a, b) => b.localeCompare(a, undefined, { numeric: true }));
  f.version.innerHTML = "<option value=''>each plugin's own version</option>" + versions.map((x) => `<option>${esc(x)}</option>`).join('');
  f.version.value = u.product_version || '';
  f.product.value = u.product || 'ATAK-CIV';
  $('#plugin-upd-product-row').hidden = !u.product_version;
  const n = u.updates.length;
  $('#plugin-upd-state').innerHTML = u.checking ? '<span class="pill">checking</span>'
    : n ? `<span class="pill warn">${n === 1 ? '1 update' : `${n} updates`}</span>`
    : u.checked && !u.error && (u.lists || []).some((l) => l.listed) ? '<span class="pill ok">up to date</span>' : '';
  const parts = [];
  if (u.error) parts.push(`<span class="error">tak.gov check failed: ${esc(u.error)}</span>`);
  parts.push(n ? '<span>tak.gov has newer versions of these plugins. Update adds the new version to the update server, and devices get it from there.</span>'
    : "<span>The update server's plugins are compared with tak.gov once a day.</span>");
  parts.push(u.checked ? `<span>Last checked ${esc(new Date(u.checked).toLocaleString())}</span>` : '<span>Not checked yet</span>');
  // What the check read, so a list tak.gov leaves empty (no MIL access, say) shows.
  for (const l of (u.lists || []).filter((x) => !x.failed)) {
    const what = `${l.product.replace('ATAK-', '')} ${l.product_version}`;
    parts.push(l.listed ? `<br><span>Compared ${l.compared} of this server's APKs with tak.gov's list for ATAK ${esc(what)} (${l.listed} plugins).</span>`
      : `<br><span class="warn-text">tak.gov lists no plugins for ATAK ${esc(what)} on this account.</span>`);
  }
  $('#plugin-upd-text').innerHTML = parts.join(' ');
  $('#plugin-upd-wrap').hidden = !n;
  $('#plugin-upd-all').hidden = n < 2;
  $('#plugin-upd-table tbody').innerHTML = u.updates.map((p, i) => `<tr>
    <td><img class="app-icon" src="api/apps/${esc(p.app_id)}/icon" alt=""></td>
    <td data-no-i18n>${esc(p.name)}<div class="muted">${esc(p.package)}</div></td>
    <td data-no-i18n>${esc(p.product.replace('ATAK-', ''))} ${esc(p.product_version)}</td>
    <td><span data-no-i18n>${esc(p.installed_version)}</span>${p.installed_atak ? `<div class="muted">for ATAK ${esc(p.installed_atak)}</div>` : ''}</td>
    <td data-no-i18n><strong>${esc(p.version)}</strong></td>
    <td><button type="button" class="small primary" data-plugin-upd="${i}">Update</button></td></tr>`).join('');
}

async function installPluginUpdate(p, btn) {
  btn.disabled = true;
  btn.textContent = 'Adding…';
  try {
    await api('POST', 'api/takgov/install', { apk_url: p.apk_url, apk_hash: p.apk_hash, icon_url: p.icon_url, name: p.name });
  } catch (ex) {
    btn.disabled = false;
    btn.textContent = 'Update';
    throw ex;
  }
}

$('#plugin-upd-table').addEventListener('click', guard(async (e) => {
  const btn = e.target.closest('[data-plugin-upd]');
  if (!btn) return;
  const p = pluginUpd.updates[+btn.dataset.pluginUpd];
  await installPluginUpdate(p, btn);
  toast(`Added ${p.name} ${p.version}`);
  await loadPluginUpdates();
}));

$('#plugin-upd-all').addEventListener('click', guard(async (e) => {
  const btn = e.currentTarget;
  btn.disabled = true;
  try {
    for (const b of document.querySelectorAll('#plugin-upd-table [data-plugin-upd]')) await installPluginUpdate(pluginUpd.updates[+b.dataset.pluginUpd], b);
    toast('Plugins updated');
  } finally {
    btn.disabled = false;
    await loadPluginUpdates();
  }
}));

$('#plugin-upd-form').addEventListener('change', guard(async () => {
  const f = $('#plugin-upd-form');
  f.version.disabled = f.product.disabled = true;
  $('#plugin-upd-state').innerHTML = '<span class="pill">checking</span>';
  try {
    pluginUpd = await api('PUT', 'api/takgov/updates/settings', { product: f.product.value, product_version: f.version.value });
  } finally {
    f.version.disabled = f.product.disabled = false;
  }
  renderPluginUpdates();
}));

$('#plugin-upd-check').addEventListener('click', guard(async (e) => {
  const btn = e.currentTarget;
  btn.disabled = true;
  try {
    pluginUpd = await api('POST', 'api/takgov/updates/check');
    renderPluginUpdates();
  } finally {
    btn.disabled = false;
  }
}));

// ---------- EdgeTAK updates ----------

let selfUpd = null;
let selfUpdChecked = false;
let selfUpdWatch = null;

async function loadSelfUpdate() {
  selfUpd = await api('GET', 'api/server/update');
  if (!selfUpdChecked && selfUpd.available && !selfUpd.latest) { // look once per visit
    selfUpdChecked = true;
    api('POST', 'api/server/update/check').then(() => loadSelfUpdate()).catch(() => {});
  }
  renderSelfUpdate();
}

function renderSelfUpdate() {
  const u = selfUpd;
  if (!u) return;
  // A dot on the Dashboard tab says an update is waiting.
  $('#tabs button[data-tab="dashboard"]').classList.toggle('has-update', !!(u.available && u.update_available) || !!pluginUpd?.updates?.length);
  markSections();
  const st = u.status;
  const running = st?.state === 'running' || !!selfUpdWatch;
  $('#update-state').innerHTML = running ? '<span class="pill warn">updating</span>'
    : u.update_available ? '<span class="pill warn">update available</span>'
    : u.latest ? '<span class="pill ok">up to date</span>' : '';
  let text;
  if (!u.available) {
    text = esc(u.reason);
  } else {
    text = `Running ${esc(u.version)}.` + (u.latest ? ` Latest ${u.latest.prerelease ? '<span class="pill warn">pre-release</span>' : 'release'}: ${esc(u.latest.version)} (${esc(new Date(u.latest.published).toLocaleDateString())}).` : '') +
      (u.checked_at ? ` <span class="muted">Checked ${esc(ago(u.checked_at))}.</span>` : '');
    if (running) text += ` <strong>${esc(st?.message || 'Starting the update')}…</strong> EdgeTAK restarts during the update; this page reloads when it is back.`;
    else if (st?.state === 'error') {
      text += ` <span class="error">Last update failed: ${esc(st.message)}</span>`;
      // Updaters installed before pre-release support only take plain versions.
      if (st.message === 'invalid version requested' && u.prereleases) text += ' <span class="muted">The updater on this server predates pre-releases: install a pre-release once with the one-line install (<code>sudo EDGETAK_VERSION=&lt;version&gt; sh</code>), and later ones work from here.</span>';
    }
    else if (st?.state === 'done' && st.at && Date.now() - new Date(st.at) < 86400000) text += ` <span class="pill ok">done</span> ${esc(st.message)}.`;
  }
  $('#update-text').innerHTML = text;
  $('#update-check').hidden = !u.available;
  $('#update-pre-row').hidden = !u.available;
  $('#update-pre').checked = !!u.prereleases;
  $('#update-check').disabled = running;
  const b = $('#update-install');
  b.hidden = !u.available || !u.update_available || running;
  if (u.latest) b.textContent = `Update to ${u.latest.version}`;
  const notes = $('#update-notes');
  notes.hidden = !u.latest?.notes;
  if (u.latest) {
    notes.querySelector('pre').textContent = u.latest.notes;
    notes.querySelector('summary').innerHTML = `Release notes for ${esc(u.latest.version)} · <a href="${esc(u.latest.url)}" target="_blank" rel="noopener">GitHub</a>`;
  }
}

$('#update-pre').addEventListener('change', guard(async (e) => {
  try {
    selfUpd = await api('PUT', 'api/server/update/settings', { prereleases: e.target.checked });
  } finally {
    renderSelfUpdate();
  }
  toast(e.target.checked ? 'Pre-releases are offered as updates' : 'Only releases are offered as updates');
}));

$('#update-check').addEventListener('click', guard(async () => {
  await api('POST', 'api/server/update/check');
  await loadSelfUpdate();
  toast(selfUpd.update_available ? `EdgeTAK ${selfUpd.latest.version} is available` : `EdgeTAK ${selfUpd.version} is the latest version`);
}));

$('#update-install').addEventListener('click', guard(async () => {
  const v = selfUpd.latest.version;
  const pre = selfUpd.latest.prerelease ? `\n\n${v} is a PRE-RELEASE, for testing. It may have problems; keep a backup.` : '';
  if (!confirm(`Update EdgeTAK ${selfUpd.version} to ${v}?${pre}\n\nEdgeTAK restarts: devices reconnect by themselves within a minute, and live video drops briefly. The update downloads ${v} from GitHub, checks it against the release checksums, and reinstalls with this server's settings.`)) return;
  await api('POST', 'api/server/update', { version: v });
  watchSelfUpdate(selfUpd.version, v);
}));

// watchSelfUpdate follows the update through EdgeTAK's restart and reloads
// the console once the new version answers.
function watchSelfUpdate(from, to) {
  const started = Date.now();
  clearInterval(selfUpdWatch);
  selfUpdWatch = setInterval(async () => {
    let v = '';
    try { v = (await (await fetch('/Marti/api/version', { cache: 'no-store' })).text()).trim(); } catch { /* restarting */ }
    try { selfUpd = await api('GET', 'api/server/update'); } catch { /* restarting */ }
    renderSelfUpdate();
    if (v && v.includes(to)) {
      clearInterval(selfUpdWatch);
      selfUpdWatch = null;
      toast(`Updated to ${to}; reloading`);
      setTimeout(() => location.reload(), 1500);
    } else if (selfUpd?.status?.state === 'error' && new Date(selfUpd.status.at) > started - 5000) {
      clearInterval(selfUpdWatch);
      selfUpdWatch = null;
      renderSelfUpdate();
      toast('The update failed; see the EdgeTAK updates card', true);
    } else if (Date.now() - started > 15 * 60000) {
      clearInterval(selfUpdWatch);
      selfUpdWatch = null;
      toast(`Still on ${from} after 15 minutes; check: journalctl -u edgetak-update`, true);
    }
  }, 3000);
  renderSelfUpdate();
}

$('#clients-table').addEventListener('click', guard(async (e) => {
  if (e.target.dataset.focus) {
    focusClient(e.target.dataset.focus);
    return;
  }
  const id = e.target.dataset.kick;
  if (!id) return;
  await api('POST', `api/clients/${id}/disconnect`);
  toast('Client disconnected');
  loadDashboard();
}));

// ---------- map ----------

// Leaflet's layer switcher shows layer names as HTML. Ours come from data
// packages, missions and map files that other people name, so show them as
// text (the layers keep their names; only the label is escaped).
if (window.L?.Control?.Layers) {
  const addItem = L.Control.Layers.prototype._addItem;
  L.Control.Layers.prototype._addItem = function (obj) { return addItem.call(this, { ...obj, name: esc(obj.name) }); };
}
//
// One map beside every tab (full screen on narrow screens), with base maps
// and overlays like ATAK's map sources. Admins can add their own sources,
// including ATAK map source XML files.

const prefs = {
  get(k, d) { try { const v = localStorage.getItem('edgetak.' + k); return v === null ? d : JSON.parse(v); } catch { return d; } },
  set(k, v) { try { localStorage.setItem('edgetak.' + k, JSON.stringify(v)); } catch { /* storage unavailable */ } },
};

const MAX_ZOOM = 21;
const esri = (svc) => `https://server.arcgisonline.com/ArcGIS/rest/services/${svc}/MapServer/tile/{z}/{y}/{x}`;
const usgs = (svc) => `https://basemap.nationalmap.gov/arcgis/rest/services/${svc}/MapServer/tile/{z}/{y}/{x}`;
const OSM_ATTR = '&copy; OpenStreetMap contributors';
// [name, layers: [url, options]...]
// Streets and Dark are Esri's: OpenStreetMap's own tile servers block
// requests without a Referer, which the console doesn't send
// (Referrer-Policy: same-origin), and CARTO's now need an API key.
const ESRI_ATTR = 'Tiles &copy; Esri, HERE, Garmin, USGS, &copy; OpenStreetMap contributors';
const BASEMAPS = [
  ['Streets', [[esri('World_Street_Map'), { maxNativeZoom: 19, attribution: ESRI_ATTR }]]],
  ['Satellite', [[esri('World_Imagery'), { maxNativeZoom: 19, attribution: 'Imagery &copy; Esri, Maxar, Earthstar Geographics' }]]],
  ['Hybrid', [[esri('World_Imagery'), { maxNativeZoom: 19, attribution: 'Imagery &copy; Esri, Maxar, Earthstar Geographics' }],
    [esri('Reference/World_Boundaries_and_Places'), { maxNativeZoom: 19 }]]],
  ['Google Hybrid', [['https://mt{s}.google.com/vt/lyrs=y&x={x}&y={y}&z={z}', { maxNativeZoom: 20, subdomains: '0123', attribution: 'Imagery &copy; Google' }]]],
  ['Topo', [['https://{s}.tile.opentopomap.org/{z}/{x}/{y}.png', { maxNativeZoom: 17, attribution: 'Map data ' + OSM_ATTR + ', SRTM | style &copy; OpenTopoMap (CC-BY-SA)' }]]],
  ['USGS Topo', [[usgs('USGSTopo'), { maxNativeZoom: 16, attribution: 'USGS The National Map' }]]],
  ['USGS Imagery Topo', [[usgs('USGSImageryTopo'), { maxNativeZoom: 16, attribution: 'USGS The National Map' }]]],
  ['Dark', [[esri('Canvas/World_Dark_Gray_Base'), { maxNativeZoom: 16, attribution: ESRI_ATTR }],
    [esri('Canvas/World_Dark_Gray_Reference'), { maxNativeZoom: 16 }]]],
];

let baseLayers = {};   // name -> layer
let overlayLayers = {}; // name -> layer
let layersControl = null;
let rebuildingLayers = false;
let devicesLayer = null;
let contactLayer = null;
let labelsLayer = null;
let trailsLayer = null;
let trailsTimer = null;
let videoLayer = null;
let reportLayer = null; // Reports plugin reports on the console map
let medevacLayer = null; // active MEDEVAC requests on the console map
let fenceLayer = null; // geofences on the console map
let aircraftLayer = null, shipLayer = null; // ADS-B and AIS feeds
let drawingLayer = null; // drawings (markers, routes, areas, circles) on the console map
let drawings = [];
let geofences = [];
let weather = null; // radar and hillshade overlays, see initWeather
let mapSources = [];
let offlineMaps = []; // MBTiles maps served by this server
let mapTimer = null;
let latestClients = [];

const isNarrow = () => window.matchMedia('(max-width: 1000px)').matches;
const mapVisible = () => !$('#map-panel').hidden;

function setMapVisible(on, remember = true) {
  $('#map-panel').hidden = !on;
  $('#workspace').classList.toggle('with-map', on);
  $('#map-toggle').setAttribute('aria-pressed', String(on));
  if (remember && !isNarrow()) prefs.set('map.open', on);
  clearInterval(mapTimer);
  if (!on) return;
  initMap();
  if (map) setTimeout(() => map.invalidateSize(), 0);
  refreshMap();
  // The dashboard refreshes clients itself; elsewhere the map polls.
  mapTimer = setInterval(() => { if (currentTab !== 'dashboard') refreshMap(); }, 3000);
}

$('#map-toggle').addEventListener('click', () => setMapVisible(!mapVisible()));
$('#map-close').addEventListener('click', () => setMapVisible(false));
$('#map-fit').addEventListener('click', () => fitDevices(true));

function tileLayer(url, opts) {
  return L.tileLayer(url, { maxZoom: MAX_ZOOM, ...opts });
}

function buildBase(def) {
  const layers = def.map(([url, opts]) => tileLayer(url, opts));
  return layers.length === 1 ? layers[0] : L.layerGroup(layers);
}

function initMap() {
  if (map || !window.L) return;
  const el = $('#map');
  el.innerHTML = '';
  const view = prefs.get('map.view', null);
  map = L.map(el, { worldCopyJump: true, maxZoom: MAX_ZOOM, zoomControl: true });
  if (view) map.setView([view.lat, view.lon], view.zoom);
  else map.setView([20, 0], 2);
  L.control.scale({ imperial: true }).addTo(map);
  devicesLayer = L.layerGroup().addTo(map);
  contactLayer = L.layerGroup().addTo(map);
  // Toggling callsign labels hides the tooltips rather than removing markers.
  labelsLayer = L.layerGroup();
  labelsLayer.on('add', () => el.classList.remove('no-labels'));
  labelsLayer.on('remove', () => el.classList.add('no-labels'));
  videoLayer = L.layerGroup();
  videoLayer.on('add', () => loadVideoFeeds().catch(() => {}));
  reportLayer = L.layerGroup();
  medevacLayer = L.layerGroup().addTo(map); // on by default: requests are urgent
  drawMedevacs(); // requests the MEDEVAC page loaded before the map existed
  reportLayer.on('add', () => { if (!reports.length) loadReportList().catch(() => {}); });
  weather = initWeather();
  fenceLayer = L.layerGroup();
  api('GET', 'api/geofences').then((r) => { geofences = r; drawFences(); }).catch(() => {});
  drawingLayer = L.layerGroup();
  api('GET', 'api/drawings').then((r) => { drawings = r; drawDrawings(); }).catch(() => {});
  aircraftLayer = L.layerGroup();
  shipLayer = L.layerGroup();
  for (const l of [aircraftLayer, shipLayer]) {
    l.on('add', () => {
      refreshFeedTracks().catch(() => {});
      clearInterval(feedTimer);
      feedTimer = setInterval(() => refreshFeedTracks().catch(() => {}), 10000);
    });
  }
  trailsLayer = L.layerGroup();
  trailsLayer.on('add', () => {
    $('#trails-show').checked = true;
    guard(loadTrails)();
    clearInterval(trailsTimer);
    trailsTimer = setInterval(() => { if (mapVisible()) loadTrails().catch(() => {}); }, 10000);
  });
  trailsLayer.on('remove', () => {
    $('#trails-show').checked = false;
    clearInterval(trailsTimer);
  });
  map.on('moveend', () => {
    const c = map.getCenter();
    prefs.set('map.view', { lat: c.lat, lon: c.lng, zoom: map.getZoom() });
    document.dispatchEvent(new Event('edgetak:mapmoved'));
  });
  map.on('baselayerchange', (e) => {
    if (rebuildingLayers) return;
    prefs.set('map.base', e.name);
    $('#basemap').value = e.name;
  });
  map.on('overlayadd overlayremove', () => {
    if (rebuildingLayers) return;
    prefs.set('map.overlays', Object.entries(overlayLayers).filter(([, l]) => map.hasLayer(l)).map(([n]) => n));
  });
  buildLayers();
  guard(loadMapSources)();
  api('GET', 'api/maps').then((r) => { offlineMaps = r.maps; buildLayers(); }).catch(() => {});
  renderEmergencyMarkers();
  if (view) fittedOnce = true;
  // Bring back the packages this viewer had on the map.
  for (const hash of prefs.get('map.packages', [])) showPackage(hash, { quiet: true }).catch(() => forgetPackage(hash));
}

// ---------- weather and terrain ----------
//
// Overlays from free public services (the console needs internet for them,
// as for the base maps):
// - Weather radar: RainViewer's worldwide composite. Its free tiles stop at
//   zoom 7 and are enlarged beyond that.
// - Weather radar (US, detailed): NEXRAD base reflectivity from the Iowa
//   Environmental Mesonet, sharper over the US.
// - Hillshade: Esri's World Hillshade, blended into the base map.
// Radar refreshes every 5 minutes while shown, and a label says how old it is.

const RADAR_REFRESH = 5 * 60 * 1000;
const NEXRAD = 'https://mesonet.agron.iastate.edu/cache/tile.py/1.0.0/nexrad-n0q-900913/{z}/{x}/{y}.png';
const NEXRAD_TIME = 'https://mesonet.agron.iastate.edu/data/gis/images/4326/USCOMP/n0q_0.json';

function initWeather() {
  const radar = L.layerGroup();
  const nexrad = tileLayer(NEXRAD + '?t=0', { maxNativeZoom: 10, opacity: 0.7, className: 'radar-tiles',
    attribution: 'NEXRAD radar &copy; Iowa Environmental Mesonet' });
  const hillshade = tileLayer(esri('Elevation/World_Hillshade'), { maxNativeZoom: 16, opacity: 0.5, className: 'hillshade-tiles',
    attribution: 'Hillshade &copy; Esri, USGS, NGA, NASA, CGIAR' });
  const label = L.control({ position: 'bottomleft' });
  label.onAdd = () => L.DomUtil.create('div', 'radar-age');
  const times = { radar: 0, nexrad: 0 };
  let timer = null;

  // The label shows the oldest radar picture on the map.
  const showAge = () => {
    const shown = [map.hasLayer(radar) && times.radar, map.hasLayer(nexrad) && times.nexrad].filter(Boolean);
    if (!shown.length) { label.remove(); return; }
    if (!label.getContainer()?.parentNode) label.addTo(map);
    label.getContainer().textContent = `Radar ${ago(new Date(Math.min(...shown)).toISOString())}`;
  };
  const loadRadar = async () => {
    const r = await fetch('https://api.rainviewer.com/public/weather-maps.json').then((res) => res.json());
    const frame = r.radar?.past?.at(-1);
    if (!frame) return;
    const layer = tileLayer(`${r.host}${frame.path}/256/{z}/{x}/{y}/2/1_1.png`, { maxNativeZoom: 7, opacity: 0.7, className: 'radar-tiles',
      attribution: 'Radar &copy; <a href="https://www.rainviewer.com" target="_blank" rel="noopener">RainViewer</a>' });
    radar.clearLayers();
    radar.addLayer(layer);
    times.radar = frame.time * 1000;
  };
  const refresh = () => {
    if (map.hasLayer(radar)) loadRadar().then(showAge).catch(() => {});
    if (map.hasLayer(nexrad)) {
      // IEM updates every 5 minutes; a new query string fetches fresh tiles.
      nexrad.setUrl(NEXRAD + '?t=' + Math.floor(Date.now() / RADAR_REFRESH));
      fetch(NEXRAD_TIME).then((res) => res.json()).then((r) => { times.nexrad = Date.parse(r.meta.valid) || 0; showAge(); }).catch(() => {});
    }
    showAge();
  };
  const watch = () => {
    clearInterval(timer);
    if (map.hasLayer(radar) || map.hasLayer(nexrad)) {
      timer = setInterval(refresh, RADAR_REFRESH);
      setTimeout(refresh, 0);
    } else {
      showAge();
    }
  };
  for (const l of [radar, nexrad]) l.on('add remove', () => setTimeout(watch, 0));
  // Keep the age label current between refreshes.
  setInterval(() => { if (map && mapVisible()) showAge(); }, 30000);
  return { radar, nexrad, hillshade };
}

// buildLayers (re)creates the layer switcher from the built-in base maps and
// the admin-defined sources, restoring the viewer's last choices.
function buildLayers() {
  if (!map) return;
  const activeBase = prefs.get('map.base', 'Streets');
  const activeOverlays = new Set(prefs.get('map.overlays', ['Devices', 'Callsigns', 'Server contact', 'Video', 'Geofences', 'Drawings', 'Aircraft', 'Ships', 'MEDEVAC']));
  // Layers added in a later version that should start on (urgent ones) are
  // turned on the first time this browser sees them; turning them off sticks.
  const seen = new Set(prefs.get('map.overlaysSeen', []));
  for (const name of ['MEDEVAC']) {
    if (!seen.has(name)) {
      activeOverlays.add(name);
      seen.add(name);
    }
  }
  prefs.set('map.overlaysSeen', [...seen]);
  prefs.set('map.overlays', [...activeOverlays]);
  // Detach the switcher first, or removing the old layers would be saved as
  // the viewer turning them off.
  rebuildingLayers = true;
  if (layersControl) layersControl.remove();
  for (const l of [...Object.values(baseLayers), ...Object.values(overlayLayers)]) map.removeLayer(l);

  baseLayers = {};
  for (const [name, def] of BASEMAPS) baseLayers[name] = buildBase(def);
  overlayLayers = { Devices: devicesLayer, Callsigns: labelsLayer, 'Server contact': contactLayer, Trails: trailsLayer, Video: videoLayer, Reports: reportLayer, MEDEVAC: medevacLayer, Geofences: fenceLayer, Drawings: drawingLayer,
    Aircraft: aircraftLayer, Ships: shipLayer, 'Weather radar': weather.radar, 'Weather radar (US, detailed)': weather.nexrad, Hillshade: weather.hillshade };
  for (const p of packageLayers.values()) overlayLayers[p.name] = p.layer;
  for (const m of offlineMaps) {
    if (m.error) continue;
    const layer = tileLayer(m.url, { minNativeZoom: m.min_zoom, maxNativeZoom: m.max_zoom, attribution: esc(m.attribution || ''),
      bounds: [[m.bounds[1], m.bounds[0]], [m.bounds[3], m.bounds[2]]] });
    (m.overlay ? overlayLayers : baseLayers)[`${m.name} (offline)`] = layer;
  }
  for (const s of mapSources) {
    const layer = tileLayer(s.url, {
      minZoom: 0, maxNativeZoom: s.max_zoom || 19, attribution: esc(s.attribution || ''),
      subdomains: s.subdomains ? (s.subdomains.includes(',') ? s.subdomains.split(',') : s.subdomains) : 'abc',
    });
    (s.overlay ? overlayLayers : baseLayers)[s.name] = layer;
  }

  (baseLayers[activeBase] || baseLayers.Streets).addTo(map);
  for (const [name, l] of Object.entries(overlayLayers)) {
    if (activeOverlays.has(name)) l.addTo(map); else map.removeLayer(l);
  }
  if (!map.hasLayer(labelsLayer)) $('#map').classList.add('no-labels');
  layersControl = L.control.layers(baseLayers, overlayLayers, { collapsed: true, position: 'topright' }).addTo(map);
  rebuildingLayers = false;

  // Values stay English: the translation runtime changes the option text.
  $('#basemap').innerHTML = Object.keys(baseLayers).map((n) => `<option value="${esc(n)}">${esc(n)}</option>`).join('');
  $('#basemap').value = baseLayers[activeBase] ? activeBase : 'Streets';
}

$('#basemap').addEventListener('change', (e) => {
  for (const l of Object.values(baseLayers)) map.removeLayer(l);
  baseLayers[e.target.value].addTo(map);
  map.fire('baselayerchange', { name: e.target.value, layer: baseLayers[e.target.value] });
  map3d?.setStyle(style3d());
});

async function refreshMap() {
  if (!map || !mapVisible()) return;
  try {
    updateMap(await api('GET', 'api/clients'));
  } catch { /* shown elsewhere */ }
}

// deviceLabel is a device's popup on the 2D and 3D maps.
function deviceLabel(c) {
  return `<strong>${esc(c.callsign)}</strong><br>${esc(c.team || '')} ${esc(c.role || '')}<br>` +
    `<span class="mono">${c.lat.toFixed(5)}, ${c.lon.toFixed(5)}</span>` +
    `${c.speed ? `<br>${(c.speed * 3.6).toFixed(1)} km/h` : ''}${c.battery != null ? `<br>Battery ${c.battery}%` : ''}` +
    `<br><span class="muted">${esc(c.username || 'anonymous')} · ${esc([c.platform, c.device].filter(Boolean).join(' '))}</span>`;
}

function updateMap(clients) {
  latestClients = clients;
  if (!map) return;
  update3dDevices(clients);
  const withPos = clients.filter(hasPos);
  const seen = new Set();
  for (const c of withPos) {
    const key = c.uid || String(c.id);
    seen.add(key);
    const color = TEAM_COLORS[c.team] || '#4cc38a';
    const label = deviceLabel(c);
    let m = markers.get(key);
    if (!m) {
      m = L.circleMarker([c.lat, c.lon], { radius: 8, weight: 2, color: '#000', fillOpacity: 0.9, className: 'live-device' }).addTo(devicesLayer);
      m.bindTooltip(esc(c.callsign), { permanent: true, direction: 'right', offset: [8, 0], className: 'live-device' });
      m.bindPopup('');
      markers.set(key, m);
    }
    m.setLatLng([c.lat, c.lon]).setStyle({ fillColor: color });
    m.setTooltipContent(esc(c.callsign));
    m.setPopupContent(label);
  }
  for (const [key, m] of markers) {
    if (!seen.has(key)) { m.remove(); markers.delete(key); }
  }
  if (!fittedOnce && withPos.length) fitDevices(false);
}

function fitDevices(explicit) {
  const pts = latestClients.filter(hasPos).map((c) => [c.lat, c.lon]);
  if (!map) return;
  if (!pts.length) {
    if (explicit) toast('No devices with a position yet');
    return;
  }
  if (map3d) {
    const b = L.latLngBounds(pts);
    if (pts.length === 1) map3d.flyTo({ center: [pts[0][1], pts[0][0]], zoom: Math.max(map3d.getZoom(), 13) });
    else map3d.fitBounds([[b.getWest(), b.getSouth()], [b.getEast(), b.getNorth()]], { padding: 60, maxZoom: 15 });
  }
  if (pts.length === 1) map.setView(pts[0], Math.max(map.getZoom(), 14));
  else map.fitBounds(L.latLngBounds(pts).pad(0.3), { maxZoom: 16 });
  fittedOnce = true;
}

// focusClient shows a device on the map (from the clients table).
function focusClient(uid) {
  const m = markers.get(uid);
  if (!m) return;
  setMapVisible(true, false);
  map.invalidateSize();
  fittedOnce = true;
  map.setView(m.getLatLng(), Math.max(map.getZoom(), 15));
  m.openPopup();
  const m3 = map3dMarkers.get(uid);
  if (map3d && m3) {
    map3d.flyTo({ center: m3.getLngLat(), zoom: Math.max(map3d.getZoom(), 14) });
    if (!m3.getPopup().isOpen()) m3.togglePopup();
  }
}

// ---------- 3D view ----------
//
// The map's 3D button swaps the flat map for a tilted MapLibre view with
// terrain: this server's own DTED (Data → Elevation), drawn into terrain
// tiles by the server so it works offline, or public elevation from the
// internet (AWS Terrain Tiles). It shows the chosen base map and the live
// devices; the other layers stay on the 2D map. MapLibre is large, so it
// loads the first time 3D is opened.

const PUBLIC_TERRAIN = 'https://s3.amazonaws.com/elevation-tiles-prod/terrarium/{z}/{x}/{y}.png';
const PUBLIC_TERRAIN_ATTR = 'Elevation: <a href="https://registry.opendata.aws/terrain-tiles/" target="_blank" rel="noopener">AWS Terrain Tiles</a>';
let map3d = null;
let map3dInfo = null; // /terrain/info
const map3dMarkers = new Map();
let maplibreLoading = null;

function loadMaplibre() {
  if (window.maplibregl) return Promise.resolve();
  maplibreLoading ||= new Promise((resolve, reject) => {
    const css = document.createElement('link');
    css.rel = 'stylesheet';
    css.href = 'vendor/maplibre-gl.css';
    document.head.appendChild(css);
    const s = document.createElement('script');
    s.src = 'vendor/maplibre-gl.js';
    s.onload = resolve;
    s.onerror = () => { maplibreLoading = null; reject(new Error('The 3D map library could not be loaded')); };
    document.head.appendChild(s);
  });
  return maplibreLoading;
}

// rasterSources turns a 2D base map (a tile layer or a group of them) into
// MapLibre sources. The tile URLs need to be absolute: MapLibre fetches
// tiles from a worker.
function rasterSources(layer) {
  const tiles = layer instanceof L.TileLayer ? [layer] : (layer?.getLayers?.() || []).filter((l) => l instanceof L.TileLayer);
  return tiles.map((t) => {
    const o = t.options;
    let url = t._url.replace(/\{r\}/g, '');
    if (url.startsWith('/')) url = location.origin + url;
    const subs = typeof o.subdomains === 'string' ? o.subdomains.split('') : (o.subdomains || []);
    const src = { type: 'raster', tiles: url.includes('{s}') && subs.length ? subs.map((d) => url.replace('{s}', d)) : [url],
      tileSize: 256, maxzoom: o.maxNativeZoom ?? 19, attribution: o.attribution || '' };
    if (o.minNativeZoom) src.minzoom = o.minNativeZoom;
    if (o.bounds) {
      const b = L.latLngBounds(o.bounds);
      src.bounds = [b.getWest(), b.getSouth(), b.getEast(), b.getNorth()];
    }
    return src;
  });
}

const map3dTerrain = () => prefs.get('map3d.terrain', map3dInfo?.cells ? 'server' : 'public');

function terrainSource() {
  if (map3dTerrain() === 'public') {
    return { type: 'raster-dem', encoding: 'terrarium', tiles: [PUBLIC_TERRAIN], tileSize: 256, maxzoom: 15, attribution: PUBLIC_TERRAIN_ATTR };
  }
  return { type: 'raster-dem', encoding: 'terrarium', tileSize: 256, maxzoom: map3dInfo.max_zoom,
    tiles: [`${location.origin}/terrain/{z}/{x}/{y}.png?v=${map3dInfo.version}`] };
}

function style3d() {
  const sources = { dem: terrainSource(), hill: terrainSource() };
  const layers = [{ id: 'background', type: 'background', paint: { 'background-color': '#9aa5ad' } }];
  rasterSources(baseLayers[$('#basemap').value] || baseLayers.Streets).forEach((src, i) => {
    sources['base' + i] = src;
    layers.push({ id: 'base' + i, type: 'raster', source: 'base' + i });
  });
  layers.push({ id: 'hillshade', type: 'hillshade', source: 'hill', paint: { 'hillshade-exaggeration': 0.35 },
    layout: { visibility: prefs.get('map3d.hillshade', true) ? 'visible' : 'none' } });
  return { version: 8, sources, layers, terrain: { source: 'dem', exaggeration: prefs.get('map3d.exaggeration', 1.5) } };
}

function show3dBar() {
  $('#map3d-terrain').value = map3dTerrain();
  const ex = prefs.get('map3d.exaggeration', 1.5);
  $('#map3d-exaggeration').value = ex;
  $('#map3d-exaggeration-value').textContent = `×${ex}`;
  $('#map3d-hillshade').checked = prefs.get('map3d.hillshade', true);
  $('#map3d-note').hidden = !(map3dTerrain() === 'server' && !map3dInfo.cells);
}

async function show3d(on) {
  $('#map-3d').setAttribute('aria-pressed', String(on));
  if (!on) {
    if (map3d) {
      // Leave the 2D map where the 3D view was (MapLibre's zoom is one less).
      const c = map3d.getCenter();
      map.setView([c.lat, c.lng], Math.round(map3d.getZoom() + 1));
      map3d.remove();
      map3d = null;
      map3dMarkers.clear();
    }
    $('#map3d').hidden = $('#map3d-bar').hidden = true;
    $('#map').hidden = false;
    map.invalidateSize();
    return;
  }
  if (map3d || !map) return;
  try {
    await loadMaplibre();
    map3dInfo = await fetch('/terrain/info', { credentials: 'same-origin' }).then((r) => {
      if (!r.ok) throw new Error('Elevation unavailable');
      return r.json();
    });
  } catch (e) {
    $('#map-3d').setAttribute('aria-pressed', 'false');
    toast(e.message);
    return;
  }
  $('#map').hidden = true;
  $('#map3d').hidden = $('#map3d-bar').hidden = false;
  $('#map3d').classList.toggle('no-labels', !map.hasLayer(labelsLayer));
  show3dBar();
  const c = map.getCenter();
  try {
    map3d = new maplibregl.Map({ container: $('#map3d'), style: style3d(), center: [c.lng, c.lat],
      zoom: Math.max(map.getZoom() - 1, 0), pitch: 60, maxPitch: 85, attributionControl: { compact: true } });
  } catch {
    toast('3D needs WebGL, which this browser has turned off');
    map3d = null;
    show3d(false);
    return;
  }
  map3d.addControl(new maplibregl.NavigationControl({ visualizePitch: true }), 'top-left');
  map3d.addControl(new maplibregl.ScaleControl({ unit: 'imperial' }), 'bottom-left');
  update3dDevices(latestClients);
}

function update3dDevices(clients) {
  if (!map3d) return;
  const seen = new Set();
  for (const c of clients.filter(hasPos)) {
    const key = c.uid || String(c.id);
    seen.add(key);
    let m = map3dMarkers.get(key);
    if (!m) {
      const el = document.createElement('div');
      el.className = 'device3d';
      el.innerHTML = '<span class="name"></span>';
      m = new maplibregl.Marker({ element: el }).setLngLat([c.lon, c.lat])
        .setPopup(new maplibregl.Popup({ offset: 12 })).addTo(map3d);
      map3dMarkers.set(key, m);
    }
    m.setLngLat([c.lon, c.lat]);
    const el = m.getElement();
    el.style.background = TEAM_COLORS[c.team] || '#4cc38a';
    el.querySelector('.name').textContent = c.callsign;
    m.getPopup().setHTML(deviceLabel(c));
  }
  for (const [key, m] of map3dMarkers) {
    if (!seen.has(key)) { m.remove(); map3dMarkers.delete(key); }
  }
}

$('#map-3d').addEventListener('click', () => show3d(!map3d));
// History and replay draw on the 2D map.
$('#history-open').addEventListener('click', () => { if (map3d) show3d(false); });
$('#map3d-terrain').addEventListener('change', (e) => {
  prefs.set('map3d.terrain', e.target.value);
  show3dBar();
  map3d?.setStyle(style3d());
});
$('#map3d-exaggeration').addEventListener('input', (e) => {
  const ex = Number(e.target.value);
  prefs.set('map3d.exaggeration', ex);
  $('#map3d-exaggeration-value').textContent = `×${ex}`;
  map3d?.setTerrain({ source: 'dem', exaggeration: ex });
});
$('#map3d-hillshade').addEventListener('change', (e) => {
  prefs.set('map3d.hillshade', e.target.checked);
  map3d?.setLayoutProperty('hillshade', 'visibility', e.target.checked ? 'visible' : 'none');
});
// The panel can be resized by dragging; MapLibre only watches the window.
new ResizeObserver(() => map3d?.resize()).observe($('#map3d'));

async function refreshContactMarker() {
  if (!map) return;
  let c;
  try { c = await api('GET', 'api/send/contact'); } catch { return; }
  contactLayer.clearLayers();
  if (!c?.enabled || (!c.lat && !c.lon)) return;
  L.marker([c.lat, c.lon], { title: c.callsign })
    .bindTooltip(esc(c.callsign || 'Server'), { permanent: true, direction: 'right', offset: [10, -12] })
    .bindPopup(`<strong>${esc(c.callsign || 'Server')}</strong><br>Server contact (direct messages)`)
    .addTo(contactLayer);
}

// ---- custom map sources ----

async function loadMapSources() {
  mapSources = await api('GET', 'api/map/sources');
  buildLayers();
  renderMapSources();
  refreshContactMarker();
}

function renderMapSources() {
  $('#map-sources-list').innerHTML = mapSources.map((s, i) => `<div class="source-block">
    <div class="source-row">
      <div class="grow"><strong>${esc(s.name)}</strong> ${s.overlay ? '<span class="pill">overlay</span>' : '<span class="pill">base map</span>'}${s.devices ? ' <span class="pill ok">on devices</span>' : ''}
        <div class="muted mono grow" title="${esc(s.url)}">${esc(s.url)}</div></div>
      <button type="button" class="small danger" data-remove-source="${i}">Remove</button>
    </div>
    <label class="check"><input type="checkbox" data-source-devices="${i}"${s.devices ? ' checked' : ''}> Send to ATAK devices</label>
    ${s.devices ? `<div class="muted picker-label">Devices in these groups (none selected = every device)</div>
      <div class="group-picker" data-source-groups="${i}">${allGroups.map((g) => `<label class="chip"><input type="checkbox" value="${esc(g.name)}"${(s.groups || []).includes(g.name) ? ' checked' : ''}>${esc(g.name)}</label>`).join('')}</div>` : ''}
    </div>`).join('') || '<p class="muted">No custom sources yet. The built-in ones are Streets, Satellite, Hybrid, Google Hybrid, Topo, USGS Topo, USGS Imagery Topo and Dark.</p>';
  // Built-in maps made of one tile layer can go to devices as they are.
  $('#ms-builtin').innerHTML = '<option value="">Choose…</option>' + BASEMAPS.filter(([name, layers]) => layers.length === 1 && !mapSources.some((s) => s.name === name))
    .map(([name]) => `<option value="${esc(name)}">${esc(name)}</option>`).join('');
}

async function saveMapSources(list) {
  mapSources = await api('PUT', 'api/map/sources', list);
  buildLayers();
  renderMapSources();
}

$('#map-sources-open').addEventListener('click', guard(async () => {
  if (!allGroups.length) allGroups = await api('GET', 'api/groups');
  renderMapSources();
  $('#map-sources-dialog').showModal();
}));

$('#map-sources-list').addEventListener('change', guard(async (e) => {
  const t = e.target;
  if (t.dataset.sourceDevices !== undefined) {
    const i = Number(t.dataset.sourceDevices);
    await saveMapSources(mapSources.map((s, j) => (j === i ? { ...s, devices: t.checked, groups: t.checked ? s.groups : [] } : s)));
    toast(t.checked ? `${mapSources[i].name} sent to devices` : `${mapSources[i].name} is no longer sent to devices (devices that have it keep it)`);
    return;
  }
  const picker = t.closest('[data-source-groups]');
  if (!picker) return;
  const i = Number(picker.dataset.sourceGroups);
  const groups = [...picker.querySelectorAll('input:checked')].map((x) => x.value);
  await saveMapSources(mapSources.map((s, j) => (j === i ? { ...s, groups } : s)));
  toast(`${mapSources[i].name}: sent to ${groups.length ? groups.join(', ') : 'every device'}`);
}));

$('#ms-builtin').addEventListener('change', guard(async (e) => {
  const entry = BASEMAPS.find(([name]) => name === e.target.value);
  if (!entry) return;
  const [name, [[url, opts]]] = entry;
  await saveMapSources([...mapSources, { name, url: url.replace('{r}', ''), max_zoom: opts.maxNativeZoom || 19, subdomains: opts.subdomains || '',
    attribution: (opts.attribution || '').replace(/<[^>]+>/g, '').replace('&copy;', '©'), devices: true, groups: [] }]);
  toast(`${name} sent to every device; pick groups to narrow it`);
}));

$('#map-sources-list').addEventListener('click', guard(async (e) => {
  const i = e.target.dataset.removeSource;
  if (i === undefined) return;
  await saveMapSources(mapSources.filter((_, j) => j !== Number(i)));
  toast('Map source removed');
}));

$('#ms-add').addEventListener('click', guard(async () => {
  const src = { name: $('#ms-name').value, url: $('#ms-url').value, max_zoom: Number($('#ms-max').value) || 19, overlay: $('#ms-overlay').checked };
  await saveMapSources([...mapSources, src]);
  $('#ms-name').value = '';
  $('#ms-url').value = '';
  toast(`Added ${src.name}`);
}));

$('#map-source-file').addEventListener('change', guard(async (e) => {
  const files = [...e.target.files];
  e.target.value = '';
  for (const f of files) {
    const r = await fetch('api/map/sources/import', { method: 'POST', headers: { 'X-EdgeTAK': '1', 'Content-Type': 'application/xml' }, body: await f.text() });
    const body = await r.json().catch(() => ({}));
    if (!r.ok) throw new Error(`${f.name}: ${body.error || r.statusText}`);
    mapSources = body;
  }
  buildLayers();
  renderMapSources();
  toast(`Imported ${files.length} map source${files.length === 1 ? '' : 's'}`);
}));

// ---- position history (trails) ----
//
// Recording is a server setting; showing trails is this viewer's choice
// (the Trails overlay), over a time window they pick.

const trailWindow = () => Number(prefs.get('trails.window', 60));

async function loadTrails() {
  if (!map || !map.hasLayer(trailsLayer)) return;
  const tracks = await api('GET', `api/history?minutes=${trailWindow()}`);
  trailsLayer.clearLayers();
  for (const t of tracks) {
    const pts = t.points.map((p) => [p.lat, p.lon]);
    if (!pts.length) continue;
    const color = TEAM_COLORS[t.team] || '#4cc38a';
    const first = new Date(t.points[0].t), last = new Date(t.points.at(-1).t);
    let metres = 0;
    for (let i = 1; i < pts.length; i++) metres += map.distance(pts[i - 1], pts[i]);
    const info = `<strong>${esc(t.callsign || t.uid)}</strong><br>${esc(first.toLocaleTimeString())} – ${esc(last.toLocaleTimeString())}` +
      `<br>${metres >= 1000 ? (metres / 1000).toFixed(2) + ' km' : Math.round(metres) + ' m'} · ${t.points.length} points`;
    // A dark casing keeps light team colours (White, Yellow) visible on any base map.
    L.polyline(pts, { color: '#000', weight: 6, opacity: 0.45, interactive: false, className: 'trail-el' }).addTo(trailsLayer);
    L.polyline(pts, { color, weight: 3, opacity: 0.95, className: 'trail-el' }).bindPopup(info)
      .bindTooltip(esc(t.callsign || t.uid), { sticky: true, className: 'trail-el' }).addTo(trailsLayer);
    for (const p of t.points.filter((_, i) => i % Math.max(1, Math.ceil(t.points.length / 60)) === 0)) {
      L.circleMarker([p.lat, p.lon], { radius: 2.5, weight: 1, color: '#000', fillColor: color, fillOpacity: 1, className: 'trail-el' })
        .bindTooltip(esc(new Date(p.t).toLocaleString()), { direction: 'top', className: 'trail-el' }).addTo(trailsLayer);
    }
  }
}

async function loadHistorySettings() {
  const st = await api('GET', 'api/history/settings');
  $('#history-enabled').checked = st.enabled;
  $('#history-retention').value = String(st.retention_hours);
  if (!$('#history-retention').value) $('#history-retention').value = '24';
  $('#history-stats').textContent = st.enabled
    ? `Recording. Stored: ${st.tracks || 0} device(s), ${st.points || 0} points, ${bytes(st.bytes || 0)}.`
    : `Recording is off.${st.points ? ` Stored from before: ${st.tracks} device(s), ${st.points} points.` : ''}`;
}

// ---- history export ----

function exportRange() {
  // The inputs hold minutes: To includes its whole minute.
  const since = new Date($('#export-since').value), until = new Date(new Date($('#export-until').value).getTime() + 59999);
  if (isNaN(since) || isNaN(until) || until <= since) throw new Error('Choose a time range: From before To');
  return { since: since.toISOString(), until: until.toISOString() };
}

const exportUIDs = () => checkedIn('#export-devices');

async function loadExportDevices() {
  let range;
  try { range = exportRange(); } catch { $('#export-devices').innerHTML = ''; return; }
  const tracks = await api('GET', `api/history?since=${encodeURIComponent(range.since)}&until=${encodeURIComponent(range.until)}`);
  $('#export-summary').textContent = tracks.length ? `${plural(tracks.length, 'device')} with positions in this time range` : 'No recorded positions in this time range';
  $('#export-devices').innerHTML = tracks.map((t) => `<label class="chip" title="${esc(t.uid)} · ${plural(t.points.length, 'position')}">
    <input type="checkbox" value="${esc(t.uid)}" checked>${esc(t.callsign || t.uid)}</label>`).join('');
  for (const b of ['#export-kml', '#export-gpx', '#export-overlay']) $(b).disabled = !tracks.length;
}

function exportDownload(format) {
  const { since, until } = exportRange();
  const uids = exportUIDs();
  if (!uids.length) throw new Error('Choose at least one device');
  const q = new URLSearchParams({ format, since, until });
  // Every device ticked: export them all (devices recorded since are included).
  if (uids.length !== $('#export-devices').querySelectorAll('input').length) for (const u of uids) q.append('uid', u);
  const a = Object.assign(document.createElement('a'), { href: `api/history/export?${q}` });
  document.body.append(a);
  a.click();
  a.remove();
}

$('#export-kml').addEventListener('click', guard(() => exportDownload('kml')));
$('#export-gpx').addEventListener('click', guard(() => exportDownload('gpx')));
$('#export-since').addEventListener('change', guard(loadExportDevices));
$('#export-until').addEventListener('change', guard(loadExportDevices));

$('#export-overlay').addEventListener('click', guard(async () => {
  const range = exportRange();
  const uids = exportUIDs();
  if (!uids.length) throw new Error('Choose at least one device');
  const name = prompt('Name the overlay', '');
  if (name === null) return;
  const r = await api('POST', 'api/history/overlay', { ...range, uids, name });
  $('#history-dialog').close();
  selectTab('overlays');
  toast(`${r.name} added to Overlays. It isn't sent yet: choose its groups with Edit, then Resume sending.`);
}));

$('#history-open').addEventListener('click', guard(async () => {
  initMap();
  $('#trails-show').checked = !!(map && map.hasLayer(trailsLayer));
  $('#trails-window').value = String(trailWindow());
  await loadHistorySettings();
  // Export defaults to the trails window shown on the map.
  $('#export-until').value = localInput(new Date());
  $('#export-since').value = localInput(new Date(Date.now() - Math.min(trailWindow(), 43200) * 60000));
  $('#history-dialog').showModal();
  loadExportDevices().catch(() => {});
}));

$('#history-save').addEventListener('click', guard(async () => {
  await api('PUT', 'api/history/settings', { enabled: $('#history-enabled').checked, retention_hours: Number($('#history-retention').value) });
  await loadHistorySettings();
  toast($('#history-enabled').checked ? 'Position history is being recorded' : 'Position history recording is off');
}));

$('#history-clear').addEventListener('click', guard(async () => {
  if (!confirm('Delete all recorded position history? This cannot be undone.')) return;
  await api('DELETE', 'api/history');
  await loadHistorySettings();
  trailsLayer?.clearLayers();
  toast('History deleted');
}));

$('#trails-show').addEventListener('change', (e) => {
  if (!map) return;
  if (e.target.checked) trailsLayer.addTo(map); else map.removeLayer(trailsLayer);
});

$('#trails-window').addEventListener('change', (e) => {
  prefs.set('trails.window', Number(e.target.value));
  guard(loadTrails)();
});

// ---- replay ----
//
// One player for two kinds of replay: position trails (History → Replay
// this period), where each device moves along its trail, and CoT history
// (Messages → CoT history → Replay on map), which also brings back markers,
// shapes and routes as they were made, changed and deleted, with chat and
// alerts in a feed under the map.

const REPLAY_TICK = 100; // ms between frames while playing
const REPLAY_GAP = 5 * 60 * 1000; // don't interpolate across gaps longer than this
const REPLAY_STALE = 2 * 60 * 1000; // fade devices whose last report is older
const REPLAY_FEED = 5; // feed lines shown

let replay = null; // { layer, start, end, time, timer, draw(t), feed }

$('#replay-open').addEventListener('click', guard(async () => {
  $('#history-dialog').close();
  await openReplay();
}));

function replayMap() {
  initMap();
  if (!map) throw new Error('The map library could not be loaded');
  if (map3d) show3d(false);
  closeReplay();
}

// startReplay shows the player for r ({ layer, start, end, draw, bounds,
// feed }) and starts playing.
function startReplay(r) {
  setMapVisible(true, false);
  map.invalidateSize();
  fittedOnce = true;
  replay = { feed: [], ...r, time: r.start, timer: null };
  const slider = $('#replay-slider');
  slider.min = r.start;
  slider.max = r.end;
  slider.value = r.start;
  $('#map').classList.add('replaying');
  $('#replay-bar').hidden = false;
  $('#replay-feed').hidden = !replay.feed.length;
  map.invalidateSize();
  if (r.bounds.length) map.fitBounds(L.latLngBounds(r.bounds).pad(0.15), { maxZoom: 17 });
  setReplayTime(r.start);
  playReplay();
}

// replayTrack is a device moving along its points: a marker with its
// callsign and the path it has taken so far.
function replayTrack(layer, points, label, color) {
  const casing = L.polyline([], { color: '#000', weight: 6, opacity: 0.45, interactive: false }).addTo(layer);
  const line = L.polyline([], { color, weight: 3, opacity: 0.95, interactive: false }).addTo(layer);
  const marker = L.circleMarker([points[0].lat, points[0].lon], { radius: 8, weight: 2, color: '#000', fillColor: color, fillOpacity: 0.9 })
    .bindTooltip(esc(label), { permanent: true, direction: 'right', offset: [8, 0] });
  return (t) => {
    const pos = replayPosition(points, t);
    if (!pos) {
      marker.remove();
      line.setLatLngs([]);
      casing.setLatLngs([]);
      return;
    }
    const path = points.slice(0, pos.i + 1).map((p) => [p.lat, p.lon]);
    path.push(pos.ll);
    line.setLatLngs(path);
    casing.setLatLngs(path);
    marker.setLatLng(pos.ll).setStyle({ fillOpacity: pos.stale ? 0.35 : 0.9, opacity: pos.stale ? 0.4 : 1 });
    if (!layer.hasLayer(marker)) marker.addTo(layer);
  };
}

async function openReplay() {
  replayMap();
  const tracks = (await api('GET', `api/history?minutes=${trailWindow()}`)).filter((t) => t.points.length);
  if (!tracks.length) throw new Error('No recorded history in this time window. Turn on recording in History first.');
  const layer = L.layerGroup().addTo(map);
  const draws = tracks.map((t) => replayTrack(layer, t.points, t.callsign || t.uid, TEAM_COLORS[t.team] || '#4cc38a'));
  startReplay({
    layer,
    start: Math.min(...tracks.map((t) => t.points[0].t)),
    end: Math.max(...tracks.map((t) => t.points.at(-1).t)),
    bounds: tracks.flatMap((t) => t.points.map((p) => [p.lat, p.lon])),
    draw: (t) => draws.forEach((d) => d(t)),
  });
}

// lastAt is the index of the last item in list (sorted by .t) at or before
// t, or -1.
function lastAt(list, t) {
  let lo = 0, hi = list.length - 1, i = -1;
  while (lo <= hi) {
    const mid = (lo + hi) >> 1;
    if (list[mid].t <= t) { i = mid; lo = mid + 1; } else hi = mid - 1;
  }
  return i;
}

// replayItemLayer draws one recorded map item the way the data package view
// does, or as a dot when its XML wasn't kept.
function replayItemLayer(e) {
  const g = L.featureGroup();
  if (e.xml) {
    const doc = new DOMParser().parseFromString(e.xml, 'application/xml');
    if (!doc.querySelector('parsererror') && drawCoT(g, doc.documentElement)) return g;
  }
  if (e.lat != null) cotMarker(e).addTo(g);
  return g;
}

async function openCoTReplay() {
  const p = cotParams();
  p.delete('positions');
  replayMap();
  const data = await api('GET', 'api/cot-history/replay?' + p);
  cotLayer?.remove();
  if (!data.prior.length && !data.events.length) throw new Error('Nothing was recorded in this time range');
  if (data.truncated) toast(`Only the first ${data.events.length} events are replayed. Choose a shorter time range to see the rest.`, true);
  await loadMilsymbol().catch(() => {});

  const layer = L.layerGroup().addTo(map);
  const tracks = new Map(); // device UID -> { points, label, type }
  const items = new Map(); // map item UID -> { versions: [{ t, e, deleted }], shown }
  const feed = [];
  const bounds = [];
  const add = (e, t) => {
    if (e.lat != null) bounds.push([e.lat, e.lon]);
    if (e.sa) {
      if (!tracks.has(e.uid)) tracks.set(e.uid, { points: [], label: e.callsign || e.uid, type: e.type });
      const tr = tracks.get(e.uid);
      if (e.lat != null) tr.points.push({ t, lat: e.lat, lon: e.lon });
      if (e.callsign) tr.label = e.callsign;
      return;
    }
    if (e.deletes) {
      items.get(e.deletes)?.versions.push({ t, deleted: true });
      return;
    }
    if (e.type.startsWith('b-t-f')) {
      feed.push({ t, chat: true, who: e.from || e.callsign || '', text: e.remarks || '' });
      return;
    }
    if (e.type.startsWith('b-a')) feed.push({ t, chat: false, who: e.callsign || e.from || e.uid, text: cotKind(e.type) || e.type });
    if (!e.xml && e.lat == null) return;
    if (!items.has(e.uid)) items.set(e.uid, { versions: [], shown: null });
    items.get(e.uid).versions.push({ t, e });
  };
  for (const e of data.prior) add(e, data.since);
  for (const e of data.events) add(e, e.t);

  const draws = [...tracks.values()].filter((tr) => tr.points.length)
    .map((tr) => replayTrack(layer, tr.points, tr.label, cotColour(tr.type)));
  const drawItems = (t) => {
    for (const it of items.values()) {
      const v = it.versions[lastAt(it.versions, t)];
      const want = v && !v.deleted && !(v.e.stale && v.e.stale < t) ? v : null;
      if (want === it.shown) continue;
      if (it.shown) it.shown.layer.remove();
      if (want) {
        want.layer ||= replayItemLayer(want.e);
        want.layer.addTo(layer);
      }
      it.shown = want;
    }
  };
  const events = data.events;
  startReplay({
    layer,
    start: data.prior.length ? data.since : events[0].t,
    end: Math.max(events.at(-1)?.t || data.since, data.prior.length ? data.since + 1000 : 0),
    bounds,
    feed,
    draw: (t) => {
      draws.forEach((d) => d(t));
      drawItems(t);
    },
  });
}

// replayPosition finds where a track is at time t: the index of the last
// point at or before t and the (interpolated) position, or null before the
// track starts.
function replayPosition(points, t) {
  const i = lastAt(points, t);
  if (i < 0) return null;
  const p = points[i], n = points[i + 1];
  if (!n || n.t - p.t > REPLAY_GAP) return { i, ll: [p.lat, p.lon], stale: t - p.t > REPLAY_STALE };
  const f = (t - p.t) / (n.t - p.t);
  return { i, ll: [p.lat + (n.lat - p.lat) * f, p.lon + (n.lon - p.lon) * f], stale: false };
}

function replayClock(t) {
  return new Date(t).toLocaleString([], { month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit', second: '2-digit' });
}

function setReplayTime(t) {
  if (!replay) return;
  replay.time = Math.min(Math.max(t, replay.start), replay.end);
  $('#replay-slider').value = replay.time;
  $('#replay-time').textContent = replayClock(replay.time);
  replay.draw(replay.time);
  if (replay.feed.length) {
    const n = lastAt(replay.feed, replay.time);
    const lines = replay.feed.slice(Math.max(0, n - REPLAY_FEED + 1), n + 1);
    const key = `${n}`;
    if ($('#replay-feed').dataset.at !== key) {
      $('#replay-feed').dataset.at = key;
      $('#replay-feed').innerHTML = lines.map((l) => `<li class="${l.chat ? '' : 'replay-alert'}"><span class="mono muted">${esc(new Date(l.t).toLocaleTimeString())}</span> <span data-no-i18n><strong>${esc(l.who)}</strong>${l.chat ? ':' : ' ·'} ${esc(l.text)}</span></li>`).join('')
        || '<li class="muted">No chat or alerts yet</li>';
    }
  }
}

function playReplay() {
  if (!replay) return;
  if (replay.time >= replay.end) setReplayTime(replay.start); // play again from the start
  clearInterval(replay.timer);
  replay.timer = setInterval(() => {
    const next = replay.time + Number($('#replay-speed').value) * REPLAY_TICK;
    setReplayTime(next);
    if (next >= replay.end) pauseReplay();
  }, REPLAY_TICK);
  $('#replay-play').textContent = '❚❚';
}

function pauseReplay() {
  if (!replay) return;
  clearInterval(replay.timer);
  replay.timer = null;
  $('#replay-play').textContent = '▶';
}

function closeReplay() {
  if (!replay) return;
  pauseReplay();
  replay.layer.remove();
  replay = null;
  $('#map').classList.remove('replaying');
  $('#replay-bar').hidden = true;
  $('#replay-feed').hidden = true;
  $('#replay-feed').innerHTML = '';
  delete $('#replay-feed').dataset.at;
  map?.invalidateSize();
}

$('#replay-play').addEventListener('click', () => (replay?.timer ? pauseReplay() : playReplay()));
$('#replay-slider').addEventListener('input', (e) => setReplayTime(Number(e.target.value)));
$('#replay-close').addEventListener('click', closeReplay);

// ---- data packages on the map ----
//
// A package is fetched like a download and drawn in the browser: CoT items
// (markers, routes, polylines, polygons, rectangles, circles) and any KML,
// KMZ or GeoJSON inside it. Each shown package is an overlay.

const packageLayers = new Map(); // hash -> { name, layer }
let packagesByHash = {};
let overlaysByHash = {}; // overlays' data packages, labelled as overlays on the map

function rememberPackages() {
  prefs.set('map.packages', [...packageLayers.keys()]);
}

function forgetPackage(hash) {
  const p = packageLayers.get(hash);
  if (p) {
    map?.removeLayer(p.layer);
    layersControl?.removeLayer(p.layer);
    delete overlayLayers[p.name];
    packageLayers.delete(hash);
  }
  rememberPackages();
}

async function showPackage(hash, { quiet = false } = {}) {
  initMap();
  if (!map) throw new Error('The map library could not be loaded');
  if (packageLayers.has(hash)) {
    const p = packageLayers.get(hash);
    p.layer.addTo(map);
    if (!quiet) fitLayer(p.layer);
    return;
  }
  const r = await fetch(`/Marti/sync/content?hash=${encodeURIComponent(hash)}`);
  if (!r.ok) throw new Error(`Could not fetch the package (${r.status})`);
  const meta = overlaysByHash[hash] || packagesByHash[hash];
  const fileName = meta?.name || r.headers.get('content-disposition')?.match(/filename="?([^";]+)"?/)?.[1] || hash.slice(0, 12);
  const layer = L.featureGroup();
  await loadMilsymbol().catch(() => {}); // without it, units are drawn as coloured dots
  const count = await drawFile(layer, fileName, new Uint8Array(await r.arrayBuffer()));
  if (!count) {
    if (!quiet) toast(`${fileName} has nothing to show on a map`, true);
    forgetPackage(hash);
    return;
  }
  let name = meta?.label || `Package: ${fileName}`;
  if (Object.prototype.hasOwnProperty.call(overlayLayers, name)) name += ` (${hash.slice(0, 6)})`;
  packageLayers.set(hash, { name, layer });
  overlayLayers[name] = layer;
  layersControl.addOverlay(layer, name);
  layer.addTo(map);
  rememberPackages();
  if (!quiet) {
    fitLayer(layer);
    toast(`${meta?.label ? meta.label.replace(/^Overlay: /, '') : fileName}: ${count} item${count === 1 ? '' : 's'} on the map`);
  }
}

function fitLayer(layer) {
  setMapVisible(true, false);
  // The panel may have just been unhidden (phones); measure it before fitting,
  // and stop the first device update from moving the view away.
  map.invalidateSize();
  fittedOnce = true;
  const b = layer.getBounds();
  if (b.isValid()) map.fitBounds(b.pad(0.2), { maxZoom: 17 });
}

const isZip = (b) => b[0] === 0x50 && b[1] === 0x4b;
const text = (b) => new TextDecoder().decode(b);

// drawFile adds whatever it understands in one file (recursing into zips)
// and returns how many items it drew.
async function drawFile(layer, name, bytes) {
  const lower = name.toLowerCase();
  if (isZip(bytes)) {
    if (!window.JSZip) throw new Error('The zip library could not be loaded');
    const zip = await JSZip.loadAsync(bytes);
    let n = 0;
    for (const f of Object.values(zip.files)) {
      if (f.dir || /(^|\/)manifest\.xml$/i.test(f.name) || !/\.(cot|xml|kml|kmz|geojson|json|zip)$/i.test(f.name)) continue;
      n += await drawFile(layer, f.name, await f.async('uint8array'));
    }
    return n;
  }
  if (/\.(geo)?json$/.test(lower)) {
    try { return drawGeoJSON(layer, JSON.parse(text(bytes))); } catch { return 0; }
  }
  const doc = new DOMParser().parseFromString(text(bytes), 'application/xml');
  if (doc.querySelector('parsererror')) return 0;
  const root = doc.documentElement;
  if (root.localName === 'kml' && window.toGeoJSON) return drawGeoJSON(layer, toGeoJSON.kml(doc));
  if (root.localName === 'event') return drawCoT(layer, root);
  if (root.localName === 'events' || root.querySelector('event')) {
    let n = 0;
    for (const ev of doc.querySelectorAll('event')) n += drawCoT(layer, ev);
    return n;
  }
  return 0;
}

// ATAK stores colours as signed 32-bit ARGB integers.
function argb(v, fallback) {
  const n = Number(v);
  if (v == null || v === '' || !Number.isFinite(n)) return fallback;
  const u = n >>> 0;
  return { color: '#' + (u & 0xffffff).toString(16).padStart(6, '0'), opacity: ((u >>> 24) & 0xff) / 255 };
}

function cotPopup(title, type, remarks) {
  return `<strong>${esc(title)}</strong><br><span class="muted mono">${esc(type)}</span>${remarks ? `<br>${esc(remarks)}` : ''}`;
}

function drawCoT(layer, ev) {
  const type = ev.getAttribute('type') || '';
  if (type.startsWith('t-x-') || type === 'b-t-f' || type.startsWith('b-f-t')) return 0; // control, chat, file transfers
  const detail = ev.querySelector('detail');
  const pt = ev.querySelector(':scope > point');
  const lat = Number(pt?.getAttribute('lat')), lon = Number(pt?.getAttribute('lon'));
  const title = detail?.querySelector('contact')?.getAttribute('callsign') || ev.getAttribute('uid') || type;
  const remarks = detail?.querySelector('remarks')?.textContent?.trim() || '';
  const stroke = argb(detail?.querySelector('strokeColor')?.getAttribute('value'), { color: '#ffff00', opacity: 1 });
  const fill = argb(detail?.querySelector('fillColor')?.getAttribute('value'), null);
  const weight = Number(detail?.querySelector('strokeWeight')?.getAttribute('value')) || 3;
  const style = { color: stroke.color, opacity: stroke.opacity || 1, weight, fillColor: fill?.color || stroke.color, fillOpacity: fill ? fill.opacity : 0 };
  const popup = cotPopup(title, type, remarks);

  // Shapes and routes list their vertices as <link point="lat,lon,hae">.
  const verts = [...(detail?.querySelectorAll('link[point]') || [])]
    .map((l) => l.getAttribute('point').split(',').map(Number)).filter(([a, b]) => Number.isFinite(a) && Number.isFinite(b)).map(([a, b]) => [a, b]);
  const ellipse = detail?.querySelector('shape ellipse');
  let item = null;
  if (ellipse && Number.isFinite(lat)) {
    item = L.circle([lat, lon], { radius: Number(ellipse.getAttribute('major')) || 1, ...style });
  } else if (verts.length >= 2) {
    const closed = type === 'u-d-r' || detail?.querySelector('closed')?.getAttribute('value') === 'true' ||
      (verts.length > 2 && verts[0][0] === verts.at(-1)[0] && verts[0][1] === verts.at(-1)[1]) || /^u-d-f/.test(type) && fill;
    item = closed ? L.polygon(verts, style) : L.polyline(verts, type.startsWith('b-m-r') ? { ...style, dashArray: '8 6' } : style);
  } else if (Number.isFinite(lat) && Number.isFinite(lon) && !(lat === 0 && lon === 0)) {
    item = cotPointMarker([lat, lon], type, detail);
  }
  if (!item) return 0;
  item.bindPopup(popup);
  if (item instanceof L.Marker || (item instanceof L.CircleMarker && !(item instanceof L.Circle))) {
    item.bindTooltip(esc(title), { permanent: true, direction: 'right', offset: item instanceof L.Marker ? [0, 0] : [8, 0] });
  } else {
    item.bindTooltip(esc(title), { sticky: true });
  }
  item.addTo(layer);
  return 1;
}

// cotPointMarker draws a point the way ATAK does: MIL-STD-2525 symbols for
// a-* types, coloured dots for spot map markers, and a pin in the marker's
// colour for everything else (waypoints, custom icon sets we don't have).
function cotPointMarker(ll, type, detail) {
  const iconset = detail?.querySelector('usericon')?.getAttribute('iconsetpath') || '';
  const color = argb(detail?.querySelector('color')?.getAttribute('argb'), null)?.color;
  const spot = type.startsWith('b-m-p-s-m') || iconset.startsWith('COT_MAPPING_SPOTMAP');
  const sidc = !spot && (iconset === '' || iconset.startsWith('COT_MAPPING_2525')) ? cotToSIDC(type) : null;
  if (sidc && window.ms) {
    try {
      const sym = new ms.Symbol(sidc, { size: 22 });
      if (sym.isValid()) {
        const { width, height } = sym.getSize();
        const a = sym.getAnchor();
        return L.marker(ll, { icon: L.icon({
          iconUrl: sym.asCanvas().toDataURL(), iconSize: [width, height], iconAnchor: [a.x, a.y],
          tooltipAnchor: [width - a.x + 2, height / 2 - a.y], popupAnchor: [0, -a.y],
        }) });
      }
    } catch { /* fall through to a plain marker */ }
  }
  if (spot) return L.circleMarker(ll, { radius: 7, weight: 2, color: '#000', fillColor: color || '#ffffff', fillOpacity: 0.95 });
  if (sidc) return L.circleMarker(ll, { radius: 7, weight: 2, color: '#000', fillColor: cotAffiliationColor(type), fillOpacity: 0.9 });
  return L.marker(ll, { icon: pinIcon(color && color !== '#ffffff' ? color : '#ffd24c') });
}

// cotToSIDC maps a CoT atom type (a-f-G-U-C-I) to a 2525B symbol code
// (SFGPUCI--------).
function cotToSIDC(type) {
  const p = type.split('-');
  if (p[0] !== 'a' || p.length < 3) return null;
  const aff = { f: 'F', h: 'H', u: 'U', n: 'N', a: 'A', s: 'S', j: 'J', k: 'K', p: 'P', o: 'U', x: 'U' }[p[1]] || 'U';
  const dim = 'PAGSUF'.includes(p[2]) ? p[2] : 'G';
  const fn = p.slice(3).join('').toUpperCase().replace(/[^A-Z0-9]/g, '');
  return 'S' + aff + dim + 'P' + (fn + '------').slice(0, 6) + '-----';
}

function pinIcon(color) {
  const svg = `<svg xmlns="http://www.w3.org/2000/svg" width="22" height="30" viewBox="0 0 22 30"><path d="M11 29S2 17.5 2 11a9 9 0 0 1 18 0c0 6.5-9 18-9 18z" fill="${color}" stroke="#000" stroke-width="1.5"/><circle cx="11" cy="11" r="3.5" fill="#000" fill-opacity=".5"/></svg>`;
  return L.divIcon({ className: 'pin-icon', html: svg, iconSize: [22, 30], iconAnchor: [11, 29], tooltipAnchor: [10, -18], popupAnchor: [0, -26] });
}

// The 2525 symbol library is large, so it loads the first time a package is shown.
let milsymbolLoading = null;
function loadMilsymbol() {
  if (window.ms) return Promise.resolve();
  milsymbolLoading ||= new Promise((resolve, reject) => {
    const s = document.createElement('script');
    s.src = 'vendor/milsymbol.js';
    s.onload = resolve;
    s.onerror = () => { milsymbolLoading = null; reject(new Error('symbol library unavailable')); };
    document.head.appendChild(s);
  });
  return milsymbolLoading;
}

// MIL-STD-2525 affiliation colours for points without their own colour.
function cotAffiliationColor(type) {
  const aff = type.startsWith('a-') ? type[2] : '';
  return { f: '#80e0ff', a: '#80e0ff', h: '#ff8080', j: '#ff8080', k: '#ff8080', n: '#aaffaa', u: '#ffff80', p: '#ffff80' }[aff] || '#ffd24c';
}

function drawGeoJSON(layer, gj) {
  let n = 0;
  L.geoJSON(gj, {
    style: (f) => {
      const p = f.properties || {};
      return { color: p.stroke || '#ffd24c', weight: p['stroke-width'] || 3, opacity: p['stroke-opacity'] ?? 1, fillColor: p.fill || p.stroke || '#ffd24c', fillOpacity: p['fill-opacity'] ?? 0.2 };
    },
    pointToLayer: (f, ll) => L.circleMarker(ll, { radius: 7, weight: 2, color: '#000', fillColor: f.properties?.['marker-color'] || '#ffd24c', fillOpacity: 0.9 }),
    onEachFeature: (f, l) => {
      n++;
      const p = f.properties || {};
      if (p.name) l.bindTooltip(esc(p.name), f.geometry?.type === 'Point' ? { permanent: true, direction: 'right', offset: [8, 0] } : { sticky: true });
      const desc = typeof p.description === 'string' ? p.description.replace(/<[^>]*>/g, ' ').trim() : '';
      l.bindPopup(`<strong>${esc(p.name || 'Feature')}</strong>${desc ? `<br>${esc(desc)}` : ''}`);
    },
  }).eachLayer((l) => l.addTo(layer));
  return n;
}

// Drag the panel's left edge to resize it.
(() => {
  const handle = $('#map-resize');
  const saved = prefs.get('map.width', null);
  if (saved) document.documentElement.style.setProperty('--map-w', saved + 'px');
  handle.addEventListener('pointerdown', (e) => {
    handle.setPointerCapture(e.pointerId);
    handle.classList.add('dragging');
  });
  handle.addEventListener('pointermove', (e) => {
    if (!handle.classList.contains('dragging')) return;
    const w = Math.min(Math.max(window.innerWidth - e.clientX, 320), window.innerWidth - 420);
    document.documentElement.style.setProperty('--map-w', w + 'px');
    map?.invalidateSize();
  });
  handle.addEventListener('pointerup', () => {
    handle.classList.remove('dragging');
    prefs.set('map.width', parseInt(getComputedStyle(document.documentElement).getPropertyValue('--map-w'), 10) || null);
  });
})();

// The sticky map panel sits below the top bar, whose height varies.
new ResizeObserver(([e]) => {
  document.documentElement.style.setProperty('--topbar-h', Math.ceil(e.target.getBoundingClientRect().height) + 'px');
}).observe($('.topbar'));
window.addEventListener('resize', () => map?.invalidateSize());

// ---------- users ----------

let allGroups = [];
let usersByName = {};

function renderNewUserPicker() {
  const checked = new Set([...document.querySelectorAll('#new-user-groups input:checked')].map((i) => i.value));
  $('#new-user-groups').innerHTML = allGroups.map((g) => `<label class="chip" title="${esc(g.description)}">
      <input type="checkbox" name="g" value="${esc(g.name)}"${checked.has(g.name) ? ' checked' : ''}>${esc(g.name)}</label>`).join('')
    + '<button type="button" class="small" id="new-user-new-group">+ New group</button>';
}

// promptNewGroup creates a group from the Users tab and refreshes the list.
async function promptNewGroup() {
  const name = prompt('Name of the new group');
  if (!name) return null;
  await api('POST', 'api/groups', { name: name.trim() });
  allGroups = await api('GET', 'api/groups');
  toast(`Group ${name.trim()} created`);
  return name.trim();
}

// ---- two-factor login (own account) ----

async function loadTwoFactor() {
  const st = await api('GET', 'api/me/2fa');
  $('#twofa-state').innerHTML = st.enabled ? '<span class="pill ok">on</span>' : '<span class="pill">off</span>';
  $('#twofa-text').innerHTML = st.enabled
    ? `Signing in to this console asks for a code from your authenticator app. Recovery codes left: <strong>${st.recovery_left}</strong>.` +
      (st.recovery_left < 3 ? ' <span class="error">Make new recovery codes soon.</span>' : '') +
      ' Devices (ATAK, WinTAK, iTAK, TAKX) keep signing in with the password.'
    : 'Optional: after the password, also ask for a 6-digit code from an authenticator app on your phone. Devices (ATAK, WinTAK, iTAK, TAKX) are not affected.';
  $('#twofa-setup').hidden = st.enabled;
  $('#twofa-recovery').hidden = !st.enabled;
  $('#twofa-disable').hidden = !st.enabled;
}

function showRecoveryCodes(codes) {
  $('#twofa-step1').hidden = true;
  $('#twofa-step2').hidden = false;
  $('#twofa-codes').textContent = codes.join('\n');
  if (!$('#twofa-dialog').open) $('#twofa-dialog').showModal();
}

$('#twofa-setup').addEventListener('click', guard(async () => {
  const { secret, uri } = await api('POST', 'api/me/2fa/setup');
  $('#twofa-step1').hidden = false;
  $('#twofa-step2').hidden = true;
  $('#twofa-form').code.value = '';
  $('#twofa-secret').textContent = secret.match(/.{1,4}/g).join(' ');
  const box = $('#twofa-qr');
  box.innerHTML = '';
  if (window.QRCode) new QRCode(box, { text: uri, width: 200, height: 200, correctLevel: QRCode.CorrectLevel.M });
  $('#twofa-dialog').showModal();
  $('#twofa-form').code.focus();
}));

$('#twofa-form').addEventListener('submit', guard(async (e) => {
  if (e.submitter?.value !== 'enable') return; // cancel / done close the dialog
  e.preventDefault();
  const res = await api('POST', 'api/me/2fa/enable', { code: e.target.code.value });
  showRecoveryCodes(res.recovery_codes);
  loadTwoFactor();
}));

$('#twofa-copy').addEventListener('click', guard(async () => {
  await navigator.clipboard.writeText($('#twofa-codes').textContent);
  toast('Recovery codes copied');
}));

$('#twofa-download').addEventListener('click', () => {
  const name = status?.server_name || 'EdgeTAK';
  const text = `${name} recovery codes for ${$('#me').textContent}\nEach code signs you in once.\n\n${$('#twofa-codes').textContent}\n`;
  const a = document.createElement('a');
  a.href = URL.createObjectURL(new Blob([text], { type: 'text/plain' }));
  a.download = `${name}-recovery-codes.txt`;
  a.click();
  setTimeout(() => URL.revokeObjectURL(a.href), 5000);
});

// reauth asks for the password and a current code before a sensitive change.
function reauth(title, text) {
  return new Promise((resolve) => {
    const d = $('#reauth-dialog');
    const f = $('#reauth-form');
    f.reset();
    $('#reauth-title').textContent = title;
    $('#reauth-text').textContent = text;
    d.onclose = () => resolve(d.returnValue === 'ok' ? { password: f.password.value, code: f.code.value } : null);
    d.showModal();
  });
}

$('#twofa-disable').addEventListener('click', guard(async () => {
  const creds = await reauth('Turn off two-factor login', 'Your password and a current code (or a recovery code) are needed.');
  if (!creds) return;
  await api('POST', 'api/me/2fa/disable', creds);
  toast('Two-factor login turned off');
  loadTwoFactor();
}));

$('#twofa-recovery').addEventListener('click', guard(async () => {
  const creds = await reauth('New recovery codes', 'The old recovery codes stop working. Your password and a current code are needed.');
  if (!creds) return;
  const res = await api('POST', 'api/me/2fa/recovery', creds);
  showRecoveryCodes(res.recovery_codes);
  loadTwoFactor();
}));

// seenLine is a user's last device connection or web sign-in: how long
// ago (the exact time on hover) and the address it came from.
function seenLine(label, s) {
  if (!s || !s.at) return '';
  return `<div class="seen muted" title="${esc(date(s.at))}"><span>${label}</span> <span>${ago(s.at)}</span>${s.ip ? ` <span data-no-i18n>${esc(s.ip)}</span>` : ''}</div>`;
}

async function loadUsers() {
  loadTwoFactor().catch(() => {});
  const [users, groups] = await Promise.all([api('GET', 'api/users'), api('GET', 'api/groups')]);
  allGroups = groups;
  usersByName = Object.fromEntries(users.map((u) => [u.username, u]));
  renderNewUserPicker();
  $('#users-table tbody').innerHTML = users.map((u) => `<tr${u.disabled ? ' class="dim"' : ''}>
    <td><strong data-no-i18n>${esc(u.username)}</strong>${u.disabled ? ` <span class="pill bad" title="Disabled${u.disabled_by ? ' by ' + esc(u.disabled_by) : ''}${u.disabled_at ? ' on ' + esc(date(u.disabled_at)) : ''}">disabled</span>` : ''}${u.source === 'ldap' ? ` <span class="pill" title="Signs in with the directory password; groups come from the directory">directory</span>` : ''}${u.event ? ` <span class="pill" title="Event account: erased when the event ends (${esc(date(u.event_ends))})">event: ${esc(u.event)}</span>` : ''}${u.directory_missing ? ' <span class="pill warn" title="Not found in the directory at the last sync. Its certificates still work: revoke them if the person left.">not in directory</span>' : ''}</td>
    <td>${userGroupPills(u)}</td>
    <td><select class="small" data-role-user="${esc(u.username)}" aria-label="Role"${u.username === $('#me').textContent || readOnly ? ' disabled' : ''}>
      <option value="user"${!u.admin && !u.viewer ? ' selected' : ''}>User</option>
      <option value="viewer"${u.viewer ? ' selected' : ''}>Read-only administrator</option>
      <option value="admin"${u.admin ? ' selected' : ''}>Administrator</option>
    </select>${u.two_factor ? ' <span class="pill ok" title="Two-factor login is on">2FA</span>' : ''}</td>
    <td>${u.online ? `<span class="pill ok">${u.online} online</span>` : '<span class="muted">offline</span>'}${seenLine('Device', u.last_device)}${seenLine('Web sign-in', u.last_web)}</td>
    <td>${esc(date(u.created))}</td>
    <td class="actions">
      <button class="small" data-act="groups" data-user="${esc(u.username)}">Groups</button>
      ${u.source === 'ldap' ? '' : `<button class="small" data-act="password" data-user="${esc(u.username)}">Password</button>`}
      ${u.username === $('#me').textContent ? '' : `<button class="small${u.disabled ? ' primary' : ''}" data-act="disable" data-user="${esc(u.username)}" data-disabled="${!!u.disabled}" title="${u.disabled ? 'Let this user sign in and connect again' : 'Block sign-in, certificates and connections, keeping the account'}">${u.disabled ? 'Enable' : 'Disable'}</button>`}
      ${u.two_factor && u.username !== $('#me').textContent ? `<button class="small" data-act="reset2fa" data-user="${esc(u.username)}" title="For a lost phone">Reset 2FA</button>` : ''}
      ${u.disabled ? '' : `<button class="small" data-act="qr" data-user="${esc(u.username)}" title="ATAK quick-connect QR code for this user">QR</button>`}
      <button class="small" data-act="package" data-user="${esc(u.username)}" title="Connection data package for this user">Package</button>
      <button class="small" data-act="p12" data-user="${esc(u.username)}">Issue .p12</button>
      <button class="small danger" data-act="delete" data-user="${esc(u.username)}">Delete</button>
    </td></tr>`).join('') || emptyRow(6, 'No users');
}

$('#user-form').addEventListener('submit', guard(async (e) => {
  e.preventDefault();
  const f = new FormData(e.target);
  await api('POST', 'api/users', {
    username: f.get('username'), password: f.get('password'), groups: f.getAll('g'), admin: f.get('role') === 'admin', viewer: f.get('role') === 'viewer',
  });
  e.target.reset();
  toast('User created');
  loadUsers();
}));

$('#new-user-groups').addEventListener('click', guard(async (e) => {
  if (e.target.id !== 'new-user-new-group') return;
  const name = await promptNewGroup();
  renderNewUserPicker();
  if (name) {
    const box = [...document.querySelectorAll('#new-user-groups input')].find((i) => i.value === name);
    if (box) box.checked = true;
  }
}));

// ---- per-user groups dialog ----

let dialogUser = null;

function userDirection(u, group) {
  if ((u.groups || []).includes(group)) return 'both';
  if ((u.groups_in || []).includes(group)) return 'in';
  if ((u.groups_out || []).includes(group)) return 'out';
  return '';
}

function renderGroupsDialog(selected) {
  $('#groups-dialog-list').innerHTML = allGroups.map((g) => {
    const cur = selected[g.name] || '';
    const opt = (v, label) => `<option value="${v}"${cur === v ? ' selected' : ''}>${label}</option>`;
    return `<div class="group-row">
      <div><strong>${esc(g.name)}</strong>${g.description ? `<div class="muted">${esc(g.description)}</div>` : ''}</div>
      <select data-group="${esc(g.name)}">${opt('', 'not a member')}${opt('both', 'in + out')}${opt('in', 'in (receive only)')}${opt('out', 'out (send only)')}</select>
    </div>`;
  }).join('') || '<p class="muted">No groups yet. Create one with "+ New group".</p>';
}

function dialogSelections() {
  return Object.fromEntries([...document.querySelectorAll('#groups-dialog-list select')].map((s) => [s.dataset.group, s.value]));
}

function openGroupsDialog(username) {
  const u = usersByName[username];
  dialogUser = username;
  $('#groups-dialog-title').textContent = `Groups for ${username}`;
  renderGroupsDialog(Object.fromEntries(allGroups.map((g) => [g.name, userDirection(u, g.name)])));
  $('#groups-dialog').showModal();
}

$('#groups-dialog-new').addEventListener('click', guard(async () => {
  const selected = dialogSelections();
  const name = await promptNewGroup();
  if (name) selected[name] = 'both';
  renderGroupsDialog(selected);
}));

$('#groups-dialog-form').addEventListener('submit', guard(async (e) => {
  e.preventDefault();
  const dialog = $('#groups-dialog');
  if (e.submitter?.value !== 'save') {
    dialog.close();
    return;
  }
  const sel = Object.entries(dialogSelections());
  const pick = (dir) => sel.filter(([, d]) => d === dir).map(([g]) => g);
  await api('PATCH', `api/users/${encodeURIComponent(dialogUser)}`, { groups: pick('both'), groups_in: pick('in'), groups_out: pick('out') });
  dialog.close();
  toast(`Groups updated for ${dialogUser}`);
  loadUsers();
}));

$('#users-table').addEventListener('change', guard(async (e) => {
  const sel = e.target.closest('select[data-role-user]');
  if (!sel) return;
  const user = sel.dataset.roleUser;
  const role = sel.value;
  try {
    await api('PATCH', `api/users/${encodeURIComponent(user)}`, role === 'viewer' ? { viewer: true } : { admin: role === 'admin', viewer: false });
    toast(role === 'admin' ? t(`${user} is an administrator`) : role === 'viewer' ? t(`${user} is a read-only administrator`) : t(`${user} is no longer an administrator`));
  } finally {
    loadUsers();
  }
}));

$('#users-table').addEventListener('click', guard(async (e) => {
  const b = e.target.closest('button[data-act]');
  if (!b) return;
  const user = b.dataset.user;
  const path = `api/users/${encodeURIComponent(user)}`;
  switch (b.dataset.act) {
    case 'groups':
      openGroupsDialog(user);
      return;
    case 'qr':
      qrPick = user;
      selectTab('connect');
      setTimeout(() => $('#qr-form').scrollIntoView({ block: 'center' }), 300);
      return;
    case 'package':
      connectPick = user; // preselected when the Connect tab loads
      selectTab('connect');
      return;
    case 'password': {
      const pw = prompt(`New password for ${user} (8+ characters)`);
      if (!pw) return;
      await api('PATCH', path, { password: pw });
      toast('Password changed');
      break;
    }
    case 'reset2fa':
      if (!confirm(`Turn off two-factor login for ${user}? They sign in with only their password until they set it up again.`)) return;
      await api('DELETE', `${path}/2fa`);
      toast(`Two-factor login reset for ${user}`);
      break;
    case 'disable': {
      const disable = b.dataset.disabled !== 'true';
      if (disable && !confirm(`Disable ${user}? They can't sign in, their devices are disconnected and their certificates stop working until you enable them again. Their account, groups and certificates are kept.`)) return;
      await api('PATCH', path, { disabled: disable });
      toast(disable ? `${user} disabled and disconnected` : `${user} enabled`);
      break;
    }
    case 'p12': {
      const pw = prompt(`Password to protect ${user}.p12 (blank = server trust store password)`, '');
      if (pw === null) return;
      await download('POST', `${path}/certificate`, { password: pw }, `${user}.p12`);
      toast('Certificate issued');
      return;
    }
    case 'delete':
      if (!confirm(`Delete ${user}? Their certificates will be revoked and live connections dropped.`)) return;
      await api('DELETE', path);
      toast('User deleted');
      break;
  }
  loadUsers();
}));

// ---------- sign-ups ----------

function renderChips(sel, selected) {
  const on = new Set(selected);
  $(sel).innerHTML = allGroups.map((g) => `<label class="chip" title="${esc(g.description)}">
      <input type="checkbox" name="g" value="${esc(g.name)}"${on.has(g.name) ? ' checked' : ''}><span data-no-i18n>${esc(g.name)}</span></label>`).join('')
    || '<span class="muted">No groups yet; create them in the Groups tab.</span>';
}

const checkedIn = (sel) => [...document.querySelectorAll(`${sel} input:checked`)].map((i) => i.value);

let invitesByCode = {};

async function loadSignups() {
  const [reg, groups] = await Promise.all([api('GET', 'api/registration'), api('GET', 'api/groups')]);
  allGroups = groups;
  const inviteSel = checkedIn('#invite-groups');
  renderChips('#invite-groups', inviteSel);
  renderChips('#registration-groups', reg.settings.default_groups || []);
  for (const r of document.querySelectorAll('#registration-form input[name="mode"]')) r.checked = r.value === reg.settings.mode;
  $('#register-url').textContent = reg.register_url;
  $('#register-url').href = reg.register_url;

  $('#requests-table tbody').innerHTML = reg.requests.map((q) => `<tr>
    <td><strong>${esc(q.username)}</strong></td>
    <td class="wrap">${esc(q.note) || '<span class="muted">-</span>'}</td>
    <td class="mono">${esc(q.remote)}</td>
    <td>${esc(ago(q.created))}</td>
    <td class="actions">
      <button class="small primary" data-act="approve" data-id="${esc(q.id)}" title="Creates the account in the groups for new accounts">Approve</button>
      <button class="small danger" data-act="reject" data-id="${esc(q.id)}">Reject</button>
    </td></tr>`).join('') || '<tr class="empty"><td colspan="5">No pending requests</td></tr>';

  invitesByCode = Object.fromEntries(reg.invites.map((i) => [i.code, i]));
  $('#invites-table tbody').innerHTML = reg.invites.map((i) => {
    const st = i.revoked ? '<span class="pill bad">revoked</span>' : i.usable ? '<span class="pill ok">active</span>' : '<span class="pill warn">used up / expired</span>';
    const groupsHTML = (i.groups || []).map((g) => `<span class="pill">${esc(g)}</span>`).join('') || '<span class="pill">__ANON__</span>';
    return `<tr>
    <td>${esc(i.label) || '<span class="muted">(no label)</span>'}</td>
    <td>${groupsHTML}</td>
    <td>${i.uses} / ${i.max_uses || '∞'}</td>
    <td>${i.expires && !i.expires.startsWith('0001') ? esc(date(i.expires)) : 'never'}</td>
    <td>${st}</td>
    <td>${esc(ago(i.created))} by ${esc(i.created_by)}</td>
    <td class="actions">${i.usable ? `<button class="small" data-act="show" data-code="${esc(i.code)}">Link / QR</button>
      <button class="small danger" data-act="revoke" data-code="${esc(i.code)}">Revoke</button>` : ''}</td></tr>`;
  }).join('') || '<tr class="empty"><td colspan="7">No invites yet</td></tr>';
}

function showInvite(inv) {
  $('#invite-dialog-title').textContent = inv.label ? `Invite: ${inv.label}` : 'Invite link';
  $('#invite-dialog-url').textContent = inv.url;
  const box = $('#invite-qr');
  box.innerHTML = '';
  if (window.QRCode) new QRCode(box, { text: inv.url, width: 220, height: 220, correctLevel: QRCode.CorrectLevel.M });
  $('#invite-dialog').showModal();
}

$('#invite-copy').addEventListener('click', guard(async () => {
  await navigator.clipboard.writeText($('#invite-dialog-url').textContent);
  toast('Link copied');
}));

$('#invite-form').addEventListener('submit', guard(async (e) => {
  e.preventDefault();
  const f = new FormData(e.target);
  const inv = await api('POST', 'api/registration/invites', {
    label: f.get('label'), groups: checkedIn('#invite-groups'),
    max_uses: Number(f.get('max_uses')) || 0, expires_days: Number(f.get('expires_days')) || 0,
  });
  e.target.querySelector('input[name="label"]').value = '';
  await loadSignups();
  showInvite(inv);
}));

$('#registration-form').addEventListener('submit', guard(async (e) => {
  e.preventDefault();
  const mode = new FormData(e.target).get('mode') || 'off';
  await api('PUT', 'api/registration', { mode, default_groups: checkedIn('#registration-groups') });
  toast('Sign-up settings saved');
  loadSignups();
}));

$('#tab-signups').addEventListener('click', guard(async (e) => {
  const b = e.target.closest('button[data-act]');
  if (!b) return;
  switch (b.dataset.act) {
    case 'show':
      showInvite(invitesByCode[b.dataset.code]);
      return;
    case 'revoke':
      if (!confirm('Revoke this invite? The link stops working; accounts already created stay.')) return;
      await api('DELETE', `api/registration/invites/${encodeURIComponent(b.dataset.code)}`);
      toast('Invite revoked');
      break;
    case 'approve': {
      const u = await api('POST', `api/registration/requests/${encodeURIComponent(b.dataset.id)}/approve`, {});
      toast(`Account ${u.username} created`);
      break;
    }
    case 'reject':
      if (!confirm('Reject this request?')) return;
      await api('DELETE', `api/registration/requests/${encodeURIComponent(b.dataset.id)}`);
      toast('Request rejected');
      break;
  }
  loadSignups();
}));

// ---------- groups ----------

const DIR_LABEL = { both: '', in: 'in', out: 'out' };

function userGroupPills(u) {
  const parts = [
    ...(u.groups || []).map((g) => [g, 'both']),
    ...(u.groups_in || []).map((g) => [g, 'in']),
    ...(u.groups_out || []).map((g) => [g, 'out']),
  ];
  if (!parts.length) return '<span class="pill">__ANON__</span>';
  const off = new Set(u.inactive || []);
  return parts.map(([g, d]) => {
    const dirs = d === 'both' ? ['IN', 'OUT'] : [d.toUpperCase()];
    const allOff = dirs.every((x) => off.has(`${g}:${x}`));
    const someOff = dirs.some((x) => off.has(`${g}:${x}`));
    const note = allOff ? ' <span class="muted" title="switched off by the user in their client (Channels)">off</span>' : someOff ? ' <span class="muted">partly off</span>' : '';
    return `<span class="pill"${allOff ? ' style="opacity:.55"' : ''}>${esc(g)}${d !== 'both' ? ` <span class="muted">${d}</span>` : ''}${note}</span>`;
  }).join('');
}

let groupsData = [];

// The policy pills under a group's name.
function groupPolicyPills(g) {
  const p = [];
  if (g.locked) p.push(`<span class="pill warn">🔒 ${esc(t('locked'))}</span>`);
  if (g.auto_join) p.push(`<span class="pill ok">${esc(t('auto-join'))}</span>`);
  if (g.default_access !== 'both' && (g.auto_join || g.locked)) p.push(`<span class="pill">${esc(t(g.default_access === 'in' ? 'joins in (receive)' : 'joins out (send)'))}</span>`);
  if (g.member_days) p.push(`<span class="pill">${esc(t(`members leave after ${plural(g.member_days, 'day')}`))}</span>`);
  return p.length ? `<div class="group-policies">${p.join('')}</div>` : '';
}

// ---- who sees whom ----

let visData = null;

async function loadVisibility() {
  visData = await api('GET', 'api/visibility');
  renderVisibility();
}

// visThrough: the groups through which a sees b.
const visThrough = (a, b) => b.out.filter((g) => a.in.includes(g));
const visName = (m) => (m.kind === 'user' ? m.name : t(m.name));

function renderVisibility() {
  if (!visData) return;
  const ms = visData.members.filter((m) => $('#vis-disabled').checked || !m.disabled);
  const sel = $('#vis-who');
  const cur = sel.value;
  sel.innerHTML = `<option value="">${esc(t('Everyone (table)'))}</option>`
    + ms.map((m) => `<option value="${esc(m.key)}"${m.key === cur ? ' selected' : ''}>${esc(visName(m))}</option>`).join('');
  const me = ms.find((m) => m.key === sel.value);

  if (me) {
    const others = ms.filter((m) => m !== me);
    const sees = others.filter((o) => visThrough(me, o).length);
    const seenBy = others.filter((o) => visThrough(o, me).length);
    const neither = others.filter((o) => !visThrough(me, o).length && !visThrough(o, me).length);
    // viewer sees target; back: target sees viewer too.
    const item = (o, via, back, viewer, target) => `<li><strong data-no-i18n>${esc(visName(o))}</strong> <span class="muted">${esc(t(`through ${via.join(', ')}`))}</span>${back ? '' : ` <span class="pill warn" title="${esc(t('They don\'t see each other both ways'))}">${esc(t('one way'))}</span>`}
      <span class="vis-edit">${back ? '' : `<button type="button" class="small" data-vis-add="${esc(target.key)}|${esc(viewer.key)}">${esc(t('Make two-way'))}</button>`}<button type="button" class="small" data-vis-del="${esc(viewer.key)}|${esc(target.key)}">${esc(t('Stop'))}</button></span></li>`;
    const list = (l) => (l.length ? `<ul class="vis-list">${l.join('')}</ul>` : `<p class="muted">${esc(t('Nobody'))}</p>`);
    const off = (me.off || []).map((x) => {
      const [g, dir] = x.split(':');
      return dir === 'IN' ? t(`${g} (receiving)`) : t(`${g} (sending)`);
    });
    const name = visName(me);
    $('#vis-focus').innerHTML = `
      <p class="muted">${esc(t(`Receives: ${me.in.join(', ') || '–'}`))} · ${esc(t(`Sends to: ${me.out.join(', ') || '–'}`))}${off.length ? ` · ${esc(t(`Switched off on their device: ${off.join(', ')}`))}` : ''}</p>
      <div class="vis-cols">
        <div><h3>${esc(t(`${name} sees`))} (${sees.length})</h3>${list(sees.map((o) => item(o, visThrough(me, o), visThrough(o, me).length, me, o)))}</div>
        <div><h3>${esc(t(`Sees ${name}`))} (${seenBy.length})</h3>${list(seenBy.map((o) => item(o, visThrough(o, me), visThrough(me, o).length, o, me)))}</div>
      </div>
      ${neither.length ? `<details><summary class="muted">${esc(t(`Don't see each other at all (${neither.length})`))}</summary><ul class="vis-list">${neither.map((o) => `<li><strong data-no-i18n>${esc(visName(o))}</strong>
        <span class="vis-edit"><button type="button" class="small" data-vis-add="${esc(me.key)}|${esc(o.key)}">${esc(t(`Let ${name} see them`))}</button><button type="button" class="small" data-vis-add="${esc(o.key)}|${esc(me.key)}">${esc(t(`Let them see ${name}`))}</button></span></li>`).join('')}</ul></details>` : ''}`;
  } else {
    $('#vis-focus').innerHTML = '';
  }

  if (ms.length > 60) {
    $('#vis-matrix').innerHTML = `<p class="muted">${esc(t(`The table shows up to 60; there are ${ms.length}. Choose someone above.`))}</p>`;
    return;
  }
  const focus = me ? me.key : '';
  const cls = (m) => (m.key === focus ? ' vis-focus' : '');
  $('#vis-matrix').innerHTML = `
    <p class="muted">${esc(t('Each row sees the columns with a dot. Hover a dot for the groups, click a square to change it, or choose a name to see one person.'))}</p>
    <div class="table-wrap"><table class="vis-matrix">
      <thead><tr><th></th>${ms.map((m) => `<th class="vis-col${cls(m)}"><span data-no-i18n>${esc(visName(m))}</span></th>`).join('')}</tr></thead>
      <tbody>${ms.map((a) => `<tr><th class="vis-row${cls(a)}" data-vis="${esc(a.key)}" data-no-i18n>${esc(visName(a))}</th>${ms.map((b) => {
    if (a === b) return '<td class="vis-self"></td>';
    const via = visThrough(a, b);
    const hl = a.key === focus || b.key === focus ? ' vis-hl' : '';
    const pair = `${esc(a.key)}|${esc(b.key)}`;
    return via.length ? `<td class="vis-yes${hl}" data-vis-del="${pair}" title="${esc(t(`${visName(a)} sees ${visName(b)} through ${via.join(', ')}`))}">●</td>` : `<td class="vis-no${hl}" data-vis-add="${pair}"></td>`;
  }).join('')}</tr>`).join('')}</tbody>
    </table></div>`;
}

$('#vis-who').addEventListener('change', renderVisibility);
$('#vis-disabled').addEventListener('change', renderVisibility);
$('#vis-card').addEventListener('click', (e) => {
  const el = e.target.closest('[data-vis-add],[data-vis-del]');
  if (!el || readOnly) return;
  const add = !!el.dataset.visAdd;
  const [viewer, target] = (el.dataset.visAdd || el.dataset.visDel).split('|');
  openVisEdit(viewer, target, add);
});

$('#vis-matrix').addEventListener('click', (e) => {
  const th = e.target.closest('th[data-vis]');
  if (!th) return;
  $('#vis-who').value = th.dataset.vis;
  renderVisibility();
  $('#vis-card').scrollIntoView({ block: 'start', behavior: 'smooth' });
});

// ---- changing who sees whom ----

let visEdit = null; // { viewer, target, add, options }

// visWhyFixed says why m's groups can't be changed here ('' if they can).
function visWhyFixed(m) {
  if (m.kind === 'user') {
    if (m.fixed === 'directory') return t(`${m.name} gets their groups from the directory`);
    if (m.fixed === 'event') return t(`${m.name} is an event account: its groups come from its event`);
    return '';
  }
  if (m.kind === 'anonymous') return t('Anonymous devices are always in the anonymous group');
  return t(`Change ${visName(m)}'s groups in its own settings`);
}

function openVisEdit(viewerKey, targetKey, add) {
  const ms = visData.members;
  const viewer = ms.find((m) => m.key === viewerKey);
  const target = ms.find((m) => m.key === targetKey);
  if (!viewer || !target || viewer === target) return;
  const locked = new Set(visData.locked || []);
  const vFixed = visWhyFixed(viewer);
  const tFixed = visWhyFixed(target);
  const vName = visName(viewer);
  const tName = visName(target);
  const options = []; // { label, changes, other }
  const notes = [];
  if (add) {
    if (!vFixed) {
      for (const g of target.out) {
        if (!locked.has(g)) options.push({ label: t(`${vName} receives ${g}`), changes: [{ user: viewer.name, group: g, in: true }] });
      }
    }
    if (!tFixed) {
      for (const g of viewer.in) {
        if (!locked.has(g)) options.push({ label: t(`${tName} sends to ${g}`), changes: [{ user: target.name, group: g, out: true }] });
      }
    }
    if (!vFixed && !tFixed) {
      for (const g of visData.groups) {
        if (!locked.has(g) && !target.out.includes(g) && !viewer.in.includes(g)) {
          options.push({ other: true, label: t(`${vName} receives and ${tName} sends to ${g}`), changes: [{ user: viewer.name, group: g, in: true }, { user: target.name, group: g, out: true }] });
        }
      }
    }
  } else {
    // Every group that carries the link has to stop carrying it.
    for (const g of visThrough(viewer, target)) {
      const ways = [];
      if (locked.has(g)) {
        notes.push(t(`${g} is locked: unlock it in its policies to change it`));
        continue;
      }
      if (!vFixed) ways.push({ label: t(`${vName} stops receiving ${g}`), change: { user: viewer.name, group: g, in: false } });
      if (!tFixed) ways.push({ label: t(`${tName} stops sending to ${g}`), change: { user: target.name, group: g, out: false } });
      if (ways.length) options.push({ group: g, ways });
    }
  }
  for (const why of [vFixed, tFixed]) if (why) notes.push(why);
  visEdit = { viewer, target, add, options };
  $('#vis-edit-title').textContent = add ? t(`Let ${vName} see ${tName}`) : t(`Stop ${vName} seeing ${tName}`);
  const radio = (name, i, label, checked) => `<label class="check"><input type="radio" name="${name}" value="${i}"${checked ? ' checked' : ''}> <span data-no-i18n>${esc(label)}</span></label>`;
  let body = '';
  if (add) {
    const main = options.filter((o) => !o.other);
    const other = options.filter((o) => o.other);
    body = main.map((o) => radio('opt', options.indexOf(o), o.label, o === options[0])).join('')
      + (other.length ? `<details${main.length ? '' : ' open'}><summary class="muted">${esc(t('Through another group'))}</summary>${other.map((o) => radio('opt', options.indexOf(o), o.label, !main.length && o === other[0])).join('')}</details>` : '');
  } else {
    body = options.map((o, i) => `<fieldset class="vis-group"><legend data-no-i18n>${esc(o.group)}</legend>${o.ways.map((w, j) => radio(`g${i}`, j, w.label, j === 0)).join('')}</fieldset>`).join('');
  }
  const possible = add ? options.length > 0 : options.length > 0 && notes.length === 0;
  $('#vis-edit-body').innerHTML = (body || '') + (notes.length ? `<ul class="vis-notes">${notes.map((n) => `<li>${esc(n)}</li>`).join('')}</ul>` : '')
    + (!options.length ? `<p class="muted">${esc(t('There is no way to change this here.'))}</p>` : '');
  $('#vis-edit-apply').disabled = !possible;
  $('#vis-edit-effects').innerHTML = '';
  $('#vis-edit-dialog').showModal();
  if (possible) visPreview();
}

function visEditChanges() {
  const f = $('#vis-edit-form');
  if (visEdit.add) {
    const o = visEdit.options[Number(f.querySelector('input[name="opt"]:checked')?.value)];
    return o ? o.changes : [];
  }
  return visEdit.options.map((o, i) => o.ways[Number(f.querySelector(`input[name="g${i}"]:checked`)?.value)]?.change).filter(Boolean);
}

// visPreview shows what else the chosen change would change.
async function visPreview() {
  const changes = visEditChanges();
  if (!changes.length) return;
  const after = await api('POST', 'api/visibility/preview', { changes });
  const before = visData.members;
  const key = (m) => m.key;
  const am = new Map(after.members.map((m) => [key(m), m]));
  const lines = [];
  for (const a of before) {
    for (const b of before) {
      if (a === b) continue;
      const was = visThrough(a, b).length > 0;
      const a2 = am.get(a.key);
      const b2 = am.get(b.key);
      if (!a2 || !b2) continue;
      const now = visThrough(a2, b2).length > 0;
      if (was === now || (a.key === visEdit.viewer.key && b.key === visEdit.target.key)) continue;
      lines.push(now ? t(`${visName(a)} will also see ${visName(b)}`) : t(`${visName(a)} will no longer see ${visName(b)}`));
    }
  }
  $('#vis-edit-effects').innerHTML = lines.length
    ? `<p><strong>${esc(t(`This also changes ${lines.length} other links:`))}</strong></p><ul class="vis-list">${lines.slice(0, 20).map((l) => `<li>${esc(l)}</li>`).join('')}</ul>${lines.length > 20 ? `<p class="muted">${esc(t(`and ${lines.length - 20} more`))}</p>` : ''}`
    : `<p class="muted">${esc(t('Nothing else changes.'))}</p>`;
}

$('#vis-edit-form').addEventListener('change', () => visPreview().catch((e) => { $('#vis-edit-effects').innerHTML = `<p class="error">${esc(e.message)}</p>`; }));

$('#vis-edit-dialog').addEventListener('close', guard(async () => {
  if ($('#vis-edit-dialog').returnValue !== 'apply' || !visEdit) return;
  const changes = visEditChanges();
  if (!changes.length) return;
  visData = await api('POST', 'api/visibility/change', { changes });
  renderVisibility();
  toast(visEdit.add ? t(`${visName(visEdit.viewer)} now sees ${visName(visEdit.target)}`) : t(`${visName(visEdit.viewer)} no longer sees ${visName(visEdit.target)}`));
  loadGroups();
}));

async function loadGroups() {
  loadVisibility().catch(() => {});
  const [groups, users] = await Promise.all([api('GET', 'api/groups'), api('GET', 'api/users')]);
  groupsData = groups;
  const userOptions = users.map((u) => `<option value="${esc(u.username)}">${esc(u.username)}</option>`).join('');
  $('#groups-table tbody').innerHTML = groups.map((g) => {
    const members = g.members.map((m) => {
      const leaves = m.expires ? t(`leaves ${new Date(m.expires).toLocaleDateString()}`) : '';
      return `<span class="member pill"${leaves ? ` title="${esc(leaves)}"` : ''}>${esc(m.username)}${DIR_LABEL[m.direction] ? ` <span class="dir">${DIR_LABEL[m.direction]}</span>` : ''}${g.locked ? (m.expires ? ' <span class="dir">⏱</span>' : '') : `<button class="until${m.expires ? ' set' : ''}" title="${esc(leaves || t('Set when they leave the group'))}" data-until="${esc(m.username)}" data-group="${esc(g.name)}" data-current="${esc(m.until || '')}">⏱</button><button title="Remove from group" data-remove="${esc(m.username)}" data-group="${esc(g.name)}">×</button>`}</span>`;
    }).join('');
    const implicit = g.builtin ? '<div class="muted">Also: users without groups and plaintext TCP clients</div>' : '';
    return `<tr>
      <td><strong>${esc(g.name)}</strong>${g.description ? `<div class="muted">${esc(g.description)}</div>` : ''}${groupPolicyPills(g)}</td>
      <td>${members || '<span class="muted">no members</span>'}${implicit}</td>
      <td>${g.locked ? '<span class="muted">locked</span>' : `<form class="addmember" data-group="${esc(g.name)}">
        <select name="user" required><option value="">user…</option>${userOptions}</select>
        <select name="direction"><option value="both">in + out</option><option value="in">in (receive)</option><option value="out">out (send)</option></select>
        <button class="small" type="submit">Add</button>
      </form>`}</td>
      <td>${g.online}</td>
      <td>${esc(g.created)}</td>
      <td class="actions">
        <button class="small" data-act="policy" data-group="${esc(g.name)}">Policies</button>
        ${g.locked ? '' : `<button class="small" data-act="describe" data-group="${esc(g.name)}" data-desc="${esc(g.description)}">Description</button>
        ${g.builtin ? '' : `<button class="small" data-act="rename" data-group="${esc(g.name)}">Rename</button>
        <button class="small danger" data-act="delete" data-group="${esc(g.name)}">Delete</button>`}`}
      </td></tr>`;
  }).join('') || emptyRow(6, 'No groups');
}

$('#group-form').addEventListener('submit', guard(async (e) => {
  e.preventDefault();
  const f = new FormData(e.target);
  await api('POST', 'api/groups', { name: f.get('name'), description: f.get('description') });
  e.target.reset();
  toast('Group created');
  loadGroups();
}));

$('#groups-table').addEventListener('submit', guard(async (e) => {
  e.preventDefault();
  const form = e.target.closest('form.addmember');
  const f = new FormData(form);
  if (!f.get('user')) return;
  await api('PUT', `api/groups/${encodeURIComponent(form.dataset.group)}/members/${encodeURIComponent(f.get('user'))}`, { direction: f.get('direction') });
  toast(`${f.get('user')} added to ${form.dataset.group}`);
  loadGroups();
}));

$('#groups-table').addEventListener('click', guard(async (e) => {
  const b = e.target.closest('button');
  if (!b || b.closest('form.addmember')) return; // a button with no type is 'submit' outside forms too
  const group = b.dataset.group;
  const path = `api/groups/${encodeURIComponent(group)}`;
  if (b.dataset.act === 'policy') return openGroupPolicy(group);
  if (b.dataset.until) return openUntil(b.dataset.until, group, b.dataset.current);
  if (b.dataset.remove) {
    await api('DELETE', `${path}/members/${encodeURIComponent(b.dataset.remove)}`);
    toast(`${b.dataset.remove} removed from ${group}`);
  } else if (b.dataset.act === 'describe') {
    const d = prompt(`Description for ${group}`, b.dataset.desc);
    if (d === null) return;
    await api('PATCH', path, { description: d });
  } else if (b.dataset.act === 'rename') {
    const n = prompt(`New name for ${group}. Members, data packages and missions follow the rename.`, group);
    if (!n || n === group) return;
    await api('PATCH', path, { name: n });
    toast('Group renamed');
  } else if (b.dataset.act === 'delete') {
    if (!confirm(`Delete group ${group}? Its members lose access to what it shares.`)) return;
    await api('DELETE', path);
    toast('Group deleted');
  } else {
    return;
  }
  loadGroups();
}));

// ---- when a member leaves a group ----

let untilFor = null;

function openUntil(user, group, current) {
  untilFor = { user, group };
  $('#until-title').textContent = t(`When ${user} leaves ${group}`);
  const f = $('#until-form');
  const d = current ? new Date(current) : new Date(Date.now() + 7 * 86400000);
  f.until.value = `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, '0')}-${String(d.getDate()).padStart(2, '0')}`;
  const now = new Date();
  f.until.min = `${now.getFullYear()}-${String(now.getMonth() + 1).padStart(2, '0')}-${String(now.getDate()).padStart(2, '0')}`;
  $('#until-clear').hidden = !current;
  $('#until-dialog').showModal();
}

$('#until-dialog').addEventListener('close', guard(async () => {
  const v = $('#until-dialog').returnValue;
  if (!untilFor || (v !== 'save' && v !== 'clear')) return;
  const { user, group } = untilFor;
  let until = '';
  if (v === 'save') {
    const [y, m, d] = $('#until-form').until.value.split('-').map(Number);
    until = new Date(y, m - 1, d, 23, 59, 59).toISOString().replace(/\.\d+Z$/, 'Z');
  }
  await api('PUT', `api/groups/${encodeURIComponent(group)}/members/${encodeURIComponent(user)}/until`, { until });
  toast(until ? t(`${user} leaves ${group} on ${new Date(until).toLocaleDateString()}`) : t(`${user} has no end date in ${group}`));
  loadGroups();
}));

function openGroupPolicy(name) {
  const g = groupsData.find((x) => x.name === name);
  if (!g) return;
  const f = $('#gpolicy-form');
  f.dataset.group = name;
  $('#gpolicy-name').textContent = name;
  f.default_access.value = g.default_access;
  f.auto_join.checked = g.auto_join;
  f.member_days.value = g.member_days;
  f.locked.checked = g.locked;
  // Users without groups are in the anonymous group already.
  f.querySelector('.gpolicy-members').hidden = g.builtin;
  $('#gpolicy-everyone').disabled = g.locked;
  $('#gpolicy-everyone-note').textContent = t(g.locked ? 'Unlock the group first.' : 'Every local user who isn\'t a member joins it, as New members join says.');
  $('#gpolicy-error').textContent = '';
  $('#gpolicy-dialog').showModal();
}

$('#gpolicy-form').addEventListener('submit', async (e) => {
  if (e.submitter?.value !== 'save') return;
  e.preventDefault();
  const f = e.target;
  try {
    await api('PUT', `api/groups/${encodeURIComponent(f.dataset.group)}/policy`, {
      default_access: f.default_access.value, auto_join: f.auto_join.checked && !f.querySelector('.gpolicy-members').hidden,
      member_days: f.querySelector('.gpolicy-members').hidden ? 0 : Number(f.member_days.value) || 0, locked: f.locked.checked,
    });
  } catch (err) {
    $('#gpolicy-error').textContent = err.message;
    return;
  }
  $('#gpolicy-dialog').close();
  toast('Group policies saved');
  loadGroups();
});

$('#gpolicy-everyone').addEventListener('click', guard(async () => {
  const f = $('#gpolicy-form');
  const name = f.dataset.group;
  if (!confirm(t(`Add every local user who isn't in ${name} to it?`))) return;
  const r = await api('POST', `api/groups/${encodeURIComponent(name)}/add-everyone`);
  toast(t(`${plural(r.added.length, 'user')} added to ${name}`));
  loadGroups();
}));

// ---------- server log ----------

const SLOG_PILL = { ERROR: 'bad', WARN: 'warn', INFO: '', DEBUG: '' };
let slogLast = '';

function slogQuery() {
  return `level=${encodeURIComponent($('#slog-level').value)}&q=${encodeURIComponent($('#slog-q').value.trim())}`;
}

async function loadServerLog() {
  const v = await api('GET', `api/logs?${slogQuery()}`);
  const c = v.counts_24h || {};
  $('#slog-summary').textContent = `${t(`${plural(c.error || 0, 'error')} and ${plural(c.warn || 0, 'warning')} in the last 24 hours`)}${v.started ? ' · ' + t(`kept since ${date(v.started)}`) : ''}`;
  const rows = v.entries.slice().reverse();
  const key = rows.length ? `${rows[0].seq}/${rows.length}/${slogQuery()}` : slogQuery();
  if (key === slogLast) return; // nothing new: keep the reader's place
  slogLast = key;
  $('#slog-table tbody').innerHTML = rows.map((e) => `<tr class="slog-${e.level.toLowerCase()}">
    <td class="nowrap">${esc(new Date(e.time).toLocaleString())}</td>
    <td><span class="pill ${SLOG_PILL[e.level] || ''}">${esc(t({ ERROR: 'error', WARN: 'warning', INFO: 'info', DEBUG: 'debug' }[e.level] || e.level))}</span></td>
    <td data-no-i18n>${esc(e.msg)}${e.attrs ? `<div class="muted mono slog-attrs">${esc(e.attrs)}</div>` : ''}</td></tr>`).join('')
    || emptyRow(3, t(v.matching === 0 && $('#slog-level').value !== 'info' ? 'No warnings or errors kept' : 'Nothing matches'));
  if (v.matching > v.entries.length) {
    $('#slog-table tbody').insertAdjacentHTML('beforeend', emptyRow(3, t(`Showing the newest ${v.entries.length} of ${v.matching}; download the log for all of them.`)));
  }
}

$('#slog-level').addEventListener('change', guard(loadServerLog));
$('#slog-q').addEventListener('input', () => { clearTimeout(loadServerLog.t); loadServerLog.t = setTimeout(guard(loadServerLog), 300); });
$('#slog-download').addEventListener('click', guard(() => download('GET', `api/logs/download?${slogQuery()}`, null, 'edgetak-log.txt')));

// ---------- certificates ----------

let certStatus = null;
let certCheckedAt = 0;

// Certificate warnings at the top of the Dashboard, with a way to the details.
async function dashCertIssues() {
  certCheckedAt = Date.now();
  const st = await api('GET', 'api/certs/status');
  certBadge(st);
  const issues = st.issues.filter((i) => i.level !== 'info');
  $('#dash-issues').innerHTML = issues.length ? issueList(issues) + '<p><button type="button" class="small" data-goto="certs">Open Certificates</button></p>' : '';
}

$('#dash-issues').addEventListener('click', (e) => {
  if (e.target.dataset.goto) selectTab(e.target.dataset.goto);
});

const CERT_PILL = { valid: 'ok', expiring: 'warn', expired: 'bad', revoked: 'bad', pending: '' };

function daysLeftText(d) {
  if (d < 0) return `expired ${plural(-d, 'day')} ago`;
  if (d === 0) return 'expires today';
  return `${plural(d, 'day')} left`;
}

// The server certificate can cover a dozen addresses; show a few, the rest on hover.
function hostList(hosts) {
  if (!hosts?.length) return '';
  const more = hosts.length > 4 ? ` <span title="${esc(hosts.slice(4).join('\n'))}">+${hosts.length - 4} more</span>` : '';
  return `<div class="muted mono">${esc(hosts.slice(0, 4).join(', '))}${more}</div>`;
}

const issueList = (issues) => issues.map((i) => `<div class="issue ${i.level}">${statusBadge(i.level)} <span>${esc(i.text)}</span></div>`).join('');

// The Certificates tab shows how many certificates need attention.
function certBadge(st) {
  const n = st.report.summary.attention || 0;
  const serious = st.issues.some((i) => i.level !== 'info');
  const tab = $('#tabs [data-tab="certs"]');
  let b = tab.querySelector('.tab-badge');
  if (!serious) { b?.remove(); markSections(); return; }
  if (!b) { b = document.createElement('span'); b.className = 'tab-badge'; tab.append(b); }
  const server = st.report.server.filter((c) => c.state === 'expiring' || c.state === 'expired').length;
  b.textContent = n + server;
  b.title = 'Certificates that need attention';
  markSections();
}

async function loadCerts() {
  certStatus = await api('GET', 'api/certs/status');
  const rep = certStatus.report;
  certBadge(certStatus);
  $('#cert-issues').innerHTML = issueList(certStatus.issues);
  const form = $('#cert-warn-form');
  if (!form.contains(document.activeElement)) {
    form.warn_days.value = rep.warn_days;
    form.validity_days.value = rep.validity_days;
  }
  $('#cert-validity-note').textContent = 'The validity applies to certificates issued from now on (enrollment, iTAK packages, Issue .p12); existing ones keep their dates, and devices get a new one when they enroll again.'
    + (rep.cap_days != null && rep.cap_days < rep.validity_days ? ` The certificate authority expires in ${plural(rep.cap_days, 'day')}, so new certificates end then.` : '');

  // Cells with several parts get one wrapper so phone layouts (one flex row per cell) keep them together.
  $('#server-certs-table tbody').innerHTML = rep.server.map((c) => `<tr>
      <td><div><strong>${esc(c.name)}</strong>${c.subject ? `<div class="muted">${esc(c.subject)}</div>` : ''}${hostList(c.hosts)}</div></td>
      <td>${esc(c.kind === 'ca' ? c.ports : c.ports ? 'ports ' + c.ports : '—')}</td>
      <td>${c.expires ? esc(new Date(c.expires).toLocaleDateString()) : '—'}</td>
      <td><div><span class="pill ${CERT_PILL[c.state]}">${esc(c.state)}</span>${c.expires ? `<div class="muted">${esc(daysLeftText(c.days_left))}</div>` : '<div class="muted">waiting for Let\'s Encrypt</div>'}</div></td>
      <td class="renewal"><div>${c.auto_renew ? '<span class="pill ok">automatic</span> ' : '<span class="pill">manual</span> '}<span class="muted">${esc(c.renewal)}</span></div></td>
    </tr>`).join('');

  const s = rep.summary;
  const tiles = [['Needs attention', s.attention || 0, 'attention'], ['Valid', s.valid || 0, 'valid'], [`Expiring (${rep.warn_days} days)`, s.expiring || 0, 'expiring'],
    ['Expired', s.expired || 0, 'expired'], ['Revoked', s.revoked || 0, 'revoked'], ['Replaced', s.replaced || 0, '']];
  $('#cert-tiles').innerHTML = tiles.map(([k, v, f]) => `<div class="stat${f === 'attention' && v ? ' alert' : ''}"><div class="v">${v}</div><div class="k">${esc(k)}</div></div>`).join('');
  renderCertTable();
}

function renderCertTable() {
  if (!certStatus) return;
  const filter = prefs.get('certs.filter', 'all');
  const hideReplaced = prefs.get('certs.hideReplaced', false);
  for (const b of $('#cert-filter').children) b.classList.toggle('active', b.dataset.filter === filter);
  $('#cert-hide-replaced').checked = hideReplaced;
  const certs = certStatus.report.certs.filter((c) => (filter === 'all' || (filter === 'attention' ? c.attention : c.state === filter))
    && !(hideReplaced && c.replaced && !c.in_use?.length));
  $('#certs-table tbody').innerHTML = certs.map((c) => {
    const notes = [c.replaced ? '<span class="pill" title="The same user and device enrolled again since">replaced</span>' : '',
      c.attention ? `<span class="status-icon ${c.state === 'expired' ? 'critical' : 'warning'}" title="Needs attention">${STATUS[c.state === 'expired' ? 'critical' : 'warning'][0]}</span>` : ''].join(' ');
    return `<tr class="${c.replaced && !c.attention ? 'dim' : ''}">
      <td><strong>${esc(c.common_name)}</strong></td>
      <td class="mono">${esc(c.client_uid || '—')}</td>
      <td class="mono" title="${esc(c.serial)}">${esc(c.serial.slice(0, 12))}…</td>
      <td>${esc(date(c.issued))}</td>
      <td><div>${esc(new Date(c.expires).toLocaleDateString())}${c.revoked ? '' : `<div class="muted">${esc(daysLeftText(c.days_left))}</div>`}</div></td>
      <td><div><span class="pill ${CERT_PILL[c.state]}">${esc(c.state)}</span> ${notes}</div></td>
      <td>${c.in_use?.length ? `<div><span class="pill ok">connected</span> ${esc(c.in_use.join(', '))}</div>` : '<span class="muted">—</span>'}</td>
      <td class="actions">${c.revoked ? '' : `<button class="small danger" data-revoke="${esc(c.serial)}">Revoke</button>`}</td>
    </tr>`;
  }).join('') || emptyRow(8, certStatus.report.certs.length ? 'No certificates match' : 'No certificates issued yet');
}

$('#cert-filter').addEventListener('click', (e) => {
  const f = e.target.closest('button')?.dataset.filter;
  if (!f) return;
  prefs.set('certs.filter', f);
  renderCertTable();
});
$('#cert-hide-replaced').addEventListener('change', (e) => { prefs.set('certs.hideReplaced', e.target.checked); renderCertTable(); });

$('#cert-warn-form').addEventListener('submit', guard(async (e) => {
  e.preventDefault();
  await api('PUT', 'api/certs/settings', { warn_days: Number(e.target.warn_days.value), validity_days: Number(e.target.validity_days.value) });
  e.target.querySelector('button').focus(); // leave the fields so the saved values show
  toast('Certificate settings saved');
  loadCerts();
}));

$('#certs-table').addEventListener('click', guard(async (e) => {
  const serial = e.target.dataset.revoke;
  if (!serial || !confirm('Revoke this certificate? Devices using it are disconnected and must re-enroll.')) return;
  await api('POST', `api/certs/${serial}/revoke`);
  toast('Certificate revoked');
  loadCerts();
}));

// ---------- chat log ----------

const CHAT_KIND = { all: 'All', team: 'Team', group: 'Group', direct: 'Direct' };
const roomLabel = (kind, room) => (kind === 'all' ? room : `${CHAT_KIND[kind] || kind}: ${room}`);
let chatLimit = 200;
let chatFilterTimer = null;
let chatStatus = null;
let chatRendered = ''; // what the list shows, to skip redrawing it unchanged

// Query string for the current filters (shared by the list and exports).
function chatParams() {
  const f = $('#chat-filter');
  const p = new URLSearchParams();
  for (const k of ['q', 'room', 'from']) if (f[k].value.trim()) p.set(k, f[k].value.trim());
  const range = f.range.value;
  if (range === 'custom') {
    if (f.since.value) p.set('since', new Date(f.since.value).toISOString());
    if (f.until.value) p.set('until', new Date(f.until.value).toISOString());
  } else if (Number(range) > 0) {
    p.set('since', new Date(Date.now() - Number(range) * 3600e3).toISOString());
  }
  return p;
}

function highlight(text, q) {
  if (!q) return esc(text);
  const re = new RegExp(q.replace(/[.*+?^${}()|[\]\\]/g, '\\$&'), 'gi');
  let out = '', last = 0;
  for (const m of text.matchAll(re)) {
    out += esc(text.slice(last, m.index)) + '<mark>' + esc(m[0]) + '</mark>';
    last = m.index + m[0].length;
  }
  return out + esc(text.slice(last));
}

function fillSelect(sel, items, first) {
  if (document.activeElement === sel) return; // refreshing would close an open list
  const cur = sel.value;
  sel.innerHTML = `<option value="">${esc(first)}</option>` + items.join('');
  sel.value = [...sel.options].some((o) => o.value === cur) ? cur : '';
}

async function loadChat() {
  const [st, rooms] = await Promise.all([api('GET', 'api/chat/settings'), api('GET', 'api/chat/rooms')]);
  chatStatus = st;
  $('#chat-enabled').checked = st.enabled;
  $('#chat-off').hidden = st.enabled;
  const f = $('#chat-filter');
  fillSelect(f.room, rooms.rooms.map((r) => `<option value="${esc(r.room_id)}">${esc(roomLabel(r.kind, r.room))} (${r.messages})</option>`), 'All conversations');
  fillSelect(f.from, rooms.senders.map((s) => `<option value="${esc(s.uid)}">${esc(s.callsign || s.uid)} (${s.messages})</option>`), 'Anyone');
  await loadChatMessages();
}

async function loadChatMessages() {
  const p = chatParams();
  const q = p.get('q') || '';
  p.set('limit', chatLimit);
  const res = await api('GET', 'api/chat?' + p);
  const key = p.get('q') + p.get('room') + p.get('from') + p.get('limit') + chatStatus?.bytes + JSON.stringify(res); // not "since": it moves with the clock
  if (key === chatRendered) return; // unchanged: keep selections and scroll as they are
  chatRendered = key;
  const st = chatStatus || {};
  const total = res.total;
  $('#chat-count').textContent = total ? `${plural(total, 'message')}${res.messages.length < total ? `, newest ${res.messages.length} shown` : ''}`
    + (st.bytes != null ? ` · ${fmtSize(st.bytes)} on disk` : '') : '';
  $('#chat-more').hidden = res.messages.length >= total;
  let day = '';
  const rows = [];
  for (const m of res.messages) {
    const d = new Date(m.time);
    const dayText = d.toLocaleDateString(undefined, { weekday: 'short', year: 'numeric', month: 'short', day: 'numeric' });
    if (dayText !== day) { day = dayText; rows.push(`<div class="chat-day">${esc(dayText)}</div>`); }
    rows.push(`<div class="chat-msg">
      <time datetime="${esc(m.time)}" title="${esc(d.toLocaleString())}">${esc(d.toLocaleTimeString())}</time>
      <div class="chat-body">
        <div class="chat-meta">
          <button type="button" class="linkish" data-chat-from="${esc(m.from_uid)}" title="Only messages from ${esc(m.from_callsign || m.from_uid)}"><strong>${highlight(m.from_callsign || m.from_uid, q)}</strong></button>
          ${m.username ? `<span class="muted">${highlight(m.username, q)}${m.console ? ' (console)' : ''}</span>` : ''}
          <span class="muted">→</span>
          <button type="button" class="pill chat-room ${esc(m.kind)}" data-chat-room="${esc(m.room_id)}" title="Only this conversation">${m.kind === 'all' ? '' : esc(CHAT_KIND[m.kind] || m.kind) + ': '}${highlight(m.room, q)}</button>
        </div>
        <div class="chat-text">${highlight(m.text, q) || '<span class="muted">(empty)</span>'}</div>
      </div>
    </div>`);
  }
  $('#chat-list').innerHTML = rows.join('') || `<p class="muted chat-empty">${total === 0 && !p.get('q') && !p.get('room') && !p.get('from') ? 'No messages recorded yet.' : 'No messages match.'}</p>`;
  for (const fmt of ['csv', 'json']) {
    const exp = chatParams();
    exp.set('format', fmt);
    $(`#chat-export-${fmt}`).href = 'api/chat/export?' + exp;
  }
}

$('#chat-filter').addEventListener('input', (e) => {
  const f = e.currentTarget;
  $('.chat-custom').hidden = f.range.value !== 'custom';
  chatLimit = 200;
  clearTimeout(chatFilterTimer);
  chatFilterTimer = setTimeout(guard(() => loadChatMessages()), e.target.name === 'q' ? 300 : 0);
});
$('#chat-filter').addEventListener('submit', (e) => e.preventDefault());

$('#chat-list').addEventListener('click', (e) => {
  const b = e.target.closest('[data-chat-room], [data-chat-from]');
  if (!b) return;
  const f = $('#chat-filter');
  if (b.dataset.chatRoom != null) f.room.value = b.dataset.chatRoom;
  if (b.dataset.chatFrom != null) f.from.value = b.dataset.chatFrom;
  chatLimit = 200;
  guard(() => loadChatMessages())();
});

$('#chat-more').addEventListener('click', guard(async () => {
  chatLimit = Math.min(chatLimit * 2, 5000);
  await loadChatMessages();
}));

$('#chat-enabled').addEventListener('change', guard(async (e) => {
  const on = e.target.checked;
  if (on && !confirm('Record chat messages? Admins can then read every GeoChat message sent through this server, including one-to-one messages. Let your users know.')) {
    e.target.checked = false;
    return;
  }
  await api('PUT', 'api/chat/settings', { enabled: on });
  toast(on ? 'Chat recording on' : 'Chat recording off');
  loadChat();
}));

$('#chat-clear').addEventListener('click', guard(async () => {
  if (!confirm('Delete every recorded chat message? This cannot be undone. Export first if you need a copy.')) return;
  await api('DELETE', 'api/chat');
  toast('Chat log cleared');
  loadChat();
}));

// ---------- CoT history ----------
//
// Every event through the server (when recording is on), searched by type,
// time, text and the map view, and exported.

const COT_KINDS = [['t-x-d-d', 'Deletion'], ['b-t-f', 'Chat'], ['b-a-o-tbl', '911 alert'], ['b-a-o-can', 'Alert cancelled'], ['b-a-g', 'Geofence alert'], ['b-a', 'Alert'],
  ['b-m-p-s-p-i', 'Point'], ['b-m-p-w', 'Waypoint'], ['b-m-p', 'Point'], ['b-m-r', 'Route'], ['u-d-c-c', 'Circle'], ['u-d-r', 'Rectangle'], ['u-d-f', 'Shape'], ['u-d-p', 'Point'],
  ['u-d', 'Drawing'], ['u-rb-a', 'Range and bearing'], ['b-i-v', 'Video'], ['b-i-x-i', 'Image'], ['b-f-t-r', 'File'], ['a-f', 'Friendly'], ['a-h', 'Hostile'], ['a-n', 'Neutral'],
  ['a-u', 'Unknown'], ['a-p', 'Pending'], ['a-', 'Unit']];
const cotKind = (type) => (COT_KINDS.find(([p]) => type.startsWith(p)) || [, ''])[1];
const cotColour = (type) => (type.startsWith('a-f') ? '#2f80ed' : type.startsWith('a-h') ? '#eb5757' : type.startsWith('a-n') ? '#27ae60' : type.startsWith('a-u') ? '#f2c94c' : '#7c4dff');
let cotLimit = 500;
let cotEvents = [];
let cotTimer = null;
let cotLayer = null;
let cotSeq = 0;

function cotParams() {
  const f = $('#cot-filter');
  const p = new URLSearchParams();
  if (f.q.value.trim()) p.set('q', f.q.value.trim());
  const kind = f.kind.value === 'custom' ? f.type.value.trim() : f.kind.value;
  if (kind) p.set('types', kind);
  const range = f.range.value;
  if (range === 'custom') {
    if (f.since.value) p.set('since', new Date(f.since.value).toISOString());
    if (f.until.value) p.set('until', new Date(f.until.value).toISOString());
  } else if (Number(range) > 0) {
    p.set('since', new Date(Date.now() - Number(range) * 3600e3).toISOString().replace(/\.\d+Z$/, 'Z'));
  }
  if (f.positions.checked) p.set('positions', '1');
  if (f.area.checked && map) {
    const b = map.getBounds();
    const w = Math.max(-180, b.getWest()), e = Math.min(180, b.getEast());
    p.set('bbox', [w, Math.max(-90, b.getSouth()), e, Math.min(90, b.getNorth())].map((n) => n.toFixed(5)).join(','));
  }
  return p;
}

async function loadCoT() {
  const st = await api('GET', 'api/cot-history/settings');
  $('#cot-enabled').checked = st.enabled;
  if (document.activeElement !== $('#cot-days')) $('#cot-days').value = st.keep_days;
  $('#cot-off').hidden = st.enabled;
  $('#cot-count').dataset.disk = st.bytes ? fmtSize(st.bytes) : '';
  await searchCoT();
}

async function searchCoT() {
  const seq = ++cotSeq;
  const p = cotParams();
  for (const fmt of ['csv', 'kml', 'json', 'zip']) {
    const exp = new URLSearchParams(p);
    exp.set('format', fmt);
    $(`#cot-export-${fmt}`).href = 'api/cot-history/export?' + exp;
  }
  p.set('limit', cotLimit);
  const res = await api('GET', 'api/cot-history?' + p);
  if (seq !== cotSeq) return; // a newer search is on its way
  cotEvents = res.events;
  const disk = $('#cot-count').dataset.disk;
  const count = !res.total ? 'No events' : res.events.length < res.total ? `${res.total} events, newest ${res.events.length} shown` : plural(res.total, 'event');
  $('#cot-count').textContent = [count, disk && `${disk} on disk`].filter(Boolean).join(' · ');
  $('#cot-more').hidden = res.events.length >= res.total || cotLimit >= 5000;
  const pos = (e) => (e.lat != null ? `${e.lat.toFixed(5)}, ${e.lon.toFixed(5)}` : '');
  $('#cot-table tbody').innerHTML = res.events.map((e, i) => {
    const d = new Date(e.t);
    // Chat has no callsign of its own: its text is what matters.
    const name = e.callsign || (e.type.startsWith('b-t-f') ? '' : e.uid);
    return `<tr>
      <td title="${esc(d.toLocaleString())}">${esc(d.toLocaleTimeString())}<div class="muted">${esc(d.toLocaleDateString())}</div></td>
      <td>${esc(cotKind(e.type))}<div class="muted mono">${esc(e.type)}</div></td>
      <td><div data-no-i18n>${name ? `<strong>${esc(name)}</strong>` : ''}${e.remarks ? `<div class="${name ? 'muted ' : ''}cot-remarks">${esc(e.remarks)}</div>` : ''}</div>${e.position_report ? '<div><span class="pill">position report</span></div>' : ''}
        <div class="row-actions"><button class="small" data-cot="${i}">Details</button>${e.lat != null ? `<button class="small" data-cot-map="${i}">Show on map</button>` : ''}</div></td>
      <td data-no-i18n>${esc(e.from_callsign || '')}${e.username ? `<div class="muted">${esc(e.username)}</div>` : ''}${e.source !== 'device' ? `<div class="muted">${esc(e.source)}</div>` : ''}</td>
      <td class="mono">${esc(pos(e))}</td></tr>`;
  }).join('') || emptyRow(5, $('#cot-enabled').checked || res.total ? 'No events match' : 'No events recorded yet');
}

function cotMarker(e) {
  return L.circleMarker([e.lat, e.lon], { radius: 7, weight: 2, color: '#fff', fillColor: cotColour(e.type), fillOpacity: 0.9 })
    .bindTooltip(`<span data-no-i18n>${esc(e.callsign || e.uid)}</span> · ${esc(cotKind(e.type) || e.type)} · ${esc(new Date(e.t).toLocaleTimeString())}`, { direction: 'right' })
    .on('click', () => showCoT(e));
}

function cotOnMap(list, fit) {
  initMap();
  if (!map) return;
  if (!cotLayer) cotLayer = L.featureGroup();
  cotLayer.clearLayers();
  for (const e of list) if (e.lat != null) cotMarker(e).addTo(cotLayer);
  cotLayer.addTo(map);
  setMapVisible(true, false);
  map.invalidateSize();
  fittedOnce = true;
  if (fit && cotLayer.getLayers().length) fitLayer(cotLayer);
}

async function showCoT(e) {
  $('#cot-dialog-title').textContent = e.callsign || e.uid;
  const row = (k, v) => (v ? `<dt>${esc(k)}</dt><dd data-no-i18n>${v}</dd>` : '');
  const render = (x) => {
    $('#cot-body').innerHTML = `<dl class="kv">
        ${row('Time', esc(new Date(x.t).toLocaleString()))}
        ${row('Type', `${esc(cotKind(x.type))} <span class="mono">${esc(x.type)}</span>`)}
        ${row('UID', `<span class="mono">${esc(x.uid)}</span>`)}
        ${row('Sent by', esc(x.from_callsign || '') + (x.username ? ` <span class="muted">${esc(x.username)}</span>` : '') + (x.from_uid ? ` <span class="muted mono">${esc(x.from_uid)}</span>` : ''))}
        ${row('Source', esc(x.source))}
        ${row('Position', x.lat != null ? `${x.lat.toFixed(6)}, ${x.lon.toFixed(6)}` : '')}
        ${row('Remarks', esc(x.remarks || ''))}
      </dl>
      ${x.xml ? `<pre class="cot-xml" data-no-i18n>${esc(x.xml.replace(/></g, '>\n<'))}</pre>` : x.position_report ? '<p class="muted">Position reports are kept without their XML.</p>' : ''}`;
  };
  render(e);
  const d = $('#cot-dialog');
  if (!d.open) d.showModal();
  if (!e.position_report) {
    const full = await api('GET', `api/cot-history/event?t=${e.t}&uid=${encodeURIComponent(e.uid)}`).catch(() => null);
    if (full && d.open) render(full);
  }
}

const cotSearchSoon = (delay) => {
  cotLimit = 500;
  clearTimeout(cotTimer);
  cotTimer = setTimeout(guard(searchCoT), delay);
};
$('#cot-filter').addEventListener('input', (e) => {
  const f = e.currentTarget;
  f.querySelector('.chat-custom').hidden = f.range.value !== 'custom';
  f.type.hidden = f.kind.value !== 'custom';
  if (e.target.name === 'area' && f.area.checked) {
    initMap();
    if (map) { setMapVisible(true, false); map.invalidateSize(); }
  }
  cotSearchSoon(e.target.name === 'q' || e.target.name === 'type' ? 400 : 0);
});
$('#cot-filter').addEventListener('submit', (e) => e.preventDefault());
// Searching the map view follows the map.
document.addEventListener('edgetak:mapmoved', () => { if (currentTab === 'cot' && $('#cot-filter').area.checked) cotSearchSoon(300); });

$('#cot-table').addEventListener('click', (ev) => {
  const b = ev.target.closest('button');
  if (!b) return;
  if (b.dataset.cot) guard(() => showCoT(cotEvents[Number(b.dataset.cot)]))();
  if (b.dataset.cotMap) {
    const e = cotEvents[Number(b.dataset.cotMap)];
    cotOnMap([e], false);
    map?.setView([e.lat, e.lon], Math.max(map.getZoom(), 14));
  }
});
$('#cot-map').addEventListener('click', () => {
  const n = cotEvents.filter((e) => e.lat != null).length;
  if (!n) return toast('None of these events has a position', true);
  cotOnMap(cotEvents, true);
});
$('#cot-replay').addEventListener('click', guard(openCoTReplay));
$('#cot-more').addEventListener('click', guard(async () => {
  cotLimit = Math.min(cotLimit * 2, 5000);
  await searchCoT();
}));

async function saveCoTSettings() {
  const days = Math.round(Number($('#cot-days').value)) || 7;
  await api('PUT', 'api/cot-history/settings', { enabled: $('#cot-enabled').checked, keep_days: days });
}
$('#cot-enabled').addEventListener('change', guard(async (e) => {
  const on = e.target.checked;
  if (on && !confirm('Record every CoT event? Admins can then search everything devices send through this server, including chat messages. Let your users know.')) {
    e.target.checked = false;
    return;
  }
  await saveCoTSettings();
  toast(on ? 'CoT recording on' : 'CoT recording off');
  loadCoT();
}));
$('#cot-days').addEventListener('change', guard(async () => {
  await saveCoTSettings();
  toast('Saved');
  loadCoT();
}));
$('#cot-clear').addEventListener('click', guard(async () => {
  if (!confirm('Delete every recorded CoT event? This cannot be undone. Export first if you need a copy.')) return;
  await api('DELETE', 'api/cot-history');
  cotLayer?.clearLayers();
  toast('CoT history cleared');
  loadCoT();
}));

// ---------- XMPP chat ----------
//
// MeshRelay: download, settings, its TAK link, the first sign-in, its log.

let mrView = null;

async function loadMeshRelay() {
  const [v, groups] = await Promise.all([api('GET', 'api/meshrelay'), allGroups.length ? allGroups : api('GET', 'api/groups')]);
  allGroups = groups;
  renderMeshRelay(v);
}

function mrMB(n) { return (n / 1048576).toFixed(1); }

function renderMeshRelay(v) {
  const first = !mrView;
  mrView = v;
  const st = v.status, set = v.settings;
  const installed = !!st.installed, dl = st.download;
  $('#mr-state').innerHTML = !installed ? '<span class="pill">not installed</span>'
    : st.ready ? '<span class="pill ok">running</span>' : set.enabled ? '<span class="pill warn">starting</span>' : '<span class="pill">off</span>';
  $('#mr-unsupported').hidden = st.supported;
  $('#mr-unsupported-text').textContent = st.unsupported || '';
  const update = installed && st.installed !== st.latest;
  $('#mr-install').hidden = !st.supported || (installed && !update && !dl && !st.download_error);
  $('#mr-install-text').textContent = !installed
    ? `MeshRelay isn't downloaded yet. EdgeTAK downloads MeshRelay Server ${st.latest} from its GitHub releases (about 25 MB) and checks it against the published checksum.`
    : update ? `MeshRelay ${st.latest} is available (this server runs ${st.installed}).` : '';
  const btn = $('#mr-install-btn');
  btn.textContent = update ? t('Update MeshRelay') : t('Download MeshRelay');
  btn.hidden = !!dl || (installed && !update);
  $('#mr-install-state').textContent = dl ? `Downloading… ${mrMB(dl.done)} of ${mrMB(dl.total)} MB` : st.download_error ? `Failed: ${st.download_error}` : '';
  $('#mr-install-state').className = st.download_error && !dl ? 'error' : 'muted';
  $('#mr-form').hidden = !installed;
  $('#mr-use-card').hidden = $('#mr-log-card').hidden = !installed || !set.enabled;

  const f = $('#mr-form');
  if (first || !f.contains(document.activeElement)) {
    f.enabled.checked = set.enabled;
    f.web_port.value = set.web_port;
    f.ptt_port.value = set.ptt_port;
    f.callsign.value = set.callsign === 'MeshRelay Dispatch' ? '' : set.callsign;
    renderChips('#mr-groups', set.groups);
  }
  const warn = [];
  if (v.serve_error) warn.push(v.serve_error);
  if (st.problem) warn.push(st.problem);
  if (st.gave_up) warn.push('MeshRelay kept stopping, so EdgeTAK stopped restarting it. Check its log below, then press Restart MeshRelay.');
  if (set.enabled && st.ready && v.link_error) warn.push(v.link_error);
  if (v.container) warn.push(`EdgeTAK runs in a container: publish the web port (TCP) and the phone port (UDP), for example "${set.web_port}:${set.web_port}" and "${set.ptt_port}:${set.ptt_port}/udp" in docker-compose.yml.`);
  if (v.firewall && v.firewall.state === 'error') warn.push(`Opening the firewall ports failed: ${v.firewall.message}`);
  $('#mr-warnings').innerHTML = warn.map((w) => `<div class="issue warning"><span class="status-icon warning" aria-hidden="true">●</span> <span>${esc(w)}</span></div>`).join('');
  $('#mr-restart').hidden = !st.running;
  $('#mr-link').hidden = !st.ready;
  $('#mr-link').disabled = !!v.linking;

  const link = v.link || {};
  const linkText = !st.ready ? t('waiting for MeshRelay to start')
    : link.status === 'connected' ? `${t('connected')} · ${link.tak_users || 0} ${t('TAK users')}`
    : link.configured ? (link.error || link.status || t('not connected')) : v.linking ? t('linking…') : t('not linked yet');
  const rows = [
    [t('MeshRelay dashboard'), `<a href="${esc(v.dashboard_url)}" target="_blank" rel="noopener" data-no-i18n>${esc(v.dashboard_url)}</a>`],
  ];
  if (v.initial_password) rows.push([t('First sign-in'), `<span class="mono" data-no-i18n>admin</span> · <span class="mono" data-no-i18n>${esc(v.initial_password)}</span>`]);
  rows.push([t('Phones'), `<span data-no-i18n>${esc(v.dashboard_url.replace(/^https:\/\/|:\d+\/$/g, ''))}</span> · ${t('UDP port')} ${set.ptt_port}`]);
  rows.push([t('TAK user'), `<span class="mono" data-no-i18n>${esc(v.account || 'meshrelay')}</span>`]);
  rows.push([t('Link to EdgeTAK'), `<span class="${link.status === 'connected' ? '' : 'muted'}">${esc(linkText)}</span>`]);
  if (v.firewall && v.firewall.message) rows.push([t('Firewall'), `<span class="muted">${esc(v.firewall.message)}</span>`]);
  else if (!v.can_firewall && !v.container) rows.push([t('Firewall'), `<span class="muted">${esc(t('open the ports yourself'))}</span>`]);
  if (!v.public_cert) rows.push([t('Certificate'), `<span class="muted">${esc(t('signed by this server\'s CA: browsers warn until they trust it, or turn on Let\'s Encrypt in Settings'))}</span>`]);
  $('#mr-details').innerHTML = rows.map(([k, val]) => `<dt>${esc(k)}</dt><dd>${val}</dd>`).join('');
  $('#mr-version').textContent = st.running ? `MeshRelay ${st.installed}${st.restarts ? ` · restarted ${st.restarts}×` : ''}` : '';
  const log = $('#mr-log');
  const atEnd = log.scrollTop + log.clientHeight >= log.scrollHeight - 4;
  log.textContent = st.log.join('\n') || '—';
  if (atEnd) log.scrollTop = log.scrollHeight;
}

$('#mr-install-btn').addEventListener('click', guard(async () => {
  renderMeshRelay(await api('POST', 'api/meshrelay/install'));
  toast('Downloading MeshRelay…');
}));

$('#mr-form').addEventListener('submit', guard(async (e) => {
  e.preventDefault();
  const f = e.target;
  renderMeshRelay(await api('PUT', 'api/meshrelay/settings', { enabled: f.enabled.checked, web_port: Number(f.web_port.value) || 0,
    ptt_port: Number(f.ptt_port.value) || 0, callsign: f.callsign.value.trim(), groups: checkedIn('#mr-groups') }));
  toast(f.enabled.checked ? 'MeshRelay settings saved' : 'MeshRelay is off');
}));

$('#mr-restart').addEventListener('click', guard(async () => {
  if (!confirm('Restart MeshRelay? Phones and dispatch consoles reconnect by themselves within a few seconds.')) return;
  renderMeshRelay(await api('POST', 'api/meshrelay/restart'));
  toast('MeshRelay restarted');
}));

$('#mr-remove').addEventListener('click', guard(async () => {
  const account = mrView?.account;
  if (!confirm(account
    ? `Remove MeshRelay from this server? EdgeTAK stops it and deletes it, with its dashboard accounts and settings, and deletes the TAK user ${account} (its certificate is revoked). Its firewall ports are closed.`
    : 'Remove MeshRelay from this server? EdgeTAK stops it and deletes it, with its dashboard accounts and settings. Its firewall ports are closed.')) return;
  const n = mrView?.recordings || 0;
  const recordings = n > 0 && confirm(`Also delete MeshRelay's ${n} radio recordings? Press Cancel to keep them on the server.`);
  renderMeshRelay(await api('POST', 'api/meshrelay/remove', { recordings }));
  toast('MeshRelay removed');
}));

$('#mr-link').addEventListener('click', guard(async () => {
  if (!confirm('Link MeshRelay to EdgeTAK again? This replaces the TAK connection of its first agency, even one set up in its own dashboard.')) return;
  renderMeshRelay(await api('POST', 'api/meshrelay/link'));
  toast('MeshRelay linked to EdgeTAK');
}));

// Prosody for TAK Chat: install, settings, rooms, who is online, its log.

let xmppView = null;
let xmppEditing = ''; // the room being edited

async function loadXMPP() {
  const [v, groups] = await Promise.all([api('GET', 'api/xmpp'), allGroups.length ? allGroups : api('GET', 'api/groups')]);
  allGroups = groups;
  renderXMPP(v);
}

function renderXMPP(v) {
  const first = !xmppView;
  xmppView = v;
  const st = v.status, set = v.settings, inst = v.install || {};
  const installing = inst.state === 'running';
  $('#xmpp-state').innerHTML = !st.installed ? '<span class="pill">not installed</span>'
    : st.running ? '<span class="pill ok">running</span>' : set.enabled ? '<span class="pill warn">starting</span>' : '<span class="pill">off</span>';
  $('#xmpp-install').hidden = st.installed;
  $('#xmpp-install-text').textContent = v.can_install ? 'Prosody is not installed yet. EdgeTAK installs it from this system\'s packages and then runs it; this takes a minute or two.' : v.install_note;
  $('#xmpp-install-btn').hidden = !v.can_install;
  $('#xmpp-install-btn').disabled = installing;
  $('#xmpp-install-state').textContent = inst.message ? `${inst.state === 'error' ? 'Failed: ' : ''}${inst.message}` : '';
  $('#xmpp-install-state').className = inst.state === 'error' ? 'error' : 'muted';
  for (const id of ['#xmpp-form', '#xmpp-connect-card', '#xmpp-rooms-card']) $(id).hidden = !st.installed;
  $('#xmpp-online-card').hidden = $('#xmpp-log-card').hidden = !st.installed || !set.enabled;

  const f = $('#xmpp-form');
  if (first || !f.contains(document.activeElement)) {
    f.enabled.checked = set.enabled;
    f.domain.value = set.domain;
    f.domain.placeholder = v.public_host || 'this server\'s address';
    for (const k of ['port', 'upload_port', 'upload_mb', 'upload_days', 'history_days']) f[k].value = set[k];
    f.user_rooms.checked = set.user_rooms;
  }
  const warn = [];
  if (v.cert_covers_domain === false) warn.push(`This server's certificate doesn't cover ${v.domain}, so devices won't trust the chat server. Use this server's address as the domain, or set EdgeTAK's public host to it.`);
  if (v.skipped_users.length) warn.push(`These users can't use XMPP chat (an XMPP name can't have @, and names differing only in capitals clash): ${v.skipped_users.join(', ')}`);
  if (st.last_exit) warn.push(`Prosody stopped unexpectedly (${st.last_exit}); see its log below.`);
  $('#xmpp-warnings').innerHTML = warn.map((w) => `<div class="issue warning"><span class="status-icon warning" aria-hidden="true">●</span> <span>${esc(w)}</span></div>`).join('');
  $('#xmpp-restart').hidden = !st.running;
  $('#xmpp-remove').disabled = installing;

  $('#xmpp-details').innerHTML = `<dt>${esc(t('Server domain'))}</dt><dd>${esc(v.domain)}</dd>
    ${v.public_host && v.public_host !== v.domain ? `<dt>${esc(t('Custom host'))}</dt><dd>${esc(v.public_host)}</dd>` : ''}<dt>${esc(t('Port'))}</dt><dd>${set.port}</dd>
    <dt>${esc(t('Username'))}</dt><dd>${esc(t('the EdgeTAK username, in lower case'))}</dd><dt>${esc(t('Password'))}</dt><dd>${esc(t('the EdgeTAK password'))}</dd>
    ${set.guests ? `<dt>${esc(t('Guests'))}</dt><dd>${esc(t('any other name, with no password'))}</dd>` : ''}`;
  $('#xmpp-jid-example').textContent = `username@${v.domain}`;

  if (!$('#xmpp-room-groups').children.length) renderChips('#xmpp-room-groups', []);
  const occ = Object.fromEntries(st.rooms.map((r) => [r.jid, r.occupants]));
  const conf = `conference.${v.domain}`;
  $('#xmpp-rooms tbody').innerHTML = v.rooms.map((r) => `<tr>
    <td><strong data-no-i18n>${esc(r.name)}</strong>${r.description ? `<div class="muted" data-no-i18n>${esc(r.description)}</div>` : ''}<div class="muted mono">${esc(r.node)}@${esc(conf)}</div></td>
    <td>${r.groups && r.groups.length ? groupPills(r.groups) : '<span class="muted">everyone</span>'}</td>
    <td>${st.running ? (occ[`${r.node}@${conf}`] || 0) : ''}</td>
    <td class="actions"><button class="small" data-xmpp-edit="${esc(r.node)}">Edit</button> <button class="small danger" data-xmpp-del="${esc(r.node)}">Delete</button></td></tr>`).join('')
    || emptyRow(4, 'No rooms yet');
  const others = st.rooms.filter((r) => !v.rooms.some((m) => `${m.node}@${conf}` === r.jid));
  $('#xmpp-user-rooms').textContent = others.length ? `Rooms people made: ${others.map((r) => `${r.name || r.jid} (${r.occupants})`).join(', ')}` : '';

  $('#xmpp-online tbody').innerHTML = st.sessions.map((s) => `<tr>
    <td data-no-i18n><strong>${esc(s.user)}</strong>${s.show && s.show !== 'online' ? ` <span class="pill">${esc(s.show)}</span>` : ''}</td>
    <td class="mono" data-no-i18n>${esc(s.resource)}</td><td class="mono">${esc(s.ip)}</td>
    <td>${s.since ? esc(new Date(s.since * 1000).toLocaleString()) : ''}</td></tr>`).join('') || emptyRow(4, 'Nobody is connected');
  $('#xmpp-version').textContent = st.running ? `Prosody ${st.version || ''}${st.restarts ? ` · restarted ${st.restarts}×` : ''}` : '';
  const log = $('#xmpp-log');
  const atEnd = log.scrollTop + log.clientHeight >= log.scrollHeight - 4;
  log.textContent = st.log.join('\n') || '—';
  if (atEnd) log.scrollTop = log.scrollHeight;
}

// ---------- Mumble voice ----------

let mumbleView = null;

async function loadMumble() {
  renderMumble(await api('GET', 'api/mumble'));
}

function renderMumble(v) {
  const first = !mumbleView;
  mumbleView = v;
  const st = v.status, set = v.settings, inst = v.install || {};
  const installing = inst.state === 'running';
  const ready = st.installed && st.python;
  $('#mumble-state').innerHTML = !ready ? `<span class="pill">${esc(t('not installed'))}</span>`
    : st.running && st.linked ? `<span class="pill ok">${esc(t('running'))}</span>` : set.enabled ? `<span class="pill warn">${esc(t('starting'))}</span>` : `<span class="pill">${esc(t('off'))}</span>`;
  $('#mumble-install').hidden = ready;
  $('#mumble-install-text').textContent = t(!v.can_install ? v.install_note : st.installed
    ? 'The Mumble server is installed, but EdgeTAK\'s sign-in link needs Python\'s Ice packages (python3-zeroc-ice and zeroc-ice-slice), which are missing or don\'t work here. Install them from here.'
    : 'The Mumble server is not installed yet. EdgeTAK installs it from this system\'s packages and then runs it; this takes a minute or two.');
  $('#mumble-install-btn').hidden = !v.can_install;
  $('#mumble-install-btn').disabled = installing;
  $('#mumble-install-state').textContent = inst.message ? `${inst.state === 'error' ? t('Failed:') + ' ' : ''}${inst.message}` : '';
  $('#mumble-install-state').className = inst.state === 'error' ? 'error' : 'muted';
  $('#mumble-form').hidden = $('#mumble-connect-card').hidden = !ready;
  $('#mumble-online-card').hidden = $('#mumble-log-card').hidden = !ready || !set.enabled;

  const f = $('#mumble-form');
  if (first || !f.contains(document.activeElement)) {
    f.enabled.checked = set.enabled;
    for (const k of ['name', 'port', 'max_users', 'bandwidth_kbps', 'welcome']) f[k].value = set[k];
    f.group_channels.checked = set.group_channels;
    f.guests.checked = set.guests;
  }
  const warn = [];
  if (!v.public_host) warn.push(t('Set EdgeTAK\'s public address (Settings) so people know where to connect.'));
  if (st.last_exit) warn.push(`${t('The Mumble server stopped unexpectedly; see its log below.')} (${st.last_exit})`);
  if (set.enabled && st.running && !st.linked) warn.push(t('EdgeTAK isn\'t linked to the Mumble server yet, so nobody can sign in; see the log below.'));
  $('#mumble-warnings').innerHTML = warn.map((w) => `<div class="issue warning"><span class="status-icon warning" aria-hidden="true">●</span> <span>${esc(w)}</span></div>`).join('');
  $('#mumble-restart').hidden = !st.running;
  $('#mumble-remove').disabled = installing;

  $('#mumble-details').innerHTML = `<dt>${esc(t('Address'))}</dt><dd>${esc(v.host)}</dd><dt>${esc(t('Port'))}</dt><dd>${set.port}</dd>
    <dt>${esc(t('Username'))}</dt><dd>${esc(t('the EdgeTAK username'))}</dd><dt>${esc(t('Password'))}</dt><dd>${esc(t('the EdgeTAK password'))}</dd>
    ${v.link ? `<dt>${esc(t('Link'))}</dt><dd class="mono"><a href="${esc(v.link)}">${esc(v.link)}</a></dd>` : ''}
    ${v.cert_sha256 ? `<dt>${esc(t('Certificate fingerprint (SHA-256)'))}</dt><dd class="mono" style="word-break:break-all">${esc(v.cert_sha256.match(/.{2}/g).join(':'))}</dd>` : ''}`;

  const top = st.channels.find((c) => c.parent < 0);
  $('#mumble-channels tbody').innerHTML = st.channels.map((c) => `<tr>
    <td data-no-i18n>${c.parent < 0 ? `<strong>${esc(set.name)}</strong>` : esc(c.name)}</td><td>${c.users || ''}</td></tr>`).join('')
    || emptyRow(2, t('No channels yet'));
  $('#mumble-online tbody').innerHTML = st.users.map((u) => `<tr>
    <td data-no-i18n><strong>${esc(u.name)}</strong>${u.guest ? ` <span class="pill">${esc(t('guest'))}</span>` : ''}${u.muted ? ` <span class="pill">${esc(t('muted'))}</span>` : ''}${u.deaf ? ` <span class="pill">${esc(t('deafened'))}</span>` : ''}</td>
    <td data-no-i18n>${esc(top && u.channel === top.name ? set.name : u.channel)}</td>
    <td data-no-i18n>${esc([u.client, u.os].filter(Boolean).join(' · '))}</td><td class="mono">${esc(u.address)}</td>
    <td>${esc(duration(u.online))}</td></tr>`).join('') || emptyRow(5, t('Nobody is connected'));
  $('#mumble-version').textContent = st.running ? `Mumble ${st.version || ''}${st.restarts ? ` · ${t('restarted')} ${st.restarts}×` : ''}` : '';
  const log = $('#mumble-log');
  const atEnd = log.scrollTop + log.clientHeight >= log.scrollHeight - 4;
  log.textContent = st.log.join('\n') || '—';
  if (atEnd) log.scrollTop = log.scrollHeight;
}

$('#mumble-install-btn').addEventListener('click', guard(async () => {
  renderMumble(await api('POST', 'api/mumble/install'));
  toast('Installing the Mumble server…');
}));

$('#mumble-form').addEventListener('submit', guard(async (e) => {
  e.preventDefault();
  const f = e.target;
  const n = (k) => Number(f[k].value) || 0;
  renderMumble(await api('PUT', 'api/mumble/settings', { enabled: f.enabled.checked, name: f.name.value.trim(), port: n('port'),
    max_users: n('max_users'), bandwidth_kbps: n('bandwidth_kbps'), welcome: f.welcome.value.trim(), group_channels: f.group_channels.checked, guests: f.guests.checked }));
  toast(f.enabled.checked ? 'Mumble voice settings saved' : 'Mumble voice is off');
}));

$('#mumble-remove').addEventListener('click', guard(async () => {
  if (!confirm('Remove Mumble voice from this server? EdgeTAK stops the Mumble server, disconnects everyone and deletes its channels and settings, then closes the voice port and uninstalls the Mumble server and its Python Ice packages. You can install it again later.')) return;
  const v = await api('POST', 'api/mumble/remove');
  renderMumble(v);
  toast(`${t('Mumble voice removed.')} ${removedNote(v.removed)}`);
}));

$('#mumble-restart').addEventListener('click', guard(async () => {
  if (!confirm(t('Restart the Mumble server? Connected apps reconnect by themselves within a few seconds.'))) return;
  renderMumble(await api('POST', 'api/mumble/restart'));
  toast('Mumble server restarted');
}));

// ---------- network ----------
//
// Every connected device sorted into radio networks (by address range),
// the internet or other local addresses; gateways that relay other devices
// show those inside them. Ping is for devices with an address.

let netView = null;
let netEdit = null; // the radio networks being edited
let netDirty = false;
const netOpen = new Set(); // boxes showing all their devices
const netPings = new Map(); // ip -> { ms, error }
const NET_CAP = 24;

async function loadNetwork() {
  renderNetwork(await api('GET', 'api/network'));
}

function netFresh(iso) {
  const s = (Date.now() - new Date(iso).getTime()) / 1000;
  return s < 120 ? 'ok' : s < 900 ? 'warn' : 'stale';
}

const netCount = (n, word) => `${n} ${word}${n === 1 ? '' : 's'}`;

function netName(d) {
  return d.callsign || d.user || d.ip || d.uid;
}

function netMatch(d, q) {
  return !q || [d.callsign, d.user, d.ip, d.uid, d.platform].some((x) => x && x.toLowerCase().includes(q));
}

function netPingHTML(ip) {
  const p = ip && netPings.get(ip);
  if (!p) return '';
  if (p.pending) return `<span class="pill">${esc(t('pinging…'))}</span>`;
  return p.error ? `<span class="pill bad">${esc(t(p.error))}</span>` : `<span class="pill ok">${esc(t(`ping ${p.ms.toFixed(p.ms < 10 ? 1 : 0)} ms`))}</span>`;
}

function netDeviceHTML(d, compact) {
  const name = netName(d);
  const fresh = netFresh(d.heard);
  const user = d.user && d.user !== name ? d.user : '';
  const kind = [d.transport ? d.transport.toUpperCase() : '', d.platform].filter(Boolean).join(' · ');
  if (compact) {
    const details = [user, d.ip, kind].filter(Boolean).join(' · ');
    return `<button type="button" class="net-dot ${fresh}" data-net-dev="${esc(d.key)}" title="${esc(`${name}${details ? ' · ' + details : ''} · ${ago(d.heard)}`)}" aria-label="${esc(name)}"></button>`;
  }
  const rtt = d.rtt_ms != null ? `<span>${esc(t(`RTT ${d.rtt_ms.toFixed(d.rtt_ms < 10 ? 1 : 0)} ms`))}</span>` : '';
  const actions = [
    d.ip && d.network !== 'internet' ? `<button type="button" class="small" data-net-ping="${esc(d.ip)}">${esc(t('Ping'))}</button>` : '',
    hasPos(d) ? `<button type="button" class="small" data-net-map="${esc(d.key)}">${esc(t('Map'))}</button>` : '',
    d.client ? `<button type="button" class="small danger" data-net-drop="${d.client}">${esc(t('Disconnect'))}</button>` : '',
  ].join(' ');
  return `<div class="net-dev">
    <span class="status-icon net-fresh ${fresh}" aria-hidden="true">●</span>
    <div class="net-dev-main"><strong data-no-i18n>${esc(name)}</strong>${user ? ` <span class="muted" data-no-i18n>${esc(user)}</span>` : ''}${d.ip ? ` <span class="muted mono">${esc(d.ip)}</span>` : ''}
      <div class="net-dev-meta muted">${kind ? `<span data-no-i18n>${esc(kind)}</span>` : ''}<span>${esc(t(`heard ${ago(d.heard)}`))}</span>${rtt}${netPingHTML(d.ip)}</div></div>
    <div class="row-actions">${actions}</div>
  </div>`;
}

// netList shows up to NET_CAP devices, then a button for the rest.
function netList(key, devs, compact) {
  const all = netOpen.has(key);
  const shown = all ? devs : devs.slice(0, NET_CAP);
  let html = shown.map((d) => netDeviceHTML(d, compact)).join('');
  if (compact && shown.length) html = `<div class="net-dots">${html}</div>`;
  if (devs.length > NET_CAP) {
    html += `<button type="button" class="small ghost net-more" data-net-more="${esc(key)}">${all ? esc(t('Show fewer')) : esc(t(`+${devs.length - NET_CAP} more`))}</button>`;
  }
  return html;
}

function renderNetwork(v) {
  netView = v;
  if (!netDirty) netEdit = v.networks.map((n) => ({ id: n.id, name: n.name, ranges: n.ranges.join(', ') }));
  drawNetwork();
  if (!netDirty) drawNetEditor();
}

function drawNetwork() {
  const v = netView;
  if (!v) return;
  const q = $('#net-search').value.trim().toLowerCase();
  const compact = $('#net-compact').checked;
  const showFed = $('#net-fed').checked;
  const byKey = new Map(v.devices.map((d) => [d.key, d]));
  const gwOwn = new Set(v.gateways.map((g) => g.device).filter(Boolean));
  const direct = v.devices.filter((d) => !d.gateway);
  const total = v.devices.length;
  $('#net-summary').textContent = `${t(netCount(total, 'device'))} · ${t(netCount(v.gateways.length, 'gateway'))}${v.rtt ? '' : ' · ' + t('round-trip times are measured on Linux servers')}`;

  const boxes = v.groups.map((g) => {
    const gws = v.gateways.filter((w) => w.network === g.id);
    const devs = direct.filter((d) => d.network === g.id && !gwOwn.has(d.key) && netMatch(d, q));
    const inGroup = v.devices.filter((d) => d.network === g.id);
    const pingable = g.kind !== 'internet' ? [...new Set(inGroup.map((d) => d.ip).filter(Boolean))] : [];
    const gwHTML = gws.map((w) => {
      const own = w.device && byKey.get(w.device);
      const relayed = v.devices.filter((d) => d.gateway === w.key && netMatch(d, q));
      if (q && !relayed.length && !(own && netMatch(own, q))) return '';
      const kind = { connection: 'gateway', meshtastic: 'Meshtastic', mesh: 'multicast', udp: 'UDP', extension: 'extension' }[w.kind] || w.kind;
      return `<div class="net-gw">
        <div class="net-gw-head"><strong data-no-i18n>${esc(w.kind === 'meshtastic' || w.kind === 'mesh' || w.kind === 'udp' ? t(w.name) : w.name)}</strong> <span class="pill">${esc(t(kind))}</span>
          <span class="muted">${esc(t(`relays ${netCount(v.devices.filter((d) => d.gateway === w.key).length, 'device')}`))}</span></div>
        ${own ? netDeviceHTML(own, false) : ''}
        <div class="net-gw-body">${netList(w.key, relayed, compact) || `<p class="muted">${esc(t('No matching devices'))}</p>`}</div>
      </div>`;
    }).join('');
    if (q && !devs.length && !gwHTML) return '';
    const kindLabel = { radio: 'radio network', local: 'local', internet: 'internet', server: 'this server' }[g.kind];
    return `<div class="net-box ${g.kind}">
      <div class="net-box-head">
        <div><h3 data-no-i18n>${esc(g.kind === 'radio' ? g.name : t(g.name))}</h3> <span class="pill">${esc(t(kindLabel))}</span>
          ${g.ranges ? `<div class="muted mono">${esc(g.ranges.join(', '))}</div>` : ''}</div>
        <span class="spacer"></span>
        <span class="muted">${esc(t(netCount(inGroup.length, 'device')))}</span>
        ${pingable.length ? `<button type="button" class="small" data-net-pingall="${esc(g.id)}">${esc(t('Ping all'))}</button>` : ''}
      </div>
      ${gwHTML}
      ${netList(g.id, devs, compact) || (gwHTML ? '' : `<p class="muted">${esc(t(q ? 'No matching devices' : 'No devices are connected from this network'))}</p>`)}
    </div>`;
  });

  if (showFed) {
    for (const f of v.federates) {
      const users = f.users.filter((u) => netMatch(u, q));
      if (q && !users.length) continue;
      const devs = users.map((u) => ({ key: 'f' + f.id + '/' + u.uid, uid: u.uid, callsign: u.callsign, heard: u.heard }));
      const state = f.state === 'connected' ? 'ok' : f.state === 'connecting' ? 'warn' : 'bad';
      boxes.push(`<div class="net-box federation">
        <div class="net-box-head">
          <div><h3 data-no-i18n>${esc(f.name)}</h3> <span class="pill">${esc(t('federation'))}</span> <span class="pill ${state}">${esc(t(f.state))}</span>
            <div class="muted">${esc(t('People heard from it in the last 24 hours'))}</div></div>
          <span class="spacer"></span><span class="muted">${esc(t(netCount(f.users.length, 'device')))}</span>
        </div>
        ${netList('f' + f.id, devs, compact) || `<p class="muted">${esc(t('Nobody heard from it yet'))}</p>`}
      </div>`);
    }
  }
  const html = boxes.filter(Boolean).join('');
  $('#net-diagram').innerHTML = `<div class="net-server"><span class="status-icon ok" aria-hidden="true">●</span> <strong data-no-i18n>${esc(status ? status.server_name : 'EdgeTAK')}</strong></div>
    <div class="net-grid">${html || `<div class="card"><p class="muted">${esc(t(q ? 'No matching devices' : 'No devices are connected.'))}</p></div>`}</div>`;
}

function drawNetEditor() {
  $('#net-networks tbody').innerHTML = netEdit.map((n, i) => `<tr>
    <td><input data-net-field="name" data-i="${i}" value="${esc(n.name)}" maxlength="80" placeholder="Mesh radios" aria-label="Name" autocomplete="off"></td>
    <td><input data-net-field="ranges" data-i="${i}" value="${esc(n.ranges)}" class="mono" placeholder="10.20.0.0/16, 192.168.50.0/24" aria-label="Address ranges" autocomplete="off" style="width:100%"></td>
    <td><div class="row-actions">${i ? `<button type="button" class="small ghost" data-net-up="${i}" title="Move up">↑</button>` : ''}<button type="button" class="small danger" data-net-del="${i}">${esc(t('Remove'))}</button></div></td></tr>`).join('')
    || emptyRow(3, t('No radio networks yet'));
  $('#net-save-state').textContent = netDirty ? t('Not saved yet') : '';
}

async function netPing(ips) {
  for (const ip of ips) netPings.set(ip, { pending: true });
  drawNetwork();
  try {
    const r = await api('POST', 'api/network/ping', { ips });
    for (const ip of ips) netPings.set(ip, r.results[ip] || { error: 'no reply' });
  } catch (e) {
    for (const ip of ips) netPings.delete(ip);
    throw e;
  } finally {
    drawNetwork();
  }
}

function showNetDeviceOnMap(d) {
  if (d.uid && markers.has(d.uid)) return focusClient(d.uid);
  initMap();
  if (!map) return;
  setMapVisible(true, false);
  map.invalidateSize();
  fittedOnce = true;
  map.setView([d.lat, d.lon], Math.max(map.getZoom(), 15));
}

$('#net-diagram').addEventListener('click', guard(async (e) => {
  const b = e.target.closest('button');
  if (!b || !netView) return;
  const ds = b.dataset;
  if (ds.netMore) {
    if (netOpen.has(ds.netMore)) netOpen.delete(ds.netMore); else netOpen.add(ds.netMore);
    return drawNetwork();
  }
  if (ds.netPing) return netPing([ds.netPing]);
  if (ds.netPingall) {
    const ips = [...new Set(netView.devices.filter((d) => d.network === ds.netPingall).map((d) => d.ip).filter(Boolean))];
    return netPing(ips);
  }
  if (ds.netMap) {
    const d = netView.devices.find((x) => x.key === ds.netMap);
    if (d) showNetDeviceOnMap(d);
    return;
  }
  if (ds.netDev) {
    const d = netView.devices.find((x) => x.key === ds.netDev);
    if (!d) return;
    $('#net-search').value = d.callsign || d.ip || d.uid;
    $('#net-compact').checked = false;
    return drawNetwork();
  }
  if (ds.netDrop) {
    const d = netView.devices.find((x) => String(x.client) === ds.netDrop);
    if (!confirm(t(`Disconnect ${d ? netName(d) : ds.netDrop}? The device usually reconnects by itself within a minute.`))) return;
    await api('POST', `api/clients/${ds.netDrop}/disconnect`);
    toast('Disconnected');
    return loadNetwork();
  }
}));

$('#net-search').addEventListener('input', drawNetwork);
for (const [id, key] of [['#net-fed', 'network.federation'], ['#net-compact', 'network.compact']]) {
  $(id).checked = prefs.get(key, false);
  $(id).addEventListener('change', () => { prefs.set(key, $(id).checked); drawNetwork(); });
}

$('#net-networks').addEventListener('input', (e) => {
  const el = e.target.closest('[data-net-field]');
  if (!el) return;
  netEdit[Number(el.dataset.i)][el.dataset.netField] = el.value;
  netDirty = true;
  $('#net-save-state').textContent = t('Not saved yet');
});
$('#net-networks').addEventListener('click', (e) => {
  const b = e.target.closest('button');
  if (!b) return;
  if (b.dataset.netDel) netEdit.splice(Number(b.dataset.netDel), 1);
  else if (b.dataset.netUp) {
    const i = Number(b.dataset.netUp);
    [netEdit[i - 1], netEdit[i]] = [netEdit[i], netEdit[i - 1]];
  } else return;
  netDirty = true;
  drawNetEditor();
});
$('#net-add').addEventListener('click', () => {
  netEdit.push({ id: '', name: '', ranges: '' });
  netDirty = true;
  drawNetEditor();
  $(`#net-networks [data-net-field="name"][data-i="${netEdit.length - 1}"]`).focus();
});
$('#net-save').addEventListener('click', guard(async () => {
  const networks = netEdit.map((n) => ({ id: n.id, name: n.name.trim(), ranges: n.ranges.split(/[\s,]+/).filter(Boolean) }));
  const v = await api('PUT', 'api/network/networks', { networks });
  netDirty = false;
  renderNetwork(v);
  toast('Radio networks saved');
}));

$('#xmpp-install-btn').addEventListener('click', guard(async () => {
  renderXMPP(await api('POST', 'api/xmpp/install'));
  toast('Installing Prosody…');
}));

$('#xmpp-form').addEventListener('submit', guard(async (e) => {
  e.preventDefault();
  const f = e.target;
  const n = (k) => Number(f[k].value) || 0;
  renderXMPP(await api('PUT', 'api/xmpp/settings', { enabled: f.enabled.checked, domain: f.domain.value.trim(), port: n('port'), upload_port: n('upload_port'),
    upload_mb: n('upload_mb'), upload_days: n('upload_days'), history_days: n('history_days'), user_rooms: f.user_rooms.checked }));
  toast(f.enabled.checked ? 'XMPP chat settings saved' : 'XMPP chat is off');
}));

// What became of a removed feature's packages (the "removed" answer).
function removedNote(removed) {
  return t({
    removing: 'Uninstalling its packages and closing its ports…',
    manual: 'Uninstall its packages yourself if you no longer need them.',
    update: 'Rerun the installer (or update EdgeTAK) to also uninstall its packages from here.',
  }[removed] || 'Uninstalling its packages couldn\'t be requested; see EdgeTAK\'s log.');
}

$('#xmpp-remove').addEventListener('click', guard(async () => {
  if (!confirm('Remove XMPP chat from this server? EdgeTAK stops Prosody and deletes its rooms, chat history, shared files and settings, then closes the chat ports and uninstalls Prosody. You can install it again later.')) return;
  const v = await api('POST', 'api/xmpp/remove');
  renderXMPP(v);
  toast(`${t('XMPP chat removed.')} ${removedNote(v.removed)}`);
}));

$('#xmpp-restart').addEventListener('click', guard(async () => {
  if (!confirm('Restart Prosody? Connected apps reconnect by themselves within a few seconds.')) return;
  renderXMPP(await api('POST', 'api/xmpp/restart'));
  toast('Prosody restarted');
}));

function xmppRoomForm(room) {
  xmppEditing = room ? room.node : '';
  const f = $('#xmpp-room-form');
  f.name.value = room ? room.name : '';
  f.description.value = room ? room.description || '' : '';
  renderChips('#xmpp-room-groups', room ? room.groups || [] : []);
  $('#xmpp-room-save').textContent = room ? t('Save room') : t('Add room');
  $('#xmpp-room-cancel').hidden = !room;
  if (room) f.name.focus();
}

$('#xmpp-room-form').addEventListener('submit', guard(async (e) => {
  e.preventDefault();
  const f = e.target;
  const body = { name: f.name.value.trim(), description: f.description.value.trim(), groups: checkedIn('#xmpp-room-groups') };
  const v = xmppEditing ? await api('PUT', `api/xmpp/rooms/${encodeURIComponent(xmppEditing)}`, body) : await api('POST', 'api/xmpp/rooms', body);
  toast(xmppEditing ? 'Room saved' : 'Room added');
  xmppRoomForm(null);
  renderXMPP(v);
}));
$('#xmpp-room-cancel').addEventListener('click', () => xmppRoomForm(null));

$('#xmpp-rooms').addEventListener('click', guard(async (e) => {
  const b = e.target.closest('button');
  if (!b) return;
  const room = xmppView.rooms.find((r) => r.node === (b.dataset.xmppEdit || b.dataset.xmppDel));
  if (!room) return;
  if (b.dataset.xmppEdit) return xmppRoomForm(room);
  if (!confirm(`Delete the room "${room.name}"? Its messages are deleted and anyone in it is removed.`)) return;
  renderXMPP(await api('DELETE', `api/xmpp/rooms/${encodeURIComponent(room.node)}`));
  toast('Room deleted');
}));

// ---------- shared map links ----------

let shareLinks = [];

async function loadShare() {
  const [links, groups] = await Promise.all([api('GET', 'api/share-links'), allGroups.length ? allGroups : api('GET', 'api/groups')]);
  allGroups = groups;
  if (!$('#share-groups').children.length) renderChips('#share-groups', []);
  renderShareLinks(links);
}

function renderShareLinks(links) {
  shareLinks = links;
  $('#share-table tbody').innerHTML = links.map((l) => `<tr${l.state === 'expired' ? ' class="muted"' : ''}>
    <td><strong data-no-i18n>${esc(l.name)}</strong><div class="muted">${esc(l.created_by)} · ${esc(date(l.created))}</div>
      ${l.state === 'active' ? `<div class="row-actions"><button class="small" data-share-copy="${esc(l.id)}">Copy link</button> <a class="button small" href="${esc(l.url)}" target="_blank" rel="noopener noreferrer">Open</a> <button class="small" data-share-qr="${esc(l.id)}">QR code</button></div>` : ''}</td>
    <td>${l.groups && l.groups.length ? groupPills(l.groups) : '<span class="muted">every device</span>'}${l.callsigns ? '' : '<div class="muted">no callsigns</div>'}</td>
    <td>${l.state === 'expired' ? '<span class="pill">ended</span>' : esc(date(l.expires))}</td>
    <td>${l.views ? `${l.views}×<div class="muted">${esc(date(l.last_viewed))}</div>` : '<span class="muted">not yet</span>'}</td>
    <td class="actions"><button class="small danger" data-share-del="${esc(l.id)}">Delete</button></td></tr>`).join('')
    || emptyRow(5, 'No shared maps yet');
}

function showShareLink(l) {
  $('#share-new').hidden = false;
  $('#share-url').textContent = l.url;
  $('#share-open').href = l.url;
  const box = $('#share-qr');
  box.innerHTML = '';
  if (window.QRCode) new QRCode(box, { text: l.url, width: 200, height: 200, correctLevel: QRCode.CorrectLevel.M });
  $('#share-new').scrollIntoView({ block: 'nearest' });
}

$('#share-form').addEventListener('submit', guard(async (e) => {
  e.preventDefault();
  const f = e.target;
  const r = await api('POST', 'api/share-links', { name: f.name.value.trim(), hours: Number(f.hours.value), groups: checkedIn('#share-groups'), callsigns: f.callsigns.checked });
  renderShareLinks(r.links);
  showShareLink(r.link);
  f.name.value = '';
  toast('Link made');
}));
$('#share-copy').addEventListener('click', guard(async () => {
  await navigator.clipboard.writeText($('#share-url').textContent);
  toast('Link copied');
}));
$('#share-done').addEventListener('click', () => { $('#share-new').hidden = true; });

$('#share-table').addEventListener('click', guard(async (e) => {
  const b = e.target.closest('button');
  if (!b) return;
  const l = shareLinks.find((x) => x.id === (b.dataset.shareCopy || b.dataset.shareQr || b.dataset.shareDel));
  if (!l) return;
  if (b.dataset.shareCopy) {
    await navigator.clipboard.writeText(l.url);
    return toast('Link copied');
  }
  if (b.dataset.shareQr) return showShareLink(l);
  if (!confirm(`Delete the shared map "${l.name}"? The link stops working at once for everyone who has it.`)) return;
  renderShareLinks(await api('DELETE', `api/share-links/${encodeURIComponent(l.id)}`));
  if ($('#share-url').textContent === l.url) $('#share-new').hidden = true;
  toast('Link deleted');
}));

// ---------- elevation ----------

let elevView = null;
let elevLayer = null;
const ELEV_RES = { 0: '~900 m (30″)', 1: '~90 m (3″)', 2: '~30 m (1″)' };
const ELEV_COLOURS = { 0: '#7c4dff', 1: '#2f80ed', 2: '#27ae60' };

async function loadElevation() {
  const [v, groups] = await Promise.all([api('GET', 'api/elevation'), allGroups.length ? allGroups : api('GET', 'api/groups')]);
  allGroups = groups;
  if (!$('#elev-groups').children.length) renderChips('#elev-groups', []);
  renderElevation(v);
}

function renderElevation(v) {
  elevView = v;
  const total = v.levels.reduce((n, l) => n + l.tiles, 0);
  $('#elev-summary').textContent = total ? `${plural(total, 'tile')} · ${fmtSize(v.levels.reduce((n, l) => n + l.bytes, 0))}` : '';
  $('#elev-levels tbody').innerHTML = v.levels.map((l) => `<tr>
    <td>DTED ${l.level}</td><td>${esc(ELEV_RES[l.level])}</td><td>${l.tiles || '<span class="muted">none</span>'}</td>
    <td>${l.tiles ? esc(fmtSize(l.bytes)) : ''}</td>
    <td class="actions">${l.tiles ? `<button class="small danger" data-elev-del="${l.level}">Delete</button>` : ''}</td></tr>`).join('');
  $('#elev-map').hidden = !total;
  const s = $('#elev-stream');
  s.checked = v.stream;
  s.disabled = !v.stream && !v.stream_host;
  $('#elev-stream-note').textContent = v.stream_host
    ? `${t('Devices use')} ${v.stream_host}${v.levels[0].tiles ? '' : ` — ${t('upload level 0 tiles for it to have anything to give')}`}. ${t('They get the setting when they next connect.')}`
    : `${t('Not available:')} ${t(v.stream_note)}`;
  if (elevLayer && map?.hasLayer(elevLayer)) drawElevation();
}

function drawElevation() {
  initMap();
  if (!map) return;
  if (!elevLayer) elevLayer = L.featureGroup();
  elevLayer.clearLayers();
  const renderer = L.canvas({ padding: 0.2 });
  // Higher levels on top.
  for (const [level, lat, lon] of [...elevView.tiles].sort((a, b) => a[0] - b[0])) {
    L.rectangle([[lat, lon], [lat + 1, lon + 1]], { renderer, weight: 1, color: ELEV_COLOURS[level], fillOpacity: 0.15, interactive: false }).addTo(elevLayer);
  }
  elevLayer.addTo(map);
}

$('#elev-map').addEventListener('click', () => {
  drawElevation();
  if (!map) return;
  setMapVisible(true, false);
  map.invalidateSize();
  fittedOnce = true;
  if (elevLayer.getLayers().length) fitLayer(elevLayer);
});

$('#elev-upload').addEventListener('submit', guard(async (e) => {
  e.preventDefault();
  const f = e.target;
  const fd = new FormData();
  for (const file of f.files.files) fd.append('files', file);
  const btn = f.querySelector('button');
  btn.disabled = true;
  try {
    const r = await new Promise((resolve, reject) => {
      const x = new XMLHttpRequest();
      x.open('POST', 'api/elevation');
      x.setRequestHeader('X-EdgeTAK', '1');
      x.upload.onprogress = (ev) => { if (ev.lengthComputable) $('#elev-progress').textContent = `${Math.floor((ev.loaded / ev.total) * 100)}%`; };
      x.upload.onload = () => { $('#elev-progress').textContent = t('Importing…'); };
      x.onload = () => {
        let body = null;
        try { body = JSON.parse(x.responseText); } catch { /* not JSON */ }
        if (x.status >= 200 && x.status < 300) resolve(body);
        else reject(new Error((body && body.error) || x.statusText));
      };
      x.onerror = () => reject(new Error('Upload failed'));
      x.send(fd);
    });
    renderElevation(r);
    f.reset();
    $('#elev-progress').textContent = '';
    toast(`${plural(r.added, 'tile')} added` + (r.skipped.length ? ` · ${r.skipped.length} skipped` : ''), r.added === 0);
    if (r.skipped.length) alert(`${t('Skipped:')}\n${r.skipped.slice(0, 20).join('\n')}${r.skipped.length > 20 ? '\n…' : ''}`);
  } finally {
    btn.disabled = false;
    if ($('#elev-progress').textContent.endsWith('%') || $('#elev-progress').textContent === t('Importing…')) $('#elev-progress').textContent = '';
  }
}));

$('#elev-levels').addEventListener('click', guard(async (e) => {
  const b = e.target.closest('[data-elev-del]');
  if (!b) return;
  if (!confirm(`Delete every DTED level ${b.dataset.elevDel} tile from this server? Devices keep the tiles they already have.`)) return;
  renderElevation(await api('DELETE', `api/elevation/levels/${b.dataset.elevDel}`));
  toast('Tiles deleted');
}));

$('#elev-stream').addEventListener('change', guard(async (e) => {
  try {
    renderElevation(await api('PUT', 'api/elevation/settings', { stream: e.target.checked }));
    toast(e.target.checked ? 'Devices will download elevation from this server' : 'Devices will download elevation from tak.gov');
  } catch (err) {
    e.target.checked = !e.target.checked;
    throw err;
  }
}));

$('#elev-send').addEventListener('submit', guard(async (e) => {
  e.preventDefault();
  const f = e.target;
  const levels = [0, 1, 2].filter((l) => f[`l${l}`].checked);
  if (!levels.length) return toast('Choose at least one level', true);
  let bbox = null;
  if (f.area.checked) {
    initMap();
    if (!map) return;
    const b = map.getBounds();
    bbox = [Math.max(-180, b.getWest()), Math.max(-90, b.getSouth()), Math.min(180, b.getEast()), Math.min(90, b.getNorth())];
  }
  $('#elev-send-state').textContent = t('Packing tiles…');
  try {
    const r = await api('POST', 'api/elevation/send', { levels, groups: checkedIn('#elev-groups'), bbox });
    $('#elev-send-state').textContent = '';
    toast(`${plural(r.tiles, 'tile')} · ${fmtSize(r.bytes)} · sent to ${plural(r.delivered, 'device')}`);
  } catch (err) {
    $('#elev-send-state').textContent = '';
    throw err;
  }
}));

// ---------- packages ----------

async function loadPackages() {
  const [pkgs, groups] = await Promise.all([api('GET', 'api/packages'), api('GET', 'api/groups')]);
  allGroups = groups;
  renderChips('#package-upload-groups', checkedIn('#package-upload-groups'));
  packagesByHash = Object.fromEntries(pkgs.map((p) => [p.hash, p]));
  const onMap = (h) => packageLayers.has(h) && map?.hasLayer(packageLayers.get(h).layer);
  $('#packages-table tbody').innerHTML = pkgs.map((p) => `<tr>
    <td class="pkg-name"><strong>${esc(p.name)}</strong><div class="muted mono" title="${esc(p.hash)}">${esc(p.hash.slice(0, 16))}…</div>
      <div class="row-actions">
        <button class="small" data-map="${esc(p.hash)}">${onMap(p.hash) ? 'Hide from map' : 'Show on map'}</button>
        <a class="button small" href="/Marti/sync/content?hash=${esc(p.hash)}">Download</a>
        <button class="small" data-groups="${esc(p.hash)}">Groups</button>
        <button class="small danger" data-del="${esc(p.hash)}" data-name="${esc(p.name)}">Delete</button>
      </div></td>
    <td>${bytes(p.size)}</td>
    <td>${esc(p.submitter)}${p.creator_uid ? `<div class="muted mono">${esc(p.creator_uid)}</div>` : ''}<div class="muted">${esc(date(p.submitted))}</div></td>
    <td>${groupPills(p.groups)}</td>
    <td>${p.tool === 'public' ? '<span class="pill ok">public</span>' : `<span class="pill">${esc(p.tool || 'private')}</span>`}</td></tr>`).join('') || emptyRow(5, 'No data packages');
}

// ---------- offline maps ----------

function renderOfflineMaps(r) {
  offlineMaps = r.maps;
  $('#maps-folder').textContent = r.folder;
  $('#maps-table tbody').innerHTML = r.maps.map((m) => `<tr>
    <td><strong>${esc(m.name)}</strong> ${m.overlay ? '<span class="pill">overlay</span>' : ''}<div class="muted mono">${esc(m.file)}</div>
      ${m.error ? `<div class="error">${esc(m.error)}</div>` : m.description ? `<div class="muted">${esc(m.description)}</div>` : ''}</td>
    <td>${esc((m.format || '').toUpperCase())}</td>
    <td>${m.error ? '' : `${m.min_zoom}–${m.max_zoom}`}</td>
    <td>${bytes(m.size)}</td>
    <td>${m.error ? '' : `<label class="check"><input type="checkbox" data-map-devices="${esc(m.file)}" ${m.devices ? 'checked' : ''}> as an ATAK map source</label>`}</td>
    <td class="actions">${m.error ? '' : `<button class="small" data-map-show="${esc(m.file)}">Show on map</button>`}
      <button class="small danger" data-map-del="${esc(m.file)}" data-name="${esc(m.name)}">Delete</button></td></tr>`).join('')
    || emptyRow(6, 'No offline maps yet');
  if (map) buildLayers();
}

async function loadOfflineMaps() {
  renderOfflineMaps(await api('GET', 'api/maps'));
}

$('#map-upload-form').addEventListener('submit', guard(async (e) => {
  e.preventDefault();
  const file = e.target.file.files[0];
  if (!file) return;
  const bar = $('#map-upload-progress');
  bar.hidden = false;
  $('#map-upload-state').textContent = `Uploading ${bytes(file.size)}…`;
  // XMLHttpRequest, for upload progress on large maps.
  const r = await new Promise((resolve, reject) => {
    const x = new XMLHttpRequest();
    x.open('POST', `api/maps?name=${encodeURIComponent(file.name)}`);
    x.setRequestHeader('X-EdgeTAK', '1');
    x.upload.onprogress = (ev) => { if (ev.lengthComputable) bar.value = ev.loaded / ev.total; };
    x.upload.onload = () => { $('#map-upload-state').textContent = 'Checking the map…'; };
    x.onload = () => {
      let body = {};
      try { body = JSON.parse(x.responseText); } catch { /* not JSON */ }
      if (x.status === 200) resolve(body); else reject(new Error(body.error || `HTTP ${x.status}`));
    };
    x.onerror = () => reject(new Error('the upload failed'));
    x.send(file);
  }).finally(() => { bar.hidden = true; bar.value = 0; $('#map-upload-state').textContent = ''; });
  e.target.reset();
  renderOfflineMaps(r);
  toast(`${file.name} added`);
}));

$('#maps-rescan').addEventListener('click', guard(async () => {
  renderOfflineMaps(await api('POST', 'api/maps/rescan'));
  toast('Maps folder read again');
}));

$('#maps-table').addEventListener('change', guard(async (e) => {
  const file = e.target.dataset.mapDevices;
  if (!file) return;
  renderOfflineMaps(await api('PUT', `api/maps/${encodeURIComponent(file)}`, { devices: e.target.checked }));
  toast(e.target.checked ? 'Devices get this map when they next connect' : 'No longer sent to devices (devices that have it keep it)');
}));

$('#maps-table').addEventListener('click', guard(async (e) => {
  const { mapShow, mapDel } = e.target.dataset;
  if (mapDel && confirm(`Delete the map ${e.target.dataset.name}? Devices using it as a map source lose its tiles.`)) {
    renderOfflineMaps(await api('DELETE', `api/maps/${encodeURIComponent(mapDel)}`));
  }
  if (mapShow) {
    const m = offlineMaps.find((x) => x.file === mapShow);
    if (!m) return;
    setMapVisible(true);
    const name = `${m.name} (offline)`;
    if (m.overlay) overlayLayers[name]?.addTo(map);
    else {
      for (const l of Object.values(baseLayers)) map.removeLayer(l);
      baseLayers[name]?.addTo(map);
      $('#basemap').value = name;
      prefs.set('map.base', name);
    }
    map.fitBounds([[m.bounds[1], m.bounds[0]], [m.bounds[3], m.bounds[2]]]);
  }
}));

// ---------- plugins (update server) ----------

const ANDROID = { 21: '5.0', 22: '5.1', 23: '6', 24: '7', 25: '7.1', 26: '8', 27: '8.1', 28: '9', 29: '10', 30: '11', 31: '12', 32: '12L', 33: '13', 34: '14', 35: '15', 36: '16' };

let appsList = [];

function renderApps(r) {
  $('#apk-url').textContent = r.url || '(set the public host in Settings)';
  $('#apk-configure').checked = r.configure_devices;
  $('#apk-versions').checked = r.version_choice;
  const vn = $('#apk-versions-note');
  vn.hidden = !r.version_choice;
  vn.textContent = !r.version_choice ? '' : r.versions?.length
    ? `Versions offered: ${r.versions.join(', ')}. A device picks one at or above its own with Check Versions and then sees the builds for it, for example to move to a newer ATAK.`
    : 'No plugins here say which ATAK version they are built for yet, so there are no versions to offer.';
  appsList = r.apps;
  // ATAK versions the plugins are built for, newest first.
  const sel = $('#apk-atak');
  const cur = sel.value;
  const vers = [...new Set(r.apps.filter((a) => a.is_plugin && a.atak_version).map((a) => a.atak_version))]
    .sort((a, b) => b.localeCompare(a, undefined, { numeric: true }));
  sel.innerHTML = '<option value="">Any ATAK version</option>' + vers.map((v) => `<option value="${esc(v)}">ATAK ${esc(v)}</option>`).join('');
  sel.value = vers.includes(cur) ? cur : '';
  sel.hidden = !vers.length;
  $('#apk-filters').hidden = !r.apps.length;
  renderAppRows();
}

// The list shows one compact row per package (all its builds, one per ATAK
// version); clicking it opens the builds with their details and buttons.
const appsOpen = new Set();
const vcmp = (x, y) => String(x || '').localeCompare(String(y || ''), undefined, { numeric: true });
const androidText = (sdk) => (sdk ? (ANDROID[sdk] ? ANDROID[sdk] + '+' : 'API ' + sdk) : '');

function appForPill(a) {
  const flavor = a.plugin_api ? a.plugin_api.split('.').pop() : '';
  return a.is_plugin
    ? (a.plugin_api ? `<span class="pill" title="A plugin built for ATAK ${esc(a.atak_version)}; runs on it and later versions">Plugin · ATAK ${esc(a.atak_version)}+${flavor && flavor !== a.atak_version ? ' ' + esc(flavor) : ''}</span>` : '<span class="pill">Plugin</span>')
    : '<span class="pill">App</span>';
}

function appBuildRow(a, many) {
  return `<tr class="app-build">
    <td></td>
    <td class="pkg-name">${a.description && a.description !== a.name ? `<div class="muted">${esc(a.description.length > 160 ? a.description.slice(0, 160) + '…' : a.description)}</div>` : ''}<div class="row-actions"><button class="small" data-kind-app="${esc(a.sha256)}" data-kind="${a.is_plugin ? 'app' : 'plugin'}" title="${a.is_plugin ? 'ATAK lists and installs it as a separate app, not a plugin' : 'ATAK lists it as a plugin'}">${a.is_plugin ? 'Treat as app' : 'Treat as plugin'}</button>
      ${many || a.offered ? `<button class="small" data-offer-app="${esc(a.sha256)}" data-offer="${a.offered ? '' : '1'}" data-version="${esc(a.version || String(a.version_code))}" title="${a.offered ? 'Devices are offered the newest build they can use, as before' : 'Devices are offered this build, even when a newer one is here'}">${a.offered ? 'Offer the newest build' : 'Offer only this build'}</button>` : ''}
      <button class="small" data-icon-app="${esc(a.sha256)}" title="Use your own icon (PNG, JPEG or WebP)">Change icon</button>
      <a class="button small" href="api/apps/${esc(a.sha256)}/apk">Download</a>
      <button class="small danger" data-del-app="${esc(a.sha256)}" data-name="${esc(a.name)} ${esc(a.version)}">Delete</button></div></td>
    <td>${esc(a.version || String(a.version_code))}</td>
    <td>${appForPill(a)}${a.kind ? '<div class="muted">set by you</div>' : ''}${a.offered ? '<div><span class="pill ok" title="You chose this build for devices">Offered to devices</span></div>' : ''}</td>
    <td>${esc(androidText(a.min_sdk))}</td>
    <td>${bytes(a.size)}</td>
    <td>${esc(date(a.uploaded))}<div class="muted">${esc(a.uploader)}</div></td></tr>`;
}

function renderAppRows() {
  const q = $('#apk-filter').value.trim().toLowerCase();
  const kind = $('#apk-kind').value;
  const atak = $('#apk-atak').value;
  const sort = $('#apk-sort').value;
  const list = appsList.filter((a) => (!q || `${a.name} ${a.package} ${a.description || ''} ${a.version || ''}`.toLowerCase().includes(q))
    && (!kind || (kind === 'plugin') === !!a.is_plugin)
    && (!atak || (a.is_plugin && a.atak_version === atak)));
  const byPkg = new Map();
  for (const a of list) {
    if (!byPkg.has(a.package)) byPkg.set(a.package, []);
    byPkg.get(a.package).push(a);
  }
  const groups = [...byPkg.values()].map((builds) => {
    builds.sort((x, y) => vcmp(y.atak_version, x.atak_version) || (y.version_code || 0) - (x.version_code || 0));
    return {
      pkg: builds[0].package, builds, first: builds[0], name: builds[0].name || builds[0].package,
      uploaded: builds.reduce((m, b) => (b.uploaded > m ? b.uploaded : m), ''),
      size: builds.reduce((n, b) => n + (b.size || 0), 0),
    };
  });
  groups.sort(sort === 'new' ? (x, y) => y.uploaded.localeCompare(x.uploaded)
    : sort === 'size' ? (x, y) => y.size - x.size
    : sort === 'builds' ? (x, y) => y.builds.length - x.builds.length || x.name.localeCompare(y.name)
    : (x, y) => x.name.localeCompare(y.name, undefined, { sensitivity: 'base' }));
  const pkgs = new Set(appsList.map((a) => a.package)).size;
  $('#apk-count').textContent = list.length === appsList.length
    ? (pkgs !== appsList.length ? `${pkgs} plugins and apps, ${appsList.length} builds` : '')
    : `${groups.length} of ${pkgs} shown`;
  $('#apk-expand').hidden = !groups.some((g) => !appsOpen.has(g.pkg));
  $('#apk-collapse').hidden = !groups.some((g) => appsOpen.has(g.pkg));
  $('#apk-table tbody').innerHTML = !appsList.length ? emptyRow(7, 'No plugins or apps yet')
    : !groups.length ? emptyRow(7, 'Nothing matches the filter') : groups.map((g) => {
      const open = appsOpen.has(g.pkg);
      const a = g.first;
      const one = g.builds.length === 1;
      const vers = [...new Set(g.builds.map((b) => b.version || String(b.version_code)))];
      const fors = [...new Set(g.builds.map((b) => (b.is_plugin && b.atak_version ? b.atak_version : '')).filter(Boolean))];
      const sdks = g.builds.map((b) => b.min_sdk).filter(Boolean);
      const offered = g.builds.find((b) => b.offered);
      return `<tr class="app-group${open ? ' open' : ''}" data-app-pkg="${esc(g.pkg)}" tabindex="0" aria-expanded="${open}">
      <td><div class="app-group-icon"><span class="caret" aria-hidden="true">▸</span><img class="app-icon" src="api/apps/${esc(a.sha256)}/icon" alt="" loading="lazy"></div></td>
      <td class="pkg-name"><strong>${esc(g.name)}</strong><div class="muted mono">${esc(g.pkg)}</div></td>
      <td>${vers.length === 1 ? esc(vers[0]) : `<span class="muted">${g.builds.length} builds</span>`}${offered && !one ? `<div class="muted">devices get ${esc(offered.version || String(offered.version_code))}</div>` : ''}</td>
      <td>${one || !fors.length ? appForPill(a) : `<span class="pill" title="Builds for these ATAK versions">ATAK ${fors.map(esc).join(' · ')}</span>`}</td>
      <td>${esc(androidText(sdks.length ? Math.min(...sdks) : 0))}</td>
      <td>${bytes(g.size)}</td>
      <td>${esc(date(g.uploaded))}</td></tr>${open ? g.builds.map((b) => appBuildRow(b, !one)).join('') : ''}`;
    }).join('');
}

function toggleAppGroup(row) {
  const pkg = row.dataset.appPkg;
  if (appsOpen.has(pkg)) appsOpen.delete(pkg); else appsOpen.add(pkg);
  renderAppRows();
  $(`#apk-table tr[data-app-pkg="${CSS.escape(pkg)}"]`)?.focus({ preventScroll: true });
}

$('#apk-table').addEventListener('click', (e) => {
  const row = e.target.closest('tr.app-group');
  if (row) toggleAppGroup(row);
});
$('#apk-table').addEventListener('keydown', (e) => {
  if (e.target.matches?.('tr.app-group') && (e.key === 'Enter' || e.key === ' ')) {
    e.preventDefault();
    toggleAppGroup(e.target);
  }
});
$('#apk-expand').addEventListener('click', () => {
  for (const r of document.querySelectorAll('#apk-table tr.app-group')) appsOpen.add(r.dataset.appPkg);
  renderAppRows();
});
$('#apk-collapse').addEventListener('click', () => {
  appsOpen.clear();
  renderAppRows();
});
$('#apk-sort').value = prefs.get('apk.sort', 'name');
if (!$('#apk-sort').value) $('#apk-sort').value = 'name';
$('#apk-sort').addEventListener('change', () => {
  prefs.set('apk.sort', $('#apk-sort').value);
  renderAppRows();
});

$('#apk-filter').addEventListener('input', renderAppRows);
$('#apk-kind').addEventListener('change', renderAppRows);
$('#apk-atak').addEventListener('change', renderAppRows);

async function loadApps() {
  renderApps(await api('GET', 'api/apps'));
}

$('#apk-form').addEventListener('submit', guard(async (e) => {
  e.preventDefault();
  const files = [...e.target.apk.files];
  if (!files.length) return;
  const fd = new FormData();
  for (const f of files) fd.append('apk', f, f.name);
  $('#apk-state').textContent = `Uploading ${plural(files.length, 'file')}…`;
  try {
    const r = await api('POST', 'api/apps', fd);
    renderApps(r);
    e.target.reset();
    if (r.added?.length) toast(`Added ${r.added.join(', ')}`);
    $('#apk-state').textContent = r.problems?.length ? r.problems.join('; ') : '';
  } catch (ex) {
    $('#apk-state').textContent = '';
    throw ex;
  }
}));

$('#apk-versions').addEventListener('change', guard(async (e) => {
  renderApps(await api('PUT', 'api/apps/settings', { version_choice: e.target.checked }));
  toast(e.target.checked ? 'Devices can now choose an ATAK version with Check Versions' : 'Devices get the list for their own ATAK version again');
}));

$('#apk-configure').addEventListener('change', guard(async (e) => {
  renderApps(await api('PUT', 'api/apps/settings', { configure_devices: e.target.checked }));
  toast(e.target.checked ? 'Devices get the update server when they next connect' : 'Devices are no longer pointed at the update server');
}));

// ---- mesh bridge ----

let meshTimer = null;

async function loadMesh() {
  clearTimeout(meshTimer);
  const [v, groups] = await Promise.all([api('GET', 'api/mesh'), api('GET', 'api/groups')]);
  allGroups = groups;
  // Don't redraw a form being edited.
  if (!$('#mesh-form').contains(document.activeElement) && !$('#mesh-form').matches(':hover')) renderMeshForm(v);
  renderMeshStatus(v);
  meshTimer = setTimeout(() => { if (currentTab === 'settings') loadMesh().catch(() => {}); }, 5000);
}

function renderMeshForm(v) {
  const f = $('#mesh-form');
  const s = v.settings;
  f.enabled.checked = s.enabled;
  for (const k of ['send_positions', 'send_chat', 'send_alerts', 'send_drawings', 'send_other']) f[k].checked = s[k];
  for (const k of ['position_seconds', 'sa_addr', 'chat_addr', 'direct_port', 'ttl']) f[k].value = s[k];
  const names = new Set([...v.available.map((i) => i.name), ...s.interfaces]);
  $('#mesh-ifaces').innerHTML = [...names].map((n) => {
    const a = v.available.find((i) => i.name === n);
    return `<label class="chip"><input type="checkbox" value="${esc(n)}"${s.interfaces.includes(n) ? ' checked' : ''}>${esc(n)}${a ? ` <span class="muted">${esc(a.addr)}</span>` : ' <span class="muted">(not here)</span>'}</label>`;
  }).join('') || '<span class="muted">No network interface here can multicast</span>';
  const names2 = allGroups.map((g) => g.name);
  if (!names2.includes(s.group)) names2.unshift(s.group);
  $('#mesh-group').innerHTML = names2.map((g) => `<option${g === s.group ? ' selected' : ''}>${esc(g)}</option>`).join('');
  $('#mesh-to').innerHTML = names2.map((g) => `<label class="chip"><input type="checkbox" value="${esc(g)}"${s.to_mesh.includes(g) ? ' checked' : ''}>${esc(g)}</label>`).join('');
}

function renderMeshStatus(v) {
  const st = v.status || {};
  const s = v.settings;
  $('#mesh-state').innerHTML = !s.enabled ? '<span class="pill">off</span>'
    : st.error ? '<span class="pill bad">not working</span>'
      : st.running ? '<span class="pill ok">on</span>' : '<span class="pill warn">starting</span>';
  if (!s.enabled) {
    $('#mesh-status').innerHTML = '';
    return;
  }
  const ifaces = (st.interfaces || []).map((i) => `${esc(i.name)}${i.addr ? ` (${esc(i.addr)})` : ''}${i.error ? `: <span class="error">${esc(i.error)}</span>` : ''}`).join(', ');
  const peers = (st.peers || []).map((p) => `<tr><td>${esc(p.callsign || '–')}</td><td class="mono">${esc(p.addr)}</td><td>${esc(p.format)}</td><td>${esc(ago(p.last))}</td></tr>`).join('');
  $('#mesh-status').innerHTML = `
    ${st.error ? `<p class="error">${esc(st.error)}</p>` : ''}
    <p class="muted">Interfaces: ${ifaces || 'none'} · ${st.from_mesh || 0} heard from the mesh · ${st.to_mesh || 0} sent to it${st.limited ? ` · ${st.limited} held back (rate limits)` : ''} · sending ${esc(st.format || '')}${st.xml_peer ? ` because ${esc(st.xml_peer)} only reads XML` : ''}</p>
    <h3>Heard on the mesh</h3>
    ${peers ? `<div class="table-wrap"><table><thead><tr><th>Callsign</th><th>Address</th><th>Format</th><th>Last heard</th></tr></thead><tbody>${peers}</tbody></table></div>` : '<p class="muted">Nothing heard yet in the last 2 minutes</p>'}`;
}

$('#mesh-form').addEventListener('submit', guard(async (e) => {
  e.preventDefault();
  const f = e.target;
  const picked = (box) => [...$(box).querySelectorAll('input:checked')].map((i) => i.value);
  const body = {
    enabled: f.enabled.checked, interfaces: picked('#mesh-ifaces'), group: f.group.value, to_mesh: picked('#mesh-to'),
    send_positions: f.send_positions.checked, send_chat: f.send_chat.checked, send_alerts: f.send_alerts.checked,
    send_drawings: f.send_drawings.checked, send_other: f.send_other.checked,
    position_seconds: Number(f.position_seconds.value) || 0, sa_addr: f.sa_addr.value, chat_addr: f.chat_addr.value,
    direct_port: Number(f.direct_port.value) || 0, ttl: Number(f.ttl.value) || 0,
  };
  const v = await api('PUT', 'api/mesh', body);
  document.activeElement?.blur();
  renderMeshForm(v);
  renderMeshStatus(v);
  toast(body.enabled ? 'Mesh bridge on' : 'Mesh bridge off');
}));

// ---- UDP CoT input ----

let udpTimer = null;

async function loadUDPInput() {
  clearTimeout(udpTimer);
  const [v, groups] = await Promise.all([api('GET', 'api/udp-input'), allGroups.length ? allGroups : api('GET', 'api/groups')]);
  allGroups = groups;
  const f = $('#udp-form');
  if (!f.contains(document.activeElement) && !f.matches(':hover')) renderUDPForm(v);
  renderUDPStatus(v);
  udpTimer = setTimeout(() => { if (currentTab === 'settings') loadUDPInput().catch(() => {}); }, 5000);
}

function renderUDPForm(v) {
  const f = $('#udp-form');
  const s = v.settings;
  f.enabled.checked = s.enabled;
  f.port.value = s.port;
  f.allow.value = s.allow.join('\n');
  const names = allGroups.map((g) => g.name);
  if (!names.includes(s.group)) names.unshift(s.group);
  $('#udp-group').innerHTML = names.map((g) => `<option${g === s.group ? ' selected' : ''}>${esc(g)}</option>`).join('');
}

function renderUDPStatus(v) {
  const st = v.status || {};
  const s = v.settings;
  $('#udp-state').innerHTML = !s.enabled ? '<span class="pill">off</span>'
    : st.error ? '<span class="pill bad">not working</span>'
      : st.running ? '<span class="pill ok">on</span>' : '<span class="pill warn">starting</span>';
  if (!s.enabled) {
    $('#udp-status').innerHTML = '';
    return;
  }
  const counts = [t(`${st.received || 0} events received`)];
  if (st.refused) counts.push(t(`${st.refused} from addresses not allowed`));
  if (st.unreadable) counts.push(t(`${st.unreadable} unreadable`));
  if (st.limited) counts.push(t(`${st.limited} over the rate limit`));
  if (st.ignored) counts.push(t(`${st.ignored} ignored (stale, pings, or a connected device's own)`));
  const rows = (st.senders || []).slice(0, 50).map((p) => `<tr><td data-no-i18n>${esc(p.callsign || '–')}</td><td class="mono" data-no-i18n>${esc(p.addr)}</td><td>${esc(p.format || '')}</td><td>${p.events}</td><td>${esc(ago(p.last))}</td></tr>`).join('');
  $('#udp-status').innerHTML = `
    ${st.error ? `<p class="error">${esc(st.error)}</p>` : ''}
    <p class="muted">${counts.map(esc).join(' · ')}</p>
    <h3>Senders</h3>
    ${rows ? `<div class="table-wrap"><table><thead><tr><th>Callsign</th><th>Address</th><th>Format</th><th>Received</th><th>Last heard</th></tr></thead><tbody>${rows}</tbody></table></div>` : '<p class="muted">Nothing received yet</p>'}`;
}

$('#udp-form').addEventListener('submit', guard(async (e) => {
  e.preventDefault();
  const f = e.target;
  const body = {
    enabled: f.enabled.checked, port: Number(f.port.value) || 0, group: f.group.value,
    allow: f.allow.value.split(/[\s,]+/).map((x) => x.trim()).filter(Boolean),
  };
  const v = await api('PUT', 'api/udp-input', body);
  document.activeElement?.blur();
  renderUDPForm(v);
  renderUDPStatus(v);
  toast(body.enabled ? 'UDP CoT input on' : 'UDP CoT input off');
}));

// ---- Meshtastic gateway ----

let mtTimer = null;

async function loadMeshtastic() {
  clearTimeout(mtTimer);
  const [v, groups] = await Promise.all([api('GET', 'api/meshtastic'), allGroups.length ? allGroups : api('GET', 'api/groups')]);
  allGroups = groups;
  const f = $('#mt-form');
  if (!f.contains(document.activeElement) && !f.matches(':hover')) renderMeshtasticForm(v);
  renderMeshtasticStatus(v);
  mtTimer = setTimeout(() => { if (currentTab === 'settings') loadMeshtastic().catch(() => {}); }, 5000);
}

function mtConnectionRows() {
  const f = $('#mt-form');
  $('#mt-address-row').hidden = f.connection.value !== 'tcp';
  $('#mt-device-row').hidden = f.connection.value !== 'serial';
}

function renderMeshtasticForm(v) {
  const f = $('#mt-form');
  const s = v.settings;
  f.enabled.checked = s.enabled;
  f.connection.value = s.connection;
  f.connection.querySelector('option[value="serial"]').disabled = !v.serial_supported && s.connection !== 'serial';
  f.address.value = s.address || '';
  f.device.value = s.device || (v.serial_devices[0] || '');
  f.channel.value = s.channel;
  f.position_seconds.value = s.position_seconds;
  for (const k of ['send_positions', 'send_chat', 'send_alerts', 'send_text', 'show_nodes']) f[k].checked = s[k];
  $('#mt-devices').innerHTML = v.serial_devices.map((d) => `<option value="${esc(d)}">`).join('');
  const names = allGroups.map((g) => g.name);
  if (!names.includes(s.group)) names.unshift(s.group);
  $('#mt-group').innerHTML = names.map((g) => `<option${g === s.group ? ' selected' : ''}>${esc(g)}</option>`).join('');
  $('#mt-to').innerHTML = names.map((g) => `<label class="chip"><input type="checkbox" value="${esc(g)}"${s.to_mesh.includes(g) ? ' checked' : ''}>${esc(g)}</label>`).join('');
  mtConnectionRows();
  const warn = [];
  if (!v.serial_supported) warn.push(t('A radio on USB works when EdgeTAK runs on Linux; here, connect to it over Wi-Fi or Ethernet.'));
  if (v.container && s.connection === 'serial') warn.push(t('EdgeTAK runs in a container: pass the radio in (devices and group_add in docker-compose.yml).'));
  $('#mt-warnings').innerHTML = warn.map((w) => `<div class="issue info"><span class="status-icon info" aria-hidden="true">●</span> <span>${esc(w)}</span></div>`).join('');
}

function renderMeshtasticStatus(v) {
  const st = v.status || {};
  const s = v.settings;
  $('#mt-state').innerHTML = !s.enabled ? `<span class="pill">${esc(t('off'))}</span>`
    : st.connected ? `<span class="pill ok">${esc(t('connected'))}</span>`
      : st.error ? `<span class="pill bad">${esc(t('not connected'))}</span>` : `<span class="pill warn">${esc(t('connecting'))}</span>`;
  const ch = (st.channels || []).find((c) => c.index === s.channel);
  $('#mt-channel-name').textContent = ch ? (ch.name || (ch.index === 0 ? t('primary') : '')) : '';
  if (!s.enabled) {
    $('#mt-status').innerHTML = '';
    return;
  }
  const r = st.radio;
  const rows = [];
  if (r) {
    rows.push([t('Radio'), `${esc(r.long_name || r.id)} <span class="mono muted" data-no-i18n>${esc(r.id)}</span>`]);
    rows.push([t('Firmware'), `<span data-no-i18n>${esc(r.firmware || '–')}</span> · ${esc(st.protocol || '')}`]);
  }
  rows.push([t('Traffic'), `${st.from_mesh || 0} ${esc(t('heard from the mesh'))} · ${st.to_mesh || 0} ${esc(t('sent to it'))}` +
    (st.limited ? ` · ${st.limited} ${esc(t('held back (airtime)'))}` : '') + (st.skipped ? ` · ${st.skipped} ${esc(t('not carried'))}` : '')]);
  const nodes = (st.nodes || []).map((n) => `<tr><td>${esc(n.tak ? (n.callsign || n.long_name) : (n.long_name || n.id))}${n.tak ? ' <span class="pill">ATAK</span>' : ''}</td>
    <td class="mono" data-no-i18n>${esc(n.id)}</td><td>${n.position ? esc(t('yes')) : '–'}</td>
    <td>${n.hops >= 0 ? n.hops : '–'}${n.via_mqtt ? ' <span class="pill">MQTT</span>' : ''}</td><td>${n.snr ? n.snr.toFixed(1) : '–'}</td><td>${esc(ago(n.last_heard))}</td></tr>`).join('');
  $('#mt-status').innerHTML = `
    ${st.error && !st.connected ? `<div class="issue warning"><span class="status-icon warning" aria-hidden="true">●</span> <span>${esc(st.error)}</span></div>` : ''}
    <dl class="kv">${rows.map(([k, val]) => `<dt>${esc(k)}</dt><dd>${val}</dd>`).join('')}</dl>
    <h3>${esc(t('Heard on the mesh'))}</h3>
    ${nodes ? `<div class="table-wrap"><table><thead><tr><th>${esc(t('Name'))}</th><th>${esc(t('Node'))}</th><th>${esc(t('Position'))}</th><th>${esc(t('Hops'))}</th><th>SNR</th><th>${esc(t('Last heard'))}</th></tr></thead><tbody>${nodes}</tbody></table></div>`
    : `<p class="muted">${esc(t('No radios heard in the last 24 hours'))}</p>`}
    <details><summary class="muted">${esc(t('Radio log'))}</summary><pre class="notes" data-no-i18n>${esc((st.log || []).join('\n') || '—')}</pre></details>`;
}

$('#mt-form').connection.addEventListener('change', mtConnectionRows);

$('#mt-form').addEventListener('submit', guard(async (e) => {
  e.preventDefault();
  const f = e.target;
  const body = {
    enabled: f.enabled.checked, connection: f.connection.value, address: f.address.value.trim(), device: f.device.value.trim(),
    channel: Number(f.channel.value) || 0, group: f.group.value, to_mesh: [...$('#mt-to').querySelectorAll('input:checked')].map((i) => i.value),
    send_positions: f.send_positions.checked, send_chat: f.send_chat.checked, send_alerts: f.send_alerts.checked,
    send_text: f.send_text.checked, show_nodes: f.show_nodes.checked, position_seconds: Number(f.position_seconds.value) || 0,
  };
  const v = await api('PUT', 'api/meshtastic', body);
  document.activeElement?.blur();
  renderMeshtasticForm(v);
  renderMeshtasticStatus(v);
  toast(body.enabled ? 'Meshtastic gateway on' : 'Meshtastic gateway off');
}));

// ---- extensions ----

const EXT_PERMS = {
  'cot:read': 'Receive CoT from its groups',
  'cot:write': 'Send CoT to its groups',
  'data:read': 'Read groups, connected devices, missions and position history',
};
let extTimer = null;
let extensions = [];

async function loadExtensions() {
  clearTimeout(extTimer);
  const [r, groups] = await Promise.all([api('GET', 'api/extensions'), api('GET', 'api/groups')]);
  allGroups = groups;
  // Don't redraw under a pointer choosing groups.
  if (!$('#ext-list').matches(':hover') || !extensions.length) renderExtensions(r.extensions);
  extTimer = setTimeout(() => { if (currentTab === 'extensions') loadExtensions().catch(() => {}); }, 5000);
}

function extState(x) {
  if (x.problem) return '<span class="pill bad">can’t run here</span>';
  if (x.running) return '<span class="pill ok">running</span>';
  if (x.enabled) return '<span class="pill warn">restarting</span>';
  return '<span class="pill">stopped</span>';
}

function extGroups(x, dir) {
  const chosen = dir === 'in' ? x.groups_in : x.groups_out;
  const label = dir === 'in' ? 'Receives CoT from these groups' : 'Sends CoT to these groups';
  return `<div class="muted picker-label">${label}${chosen.length ? '' : ' <span class="pill warn">none chosen</span>'}</div>
    <div class="group-picker" data-ext-dir="${dir}">${allGroups.map((g) => `<label class="chip"><input type="checkbox" value="${esc(g.name)}"${chosen.includes(g.name) ? ' checked' : ''}>${esc(g.name)}</label>`).join('') || '<span class="muted">No groups yet</span>'}</div>`;
}

function renderExtensions(list) {
  extensions = list;
  $('#ext-list').innerHTML = list.map((x) => {
    const perms = x.permissions || [];
    const facts = [];
    if (x.running) facts.push(`running since ${esc(ago(x.started))}`);
    if (perms.includes('cot:read')) facts.push(`${x.received} received${x.running && !x.streaming ? ' (not reading)' : ''}`);
    if (perms.includes('cot:write')) facts.push(`${x.sent} sent`);
    if (x.dropped) facts.push(`${x.dropped} dropped`);
    if (x.restarts) facts.push(`${x.restarts} restarts`);
    return `<div class="ext-item" data-ext="${esc(x.id)}">
      <div class="ext-head"><strong>${esc(x.name)}</strong> <span class="muted">${esc(x.version)} · ${esc(x.id)}</span> ${extState(x)}</div>
      ${x.description ? `<p class="muted">${esc(x.description)}</p>` : ''}
      ${x.author || x.homepage ? `<p class="muted">${x.author ? `By ${esc(x.author)}` : ''}${x.author && x.homepage ? ' · ' : ''}${x.homepage && /^https?:\/\//.test(x.homepage) ? `<a href="${esc(x.homepage)}" target="_blank" rel="noopener">${esc(x.homepage)}</a>` : ''}</p>` : ''}
      <div class="ext-perms">${perms.map((p) => `<span class="pill">${esc(EXT_PERMS[p] || p)}</span>`).join(' ')}${x.page ? ' <span class="pill">A page in the console</span>' : ''}${!perms.length && !x.page ? '<span class="muted">Asks for no permissions</span>' : ''}</div>
      ${perms.includes('cot:read') ? extGroups(x, 'in') : ''}
      ${perms.includes('cot:write') ? extGroups(x, 'out') : ''}
      ${x.problem ? `<p class="error">${esc(x.problem)}</p>` : ''}
      ${facts.length ? `<p class="muted">${facts.join(' · ')}</p>` : ''}
      ${x.last_exit && (!x.running || x.restarts) ? `<p class="muted">Last stopped: ${esc(x.last_exit)}</p>` : ''}
      <div class="inline-form">
        ${x.enabled ? '<button type="button" class="small" data-ext-stop>Stop</button>' : `<button type="button" class="small primary" data-ext-start${x.problem ? ' disabled' : ''}>Start</button>`}
        ${x.running ? '<button type="button" class="small" data-ext-restart>Restart</button>' : ''}
        ${x.page_path ? '<button type="button" class="small" data-ext-open>Open page</button>' : ''}
        <button type="button" class="small" data-ext-log>Log</button>
        <button type="button" class="small" data-ext-update>Update…</button>
        <button type="button" class="small danger" data-ext-remove>Remove</button>
        ${x.installed_by ? `<span class="muted">installed ${esc(ago(x.installed_at))} by ${esc(x.installed_by)}</span>` : ''}
      </div>
    </div>`;
  }).join('') || '<p class="muted">No extensions installed.</p>';
}

async function extSet(id, body) {
  renderExtensions((await api('PUT', `api/extensions/${encodeURIComponent(id)}`, body)).extensions);
}

const extPicker = Object.assign(document.createElement('input'), { type: 'file', accept: '.zip,application/zip' });
$('#ext-install').addEventListener('click', () => extPicker.click());
extPicker.addEventListener('change', guard(async () => {
  const file = extPicker.files[0];
  extPicker.value = '';
  if (!file) return;
  toast(`Uploading ${file.name}…`);
  const r = await fetch('api/extensions', { method: 'POST', headers: { 'X-EdgeTAK': '1', 'Content-Type': 'application/zip' }, body: file });
  const body = await r.json().catch(() => ({}));
  if (!r.ok) throw new Error(body.error || `HTTP ${r.status}`);
  const x = body.extension;
  toast(body.updated ? `${x.name} updated to ${x.version}` : `${x.name} installed: check what it may do, choose its groups, then start it`);
  await loadExtensions();
}));

$('#ext-list').addEventListener('change', guard(async (e) => {
  const picker = e.target.closest('[data-ext-dir]');
  if (!picker) return;
  const id = e.target.closest('.ext-item').dataset.ext;
  const groups = [...picker.querySelectorAll('input:checked')].map((i) => i.value);
  await extSet(id, { [picker.dataset.extDir === 'in' ? 'groups_in' : 'groups_out']: groups });
  toast('Groups saved');
}));

$('#ext-list').addEventListener('click', guard(async (e) => {
  const b = e.target.closest('button');
  const item = e.target.closest('.ext-item');
  if (!b || !item) return;
  const id = item.dataset.ext;
  const x = extensions.find((v) => v.id === id);
  if (b.hasAttribute('data-ext-start')) {
    // Translated one by one: the dialog's text is translated as a whole.
    const perms = (x.permissions || []).map((p) => (window.t || String)(EXT_PERMS[p] || p));
    if (!confirm(`Start ${x.name}? It runs on this server as a program${perms.length ? ', and may: ' + perms.join('; ') : ''}.`)) return;
    await extSet(id, { enabled: true });
    toast(`${x.name} started`);
  } else if (b.hasAttribute('data-ext-stop')) {
    await extSet(id, { enabled: false });
    toast(`${x.name} stopped`);
  } else if (b.hasAttribute('data-ext-restart')) {
    renderExtensions((await api('POST', `api/extensions/${encodeURIComponent(id)}/restart`)).extensions);
    toast(`${x.name} restarting`);
  } else if (b.hasAttribute('data-ext-open')) {
    $('#ext-page-title').textContent = x.name;
    $('#ext-page').src = x.page_path;
    $('#ext-page-new').href = x.page_path;
    $('#ext-page-card').hidden = false;
    $('#ext-page-card').scrollIntoView({ behavior: 'smooth' });
  } else if (b.hasAttribute('data-ext-log')) {
    const r = await api('GET', `api/extensions/${encodeURIComponent(id)}/log`);
    $('#ext-log-title').textContent = `${x.name}: log`;
    $('#ext-log').textContent = r.lines.join('\n') || 'Nothing printed yet.';
    $('#ext-log-dialog').showModal();
    $('#ext-log').scrollTop = $('#ext-log').scrollHeight;
  } else if (b.hasAttribute('data-ext-update')) {
    extPicker.click();
  } else if (b.hasAttribute('data-ext-remove')) {
    if (!confirm(`Remove ${x.name}? It stops and its files are deleted.`)) return;
    const data = confirm(`Also delete the data ${x.name} saved (its settings and files)? Cancel keeps it, for installing it again later.`);
    renderExtensions((await api('DELETE', `api/extensions/${encodeURIComponent(id)}${data ? '?data=1' : ''}`)).extensions);
    if ($('#ext-page').getAttribute('src') === x.page_path) $('#ext-page-close').click();
    toast(`${x.name} removed`);
  }
}));
$('#ext-page-close').addEventListener('click', () => {
  $('#ext-page-card').hidden = true;
  $('#ext-page').removeAttribute('src');
});
$('#ext-log-close').addEventListener('click', () => $('#ext-log-dialog').close());

// ---- logo ----

// printLogo is the logo for a printed sheet (opened in a new window).
const printLogo = () => (status?.logo ? `<img class="print-logo" src="${location.origin}/admin/logo.png?v=${encodeURIComponent(status.logo)}" alt="">` : '');

function renderLogo(v) {
  if (status) status.logo = v;
  showLogo(v);
  $('#logo-state').innerHTML = v ? '<span class="pill ok">custom</span>' : '<span class="pill">default</span>';
  $('#logo-preview').replaceChildren(v ? Object.assign(document.createElement('img'), { src: `/admin/logo.png?v=${encodeURIComponent(v)}`, alt: 'Current logo' }) : '');
  $('#logo-remove').hidden = !v;
}

async function loadLogo() {
  renderLogo((await api('GET', 'api/logo')).logo);
}

const logoPicker = Object.assign(document.createElement('input'), { type: 'file', accept: 'image/png,image/jpeg,image/webp' });
$('#logo-upload').addEventListener('click', () => logoPicker.click());
logoPicker.addEventListener('change', guard(async () => {
  const file = logoPicker.files[0];
  logoPicker.value = '';
  if (!file) return;
  const r = await fetch('api/logo', { method: 'PUT', headers: { 'X-EdgeTAK': '1', 'Content-Type': file.type }, body: file });
  const body = await r.json().catch(() => ({}));
  if (!r.ok) throw new Error(body.error || `HTTP ${r.status}`);
  renderLogo(body.logo);
  toast('Logo changed');
}));
$('#logo-remove').addEventListener('click', guard(async () => {
  if (!confirm('Remove the logo? The pages go back to the ◆ mark and the EdgeTAK icon.')) return;
  renderLogo((await api('DELETE', 'api/logo')).logo);
  toast('Logo removed');
}));

// Change icon: pick an image and send it as the request body.
let iconTarget = '';
const iconPicker = Object.assign(document.createElement('input'), { type: 'file', accept: 'image/png,image/jpeg,image/webp' });
iconPicker.addEventListener('change', guard(async () => {
  const file = iconPicker.files[0];
  iconPicker.value = '';
  if (!file || !iconTarget) return;
  const r = await fetch(`api/apps/${encodeURIComponent(iconTarget)}/icon`, { method: 'PUT', headers: { 'X-EdgeTAK': '1', 'Content-Type': file.type }, body: file });
  const body = await r.json().catch(() => ({}));
  if (!r.ok) throw new Error(body.error || `HTTP ${r.status}`);
  renderApps(body);
  // The icon URL is unchanged: reload the row's image.
  const img = $(`#apk-table img[src="api/apps/${iconTarget}/icon"]`);
  if (img) img.src = `api/apps/${iconTarget}/icon?t=${Date.now()}`;
  toast('Icon changed. Devices see it the next time ATAK refreshes its plugin list.');
}));

$('#apk-table').addEventListener('click', guard(async (e) => {
  if (e.target.dataset.kindApp) {
    const kind = e.target.dataset.kind;
    renderApps(await api('PUT', `api/apps/${encodeURIComponent(e.target.dataset.kindApp)}/kind`, { kind }));
    toast(`ATAK sees it as ${kind === 'app' ? 'an app' : 'a plugin'} the next time it refreshes the update server's list`);
    return;
  }
  if (e.target.dataset.offerApp) {
    const on = !!e.target.dataset.offer;
    renderApps(await api('PUT', `api/apps/${encodeURIComponent(e.target.dataset.offerApp)}/offered`, { offered: on }));
    toast(on ? `Devices are offered ${e.target.dataset.version} the next time ATAK refreshes the update server's list`
      : 'Devices are offered the newest build the next time ATAK refreshes the update server\'s list');
    return;
  }
  if (e.target.dataset.iconApp) {
    iconTarget = e.target.dataset.iconApp;
    iconPicker.click();
    return;
  }
  const id = e.target.dataset.delApp;
  if (!id || !confirm(`Delete ${e.target.dataset.name}? Devices can no longer install or update it from here.`)) return;
  renderApps(await api('DELETE', `api/apps/${encodeURIComponent(id)}`));
}));

// ---------- tak.gov plugins ----------

// ATAK 5.5 and later (a newer version the server has plugins for is added).
const TAKGOV_VERSIONS = ['5.9.0', '5.8.0', '5.7.0', '5.6.0', '5.5.0'];
const takgovVersionOK = (v) => /^\d+(\.\d+)*$/.test(v) && v.localeCompare('5.5', undefined, { numeric: true }) >= 0;
let takgov = {};
let takgovPlugins = [];
let takgovTimer = null;

function renderTakGov(v) {
  takgov = v;
  const pending = !v.linked && v.pending;
  $('#takgov-unlinked').hidden = v.linked || !!pending;
  $('#takgov-pending').hidden = !pending;
  $('#takgov-linked').hidden = !v.linked;
  $('#takgov-status').innerHTML = v.linked
    ? `<span class="pill ok" title="Linked ${esc(date(v.linked_at))}${v.linked_by ? ' by ' + esc(v.linked_by) : ''}">linked${v.account ? ': ' + esc(v.account) : ''}</span>`
    : '<span class="pill">not linked</span>';
  if (pending) {
    $('#takgov-code').textContent = v.pending.user_code;
    $('#takgov-open').href = v.pending.verification_uri_complete || v.pending.verification_uri;
  }
  const f = $('#takgov-form');
  if (!f.product.dataset.loaded) {
    // The last product browsed; one typed by hand before the dropdown may not be a choice.
    f.product.value = String(v.product || '').toUpperCase();
    if (!f.product.value) f.product.value = 'ATAK-CIV';
    f.product.dataset.loaded = '1';
  }
  // tak.gov's ATAK versions, plus the one last browsed (or the server's plugins are for).
  let chosen = f.version.value || v.product_version;
  if (!takgovVersionOK(chosen)) chosen = '5.6.0';
  const versions = [...new Set([...TAKGOV_VERSIONS, v.product_version, chosen].filter(takgovVersionOK))]
    .sort((a, b) => b.localeCompare(a, undefined, { numeric: true }));
  f.version.innerHTML = versions.map((x) => `<option>${esc(x)}</option>`).join('');
  f.version.value = chosen;
  clearTimeout(takgovTimer);
  if (pending) takgovTimer = setTimeout(pollTakGov, (v.pending.interval || 5) * 1000);
}

async function loadTakGov() {
  renderTakGov(await api('GET', 'api/takgov'));
  if (takgov.linked && !takgovPlugins.length && $('#takgov-table').hidden) showTakGovPlugins().catch(() => {});
}

async function pollTakGov() {
  if (!takgov.pending || $('#tab-plugins').hidden) return;
  let v;
  try {
    v = await api('POST', 'api/takgov/poll');
  } catch (ex) {
    $('#takgov-wait').textContent = ex.message;
    renderTakGov({ ...takgov, pending: null });
    return;
  }
  renderTakGov(v);
  if (v.state === 'linked') {
    toast(`Linked to tak.gov${v.account ? ' as ' + v.account : ''}`);
    showTakGovPlugins().catch((ex) => toast(ex.message));
  } else if (v.state === 'expired' || v.state === 'denied') {
    toast(v.state === 'denied' ? 'Sign-in was declined at tak.gov' : 'The code expired; link again');
  }
}

function renderTakGovPlugins() {
  const q = $('#takgov-filter').value.trim().toLowerCase();
  const list = takgovPlugins.filter((p) => !q || `${p.display_name} ${p.package_name} ${p.description}`.toLowerCase().includes(q));
  $('#takgov-table').hidden = false;
  $('#takgov-filter').hidden = !takgovPlugins.length;
  $('#takgov-table tbody').innerHTML = list.map((p, i) => `<tr>
    <td>${p.icon_url ? `<img class="app-icon" loading="lazy" src="api/takgov/icon?url=${encodeURIComponent(p.icon_url)}" alt="" onerror="this.style.visibility='hidden'">` : ''}</td>
    <td class="pkg-name"><strong>${esc(p.display_name || p.package_name)}</strong><div class="muted mono">${esc(p.package_name)}</div>${p.description ? `<div class="muted">${esc(p.description.length > 160 ? p.description.slice(0, 160) + '…' : p.description)}</div>` : ''}
      <div class="row-actions">${p.installed ? '<span class="pill ok">on this server</span>' : `<button class="small primary" data-takgov-install="${takgovPlugins.indexOf(p)}">Add</button>`}
        <span class="muted">${esc([p.version, p.apk_size_bytes ? bytes(p.apk_size_bytes) : ''].filter(Boolean).join(' · '))}</span></div></td></tr>`).join('')
    || emptyRow(2, takgovPlugins.length ? 'No plugin matches' : 'tak.gov lists no plugins for this product and version');
}

async function showTakGovPlugins() {
  const f = $('#takgov-form');
  const r = await api('GET', `api/takgov/plugins?product=${encodeURIComponent(f.product.value.trim())}&product_version=${encodeURIComponent(f.version.value.trim())}`);
  takgovPlugins = r.plugins;
  renderTakGovPlugins();
}

$('#takgov-link').addEventListener('click', guard(async () => {
  $('#takgov-wait').textContent = 'Waiting for you to sign in…';
  renderTakGov(await api('POST', 'api/takgov/link'));
}));
$('#takgov-cancel').addEventListener('click', () => {
  clearTimeout(takgovTimer);
  renderTakGov({ ...takgov, pending: null });
});
$('#takgov-unlink').addEventListener('click', guard(async () => {
  if (!confirm('Unlink the tak.gov account? Plugins already added stay on this server.')) return;
  renderTakGov(await api('DELETE', 'api/takgov'));
  takgovPlugins = [];
  $('#takgov-table').hidden = true;
  $('#takgov-filter').hidden = true;
}));
$('#takgov-form').addEventListener('submit', guard(async (e) => {
  e.preventDefault();
  await showTakGovPlugins();
}));
$('#takgov-filter').addEventListener('input', renderTakGovPlugins);
$('#takgov-form').version.addEventListener('change', () => $('#takgov-form').requestSubmit());
$('#takgov-table').addEventListener('click', guard(async (e) => {
  const btn = e.target.closest('[data-takgov-install]');
  if (!btn) return;
  const p = takgovPlugins[Number(btn.dataset.takgovInstall)];
  btn.disabled = true;
  btn.textContent = 'Adding…';
  try {
    const r = await api('POST', 'api/takgov/install', { apk_url: p.apk_url, apk_hash: p.apk_hash, icon_url: p.icon_url, name: p.display_name });
    renderApps(r);
    p.installed = true;
    renderTakGovPlugins();
    toast(`Added ${r.added.join(', ')}`);
  } catch (ex) {
    btn.disabled = false;
    btn.textContent = 'Add';
    throw ex;
  }
}));

$('#package-form').addEventListener('submit', guard(async (e) => {
  e.preventDefault();
  const file = e.target.assetfile.files[0];
  if (!file) return;
  const fd = new FormData();
  fd.append('assetfile', file, file.name);
  const groups = checkedIn('#package-upload-groups');
  const url = await (await api('POST', `/Marti/sync/missionupload?filename=${encodeURIComponent(file.name)}&creatorUid=admin-console`, fd)).text();
  if (groups.length) {
    const hash = new URL(url.trim(), location.href).searchParams.get('hash');
    await api('PUT', `api/packages/${hash}/groups`, { groups });
  }
  e.target.reset();
  toast(groups.length ? `Package uploaded for ${groups.join(', ')}` : 'Package uploaded');
  loadPackages();
}));

$('#packages-table').addEventListener('click', guard(async (e) => {
  const show = e.target.dataset.map;
  if (show) {
    const p = packageLayers.get(show);
    if (p && map?.hasLayer(p.layer)) forgetPackage(show);
    else await showPackage(show);
    loadPackages();
    return;
  }
  const edit = e.target.dataset.groups;
  if (edit) {
    const p = packagesByHash[edit];
    $('#package-groups-title').textContent = `Groups for ${p.name}`;
    renderChips('#package-groups-list', p.groups);
    $('#package-groups-dialog').dataset.hash = edit;
    $('#package-groups-dialog').showModal();
    return;
  }
  const hash = e.target.dataset.del;
  if (!hash || !confirm(`Delete ${e.target.dataset.name}?`)) return;
  forgetPackage(hash);
  await api('DELETE', `api/packages/${hash}`);
  toast('Package deleted');
  loadPackages();
}));

$('#package-groups-form').addEventListener('submit', guard(async (e) => {
  const dialog = $('#package-groups-dialog');
  if (e.submitter?.value !== 'save') return;
  e.preventDefault();
  const groups = checkedIn('#package-groups-list');
  if (!groups.length) {
    toast('Pick at least one group', true);
    return;
  }
  const p = await api('PUT', `api/packages/${dialog.dataset.hash}/groups`, { groups });
  dialog.close();
  toast(`${p.name}: available to ${groups.join(', ')}`);
  loadPackages();
}));

// ---------- video ----------

let videoStatus = null;
let editingFeed = null; // uid being edited, or null for a new feed

async function loadVideoFeeds() {
  videoStatus = await api('GET', 'api/video');
  renderVideoMarkers();
  return videoStatus;
}

async function loadVideo() {
  const [st, groups] = await Promise.all([loadVideoFeeds(), api('GET', 'api/groups'), loadMediaMTX().catch(() => {})]);
  allGroups = groups;
  renderAnon(st);
  // The tab refreshes every 5 s; the recordings folder is scanned less often.
  if (st.enabled && Date.now() - recCheckedAt > 15000) await loadRecordings().catch(() => {});
  const host = st.host;
  const removed = mtx?.install?.done === 'removed';
  $('#video-server-body').innerHTML = !st.enabled || removed
    ? `<h2>Media server</h2>${removed || mtx?.install?.running || mtx?.install?.done ? '' : '<p class="muted">The MediaMTX media server is not set up, so this server only lists external feeds (cameras or media servers with their own URL).</p>'}
       ${videoInstallHTML()}`
    : `<div class="card-head"><h2>Media server</h2>${st.mediamtx_error
      ? `<span class="pill bad" title="${esc(st.mediamtx_error)}">MediaMTX not reachable</span>` : '<span class="pill ok">MediaMTX connected</span>'}</div>
      <p class="muted">Publish to this server with an EdgeTAK username and password; pick any stream name. Live streams appear below automatically, visible to the publisher's groups.</p>
      <div class="publish-urls">
        <span class="muted">RTSP</span><code>rtsp://USER:PASSWORD@${esc(host)}:${st.rtsp_port}/NAME</code>
        <span class="muted">RTMP</span><code>rtmp://${esc(host)}:${st.rtmp_port}/NAME?user=USER&amp;pass=PASSWORD</code>
        <span class="muted">SRT</span><code>srt://${esc(host)}:${st.srt_port}?streamid=publish:NAME:USER:PASSWORD</code>
        ${st.rtsps_port ? `<span class="muted">RTSPS</span><code>rtsps://USER:PASSWORD@${esc(st.tls_host || host)}:${st.rtsps_port}/NAME</code>` : ''}
        ${st.rtmps_port ? `<span class="muted">RTMPS</span><code>rtmps://${esc(st.tls_host || host)}:${st.rtmps_port}/NAME?user=USER&amp;pass=PASSWORD</code>` : ''}
      </div>
      <p class="muted">ATAK UAS tool / DJI: use the RTMP or RTSP address. Viewers never need the password: their devices get personal links.</p>
      ${videoTLSNote(st)}`;

  $('#video-table tbody').innerHTML = st.feeds.map((f) => {
    const rec = recStatus && !recStatus.paused && (recStatus.settings.mode === 'all' || (recStatus.settings.mode === 'feeds' && f.record));
    const status = f.hosted
      ? (f.live ? `<span class="pill ok">live</span>${rec ? ' <span class="pill bad" title="Being recorded">● rec</span>' : ''} <span class="muted">${f.readers} watching${f.tracks?.length ? ' · ' + esc(f.tracks.join(', ')) : ''}</span>`
        : `<span class="pill">offline</span>${f.record && recStatus?.settings.mode === 'feeds' ? ' <span class="muted">records when live</span>' : ''}`)
      : '<span class="pill">external</span>';
    const pos = f.lat != null ? `<span class="mono">${f.lat.toFixed(5)}, ${f.lon.toFixed(5)}</span>` : '<span class="muted">—</span>';
    const anonOn = st.settings && st.settings.anon_publish !== 'off';
    const openNote = f.open_publish
      ? `<div class="muted">${anonOn ? '' : '<span class="pill warn" title="Turn on publishing without a login above">off</span> '}No-login publish: <span class="mono">rtsp://${esc(host)}:${st.rtsp_port}/${esc(f.path)}</span></div>` : '';
    const src = (f.hosted ? `server stream <span class="mono">${esc(f.path)}</span>${f.publisher ? ` · from ${esc(f.publisher)}` : (f.live ? ' · no login' : '')}` : `<span class="mono">${esc(redactURL(f.url))}</span>`) + openNote;
    return `<tr>
      <td><strong>${esc(f.alias)}</strong><div class="muted">${src}</div></td>
      <td>${status}</td>
      <td>${groupPills(f.groups)}</td>
      <td>${pos}</td>
      <td class="actions">
        ${f.hosted && f.live ? `<button class="small primary" data-act="watch" data-uid="${esc(f.uid)}">Watch</button>` : ''}
        ${f.saved ? `<button class="small" data-act="edit" data-uid="${esc(f.uid)}">Edit</button>
          <button class="small danger" data-act="delete" data-uid="${esc(f.uid)}">Delete</button>`
        : `<button class="small" data-act="save" data-uid="${esc(f.uid)}" title="Name it, choose who can watch and give it a position">Save as feed</button>`}
      </td></tr>`;
  }).join('') || emptyRow(5, st.enabled ? 'No feeds yet. Publish a stream or add an external camera.' : 'No feeds yet');
}

// Encrypted streaming (RTSPS, RTMPS): which certificate, and TAK ICU's switch.
function videoTLSNote(st) {
  if (!st.rtsps_port && !st.rtmps_port) {
    return st.tls_note ? `<p class="muted"><span>Encrypted streaming (RTSPS, RTMPS) is off:</span> <span>${esc(st.tls_note)}</span></p>` : '';
  }
  const icu = st.rtsps_port ? ` <span>In TAK ICU, turn on Use SSL and set the port to ${st.rtsps_port}.</span>` : '';
  return st.tls_cert === 'public'
    ? `<p class="muted"><span>Encrypted streams (RTSPS, RTMPS) use the server's public certificate, which phones and cameras trust.</span>${icu}</p>`
    : `<p class="muted"><span>Encrypted streams (RTSPS, RTMPS) use EdgeTAK's own certificate: apps that check it must trust EdgeTAK's CA. A Let's Encrypt certificate (Settings) is trusted everywhere.</span>${icu}</p>`;
}

// ---- installing and removing MediaMTX ----

const VIDEO_PORTS = 'RTSP 8554, RTMP 1935, SRT 8890/udp, RTSPS 8322, RTMPS 1936';
let videoRestartWait = false;

function videoInstallHTML() {
  const m = mtx || {};
  const i = m.install || {};
  const ports = i.ports ? `<p class="muted"><span>Firewall:</span> <span data-no-i18n>${esc(i.ports)}</span></p>` : '';
  if (i.running) return `<p><span class="pill warn">installing</span> <span>${esc(i.step || 'starting')}</span>…</p>`;
  if (i.done === 'installed') {
    return `<p><span class="pill ok">installed</span> ${m.self_restart
      ? '<span>MediaMTX is installed. EdgeTAK is restarting to start it…</span>'
      : '<span>MediaMTX is installed. Restart EdgeTAK to start video.</span>'}</p>${ports}`;
  }
  if (i.done === 'removed') {
    return `<p><span class="pill">removed</span> ${m.self_restart
      ? '<span>MediaMTX is removed. EdgeTAK is restarting…</span>'
      : '<span>MediaMTX is removed. Restart EdgeTAK to finish.</span>'}</p>${ports}`;
  }
  const err = i.error ? `<p class="error"><span>Installing MediaMTX failed:</span> <span data-no-i18n>${esc(i.error)}</span></p>` : '';
  if (!m.can_install) {
    return `${err}<p class="muted">${esc(m.install_note || 'To host streams here, reinstall with --video, which installs MediaMTX alongside EdgeTAK.')}</p>`;
  }
  return `${err}<p class="muted">To host streams here (from ATAK, drones, cameras and OBS), install MediaMTX. EdgeTAK downloads it from GitHub, checks it, runs it and keeps it updated from this page.</p>
    <div><button type="button" class="primary small" id="video-install">Install MediaMTX</button></div>`;
}

// After an install or removal EdgeTAK restarts: wait for it, then reload.
async function waitVideoRestart() {
  if (videoRestartWait) return;
  videoRestartWait = true;
  await new Promise((res) => setTimeout(res, 4000));
  for (let i = 0; i < 90; i++) {
    try {
      const res = await fetch('/', { cache: 'no-store' });
      if (res.ok) { location.reload(); return; }
    } catch { /* still restarting */ }
    await new Promise((res) => setTimeout(res, 2000));
  }
  toast('EdgeTAK has not come back yet. If it runs without a service manager, start it again.');
}

// Follow an install until it ends.
async function followVideoInstall() {
  let lost = 0;
  for (let n = 0; n < 600; n++) {
    try {
      await loadVideo();
      lost = 0;
    } catch {
      // EdgeTAK stopped answering: it finished and is restarting.
      if (++lost >= 2 && mtx?.self_restart) {
        mtx.install = { ...mtx.install, running: false, done: 'installed' };
        $('#video-server-body').innerHTML = `<h2>Media server</h2>${videoInstallHTML()}`;
        waitVideoRestart();
        return;
      }
    }
    const i = mtx?.install || {};
    if (!i.running) {
      if (i.error) toast(i.error);
      if (i.done && mtx.self_restart) waitVideoRestart();
      return;
    }
    await new Promise((res) => setTimeout(res, 1500));
  }
}

$('#video-server').addEventListener('click', guard(async (e) => {
  if (!e.target.closest('#video-install')) return;
  const paras = [`Install MediaMTX ${mtx.version}? EdgeTAK downloads it from GitHub and checks its checksum.`,
    mtx.firewall ? `It also opens the video ports in the firewall: ${VIDEO_PORTS}.`
      : `Devices reach it on ${VIDEO_PORTS}: open them in the firewall if one is on.`,
    mtx.self_restart ? 'EdgeTAK then restarts, so connected devices reconnect after a few seconds.' : 'Then restart EdgeTAK to start video.'];
  if (!confirm(paras.join('\n\n'))) return;
  mtx = await api('POST', 'api/video/mediamtx/install');
  await followVideoInstall();
}));

$('#mediamtx-remove').addEventListener('click', guard(async () => {
  const paras = ['Remove MediaMTX?',
    'Live streams stop and devices can no longer publish to this server. Saved feeds, external feeds and recordings are kept.',
    mtx.firewall ? 'It also closes the video ports in the firewall.' : '',
    mtx.self_restart ? 'EdgeTAK then restarts, so connected devices reconnect after a few seconds.' : 'Then restart EdgeTAK to finish.'];
  if (!confirm(paras.filter(Boolean).join('\n\n'))) return;
  const r = await api('POST', 'api/video/mediamtx/remove');
  mtx = r;
  if (r.warning) toast(r.warning);
  await loadVideo().catch(() => {});
  if (r.self_restart) waitVideoRestart();
}));

// ---- MediaMTX process (when EdgeTAK runs it) ----

let mtx = null;
let mtxChecked = false;

async function loadMediaMTX() {
  mtx = await api('GET', 'api/video/mediamtx');
  const card = $('#mediamtx-section');
  card.hidden = !mtx.managed;
  if (!mtx.managed) return;
  if (!mtxChecked && !mtx.latest) { // look for updates once per visit
    mtxChecked = true;
    api('POST', 'api/video/mediamtx/check').then(() => loadMediaMTX()).catch(() => {});
  }
  const u = mtx.update;
  $('#mediamtx-state').innerHTML = u.running ? '<span class="pill warn">updating</span>'
    : mtx.running && mtx.version ? '<span class="pill ok">running</span>' : mtx.running ? '<span class="pill warn">starting</span>' : '<span class="pill bad">stopped</span>';
  const info = [
    ['Version', mtx.version || 'unknown'],
    ['Latest release', mtx.latest ? `${mtx.latest.version} (${new Date(mtx.latest.published).toLocaleDateString()})` : 'not checked yet'],
    ['Running since', mtx.started ? new Date(mtx.started).toLocaleString() : '—'],
    ['Restarts', String(mtx.restarts)],
  ];
  if (mtx.last_exit) info.push(['Last exit', mtx.last_exit]);
  $('#mediamtx-info').innerHTML = info.map(([k, v]) => `<dt>${esc(k)}</dt><dd>${esc(v)}</dd>`).join('');

  $('#mediamtx-update-status').innerHTML = u.running ? `Updating: ${esc(u.step)}…`
    : u.error ? `<span class="error">${esc(u.error)}</span>`
    : u.result ? `<span class="pill ok">done</span> ${esc(u.result)}` : '';
  const up = $('#mediamtx-update');
  up.hidden = !mtx.update_available || u.running;
  if (mtx.latest) up.textContent = `Update to ${mtx.latest.version}`;
  const rb = $('#mediamtx-rollback');
  rb.hidden = !mtx.previous || u.running;
  rb.textContent = `Roll back to ${mtx.previous}`;
  for (const b of document.querySelectorAll('#mediamtx-actions button')) b.disabled = u.running;
  $('#mediamtx-remove').hidden = !mtx.removable;
  const notes = $('#mediamtx-notes');
  notes.hidden = !mtx.latest?.notes;
  if (mtx.latest) {
    notes.querySelector('pre').textContent = mtx.latest.notes;
    notes.querySelector('summary').innerHTML = `Release notes for ${esc(mtx.latest.version)} · <a href="${esc(mtx.latest.url)}" target="_blank" rel="noopener">GitHub</a>`;
  }
  const log = $('#mediamtx-log');
  const atBottom = log.scrollTop + log.clientHeight >= log.scrollHeight - 4;
  log.textContent = mtx.log.join('\n') || '(no output yet)';
  if (atBottom) log.scrollTop = log.scrollHeight;
}

$('#mediamtx-check').addEventListener('click', guard(async () => {
  await api('POST', 'api/video/mediamtx/check');
  await loadMediaMTX();
  toast(mtx.update_available ? `MediaMTX ${mtx.latest.version} is available` : `MediaMTX ${mtx.version} is the latest version`);
}));

$('#mediamtx-update').addEventListener('click', guard(async () => {
  const v = mtx.latest.version;
  if (!confirm(`Update MediaMTX ${mtx.version} to ${v}?\n\nLive streams drop for a few seconds while it restarts. If ${v} does not start, EdgeTAK goes back to ${mtx.version} automatically.`)) return;
  await api('POST', 'api/video/mediamtx/update', { version: v });
  toast(`Updating MediaMTX to ${v}`);
  await loadMediaMTX();
}));

$('#mediamtx-rollback').addEventListener('click', guard(async () => {
  if (!confirm(`Go back to MediaMTX ${mtx.previous}? Live streams drop for a few seconds.`)) return;
  await api('POST', 'api/video/mediamtx/rollback');
  toast(`Rolled back to ${mtx.previous}`);
  await loadMediaMTX();
}));

$('#mediamtx-restart').addEventListener('click', guard(async () => {
  if (!confirm('Restart MediaMTX? Live streams drop for a few seconds.')) return;
  await api('POST', 'api/video/mediamtx/restart');
  toast('MediaMTX restarting');
  setTimeout(() => loadMediaMTX().catch(() => {}), 2000);
}));

const redactURL = (u) => String(u || '').replace(/\/\/([^:/@]+):[^@]*@/, '//$1:•••@');
const feedByUID = (uid) => videoStatus?.feeds.find((f) => f.uid === uid);

function openFeedDialog(f) {
  editingFeed = f?.saved ? f.uid : null;
  const form = $('#feed-form');
  form.reset();
  $('#feed-dialog-title').textContent = f?.saved ? `Edit ${f.alias}` : 'Add feed';
  form.alias.value = f?.alias || '';
  const kind = f && !f.hosted ? 'url' : 'path';
  form.kind.value = kind;
  form.path.value = f?.hosted ? f.path : '';
  form.url.value = f && !f.hosted ? f.url : '';
  form.lat.value = f?.lat ?? '';
  form.lon.value = f?.lon ?? '';
  form.open_publish.checked = !!f?.open_publish;
  form.record.checked = !!f?.record;
  syncFeedKind();
  renderChips('#feed-groups', f?.groups || []);
  $('#feed-dialog').showModal();
}

function syncFeedKind() {
  const url = $('#feed-form').kind.value === 'url';
  $('#feed-url-label').hidden = !url;
  $('#feed-path-label').hidden = url;
  $('#feed-open-label').hidden = url;
  $('#feed-record-label').hidden = url;
}

// ---- publishing without a login ----

let anonEditing = false; // don't overwrite the form while the admin is changing it

function renderAnon(st) {
  $('#anon-card').hidden = !st.enabled;
  if (!st.enabled || anonEditing) return;
  const s = st.settings || { anon_publish: 'off', anon_groups: [] };
  for (const r of document.querySelectorAll('#anon-form input[name="anon"]')) r.checked = r.value === s.anon_publish;
  renderChips('#anon-groups', s.anon_groups || []);
  $('#anon-groups-wrap').hidden = s.anon_publish !== 'any';
  $('#anon-url').textContent = `rtsp://${st.host}:${st.rtsp_port}/NAME`;
  // What is accepted without a login right now.
  const open = [...new Map(st.feeds.filter((f) => f.saved && f.open_publish).map((f) => [f.path, f])).values()];
  const sum = $('#anon-summary');
  sum.className = '';
  if (s.anon_publish === 'off') {
    sum.innerHTML = '<span class="pill">off</span> <span>Every stream needs a login.</span>';
  } else if (s.anon_publish === 'any') {
    sum.innerHTML = '<span class="pill warn">any name</span> <span>Any stream name is accepted without a login.</span>';
  } else if (!open.length) {
    sum.innerHTML = '<span class="pill warn">none yet</span> <span>No feed accepts a stream without a login yet. Add one under Feeds: give it a stream name and tick Allow publishing without a login.</span>';
  } else {
    sum.innerHTML = `<span>Accepted without a login:</span> ${open.map((f) => `<code data-no-i18n>rtsp://${esc(st.host)}:${st.rtsp_port}/${esc(f.path)}</code>${st.rtsps_port ? `<code data-no-i18n>rtsps://${esc(st.tls_host || st.host)}:${st.rtsps_port}/${esc(f.path)}</code>` : ''}`).join(' ')}`;
  }
}

$('#anon-form').addEventListener('change', (e) => {
  anonEditing = true;
  if (e.target.name === 'anon') $('#anon-groups-wrap').hidden = e.target.value !== 'any';
});

$('#anon-form').addEventListener('submit', guard(async (e) => {
  e.preventDefault();
  const mode = new FormData(e.target).get('anon') || 'off';
  if (mode === 'any' && !confirm('Let anyone who can reach this server publish video under any stream name?\n\nThe safer choice is "Only to feeds marked …", which limits it to stream names you saved.')) return;
  await api('PUT', 'api/video/settings', { anon_publish: mode, anon_groups: checkedIn('#anon-groups') });
  anonEditing = false;
  toast('Saved');
  loadVideo();
}));
for (const r of document.querySelectorAll('#feed-form input[name="kind"]')) r.addEventListener('change', syncFeedKind);

$('#video-add').addEventListener('click', () => openFeedDialog(null));

$('#feed-map-center').addEventListener('click', () => {
  initMap();
  if (!map) return;
  const c = map.getCenter();
  $('#feed-form').lat.value = c.lat.toFixed(6);
  $('#feed-form').lon.value = c.lng.toFixed(6);
});

$('#feed-form').addEventListener('submit', guard(async (e) => {
  if (e.submitter?.value !== 'save') return;
  e.preventDefault();
  const f = e.target;
  const num = (v) => (v === '' ? null : Number(v));
  const body = {
    alias: f.alias.value, groups: checkedIn('#feed-groups'), lat: num(f.lat.value), lon: num(f.lon.value),
    ...(f.kind.value === 'url' ? { url: f.url.value } : { path: f.path.value, open_publish: f.open_publish.checked, record: f.record.checked }),
  };
  if ((body.lat == null) !== (body.lon == null)) throw new Error('Enter both latitude and longitude, or neither');
  await api(editingFeed ? 'PUT' : 'POST', editingFeed ? `api/video/feeds/${encodeURIComponent(editingFeed)}` : 'api/video/feeds', body);
  $('#feed-dialog').close();
  toast('Feed saved');
  loadVideo();
}));

$('#video-table').addEventListener('click', guard(async (e) => {
  const b = e.target.closest('button[data-act]');
  if (!b) return;
  const f = feedByUID(b.dataset.uid);
  switch (b.dataset.act) {
    case 'watch': return playFeed(f);
    case 'edit': return openFeedDialog(f);
    case 'save': return openFeedDialog({ ...f, saved: false, alias: f.alias });
    case 'delete':
      if (!confirm(`Delete the feed ${f.alias}? Devices lose it from their list.`)) return;
      await api('DELETE', `api/video/feeds/${encodeURIComponent(f.uid)}`);
      toast('Feed deleted');
      return loadVideo();
  }
}));

// ---- recording ----

let recStatus = null;
let recCheckedAt = 0;
let recEditing = false; // don't overwrite the form while the admin is changing it

function fmtDuration(sec) {
  sec = Math.round(sec || 0);
  const h = Math.floor(sec / 3600), m = Math.floor((sec % 3600) / 60), s = sec % 60;
  return h ? `${h} h ${String(m).padStart(2, '0')} min` : m ? `${m} min ${String(s).padStart(2, '0')} s` : `${s} s`;
}

const segURL = (stream, file, download) => `video/recordings/file?${new URLSearchParams({ path: stream, file, ...(download ? { download: '1' } : {}) })}`;

async function loadRecordings() {
  recCheckedAt = Date.now();
  recStatus = await api('GET', 'api/video/recordings');
  const r = recStatus;
  $('#record-card').hidden = !r.enabled;
  $('#recordings-card').hidden = !r.enabled || (!r.streams.length && r.settings.mode === 'off');
  $('#record-seg-min').textContent = r.segment_minutes;
  $('#record-state').innerHTML = r.paused ? '<span class="pill bad">paused: disk nearly full</span>'
    : r.settings.mode === 'off' ? '<span class="pill">off</span>'
    : `<span class="pill ok">${r.settings.mode === 'all' ? 'every stream' : 'saved feeds'}</span>`;
  if (!recEditing) {
    const f = $('#record-form');
    for (const el of f.querySelectorAll('input[name="mode"]')) el.checked = el.value === r.settings.mode;
    f.keep_days.value = r.settings.keep_days;
  }
  const disk = r.disk_total ? ` · disk ${Math.round((100 * r.disk_used) / r.disk_total)}% full (${fmtSize(r.disk_total - r.disk_used)} free)` : '';
  $('#record-usage').textContent = `Recordings use ${fmtSize(r.bytes)}${disk}.`;
  $('#recordings-total').textContent = r.streams.length ? `${plural(r.streams.reduce((n, s) => n + s.spans.length, 0), 'recording')} · ${fmtSize(r.bytes)}` : '';

  $('#recordings').innerHTML = r.streams.map((st) => `<div class="rec-stream">
      <div class="card-head"><h3>${esc(st.alias || st.path)}${st.alias ? ` <span class="muted mono">${esc(st.path)}</span>` : ''}</h3>
        <span><span class="muted">${fmtSize(st.bytes)}</span> <button type="button" class="small danger" data-rec-act="delete-all" data-path="${esc(st.path)}">Delete all</button></span></div>
      <div class="table-wrap"><table>
        <thead><tr><th>Started</th><th>Length</th><th>Size</th><th></th></tr></thead>
        <tbody>${st.spans.map((sp, i) => `<tr>
          <td>${esc(new Date(sp.start).toLocaleString())}${sp.recording ? ' <span class="pill bad">● recording</span>' : ''}</td>
          <td>${esc(fmtDuration(sp.duration))}${sp.segments.length > 1 ? ` <span class="muted">(${sp.segments.length} parts)</span>` : ''}</td>
          <td>${fmtSize(sp.bytes)}</td>
          <td class="actions">
            <button type="button" class="small primary" data-rec-act="play" data-path="${esc(st.path)}" data-i="${i}">Play</button>
            <a class="button small" href="video/recordings/export?${new URLSearchParams({ path: st.path, start: sp.start, duration: sp.duration })}" title="One MP4 file, made by the media server">Download</a>
            ${sp.recording ? '' : `<button type="button" class="small danger" data-rec-act="delete" data-path="${esc(st.path)}" data-i="${i}">Delete</button>`}
          </td></tr>`).join('')}</tbody>
      </table></div>
    </div>`).join('') || `<p class="muted">${r.settings.mode === 'off' ? 'Recording is off.' : 'No recordings yet. Streams are recorded while they are live.'}</p>`;
}

$('#record-form').addEventListener('input', () => { recEditing = true; });
$('#record-form').addEventListener('submit', guard(async (e) => {
  e.preventDefault();
  const f = e.target;
  const mode = new FormData(f).get('mode') || 'off';
  await api('PUT', 'api/video/recording', { mode, keep_days: Number(f.keep_days.value) });
  recEditing = false;
  toast(mode === 'off' ? 'Recording is off' : 'Recording settings saved');
  recCheckedAt = 0;
  loadVideo();
}));

$('#recordings').addEventListener('click', guard(async (e) => {
  const b = e.target.closest('[data-rec-act]');
  if (!b) return;
  const st = recStatus.streams.find((s) => s.path === b.dataset.path);
  const sp = st?.spans[Number(b.dataset.i)];
  const name = st?.alias || b.dataset.path;
  switch (b.dataset.recAct) {
    case 'play':
      return playRecording(st, sp);
    case 'delete':
      if (!confirm(`Delete the recording of ${name} from ${new Date(sp.start).toLocaleString()}? This cannot be undone.`)) return;
      await api('DELETE', `api/video/recordings?${new URLSearchParams({ path: st.path, start: sp.start })}`);
      break;
    case 'delete-all':
      if (!confirm(`Delete every recording of ${name}? This cannot be undone.`)) return;
      await api('DELETE', `api/video/recordings?${new URLSearchParams({ path: b.dataset.path })}`);
      break;
  }
  toast('Recording deleted');
  await loadRecordings();
}));

// A recording is played part by part (each part is one file, so seeking
// works within it); the next part starts when one ends.
let recQueue = null;

function playRecording(st, sp) {
  const video = $('#player');
  stopPlayer();
  const parts = sp.segments.slice().sort((a, b) => new Date(a.start) - new Date(b.start));
  recQueue = { st, parts, i: 0 };
  $('#player-title').textContent = `${st.alias || st.path} · ${new Date(sp.start).toLocaleString()}`;
  const list = $('#player-parts');
  list.hidden = parts.length < 2;
  list.innerHTML = parts.map((p, i) => `<button type="button" class="small" data-part="${i}">${esc(new Date(p.start).toLocaleTimeString())}</button>`).join('')
    + `<span class="spacer"></span><a class="button small" id="player-part-download" href="#">Download this part</a>`;
  if (parts.length < 2) list.hidden = true;
  $('#player-dialog').showModal();
  playPart(0);
  video.onended = () => { if (recQueue && recQueue.i < recQueue.parts.length - 1) playPart(recQueue.i + 1); };
}

function playPart(i) {
  const video = $('#player');
  const p = recQueue.parts[i];
  recQueue.i = i;
  video.src = segURL(recQueue.st.path, p.file);
  video.play().catch(() => {});
  const n = recQueue.parts.length;
  $('#player-status').textContent = `Recorded ${new Date(p.start).toLocaleString()} · ${n > 1 ? `part ${i + 1} of ${n} · ` : ''}${fmtDuration(p.duration)}${p.recording ? ' · still recording' : ''}`;
  for (const b of $('#player-parts').querySelectorAll('[data-part]')) b.classList.toggle('primary', Number(b.dataset.part) === i);
  const dl = $('#player-part-download');
  if (dl) dl.href = segURL(recQueue.st.path, p.file, true);
}

$('#player-parts').addEventListener('click', (e) => {
  const b = e.target.closest('[data-part]');
  if (b && recQueue) playPart(Number(b.dataset.part));
});

// ---- player (HLS through EdgeTAK's relay) ----

let hlsPlayer = null;
let hlsLoading = null;
function loadHls() {
  if (window.Hls) return Promise.resolve();
  hlsLoading ||= new Promise((resolve, reject) => {
    const s = document.createElement('script');
    s.src = 'vendor/hls.min.js';
    s.onload = resolve;
    s.onerror = () => { hlsLoading = null; reject(new Error('The video player could not be loaded')); };
    document.head.appendChild(s);
  });
  return hlsLoading;
}

async function playFeed(f) {
  if (!f?.hosted) throw new Error('Only streams on this server can be played in the console');
  const video = $('#player');
  stopPlayer();
  $('#player-title').textContent = f.alias;
  $('#player-status').textContent = 'Connecting…';
  $('#player-dialog').showModal();
  const src = `video/hls/${f.path.split('/').map(encodeURIComponent).join('/')}/index.m3u8`;
  if (video.canPlayType('application/vnd.apple.mpegurl')) {
    video.src = src; // Safari plays HLS natively
  } else {
    await loadHls();
    if (!Hls.isSupported()) throw new Error('This browser cannot play HLS video');
    hlsPlayer = new Hls({ liveSyncDurationCount: 2, manifestLoadingMaxRetry: 6 });
    hlsPlayer.on(Hls.Events.ERROR, (_, d) => {
      if (d.fatal) $('#player-status').textContent = `Playback error: ${d.details}. The stream may have stopped, or use a codec browsers can't play (H.265).`;
    });
    hlsPlayer.loadSource(src);
    hlsPlayer.attachMedia(video);
  }
  video.onplaying = () => { $('#player-status').textContent = 'Live. Delay is a few seconds behind real time.'; };
  video.play().catch(() => {});
}

function stopPlayer() {
  const video = $('#player');
  hlsPlayer?.destroy();
  hlsPlayer = null;
  recQueue = null;
  video.onended = null;
  $('#player-parts').hidden = true;
  video.removeAttribute('src');
  video.load();
}
$('#player-dialog').addEventListener('close', stopPlayer);

// ---- camera markers on the map ----

function cameraIcon(live) {
  const svg = `<svg xmlns="http://www.w3.org/2000/svg" width="30" height="30" viewBox="0 0 30 30"><circle cx="15" cy="15" r="13" fill="${live ? '#1f8f5c' : '#5d6c72'}" stroke="#000" stroke-width="1.5"/>` +
    '<rect x="7" y="10" width="12" height="10" rx="2" fill="#fff"/><path d="M19 13.5l5-3v9l-5-3z" fill="#fff"/></svg>';
  return L.divIcon({ className: 'camera-icon', html: svg, iconSize: [30, 30], iconAnchor: [15, 15], tooltipAnchor: [14, 0], popupAnchor: [0, -14] });
}

function renderVideoMarkers() {
  if (!map || !videoLayer) return;
  videoLayer.clearLayers();
  for (const f of videoStatus?.feeds || []) {
    if (f.lat == null || f.lon == null) continue;
    const m = L.marker([f.lat, f.lon], { icon: cameraIcon(!f.hosted || f.live) })
      .bindTooltip(esc(f.alias), { permanent: true, direction: 'right' })
      .bindPopup(`<strong>${esc(f.alias)}</strong><br>${f.hosted ? (f.live ? 'Live' : 'Offline') : 'External camera'}` +
        (f.hosted && f.live ? `<br><button class="small primary" data-watch="${esc(f.uid)}">Watch</button>` : ''));
    m.addTo(videoLayer);
  }
}

document.addEventListener('click', guard(async (e) => {
  const uid = e.target.dataset?.watch;
  if (uid) await playFeed(feedByUID(uid));
}));

// ---------- missions ----------

const ROLE_LABELS = { MISSION_SUBSCRIBER: 'subscribers can edit', MISSION_READONLY_SUBSCRIBER: 'read-only', MISSION_OWNER: 'everyone owner' };

async function loadMissions() {
  const missions = await api('GET', 'api/missions');
  $('#missions-table tbody').innerHTML = missions.map((m) => {
    const access = [
      m.password_protected ? '<span class="pill warn">password</span>' : '',
      m.invite_only ? '<span class="pill warn">invite only</span>' : '',
      `<span class="pill">${esc(ROLE_LABELS[m.default_role] || m.default_role)}</span>`,
    ].join('');
    return `<tr>
      <td><div><strong>${esc(m.name)}</strong>${m.description ? `<div class="muted">${esc(m.description)}</div>` : ''}
        ${m.items || m.files ? `<div><button class="small" data-map-mission="${esc(m.name)}">${missionShown(m.name) ? 'Hide on map' : 'Show on map'}</button></div>` : ''}</div></td>
      <td>${esc(m.creator || '—')}<div class="muted mono">${esc(m.creator_uid)}</div></td>
      <td>${groupPills(m.groups)}</td>
      <td>${access}</td>
      <td>${m.items}</td>
      <td>${m.files}</td>
      <td title="${esc(m.subscribers.join(', '))}">${m.subscribers.length}</td>
      <td>${m.logs}</td>
      <td title="${esc(date(m.last_edited))}">${ago(m.last_edited)}</td>
      <td class="actions">
        <button class="small" data-tpl-from="${esc(m.name)}">Save as template</button>
        <a class="button small" href="/Marti/api/missions/${encodeURIComponent(m.name)}/archive">Export</a>
        <button class="small danger" data-del-mission="${esc(m.name)}">Delete</button>
      </td></tr>`;
  }).join('') || emptyRow(10, 'No missions yet. Create one from Data Sync in ATAK.');
  loadTemplates().catch(() => {});
}

// ---- missions on the map ----
//
// A mission's map items (its latest CoT) and the files in it the map can
// read (KML, KMZ, GeoJSON, CoT, data packages) drawn as one layer.

const missionLayers = new Map(); // name -> { label, layer }
const MAP_FILE = /\.(kml|kmz|zip|geojson|json|cot|xml)$/i;

const missionShown = (name) => {
  const m = missionLayers.get(name);
  return !!(m && map?.hasLayer(m.layer));
};

function hideMission(name) {
  const m = missionLayers.get(name);
  if (!m) return;
  map?.removeLayer(m.layer);
  layersControl?.removeLayer(m.layer);
  delete overlayLayers[m.label];
  missionLayers.delete(name);
}

async function showMission(name) {
  initMap();
  if (!map) throw new Error('The map library could not be loaded');
  hideMission(name); // drawn fresh: missions change
  const path = `/Marti/api/missions/${encodeURIComponent(name)}`;
  const layer = L.featureGroup();
  await loadMilsymbol().catch(() => {});
  let count = 0, skipped = 0;
  const cot = await fetch(`${path}/cot`);
  if (!cot.ok) throw new Error(`Could not read the mission (${cot.status})`);
  count += await drawFile(layer, 'mission.xml', new Uint8Array(await cot.arrayBuffer()));
  const info = await fetch(path).then((r) => (r.ok ? r.json() : null)).catch(() => null);
  for (const c of info?.data?.[0]?.contents || []) {
    const f = c.data || {};
    if (!MAP_FILE.test(f.name || '')) continue;
    try {
      const r = await fetch(`/Marti/sync/content?hash=${encodeURIComponent(f.hash)}`);
      if (r.ok) count += await drawFile(layer, f.name, new Uint8Array(await r.arrayBuffer()));
    } catch {
      skipped++;
    }
  }
  if (!count) {
    toast(`${name} has nothing to show on a map${skipped ? ` (${plural(skipped, 'file')} couldn't be read)` : ''}`, true);
    return;
  }
  const label = `Mission: ${name}`;
  missionLayers.set(name, { label, layer });
  overlayLayers[label] = layer;
  layersControl.addOverlay(layer, label);
  layer.addTo(map);
  fitLayer(layer);
  toast(`${name}: ${plural(count, 'item')} on the map`);
}

$('#missions-table').addEventListener('click', guard(async (e) => {
  const show = e.target.dataset.mapMission;
  if (show) {
    if (missionShown(show)) hideMission(show);
    else await showMission(show);
    loadMissions();
    return;
  }
  const from = e.target.dataset.tplFrom;
  if (from) {
    const name = prompt(t('Name the template:'), from);
    if (!name || !name.trim()) return;
    renderTemplates(await api('POST', 'api/mission-templates', { mission: from, name: name.trim() }));
    toast('Template saved');
    return;
  }
  const name = e.target.dataset.delMission;
  if (!name || !confirm(`Delete mission "${name}"? Subscribers are notified and its change history is lost. Files stay on the Data Packages tab.`)) return;
  await api('DELETE', `api/missions/${encodeURIComponent(name)}`);
  toast('Mission deleted');
  loadMissions();
}));

// ---- mission templates ----

let missionTemplates = [];

async function loadTemplates() {
  renderTemplates(await api('GET', 'api/mission-templates'));
}

function renderTemplates(list) {
  missionTemplates = list;
  $('#tpl-table tbody').innerHTML = list.map((tp) => `<tr>
    <td><strong data-no-i18n>${esc(tp.name)}</strong>${tp.description ? `<div class="muted" data-no-i18n>${esc(tp.description)}</div>` : ''}
      <div class="muted">${esc(tp.from ? `${t('from')} ${tp.from}` : '')} · ${esc(tp.created_by)} · ${esc(date(tp.created))}</div></td>
    <td>${groupPills(tp.groups)}<div class="muted">${esc(ROLE_LABELS[tp.default_role] || tp.default_role)}${tp.invite_only ? ` · ${esc(t('invite only'))}` : ''}</div></td>
    <td>${plural(tp.items, 'map item')} · ${plural(tp.files, 'file')}${tp.missing_files ? `<div class="error">${esc(`${tp.missing_files} ${t('file(s) were deleted from Data Packages')}`)}</div>` : ''}</td>
    <td class="actions"><button class="small primary" data-tpl-new="${esc(tp.id)}">New mission</button> <button class="small" data-tpl-edit="${esc(tp.id)}">Edit</button> <button class="small danger" data-tpl-del="${esc(tp.id)}">Delete</button></td></tr>`).join('')
    || emptyRow(4, 'No templates yet');
}

$('#tpl-table').addEventListener('click', guard(async (e) => {
  const b = e.target.closest('button');
  if (!b) return;
  const tpl = missionTemplates.find((x) => x.id === (b.dataset.tplNew || b.dataset.tplEdit || b.dataset.tplDel));
  if (!tpl) return;
  if (b.dataset.tplNew) {
    const f = $('#tpl-new-form');
    f.reset();
    f.dataset.id = tpl.id;
    $('#tpl-new-name').textContent = tpl.name;
    f.name.value = `${tpl.name} ${new Date().toISOString().slice(0, 10)}`;
    $('#tpl-new').showModal();
  } else if (b.dataset.tplEdit) {
    const f = $('#tpl-edit-form');
    f.dataset.id = tpl.id;
    f.name.value = tpl.name;
    f.description.value = tpl.description || '';
    f.default_role.value = tpl.default_role || 'MISSION_SUBSCRIBER';
    f.invite_only.checked = tpl.invite_only;
    if (!allGroups.length) allGroups = await api('GET', 'api/groups');
    renderChips('#tpl-edit-groups', tpl.groups);
    $('#tpl-edit').showModal();
  } else if (confirm(`Delete the template "${tpl.name}"? Missions made from it stay.`)) {
    renderTemplates(await api('DELETE', `api/mission-templates/${encodeURIComponent(tpl.id)}`));
    toast('Template deleted');
  }
}));

$('#tpl-new').addEventListener('close', guard(async () => {
  const d = $('#tpl-new');
  if (d.returnValue !== 'create') return;
  const f = $('#tpl-new-form');
  const r = await api('POST', `api/mission-templates/${encodeURIComponent(f.dataset.id)}/create`,
    { name: f.name.value.trim(), password: f.password.value, invite: f.invite.checked });
  toast(`Mission ${r.mission} made · ${plural(r.items, 'map item')} · ${plural(r.files, 'file')}${r.invited ? ` · ${plural(r.invited, 'device')} invited` : ''}`);
  if (r.missing_files) toast(`${r.missing_files} ${t('file(s) were deleted from Data Packages')}`, true);
  loadMissions();
}));

$('#tpl-edit').addEventListener('close', guard(async () => {
  const d = $('#tpl-edit');
  if (d.returnValue !== 'save') return;
  const f = $('#tpl-edit-form');
  renderTemplates(await api('PUT', `api/mission-templates/${encodeURIComponent(f.dataset.id)}`, {
    name: f.name.value.trim(), description: f.description.value.trim(), default_role: f.default_role.value,
    invite_only: f.invite_only.checked, groups: checkedIn('#tpl-edit-groups'),
  }));
  toast('Template saved');
}));

// ---------- MEDEVAC ----------
//
// 9-line MEDEVAC requests from ATAK's MedLine tool: a board with each line
// decoded, a status the console tracks, and markers on the map.

let medevacs = [];
let medevacNewest = null; // the newest request seen, to notice new ones
const MEDEVAC_STATUS = { open: 'Requested', acknowledged: 'Acknowledged', en_route: 'En route', complete: 'Complete', cancelled: 'Cancelled' };
const MEDEVAC_PREC = [['urgent', 'A', 'Urgent'], ['urgent_surgical', 'B', 'Urgent surgical'], ['priority', 'C', 'Priority'], ['routine', 'D', 'Routine'], ['convenience', 'E', 'Convenience']];
const MEDEVAC_SECURITY = { 0: 'N - No enemy troops in area', 1: 'P - Possible enemy troops in area', 2: 'E - Enemy troops, approach with caution', 3: 'X - Enemy troops, armed escort required' };
const MEDEVAC_MARKING = { 0: 'A - Panels', 1: 'B - Pyrotechnic signal', 2: 'C - Smoke', 3: 'D - None', 4: 'E - Other' };
const num = (v) => Number(v) || 0;

async function loadMedevac() {
  medevacs = await api('GET', 'api/medevac');
  renderMedevac();
}

function medevacPatients(m) {
  const f = m.fields || {};
  return MEDEVAC_PREC.filter(([k]) => num(f[k])).map(([k, l, name]) => `<span class="pill${k.startsWith('urgent') ? ' bad' : k === 'priority' ? ' warn' : ''}" title="${esc(name)}">${num(f[k])} ${esc(l)}</span>`).join(' ');
}

function renderMedevac() {
  const all = $('#medevac-filter').value === 'all';
  const list = medevacs.filter((m) => all || (m.status !== 'complete' && m.status !== 'cancelled'));
  $('#medevac-table tbody').innerHTML = list.map((m) => {
    const f = m.fields || {};
    const type = [num(f.litter) ? `${num(f.litter)} ${t('litter')}` : '', num(f.ambulatory) ? `${num(f.ambulatory)} ${t('ambulatory')}` : ''].filter(Boolean).join(', ');
    return `<tr${m.status === 'open' ? ' class="medevac-open"' : ''}>
      <td><strong data-no-i18n>${esc(m.title)}</strong>
        <div class="muted"><span data-no-i18n>${esc(m.from_callsign || '')}</span>${m.username ? ` · <span data-no-i18n>${esc(m.username)}</span>` : ''} · ${esc(ago(m.created))}${m.removed ? ` · <span class="pill">${esc(t('removed on the device'))}</span>` : ''}</div>
        <div class="row-actions"><button class="small" data-medevac="${esc(m.id)}">Details</button> <button class="small" data-medevac-map="${esc(m.id)}">Show on map</button></div></td>
      <td>${medevacPatients(m) || '<span class="muted">—</span>'}${type ? `<div class="muted">${esc(type)}</div>` : ''}</td>
      <td><span class="mono" data-no-i18n>${esc(m.mgrs || '')}</span><div class="muted mono">${m.lat.toFixed(5)}, ${m.lon.toFixed(5)}</div></td>
      <td><select data-medevac-status="${esc(m.id)}" aria-label="Status">${Object.entries(MEDEVAC_STATUS).map(([k, v]) => `<option value="${k}"${m.status === k ? ' selected' : ''}>${esc(t(v))}</option>`).join('')}</select>
        ${m.status_by ? `<div class="muted">${esc(m.status_by)} · ${esc(ago(m.status_at))}</div>` : ''}</td></tr>`;
  }).join('') || emptyRow(4, all ? 'No MEDEVAC requests yet' : 'No active MEDEVAC requests');
  drawMedevacs();
}

function drawMedevacs() {
  if (!medevacLayer) return;
  medevacLayer.clearLayers();
  for (const m of medevacs) {
    if (m.status === 'complete' || m.status === 'cancelled') continue;
    const icon = L.divIcon({ className: 'medevac-icon', html: '<span>✚</span>', iconSize: [26, 26], iconAnchor: [13, 13] });
    L.marker([m.lat, m.lon], { icon }).bindTooltip(`<span data-no-i18n>${esc(m.title)}</span>`, { direction: 'right', offset: [12, 0] })
      .on('click', () => showMedevac(m.id)).addTo(medevacLayer);
  }
}

function showMedevac(id) {
  const m = medevacs.find((x) => x.id === id);
  if (!m) return;
  const f = m.fields || {};
  const yes = (k) => f[k] === 'true';
  const line = (n, label, value) => `<tr><td class="muted">${n}</td><td class="muted">${esc(t(label))}</td><td data-no-i18n>${value || '<span class="muted">—</span>'}</td></tr>`;
  const counts = (pairs) => pairs.filter(([k]) => num(f[k])).map(([k, l]) => `${num(f[k])} × ${esc(t(l))}`).join('<br>');
  const equipment = [['equipment_none', 'None'], ['hoist', 'Hoist'], ['extraction_equipment', 'Extraction equipment'], ['ventilator', 'Ventilator'], ['equipment_other', 'Other']]
    .filter(([k]) => yes(k)).map(([, l]) => esc(t(l))).join(', ') + (f.equipment_detail ? `: ${esc(f.equipment_detail)}` : '');
  const terrain = [['terrain_none', 'None'], ['terrain_slope', 'Slope'], ['terrain_rough', 'Rough'], ['terrain_loose', 'Loose'], ['terrain_other', 'Other']]
    .filter(([k]) => yes(k)).map(([k, l]) => esc(t(l)) + (k === 'terrain_slope' && f.terrain_slope_dir ? ` (${esc(f.terrain_slope_dir)})` : '')).join(', ')
    + (f.terrain_other_detail ? `: ${esc(f.terrain_other_detail)}` : '') + (f.obstacles ? `<div>${esc(t('Obstacles'))}: ${esc(f.obstacles)}</div>` : '');
  const marking = f.hlz_marking === '4' && f.hlz_other ? `E - ${esc(f.hlz_other)}` : esc(t(MEDEVAC_MARKING[f.hlz_marking] || ''));
  $('#medevac-dialog-title').textContent = m.title;
  $('#medevac-body').innerHTML = `
    <p class="muted"><span data-no-i18n>${esc(m.from_callsign || '')}</span>${m.username ? ` · <span data-no-i18n>${esc(m.username)}</span>` : ''} · ${esc(date(m.created))} · ${esc(t(MEDEVAC_STATUS[m.status] || m.status))}</p>
    <div class="table-wrap"><table class="medevac-lines"><tbody>
      ${line(1, 'Location', `${esc(m.mgrs || '')}<div class="muted mono">${m.lat.toFixed(6)}, ${m.lon.toFixed(6)}</div>`)}
      ${line(2, 'Frequency and callsign', [esc(f.freq || ''), esc(m.title)].filter(Boolean).join(' · '))}
      ${line(3, 'Patients by precedence', counts(MEDEVAC_PREC.map(([k, l, name]) => [k, `${l} - ${name}`])))}
      ${line(4, 'Special equipment', equipment)}
      ${line(5, 'Patients by type', counts([['litter', 'Litter'], ['ambulatory', 'Ambulatory']]))}
      ${line(6, 'Security at pick-up site', esc(t(MEDEVAC_SECURITY[f.security] || '')))}
      ${line(7, 'Marking of pick-up site', marking)}
      ${line(8, 'Patient nationality and status', counts([['us_military', 'US military'], ['us_civilian', 'US civilian'], ['nonus_military', 'Non-US military'], ['nonus_civilian', 'Non-US civilian'], ['epw', 'EPW'], ['child', 'Child']]))}
      ${line(9, 'Terrain and obstacles', terrain)}
    </tbody></table></div>
    ${f.medline_remarks ? `<p data-no-i18n>${esc(f.medline_remarks)}</p>` : ''}
    ${m.zmists && m.zmists.length ? `<h3>ZMIST</h3><div class="table-wrap"><table><thead><tr><th>${esc(t('Patient'))}</th><th>Z</th><th>M</th><th>I</th><th>S</th><th>T</th></tr></thead><tbody data-no-i18n>
      ${m.zmists.map((z) => `<tr><td>${esc(z.title)}</td><td>${esc(z.z || '')}</td><td>${esc(z.m || '')}</td><td>${esc(z.i || '')}</td><td>${esc(z.s || '')}</td><td>${esc(z.t || '')}</td></tr>`).join('')}</tbody></table></div>` : ''}
    <h3>${esc(t('History'))}</h3>
    <ul class="medevac-history">${(m.history || []).map((h) => `<li>${esc(date(h.at))} · ${esc(t(MEDEVAC_STATUS[h.what] || h.what))}${h.by ? ` · <span data-no-i18n>${esc(h.by)}</span>` : ''}</li>`).join('')}</ul>
    <div class="inline-form"><button type="button" class="small" data-medevac-map="${esc(m.id)}">Show on map</button><span class="spacer"></span><button type="button" class="small danger" data-medevac-del="${esc(m.id)}">Remove from board</button></div>`;
  const d = $('#medevac-dialog');
  if (!d.open) d.showModal();
}

function showMedevacOnMap(id) {
  const m = medevacs.find((x) => x.id === id);
  if (!m) return;
  initMap();
  if (!map) return;
  drawMedevacs();
  setMapVisible(true, false);
  map.invalidateSize();
  fittedOnce = true;
  map.setView([m.lat, m.lon], Math.max(map.getZoom(), 15));
}

const medevacClick = guard(async (e) => {
  const b = e.target.closest('button');
  if (!b) return;
  if (b.dataset.medevac) return showMedevac(b.dataset.medevac);
  if (b.dataset.medevacMap) {
    $('#medevac-dialog').close();
    return showMedevacOnMap(b.dataset.medevacMap);
  }
  const id = b.dataset.medevacDel;
  const m = medevacs.find((x) => x.id === id);
  if (!m || !confirm(`Remove "${m.title}" from the board? It stays on devices.`)) return;
  medevacs = await api('DELETE', `api/medevac/${encodeURIComponent(id)}`);
  $('#medevac-dialog').close();
  renderMedevac();
  toast('Removed from the board');
});
$('#medevac-table').addEventListener('click', medevacClick);
$('#medevac-body').addEventListener('click', medevacClick);
$('#medevac-filter').addEventListener('change', renderMedevac);
$('#medevac-table').addEventListener('change', guard(async (e) => {
  const id = e.target.dataset.medevacStatus;
  if (!id) return;
  medevacs = await api('PUT', `api/medevac/${encodeURIComponent(id)}/status`, { status: e.target.value });
  renderMedevac();
  toast('Status saved');
}));

// The tab's badge and a toast for new requests, wherever the console is.
async function pollMedevac() {
  const s = await api('GET', 'api/medevac?summary=1');
  const badge = $('#medevac-badge');
  badge.hidden = !s.active;
  badge.textContent = s.active;
  if (medevacNewest !== null && s.newest > medevacNewest) {
    toast(t('New MEDEVAC request'), true);
    if (currentTab === 'medevac') loadMedevac().catch(() => {});
  }
  if (medevacNewest === null || s.newest > medevacNewest) medevacNewest = s.newest;
  if (s.active && map && !medevacs.length) loadMedevac().catch(() => {});
}
setInterval(() => pollMedevac().catch(() => {}), 10000);
setTimeout(() => pollMedevac().catch(() => {}), 1500);

// ---------- send to devices ----------

function sendScope() {
  return document.querySelector('input[name="send-scope"]:checked').value;
}

function syncSendScope() {
  const scope = sendScope();
  $('#send-groups').hidden = scope !== 'groups';
  $('#send-clients').hidden = scope !== 'clients';
}

let contactLoaded = false;

async function loadSendLive() {
  const [history, inbox] = await Promise.all([api('GET', 'api/send/history'), api('GET', 'api/send/inbox')]);
  $('#send-history tbody').innerHTML = history.map((h) => `<tr>
      <td title="${esc(date(h.time))}">${ago(h.time)}</td>
      <td><span class="pill">${esc(h.kind)}</span> ${esc(h.summary)}</td>
      <td>${esc(h.to)}</td><td>${h.delivered}</td><td>${esc(h.admin)}</td></tr>`).join('')
    || emptyRow(5, 'Nothing sent yet');
  $('#send-inbox tbody').innerHTML = inbox.map((m) => `<tr>
      <td title="${esc(date(m.time))}">${ago(m.time)}</td>
      <td><strong>${esc(m.from_callsign || m.from_uid)}</strong><div class="muted">${esc(m.username || 'anonymous')}</div></td>
      <td style="white-space: pre-wrap">${esc(m.text)}</td>
      <td class="actions"><button class="small" data-reply="${esc(m.from_uid)}" data-name="${esc(m.from_callsign)}">Reply</button></td></tr>`).join('')
    || emptyRow(4, 'No messages yet');
}

// ---------- scheduled sends ----------

let schedules = [];
let editingSched = null;
let schedPackages = [];
const DAY_NAMES = ['Sun', 'Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat'];

function schedWhen(c) {
  const t = new Date(c.start).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' });
  const until = c.until ? `, until ${new Date(c.until).toLocaleDateString()}` : '';
  switch (c.repeat) {
    case 'once': return `once, ${date(c.start)}`;
    case 'hourly': return `every ${c.every} hour${c.every === 1 ? '' : 's'} from ${t}${until}`;
    case 'daily': return `every day at ${t}${until}`;
    case 'weekdays': return `weekdays at ${t}${until}`;
    default: return `${c.days.map((d) => DAY_NAMES[d]).join(', ')} at ${t}${until}`;
  }
}

function renderSchedules(list) {
  schedules = list;
  $('#sched-tz').textContent = Intl.DateTimeFormat().resolvedOptions().timeZone;
  $('#sched-table tbody').innerHTML = list.map((c) => {
    const done = !c.next;
    return `<tr${c.off || done ? ' class="dim"' : ''}>
    <td><div><strong>${esc(c.name)}</strong>${c.off ? ' <span class="pill warn">paused</span>' : done ? ' <span class="pill">finished</span>' : ''}
      <div class="muted">${c.kind === 'message' ? esc(truncateText(c.text, 90)) : 'Data package: ' + esc(c.package_name || '(deleted)')}</div></div></td>
    <td>${c.all ? 'everyone' : c.groups.map((g) => `<span class="pill">${esc(g)}</span>`).join(' ')}</td>
    <td><div>${esc(schedWhen(c))}${c.next && !c.off ? `<div class="muted">next ${esc(date(c.next))}</div>` : ''}</div></td>
    <td>${c.last_run || c.last_result ? `<div class="muted">${c.last_run ? esc(ago(c.last_run)) + ': ' : ''}${esc(c.last_result || '')}</div>` : '<span class="muted">not yet</span>'}</td>
    <td class="actions wrap-actions">
      <button class="small" data-sched-run="${esc(c.id)}">Send now</button>
      <button class="small" data-sched-edit="${esc(c.id)}">Edit</button>
      ${done ? '' : `<button class="small" data-sched-off="${esc(c.id)}">${c.off ? 'Resume' : 'Pause'}</button>`}
      <button class="small danger" data-sched-del="${esc(c.id)}">Delete</button></td></tr>`;
  }).join('') || emptyRow(5, 'Nothing scheduled');
}

async function loadSchedules() {
  renderSchedules(await api('GET', 'api/schedules'));
}

function schedFormChanged() {
  const f = $('#sched-form');
  const pkg = f.kind.value === 'package';
  $('#sched-text-row').hidden = pkg;
  $('#sched-pkg-row').hidden = !pkg;
  $('#sched-groups-row').hidden = f.all.checked;
  $('#sched-every-row').hidden = f.repeat.value !== 'hourly';
  $('#sched-days').hidden = f.repeat.value !== 'weekly';
}

async function openSchedDialog(c) {
  if (!allGroups.length) allGroups = await api('GET', 'api/groups');
  schedPackages = await api('GET', 'api/packages');
  editingSched = c;
  const f = $('#sched-form');
  $('#sched-title').textContent = c ? `Edit ${c.name}` : 'Schedule a send';
  f.name.value = c?.name || '';
  f.kind.value = c?.kind || 'message';
  f.text.value = c?.text || '';
  f.from.value = c?.from || '';
  f.all.checked = c ? c.all : false;
  f.package.innerHTML = schedPackages.map((p) => `<option value="${esc(p.hash)}">${esc(p.name)}</option>`).join('') || '<option value="">No data packages uploaded</option>';
  if (c?.package_hash) f.package.value = c.package_hash;
  renderChips('#sched-groups', c?.groups || []);
  const first = c ? new Date(c.start) : new Date(Math.ceil((Date.now() + 60000) / 300000) * 300000);
  f.start.value = localInput(first);
  f.repeat.value = c?.repeat || 'daily';
  f.every.value = c?.every || 4;
  for (const d of $('#sched-days').querySelectorAll('input')) d.checked = (c?.days || [1, 2, 3, 4, 5]).includes(Number(d.value));
  f.until.value = c?.until ? new Date(c.until).toISOString().slice(0, 10) : '';
  $('#sched-error').textContent = '';
  schedFormChanged();
  $('#sched-dialog').showModal();
}

$('#sched-add').addEventListener('click', guard(() => openSchedDialog(null)));
$('#sched-form').addEventListener('change', schedFormChanged);
$('#sched-form').addEventListener('submit', async (e) => {
  if (e.submitter?.value !== 'save') return;
  e.preventDefault();
  const f = e.target;
  const body = { name: f.name.value, kind: f.kind.value, text: f.text.value, from: f.from.value, package_hash: f.package.value,
    all: f.all.checked, groups: checkedIn('#sched-groups'), start: new Date(f.start.value).toISOString(), repeat: f.repeat.value,
    every: Number(f.every.value) || 1, days: checkedIn('#sched-days').map(Number), off: editingSched?.off || false,
    until: f.until.value ? new Date(f.until.value + 'T23:59:59').toISOString() : '0001-01-01T00:00:00Z' };
  try {
    renderSchedules(await api(editingSched ? 'PUT' : 'POST', editingSched ? `api/schedules/${encodeURIComponent(editingSched.id)}` : 'api/schedules', body));
    $('#sched-dialog').close();
    toast(editingSched ? 'Schedule saved' : 'Scheduled');
  } catch (ex) {
    $('#sched-error').textContent = ex.message;
  }
});

$('#sched-table').addEventListener('click', guard(async (e) => {
  const d = e.target.dataset;
  const c = schedules.find((x) => x.id === (d.schedRun || d.schedEdit || d.schedOff || d.schedDel));
  if (!c) return;
  if (d.schedRun && confirm(`Send ${c.name} now?`)) {
    const r = await api('POST', `api/schedules/${encodeURIComponent(c.id)}/run`);
    renderSchedules(r.schedules);
    toast(r.result);
    loadSendLive().catch(() => {});
  }
  if (d.schedEdit) await openSchedDialog(c);
  if (d.schedOff) renderSchedules(await api('PATCH', `api/schedules/${encodeURIComponent(c.id)}`, { off: !c.off }));
  if (d.schedDel && confirm(`Delete the schedule ${c.name}?`)) renderSchedules(await api('DELETE', `api/schedules/${encodeURIComponent(c.id)}`));
}));

async function loadSend() {
  loadSchedules().catch(() => {});
  const [groups, clients, packages, contact] = await Promise.all([
    api('GET', 'api/groups'), api('GET', 'api/clients'), api('GET', 'api/packages'), api('GET', 'api/send/contact'),
  ]);
  if (!contactLoaded) {
    const f = $('#contact-form');
    f.enabled.checked = contact.enabled;
    f.callsign.value = contact.callsign;
    f.lat.value = contact.lat || '';
    f.lon.value = contact.lon || '';
    contactLoaded = true;
  }
  await loadSendLive();
  const keep = (sel) => new Set([...document.querySelectorAll(`${sel} input:checked`)].map((i) => i.value));
  const gKeep = keep('#send-groups');
  const cKeep = keep('#send-clients');
  $('#send-groups').innerHTML = groups.map((g) => `<label class="chip" title="${g.online} connected">
      <input type="checkbox" value="${esc(g.name)}"${gKeep.has(g.name) ? ' checked' : ''}>${esc(g.name)} <span class="muted">${g.online}</span></label>`).join('')
    || '<span class="muted">No groups</span>';
  $('#send-clients').innerHTML = clients.map((c) => `<label class="chip">
      <input type="checkbox" value="${c.id}"${cKeep.has(String(c.id)) ? ' checked' : ''}>${esc(c.callsign || '(no callsign)')}
      <span class="muted">${esc(c.username || 'anonymous')}</span></label>`).join('')
    || '<span class="muted">No devices connected</span>';
  const pkgSel = $('#send-package');
  const current = pkgSel.value;
  pkgSel.innerHTML = packages.map((p) => `<option value="${esc(p.hash)}"${p.hash === current ? ' selected' : ''}>${esc(p.name)} (${bytes(p.size)})</option>`).join('')
    || '<option value="">No data packages; upload one on the Data Packages tab</option>';
  if (!$('#send-from').value && status) $('#send-from').value = status.server_name;
  syncSendScope();
}

$('#send-direct').addEventListener('change', (e) => {
  // Direct messages always come from the server contact's callsign.
  $('#send-from').disabled = e.target.checked;
});

$('#contact-form').addEventListener('submit', guard(async (e) => {
  e.preventDefault();
  const f = e.target;
  await api('PUT', 'api/send/contact', {
    enabled: f.enabled.checked, callsign: f.callsign.value, lat: Number(f.lat.value) || 0, lon: Number(f.lon.value) || 0,
  });
  toast(f.enabled.checked ? 'Server contact is on devices' : 'Server contact removed from devices');
  refreshContactMarker();
}));

$('#contact-here').addEventListener('click', () => {
  if (!navigator.geolocation) {
    toast('This browser cannot share its location', true);
    return;
  }
  navigator.geolocation.getCurrentPosition((p) => {
    $('#contact-form').lat.value = p.coords.latitude.toFixed(6);
    $('#contact-form').lon.value = p.coords.longitude.toFixed(6);
  }, (err) => toast(`Location unavailable: ${err.message}`, true));
});

$('#send-inbox').addEventListener('click', guard(async (e) => {
  const b = e.target.closest('button[data-reply]');
  if (!b) return;
  const text = prompt(`Reply to ${b.dataset.name}`);
  if (!text) return;
  await api('POST', 'api/send/reply', { uid: b.dataset.reply, text });
  toast(`Reply sent to ${b.dataset.name}`);
  loadSendLive();
}));

function sendTarget() {
  const scope = sendScope();
  const picked = (sel) => [...document.querySelectorAll(`${sel} input:checked`)].map((i) => i.value);
  if (scope === 'all') return { all: true };
  if (scope === 'groups') {
    const groups = picked('#send-groups');
    if (!groups.length) throw new Error('Pick at least one group');
    return { groups };
  }
  const clients = picked('#send-clients').map(Number);
  if (!clients.length) throw new Error('Pick at least one device');
  return { clients };
}

for (const r of document.querySelectorAll('input[name="send-scope"]')) r.addEventListener('change', syncSendScope);

$('#send-message-form').addEventListener('submit', guard(async (e) => {
  e.preventDefault();
  const f = new FormData(e.target);
  const direct = $('#send-direct').checked;
  const res = await api('POST', 'api/send/message', { from: $('#send-from').value, text: f.get('text'), direct, to: sendTarget() });
  e.target.querySelector('textarea').value = '';
  toast(`${direct ? 'Direct message' : 'Message'} delivered to ${res.delivered} device(s)` + (res.skipped ? `; ${res.skipped} skipped (no position report yet)` : ''));
  loadSend();
}));

$('#send-package-form').addEventListener('submit', guard(async (e) => {
  e.preventDefault();
  const hash = $('#send-package').value;
  if (!hash) throw new Error('Upload a data package first');
  const res = await api('POST', 'api/send/package', { from: $('#send-from').value, hash, to: sendTarget() });
  toast(`Package offered to ${res.delivered} device(s)` + (res.skipped ? `; ${res.skipped} skipped (no download port for their connection)` : ''));
  loadSend();
}));

// ---------- connect ----------

// The user dropdown suits the transport: iTAK packages carry the user's
// certificate, so one is required; TCP is anonymous, so none applies.
function connectModeChanged() {
  const mode = $('#connect-mode').value, sel = $('#connect-user');
  sel.disabled = mode === 'tcp';
  sel.required = mode === 'itak';
  sel.options[0].textContent = mode === 'itak' ? 'Choose a user' : mode === 'tcp' ? 'Not used for TCP' : 'No username: they type it in the app';
  $('#connect-user-hint').textContent = mode === 'itak' ? 'The package includes a new certificate for this user, for one device.'
    : mode === 'tcp' ? 'TCP connections are anonymous.'
    : $('#connect-user').value ? 'The package includes a new certificate for this user, so the app connects without asking for a password. Make one per device; revoke it on the Certificates tab.'
    : 'Without a user, the app asks for a username and password when it enrolls.';
}
$('#connect-mode').addEventListener('change', connectModeChanged);
$('#connect-user').addEventListener('change', connectModeChanged);

let connectPick = null;
let qrPick = null;

async function loadConnect() {
  if (!$('#connect-host').value && status) $('#connect-host').value = status.device_host || status.public_host || location.hostname;
  const users = await api('GET', 'api/users');
  const sel = $('#connect-user');
  const keep = connectPick ?? sel.value;
  connectPick = null;
  sel.length = 1;
  for (const u of users.sort((a, b) => a.username.localeCompare(b.username))) {
    sel.add(new Option(u.username + (u.admin ? ' (admin)' : ''), u.username));
  }
  sel.value = users.some((u) => u.username === keep) ? keep : '';
  connectModeChanged();
  // Quick-connect QR: active users only.
  const qsel = $('#qr-user');
  const qkeep = qrPick ?? qsel.value;
  qrPick = null;
  qsel.length = 1;
  for (const u of users.filter((x) => !x.disabled)) qsel.add(new Option(u.username, u.username));
  qsel.value = users.some((u) => u.username === qkeep) ? qkeep : '';
  renderQRCodes(await api('GET', 'api/enroll-codes'));
  const url = status?.signin_url || location.origin + '/';
  $('#account-url').textContent = url;
  $('#account-url').href = url;
}

$('#connect-form').addEventListener('submit', guard(async (e) => {
  e.preventDefault();
  const q = new URLSearchParams(new FormData(e.target));
  await download('GET', `api/connection-package?${q}`, undefined, 'edgetak.zip');
}));

// ---- plain TCP ----

function renderPlainTCP(v) {
  $('#tcp-port').textContent = v.port || '8087';
  $('#tcp-on').checked = v.on;
  $('#tcp-on').disabled = !v.configured;
  $('#tcp-state').innerHTML = !v.configured ? '<span class="pill">off in the server configuration</span>'
    : v.on ? '<span class="pill warn">on</span>' : '<span class="pill ok">off</span>';
}

async function loadPlainTCP() {
  renderPlainTCP(await api('GET', 'api/plain-tcp'));
}

$('#tcp-on').addEventListener('change', guard(async (e) => {
  const on = e.target.checked;
  try {
    renderPlainTCP(await api('PUT', 'api/plain-tcp', { on }));
    toast(on ? 'Plain TCP is on' : 'Plain TCP is off');
  } catch (ex) {
    e.target.checked = !on;
    throw ex;
  }
}));

// ---- Let's Encrypt ----

function renderLetsEncrypt(v) {
  const f = $('#le-form');
  const on = v.mode === 'letsencrypt';
  if (!f.contains(document.activeElement)) {
    f.domain.value = v.domain || '';
    f.email.value = v.email || '';
  }
  $('#le-on').textContent = on ? 'Save and restart' : 'Turn on';
  $('#le-off').hidden = !on;
  const enroll = status?.listeners?.enroll;
  if (enroll) $('#le-port').textContent = enroll.split(':').pop();
  const cur = v.current || {};
  $('#le-state').innerHTML = v.pending ? '<span class="pill warn">waiting for a restart</span>'
    : !on ? '<span class="pill">off</span>'
    : cur.status === 'pending' ? '<span class="pill warn">requesting</span>' : '<span class="pill ok">on</span>';
  $('#le-current').textContent = on && cur.mode === 'letsencrypt'
    ? (cur.status === 'pending'
      ? 'Requesting the certificate. If this lasts more than a few minutes, check the DNS record and that port 80 is open.'
      : `Certificate from ${cur.issuer}, renewed automatically; it expires ${new Date(cur.not_after).toLocaleDateString()}.`)
    : '';
  $('#le-current').hidden = !$('#le-current').textContent;
}

async function loadLetsEncrypt() {
  try {
    renderLetsEncrypt(await api('GET', 'api/letsencrypt'));
  } catch {
    $('#le-card').hidden = true; // no configuration file to change
  }
}

$('#le-form').addEventListener('submit', guard(async (e) => {
  e.preventDefault();
  const f = e.target;
  const on = e.submitter?.value !== 'off';
  if (on && !f.domain.value.trim()) { toast('Enter the domain name'); return; }
  if (!confirm(on ? `Use a Let's Encrypt certificate for ${f.domain.value.trim()}?\n\nEdgeTAK restarts: devices reconnect by themselves within a minute.`
    : "Turn Let's Encrypt off?\n\nEdgeTAK restarts and uses its own certificate on the enrollment port again. Quick connect stops working until apps trust the EdgeTAK CA.")) return;
  const v = await api('PUT', 'api/letsencrypt', { on, domain: f.domain.value, email: f.email.value });
  renderLetsEncrypt(v);
  if (!v.restarting) {
    $('#le-progress').textContent = 'Saved. Restart EdgeTAK to apply it.';
    return;
  }
  $('#le-progress').textContent = 'EdgeTAK is restarting…';
  await new Promise((res) => setTimeout(res, 4000));
  for (let i = 0; i < 90; i++) {
    try {
      const res = await fetch('/', { cache: 'no-store' });
      if (res.ok) { location.reload(); return; }
    } catch { /* still restarting */ }
    await new Promise((res) => setTimeout(res, 2000));
  }
  $('#le-progress').textContent = 'EdgeTAK has not come back yet. If it runs without a service manager, start it again.';
}));

// ---- remote access (FRP) ----

let frpTimer = null;
let frpInfo = null;

function frpTemplate(v) {
  const name = (v.server_name || 'edgetak').toLowerCase().replace(/[^a-z0-9]+/g, '-').replace(/^-|-$/g, '') || 'edgetak';
  const proxy = (what, port) => `
[[proxies]]
name = "${name}-${what}"
type = "tcp"
localIP = "127.0.0.1"
localPort = ${port}
remotePort = ${port}
`;
  return `# EdgeTAK through an FRP server (frps). Fill in your FRP server's
# address, port and token; the ports below must be allowed on it.
serverAddr = "frp.example.com"
serverPort = 7000
auth.method = "token"
auth.token = "CHANGE-ME"
${proxy('streaming', v.ports.tls || 8089)}${proxy('api', v.ports.https || 8443)}${proxy('enroll', v.ports.enroll || 8446)}`;
}

function renderFRP(v) {
  frpInfo = v;
  const st = v.status, box = $('#frp-body');
  let state = '<span class="pill">off</span>';
  if (st.installing) state = '<span class="pill warn">downloading frpc…</span>';
  else if (st.enabled && st.connected) state = '<span class="pill ok">connected</span>';
  else if (st.enabled && (st.login_error || st.install_error)) state = '<span class="pill bad">problem</span>';
  else if (st.enabled) state = '<span class="pill warn">connecting…</span>';
  $('#frp-state').innerHTML = state;
  const proxies = Object.entries(st.proxies || {});
  box.innerHTML = !st.has_config
    ? `<p class="muted">No config yet.</p><button type="button" class="primary" id="frp-new">Set up remote access</button>`
    : `<dl class="kv">
        <dt>FRP server</dt><dd class="mono">${esc(v.server_addr)}</dd>
        <dt>Forwarded ports</dt><dd class="mono">${esc((v.remote_ports || []).join(', ') || '—')}</dd>
        <dt>frpc</dt><dd>${st.installed ? 'v' + esc(st.version) : 'downloaded when you connect'}${st.running ? ` · running since ${esc(ago(st.since))}` : ''}</dd>
      </dl>
      ${st.install_error ? `<p class="error">${esc(st.install_error)}</p>` : ''}
      ${st.login_error ? `<p class="error">Can't log in to the FRP server: ${esc(st.login_error)}</p>` : ''}
      ${proxies.length ? `<div class="stack">${proxies.map(([n, r]) => `<div>${r === 'ok' ? '<span class="pill ok">open</span>' : '<span class="pill bad">failed</span>'} <span class="mono">${esc(n)}</span>${r === 'ok' ? '' : ` <span class="muted">${esc(r)}</span>`}</div>`).join('')}</div>` : ''}
      ${st.last_exit && st.enabled ? `<p class="muted">frpc stopped: ${esc(st.last_exit)} (restarting)</p>` : ''}
      ${v.cert_missing ? `<p class="muted">EdgeTAK's certificate doesn't name ${esc(v.server_addr)} yet; it adds it when it starts. <button type="button" class="small" id="frp-restart">Restart EdgeTAK</button></p>` : ''}
      <div class="inline-form">
        <button type="button" class="${st.enabled ? 'danger' : 'primary'}" id="frp-toggle">${st.enabled ? 'Disconnect' : 'Connect'}</button>
        <button type="button" id="frp-use" title="Packages and QR codes on the Connect page point devices at the FRP server">Use for devices</button>
        <button type="button" id="frp-replace">Replace config</button>
        <button type="button" class="danger" id="frp-remove">Remove config</button>
      </div>
      ${st.log && st.log.length ? `<details><summary>frpc log</summary><pre class="notes">${esc(st.log.slice(-60).join('\n'))}</pre></details>` : ''}`;
  clearTimeout(frpTimer);
  if (st.installing || (st.enabled && !st.connected)) {
    frpTimer = setTimeout(() => { if (currentTab === 'settings') loadFRP().catch(() => {}); }, 3000);
  }
}

async function loadFRP() {
  renderFRP(await api('GET', 'api/frp'));
}

function showFRPForm(on) {
  $('#frp-form').hidden = !on;
  if (on) $('#frp-form').config.focus();
}

$('#frp-body').addEventListener('click', guard(async (e) => {
  const id = e.target.id;
  if (id === 'frp-new' || id === 'frp-replace') showFRPForm(true);
  else if (id === 'frp-toggle') {
    const on = !frpInfo.status.enabled;
    renderFRP(await api('PUT', 'api/frp/enabled', { on }));
    toast(on ? 'Connecting…' : 'Disconnected');
  } else if (id === 'frp-use') {
    $('#connect-host').value = frpInfo.server_addr;
    toast(`Packages and QR codes on the Connect page now point devices at ${frpInfo.server_addr}`);
    selectTab('connect');
  } else if (id === 'frp-remove') {
    if (!confirm('Remove the remote access config? EdgeTAK disconnects from the FRP server.')) return;
    renderFRP(await api('DELETE', 'api/frp/config'));
  } else if (id === 'frp-restart') {
    if (!confirm('Restart EdgeTAK? Devices reconnect by themselves within a few seconds.')) return;
    await api('POST', 'api/server/restart');
    toast('Restarting EdgeTAK…');
    setTimeout(() => location.reload(), 8000);
  }
}));
$('#frp-template').addEventListener('click', () => {
  const f = $('#frp-form');
  if (f.config.value.trim() && !confirm('Replace what you typed with the template?')) return;
  f.config.value = frpTemplate(frpInfo);
});
$('#frp-file').addEventListener('change', async (e) => {
  const file = e.target.files[0];
  if (file) $('#frp-form').config.value = await file.text();
  e.target.value = '';
});
$('#frp-cancel').addEventListener('click', () => { $('#frp-form').config.value = ''; showFRPForm(false); });
$('#frp-form').addEventListener('submit', guard(async (e) => {
  e.preventDefault();
  renderFRP(await api('PUT', 'api/frp/config', { config: e.target.config.value }));
  e.target.config.value = '';
  showFRPForm(false);
  toast('Config saved');
}));

// ---- aircraft and ship feeds ----

function feedStatusText(st, what) {
  if (!st || !st.running) return '';
  if (st.error) return `Problem: ${st.error}`;
  if (!st.last) return 'Starting…';
  return `${st.tracks} ${what} now · last data ${ago(st.last)}`;
}

function renderFeeds(v) {
  const f = $('#feeds-form'), s = v.settings;
  f.lat.value = s.lat || '';
  f.lon.value = s.lon || '';
  f.adsb_radius.value = s.adsb.radius_nm;
  f.ais_radius.value = s.ais.radius_nm;
  f.adsb.checked = s.adsb.enabled;
  f.source.value = s.adsb.source;
  f.custom_url.value = s.adsb.custom_url || '';
  f.header_name.value = s.adsb.header_name || '';
  f.header_value.value = '';
  f.header_value.placeholder = v.has_header_value ? 'saved (leave blank to keep)' : 'if the API needs one';
  $('#feeds-custom').hidden = s.adsb.source !== 'custom';
  f.interval.value = s.adsb.interval_sec;
  f.ais.checked = s.ais.enabled;
  f.key.value = '';
  f.key.placeholder = v.has_api_key ? 'saved (leave blank to keep)' : 'API key';
  renderChips('#feeds-adsb-groups', s.adsb.groups || []);
  renderChips('#feeds-ais-groups', s.ais.groups || []);
  const st = v.status || {};
  $('#feeds-adsb-status').textContent = feedStatusText(st.adsb, 'aircraft');
  $('#feeds-ais-status').textContent = feedStatusText(st.ais, 'ships');
  const on = s.adsb.enabled || s.ais.enabled, bad = (st.adsb && st.adsb.error) || (st.ais && st.ais.error);
  $('#feeds-state').innerHTML = !on ? '<span class="pill">off</span>' : bad ? '<span class="pill warn">problem</span>' : '<span class="pill ok">on</span>';
}

async function loadFeeds() {
  if (!allGroups.length) allGroups = await api('GET', 'api/groups');
  renderFeeds(await api('GET', 'api/feeds'));
}

$('#feeds-form').source.addEventListener('change', (e) => { $('#feeds-custom').hidden = e.target.value !== 'custom'; });

$('#feeds-center').addEventListener('click', () => {
  if (!map) return toast('Open the map first (Map, top right)', true);
  const c = map.getCenter();
  const f = $('#feeds-form');
  f.lat.value = c.lat.toFixed(4);
  f.lon.value = c.lng.toFixed(4);
});

$('#feeds-form').addEventListener('submit', guard(async (e) => {
  e.preventDefault();
  const f = e.target;
  const v = await api('PUT', 'api/feeds', {
    lat: Number(f.lat.value), lon: Number(f.lon.value),
    adsb: { enabled: f.adsb.checked, source: f.source.value, custom_url: f.custom_url.value, header_name: f.header_name.value, header_value: f.header_value.value,
      radius_nm: Number(f.adsb_radius.value), interval_sec: Number(f.interval.value), groups: checkedIn('#feeds-adsb-groups') },
    ais: { enabled: f.ais.checked, api_key: f.key.value, radius_nm: Number(f.ais_radius.value), groups: checkedIn('#feeds-ais-groups') },
  });
  renderFeeds(v);
  toast('Saved');
  setTimeout(() => { if (currentTab === 'settings') loadFeeds().catch(() => {}); }, 4000);
}));

// The aircraft and ships on the console map.
const feedMarkers = new Map();
let feedTimer = null;

async function refreshFeedTracks() {
  if (!map || !mapVisible() || !(map.hasLayer(aircraftLayer) || map.hasLayer(shipLayer))) return;
  const tracks = await api('GET', 'api/feeds/tracks');
  const seen = new Set();
  for (const t of tracks) {
    seen.add(t.uid);
    const layer = t.kind === 'ship' ? shipLayer : aircraftLayer;
    let m = feedMarkers.get(t.uid);
    if (!m) {
      m = L.circleMarker([t.lat, t.lon], { radius: t.kind === 'ship' ? 5 : 4, weight: 1, color: '#000', fillOpacity: 0.9,
        fillColor: t.kind === 'ship' ? '#2bb3a8' : '#4d8dff' }).addTo(layer);
      m.bindTooltip('', { direction: 'right', offset: [6, 0] });
      m.bindPopup('');
      feedMarkers.set(t.uid, m);
    }
    m.setLatLng([t.lat, t.lon]);
    m.setTooltipContent(esc(t.callsign));
    m.setPopupContent(`<strong>${esc(t.callsign)}</strong><br>${esc(t.remarks)}<br><span class="muted">${esc(ago(t.seen))}</span>`);
  }
  for (const [uid, m] of feedMarkers) {
    if (!seen.has(uid)) {
      m.remove();
      feedMarkers.delete(uid);
    }
  }
}

// ---- ZeroTier ----

let ztTimer = null;

const ztStatus = {
  OK: '<span class="pill ok">connected</span>',
  REQUESTING_CONFIGURATION: '<span class="pill warn">joining…</span>',
  ACCESS_DENIED: '<span class="pill warn">waiting for authorization</span>',
  NOT_FOUND: '<span class="pill bad">no such network</span>',
  PORT_ERROR: '<span class="pill bad">port error</span>',
};

// The console at another of this server's addresses.
function consoleAt(ip) {
  const host = ip.includes(':') ? `[${ip}]` : ip;
  return `${location.protocol}//${host}${location.port ? ':' + location.port : ''}/admin/`;
}

function renderZeroTier(v) {
  const box = $('#zt-body');
  const inst = v.install;
  const busy = inst && inst.state === 'running';
  if (!v.connected) {
    $('#zt-state').innerHTML = busy ? '<span class="pill warn">installing…</span>' : '<span class="pill">not set up</span>';
    box.innerHTML = `
      ${inst ? `<p class="${inst.state === 'error' ? 'error' : 'muted'}">${esc(inst.message)}</p>` : ''}
      ${v.error ? `<p class="error">${esc(v.error)}</p>` : ''}
      ${v.can_install
        ? `<p class="muted">Installs ZeroTier from its official package repository (checked against ZeroTier's signing key), or connects EdgeTAK to a ZeroTier already installed on this server.</p>
           ${busy ? '' : '<button type="button" class="primary" id="zt-install">Install ZeroTier</button>'}`
        : `<p class="muted">${esc(v.install_note)}</p>`}`;
  } else {
    const n = v.node;
    $('#zt-state').innerHTML = n.online ? '<span class="pill ok">online</span>' : '<span class="pill warn">offline</span>';
    const rows = v.networks.map((nw) => {
      const ips = (nw.assignedAddresses || []).map((a) => a.split('/')[0]);
      return `<tr>
        <td><strong>${esc(nw.name || '(unnamed)')}</strong><div class="muted mono">${esc(nw.id)}</div></td>
        <td>${ztStatus[nw.status] || esc(nw.status)}${nw.status === 'ACCESS_DENIED' ? `<div class="muted">Authorize node <span class="mono">${esc(n.address)}</span> in ZeroTier Central (my.zerotier.com)</div>` : ''}</td>
        <td>${ips.map((ip) => `<div class="mono">${esc(ip)} <button type="button" class="small" data-zt-use="${esc(ip)}" title="Packages and QR codes on the Connect page point devices at this address">Use for devices</button> <a href="${esc(consoleAt(ip))}" title="Open the console at this address (this computer must be on the network)">open console</a></div>`).join('') || '<span class="muted">none yet</span>'}</td>
        <td class="actions"><button class="small danger" data-zt-leave="${esc(nw.id)}">Leave</button></td></tr>`;
    }).join('') || emptyRow(4, 'Not on any network yet');
    box.innerHTML = `
      <dl class="kv"><dt>Node ID</dt><dd class="mono">${esc(n.address)}</dd><dt>Version</dt><dd>${esc(n.version)}</dd></dl>
      ${v.error ? `<p class="error">${esc(v.error)}</p>` : ''}
      <form id="zt-join" class="inline-form">
        <input name="nwid" placeholder="Network ID (16 characters)" pattern="[0-9a-fA-F]{16}" required aria-label="ZeroTier network ID">
        <button type="submit">Join network</button>
      </form>
      <div class="table-wrap"><table id="zt-networks">
        <thead><tr><th>Network</th><th>Status</th><th>This server's address</th><th></th></tr></thead>
        <tbody>${rows}</tbody>
      </table></div>
      ${(v.cert_missing || []).length ? `<p class="muted">EdgeTAK's certificate doesn't cover ${v.cert_missing.map(esc).join(', ')} yet; devices connecting there need it. EdgeTAK adds this machine's addresses when it starts.
        <button type="button" class="small" id="zt-restart">Restart EdgeTAK</button></p>` : ''}
      <p class="muted">Devices on the network connect to this server's ZeroTier address. <em>Use for devices</em> makes the Connect page's packages and QR codes point at it (or open the console there, if this computer is on the network).</p>
      ${v.can_remove ? '<p><button type="button" class="small danger" id="zt-remove">Remove ZeroTier</button></p>' : ''}`;
  }
  // Keep watching while something is changing.
  clearTimeout(ztTimer);
  if (busy || (v.connected && v.networks.some((nw) => nw.status !== 'OK'))) {
    ztTimer = setTimeout(() => { if (currentTab === 'settings') loadZeroTier().catch(() => {}); }, 4000);
  }
}

async function loadZeroTier() {
  renderZeroTier(await api('GET', 'api/zerotier'));
}

$('#zt-body').addEventListener('click', guard(async (e) => {
  if (e.target.id === 'zt-install') {
    renderZeroTier(await api('POST', 'api/zerotier/install'));
    toast('Installing ZeroTier…');
    setTimeout(() => loadZeroTier().catch(() => {}), 1500);
  } else if (e.target.id === 'zt-remove') {
    if (!confirm('Remove ZeroTier from this server? It leaves every network and ZeroTier is uninstalled. Devices that reach this server through ZeroTier lose their connection, and so does this console if you opened it at a ZeroTier address.')) return;
    renderZeroTier(await api('POST', 'api/zerotier/remove'));
    toast('Removing ZeroTier…');
    setTimeout(() => loadZeroTier().catch(() => {}), 1500);
  } else if (e.target.dataset.ztLeave) {
    if (!confirm(`Leave ZeroTier network ${e.target.dataset.ztLeave}? Devices that reach this server through it lose their connection.`)) return;
    renderZeroTier(await api('DELETE', `api/zerotier/networks/${e.target.dataset.ztLeave}`));
  } else if (e.target.dataset.ztUse) {
    $('#connect-host').value = e.target.dataset.ztUse;
    toast(`Packages and QR codes on the Connect page now point devices at ${e.target.dataset.ztUse}`);
    selectTab('connect');
  } else if (e.target.id === 'zt-restart') {
    if (!confirm('Restart EdgeTAK? Devices reconnect by themselves within a few seconds.')) return;
    await api('POST', 'api/server/restart');
    toast('Restarting EdgeTAK…');
    setTimeout(() => location.reload(), 8000);
  }
}));
$('#zt-body').addEventListener('submit', guard(async (e) => {
  if (e.target.id !== 'zt-join') return;
  e.preventDefault();
  renderZeroTier(await api('POST', 'api/zerotier/networks', { network_id: e.target.nwid.value }));
  toast('Joining the network…');
}));

// ---------- TerraTAK ----------
//
// TAK Product Center's tile server, run next to EdgeTAK in a container. The
// root-owned helper installs Docker and loads the image uploaded here;
// EdgeTAK serves TerraTAK's app on its own port to administrators.

let terratak = null;
let ttTimer = null;
const ttLayers = {}; // tileset id → Leaflet layer on the console map

function terratakAppURL(t) {
  return t.app_port ? `https://${location.hostname}:${t.app_port}/` : '';
}

function renderTerraTAK(t) {
  terratak = t;
  const st = t.status;
  const busy = st && st.state === 'running';
  $('#tt-state').innerHTML = !t.enabled ? '<span class="pill">off</span>'
    : t.reachable ? '<span class="pill ok">running</span>' : '<span class="pill warn">not answering</span>';
  const status = st ? `<p class="${st.state === 'error' ? 'error' : 'muted'}">${esc(st.message || st.state)}</p>` : '';
  const upload = `<form id="tt-upload" class="inline-form">
      <input type="file" name="file" accept=".tar" required>
      <button class="primary" type="submit"${busy ? ' disabled' : ''}>Upload and start</button>
      <span class="muted" id="tt-progress"></span>
    </form>`;
  let body = '';
  if (!t.can_manage && !t.enabled) {
    body = `<p>${esc(t.manage_note)}</p>`;
  } else if (!t.enabled) {
    body = `<ol class="steps">
      <li><strong>Docker.</strong> ${t.runtime
        ? `<span class="pill ok">installed</span> <span class="muted">TerraTAK runs in a container (${esc(t.runtime)}).</span>`
        : `TerraTAK runs in a container, so this server needs Docker. <button type="button" class="small primary" id="tt-docker"${busy ? ' disabled' : ''}>Install Docker</button>`}</li>
      <li><strong>The TerraTAK image.</strong> <span>Download it from tak.gov (Products → TerraTAK) for this server's processor: amd64 for most PCs and servers, arm64 for a Raspberry Pi. It's about 650 MB.</span>${t.runtime ? upload : ''}</li>
    </ol>${status}`;
  } else {
    const url = terratakAppURL(t);
    body = `<dl class="kv">
        <dt>Version</dt><dd>${t.version ? esc(t.version) : '—'}</dd>
        <dt>Address</dt><dd>${url ? `<a href="${esc(url)}" target="_blank" rel="noopener">${esc(url)}</a>` : '—'}</dd>
      </dl>
      ${t.error ? `<p class="error">${esc(t.error)}</p>` : ''}${status}
      <div class="row-actions">${url ? `<a class="button primary" href="${esc(url)}" target="_blank" rel="noopener">Open TerraTAK</a>` : ''}
        ${t.can_manage ? `<button type="button" id="tt-restart"${busy ? ' disabled' : ''}>Restart</button>
        <button type="button" class="danger" id="tt-remove"${busy ? ' disabled' : ''}>Remove</button>` : ''}</div>
      ${t.can_manage ? `<details class="tt-update"><summary>Update TerraTAK</summary><p class="muted">Upload a newer image from tak.gov; tilesets and source data are kept.</p>${upload}</details>` : ''}`;
  }
  $('#tt-body').innerHTML = body;

  $('#tt-tilesets-card').hidden = !t.reachable;
  $('#tt-table tbody').innerHTML = (t.tilesets || []).map((x) => `<tr>
      <td><strong>${esc(x.name)}</strong></td>
      <td><span class="pill">${esc(x.content_type || '')}</span></td>
      <td>${x.min_zoom}–${x.max_zoom}</td>
      <td>${x.added ? esc(date(x.added)) : ''}</td>
      <td>${x.content_type === 'imagery' ? `<label class="check"><input type="checkbox" data-tt-devices="${esc(x.id)}" ${x.devices ? 'checked' : ''}> as an ATAK map source</label>` : '<span class="muted">imagery only</span>'}</td>
      <td class="actions">${x.content_type === 'imagery' ? `<button class="small" data-tt-show="${esc(x.id)}">${ttLayers[x.id] ? 'Hide from map' : 'Show on map'}</button>` : ''}</td></tr>`).join('')
    || emptyRow(6, 'No tilesets yet: make one in TerraTAK');

  // Keep checking while the helper works, and while EdgeTAK restarts to
  // turn TerraTAK on or off after it (about 15 seconds).
  const recent = st && st.state === 'done' && Date.now() - new Date(st.at) < 90000;
  const settling = recent && ((/ is running$/.test(st.message) && !t.reachable) || (/ was removed/.test(st.message) && t.enabled));
  clearTimeout(ttTimer);
  if ((busy || settling) && currentTab === 'terratak') ttTimer = setTimeout(pollTerraTAK, 3000);
}

function pollTerraTAK() {
  if (currentTab !== 'terratak') return;
  api('GET', 'api/terratak').then(renderTerraTAK).catch(() => { ttTimer = setTimeout(pollTerraTAK, 3000); });
}

async function loadTerraTAK() {
  renderTerraTAK(await api('GET', 'api/terratak'));
}

// The image is large: XHR shows the upload's progress.
function uploadTerraTAKImage(file) {
  return new Promise((resolve, reject) => {
    const xhr = new XMLHttpRequest();
    xhr.open('POST', 'api/terratak/image');
    xhr.setRequestHeader('X-EdgeTAK', '1');
    xhr.upload.onprogress = (e) => {
      if (e.lengthComputable) $('#tt-progress').textContent = `${Math.floor((e.loaded / e.total) * 100)}%`;
    };
    xhr.onload = () => {
      let body = null;
      try { body = JSON.parse(xhr.responseText); } catch { /* not JSON */ }
      if (xhr.status >= 200 && xhr.status < 300) resolve(body);
      else reject(new Error((body && body.error) || xhr.statusText));
    };
    xhr.onerror = () => reject(new Error('Upload failed'));
    xhr.send(file);
  });
}

$('#tab-terratak').addEventListener('click', guard(async (e) => {
  const id = e.target.id;
  if (id === 'tt-docker') {
    if (!confirm('Install Docker on this server? It comes from your system\'s package sources (docker.io, or Podman on Red Hat-type systems).')) return;
    renderTerraTAK(await api('POST', 'api/terratak/docker'));
    toast('Installing Docker…');
  } else if (id === 'tt-restart') {
    renderTerraTAK(await api('POST', 'api/terratak/restart'));
    toast('Restarting TerraTAK…');
  } else if (id === 'tt-remove') {
    if (!confirm('Remove TerraTAK from this server? Its container and image are deleted; its tilesets and source data are kept for when you load it again.')) return;
    renderTerraTAK(await api('POST', 'api/terratak/remove'));
    toast('Removing TerraTAK…');
  } else if (id === 'tt-refresh') {
    await loadTerraTAK();
  } else if (e.target.dataset.ttShow) {
    const tid = e.target.dataset.ttShow;
    const x = (terratak?.tilesets || []).find((v) => v.id === tid);
    if (!x) return;
    setMapVisible(true);
    if (ttLayers[tid]) {
      map.removeLayer(ttLayers[tid]);
      delete ttLayers[tid];
    } else {
      ttLayers[tid] = L.tileLayer(`/terratak/tiles/${encodeURIComponent(tid)}/{z}/{x}/{y}`, { minZoom: 0, maxZoom: MAX_ZOOM, maxNativeZoom: x.max_zoom, zIndex: 300 }).addTo(map);
      if (x.bounds) map.fitBounds([[x.bounds[1], x.bounds[0]], [x.bounds[3], x.bounds[2]]]);
    }
    renderTerraTAK(terratak);
  }
}));

$('#tab-terratak').addEventListener('change', guard(async (e) => {
  const tid = e.target.dataset.ttDevices;
  if (!tid) return;
  renderTerraTAK(await api('PUT', `api/terratak/tilesets/${encodeURIComponent(tid)}`, { devices: e.target.checked }));
  toast(e.target.checked ? 'Devices get this map when they next connect' : 'No longer sent to devices (devices that have it keep it)');
}));

$('#tab-terratak').addEventListener('submit', guard(async (e) => {
  if (e.target.id !== 'tt-upload') return;
  e.preventDefault();
  const file = e.target.file.files[0];
  if (!file) return;
  e.target.querySelector('button').disabled = true;
  try {
    renderTerraTAK(await uploadTerraTAKImage(file));
    toast('Loading TerraTAK… this takes a minute or two');
  } finally {
    const b = e.target.querySelector('button');
    if (b) b.disabled = false;
  }
}));

// ---- theme ----

// Auto (the device's setting) → Light → Dark; theme.js applies it on load.
const THEMES = { auto: '◐ Auto', light: '☀ Light', dark: '☾ Dark' };

function currentTheme() {
  const t = document.documentElement.dataset.theme;
  return t === 'light' || t === 'dark' ? t : 'auto';
}

function showTheme() {
  const t = currentTheme();
  $('#theme-toggle').textContent = THEMES[t];
  $('#theme-toggle').title = t === 'auto' ? "Theme: following this device's setting (click for light)"
    : `Theme: ${t} (click for ${t === 'light' ? 'dark' : "this device's setting"})`;
}

$('#theme-toggle').addEventListener('click', () => {
  const next = { auto: 'light', light: 'dark', dark: 'auto' }[currentTheme()];
  if (next === 'auto') delete document.documentElement.dataset.theme;
  else document.documentElement.dataset.theme = next;
  try {
    if (next === 'auto') localStorage.removeItem('edgetak.theme');
    else localStorage.setItem('edgetak.theme', next);
  } catch { /* storage blocked: this page only */ }
  showTheme();
});
showTheme();

// ---- help ----

let helpLoaded = false;

async function loadHelp() {
  if (!helpLoaded) {
    const lang = window.EDGETAK_LANG || 'en';
    let r = lang === 'en' ? null : await fetch(`help.${lang}.html`);
    if (!r || !r.ok) r = await fetch('help.html');
    if (!r.ok) throw new Error(`Help could not be loaded (${r.status})`);
    $('#help-body').innerHTML = await r.text();
    helpLoaded = true;
    const groups = new Map();
    for (const t of document.querySelectorAll('.help-topic')) {
      if (!groups.has(t.dataset.group)) groups.set(t.dataset.group, []);
      groups.get(t.dataset.group).push(t);
      t.classList.add('card');
      if (t.dataset.tab) {
        const label = $(`#tabs [data-tab="${t.dataset.tab}"]`)?.textContent || t.dataset.title;
        t.querySelector('h2').insertAdjacentHTML('afterend', `<p><button type="button" class="small" data-goto="${esc(t.dataset.tab)}">Open ${esc(label)}</button></p>`);
      }
    }
    $('#help-toc').innerHTML = [...groups].map(([g, ts]) => `<div class="help-group">${esc(g)}</div>`
      + ts.map((t) => `<a href="#" data-help="${esc(t.id.replace(/^help-/, ''))}">${esc(t.dataset.title)}</a>`).join('')).join('');
  }
  $('#help-search').value = '';
  filterHelp();
  const topic = $(`#help-${helpFrom}`) ? helpFrom : 'start';
  showHelp(topic, false);
}

function showHelp(topic, smooth = true) {
  const t = $(`#help-${topic}`);
  if (!t) return;
  for (const a of $('#help-toc').querySelectorAll('a')) a.classList.toggle('active', a.dataset.help === topic);
  t.scrollIntoView({ behavior: smooth ? 'smooth' : 'auto', block: 'start' });
}

function filterHelp() {
  const q = $('#help-search').value.trim().toLowerCase();
  let shown = 0;
  for (const t of document.querySelectorAll('.help-topic')) {
    const hit = !q || t.textContent.toLowerCase().includes(q);
    t.hidden = !hit;
    shown += hit;
    const link = $(`#help-toc [data-help="${t.id.replace(/^help-/, '')}"]`);
    if (link) link.hidden = !hit;
  }
  let none = $('#help-none');
  if (!none) {
    $('#help-body').insertAdjacentHTML('beforeend', '<p class="muted" id="help-none" hidden>Nothing matches. Try another word, or see the full manual on GitHub.</p>');
    none = $('#help-none');
  }
  none.hidden = shown > 0;
}

$('#help-search').addEventListener('input', filterHelp);
// Links in the help (and its contents): data-help shows a topic, data-goto opens a console page.
for (const box of [$('#help-toc'), $('#help-body')]) {
  box.addEventListener('click', (e) => {
    const a = e.target.closest('[data-help], [data-goto]');
    if (!a) return;
    e.preventDefault();
    if (a.dataset.goto) return selectTab(a.dataset.goto);
    if ($('#help-search').value) {
      $('#help-search').value = '';
      filterHelp();
    }
    showHelp(a.dataset.help);
  });
}

// ---- printable QR sheet ----

let qrSheetUsers = [];

async function openQRSheet() {
  const [users, groups] = await Promise.all([api('GET', 'api/users'), api('GET', 'api/groups')]);
  qrSheetUsers = users.filter((u) => !u.disabled);
  const sel = $('#qr-sheet-form').group;
  sel.length = 1;
  for (const g of groups) sel.add(new Option(g.name, g.name));
  renderQRSheetUsers();
  $('#qr-sheet-dialog').showModal();
}

function renderQRSheetUsers() {
  const g = $('#qr-sheet-form').group.value;
  const list = qrSheetUsers.filter((u) => !g || (u.groups || []).includes(g));
  $('#qr-sheet-users').innerHTML = list.map((u) => `<label class="check"><input type="checkbox" value="${esc(u.username)}" checked> ${esc(u.username)}</label>`).join('')
    || '<p class="muted">No active users in this group</p>';
  countQRSheet();
}

function countQRSheet() {
  const n = $('#qr-sheet-users').querySelectorAll('input:checked').length;
  $('#qr-sheet-count').textContent = `${n} selected`;
}

for (const b of document.querySelectorAll('.qr-sheet-open')) b.addEventListener('click', guard(openQRSheet));
$('#qr-sheet-close').addEventListener('click', () => $('#qr-sheet-dialog').close());
$('#qr-sheet-form').group.addEventListener('change', renderQRSheetUsers);
$('#qr-sheet-users').addEventListener('change', countQRSheet);
for (const [id, on] of [['#qr-sheet-all', true], ['#qr-sheet-none', false]]) {
  $(id).addEventListener('click', () => {
    for (const c of $('#qr-sheet-users').querySelectorAll('input')) c.checked = on;
    countQRSheet();
  });
}

$('#qr-sheet-form').addEventListener('submit', async (e) => {
  e.preventDefault();
  const f = e.target;
  const usernames = [...$('#qr-sheet-users').querySelectorAll('input:checked')].map((x) => x.value);
  if (!usernames.length) return toast('Choose at least one user', true);
  if (!window.QRCode) return toast('QR library unavailable offline', true);
  // Open the window now, while the click still allows pop-ups.
  const w = window.open('', '_blank');
  if (!w) return toast('Allow pop-ups to print the sheet', true);
  w.document.write('<p style="font:16px system-ui,sans-serif">Making QR codes…</p>');
  let r;
  try {
    const host = $('#connect-host').value || status?.public_host || location.hostname;
    r = await api('POST', 'api/enroll-codes/batch', { usernames, hours: Number(f.hours.value), one_device: f.one.checked, host });
  } catch (ex) {
    w.close();
    return toast(ex.message, true);
  }
  const tmp = document.createElement('div');
  const cards = r.cards.map((c) => {
    tmp.innerHTML = '';
    new QRCode(tmp, { text: c.qr_link, width: 240, height: 240, correctLevel: QRCode.CorrectLevel.M });
    const img = tmp.querySelector('canvas')?.toDataURL() || tmp.querySelector('img')?.src;
    return `<div class="card"><div class="name">${esc(c.username)}</div><img src="${img}" alt="QR code for ${esc(c.username)}">
      <div>Scan with the phone's camera: ATAK connects as <strong>${esc(c.username)}</strong>.</div>
      <div class="muted">Works until ${esc(date(c.expires))}${f.one.checked ? ', for one device' : ''}. Keep it private.</div></div>`;
  }).join('');
  const name = status?.server_name || 'EdgeTAK';
  w.document.open();
  w.document.write(`<!doctype html><html><head><meta charset="utf-8"><title>${esc(name)} QR codes</title>
    <style>body{font:14px system-ui,sans-serif;color:#111;margin:24px}h1{font-size:20px;margin:0 0 16px}.grid{display:grid;grid-template-columns:repeat(2,1fr);gap:16px}
    .card{border:1px dashed #999;border-radius:8px;padding:16px;text-align:center;break-inside:avoid;page-break-inside:avoid}.name{font-size:20px;font-weight:700}
    img{width:200px;height:200px;margin:10px auto;display:block}.muted{color:#555;font-size:12px;margin-top:6px}img.print-logo{width:auto;height:56px;max-width:240px;margin:0 0 12px}</style></head>
    <body>${printLogo()}<h1>${esc(name)}: ATAK QR codes</h1><div class="grid">${cards}</div><script>onload=()=>print()<\/script></body></html>`);
  w.document.close();
  window.translateDOM?.(w.document.body);
  $('#qr-sheet-dialog').close();
  renderQRCodes(r.codes);
  toast(`Made ${r.cards.length} QR code(s)` + (r.skipped.length ? `; skipped ${r.skipped.join(', ')}` : ''));
});

let qrCodes = [];

// What a code set up: each certificate it issued and the device using it.
function qrDevice(d) {
  if (d.revoked) return '<div><span class="pill">revoked</span></div>';
  if (d.online) return `<div><span class="pill ok">online</span> ${esc(d.callsign || 'connecting')}</div>`;
  if (d.connected) return `<div><span class="pill">offline</span> <span class="muted">first connected ${esc(ago(d.connected))}</span></div>`;
  return '<div title="If the phone was already connected to this server as someone else, restart ATAK"><span class="pill warn">never connected</span></div>';
}

function renderQRCodes(list) {
  qrCodes = list;
  const state = { active: '<span class="pill ok">active</span>', used: '<span class="pill">used</span>', expired: '<span class="pill">expired</span>' };
  $('#qr-codes tbody').innerHTML = list.map((c) => {
    const live = (c.devices || []).filter((d) => !d.revoked).length;
    const buttons = [
      c.state === 'active' ? `<button class="small" data-qr-del="${esc(c.id)}" title="Stop the code being used; devices it set up stay connected">Revoke</button>` : '',
      live ? `<button class="small danger" data-qr-cut="${esc(c.id)}" title="Revoke the certificates this code issued and remove the code">Disconnect</button>` : '',
      c.state !== 'active' && !live ? `<button class="small" data-qr-del="${esc(c.id)}">Remove</button>` : '',
    ].join('');
    return `<tr${c.state === 'active' || live ? '' : ' class="dim"'}>
    <td><strong>${esc(c.username)}</strong></td>
    <td><div>${state[c.state] || esc(c.state)}${c.app === 'itak' ? ' <span class="pill">iTAK</span>' : ''}${c.replace ? ' <span class="pill warn">replaces devices</span>' : ''}</div>
      <div class="muted">${c.one_device ? 'one device' : 'any number of devices'}${c.state === 'active' ? ' · until ' + esc(date(c.expires)) : ''}</div>
      <div class="muted">made ${esc(ago(c.created))} by ${esc(c.created_by)}${c.used ? ' · first used ' + esc(ago(c.used)) : ''}</div></td>
    <td>${(c.devices || []).map(qrDevice).join('') || '<span class="muted">none yet</span>'}</td>
    <td class="actions">${buttons}</td></tr>`;
  }).join('') || emptyRow(4, 'None yet');
}

$('#qr-form').addEventListener('submit', guard(async (e) => {
  e.preventDefault();
  const f = e.target;
  const host = $('#connect-host').value || status?.public_host || location.hostname;
  const user = f.username.value;
  if (f.replace.checked) {
    const now = Date.now();
    const n = (await api('GET', 'api/certs')).filter((c) => c.common_name === user && !c.revoked && new Date(c.expires) > now).length;
    const what = n ? `${user}'s ${n === 1 ? 'current device certificate is' : `${n} current device certificates are`} revoked and ${n === 1 ? 'that device' : 'those devices'} disconnected` : `any devices ${user} has are disconnected (none have a certificate now)`;
    if (!confirm(`Replace ${user}'s devices?\n\nWhen the new phone scans this code, ${what}. They would need a new QR code to connect again.\n\nNothing changes until the code is scanned.`)) return;
  }
  const r = await api('POST', 'api/enroll-codes', { username: user, hours: Number(f.hours.value), one_device: f.one.checked, replace: f.replace.checked, app: f.app.value, host });
  f.replace.checked = false;
  // Without Let's Encrypt, ATAK doesn't trust this server yet: the QR code
  // imports a connection package with a certificate instead of enrolling.
  // The server picks iTAK's QR code the same way.
  const link = r.app === 'itak' ? r.qr_link : r.local && r.package_link ? r.package_link : r.link;
  const box = $('#qr');
  box.innerHTML = '';
  if (window.QRCode) {
    new QRCode(box, { text: link, width: 220, height: 220, correctLevel: QRCode.CorrectLevel.M });
  } else {
    toast('QR library unavailable offline; use the link below', true);
  }
  let how = 'ATAK enrolls and connects.';
  if (r.app === 'itak' && !r.local) how = "In iTAK, add a server and scan this code (Settings → Network → Servers → + → Scan QR). It holds a one-time code, so iTAK signs in and enrolls by itself.";
  else if (r.app === 'itak') how = "Scan it with the iPhone's camera and download the file. Then in iTAK add a server with Upload Server Package and choose the file (Files → Downloads). iTAK connects with a certificate for them.";
  else if (r.local && r.package_link) how = 'ATAK imports a connection package with a certificate for them and connects.';
  else if (r.local) how = 'Plain HTTP (port 8080) is off, so this only works on a phone that already trusts this server (one that imported a connection package from it).';
  if (r.replace) how += ` When it is scanned, ${r.username}'s other devices are disconnected.`;
  $('#qr-info').textContent = `For ${r.username}: works until ${date(r.expires)}${r.one_device ? ', for one device' : ''}. ${how} Treat it like a password until then.`;
  $('#qr-uri').textContent = link;
  renderQRCodes(r.codes);
}));

$('#qr-codes').addEventListener('click', guard(async (e) => {
  const { qrDel, qrCut } = e.target.dataset;
  if (qrCut) {
    const c = qrCodes.find((x) => x.id === qrCut);
    const n = (c?.devices || []).filter((d) => !d.revoked).length;
    if (!confirm(`Disconnect the ${n} device${n === 1 ? '' : 's'} this code set up for ${c?.username}? Their certificates are revoked, so they can't reconnect without a new QR code, and the code is removed.`)) return;
    renderQRCodes(await api('DELETE', `api/enroll-codes/${encodeURIComponent(qrCut)}?certs=1`));
    toast('Devices disconnected');
    return;
  }
  if (!qrDel) return;
  renderQRCodes(await api('DELETE', `api/enroll-codes/${encodeURIComponent(qrDel)}`));
  $('#qr').innerHTML = '';
  $('#qr-info').textContent = '';
  $('#qr-uri').textContent = '';
}));

// On phones tables are shown as cards; label every cell with its column
// header so the CSS can show it.
function labelCells(table) {
  const heads = [...table.querySelectorAll('thead th')].map((th) => th.textContent.trim());
  for (const tr of table.querySelectorAll('tbody tr')) {
    [...tr.children].forEach((td, i) => {
      if (heads[i] && !td.hasAttribute('colspan') && !td.classList.contains('actions')) td.dataset.label = heads[i];
      // Cells wrap so tables fit beside the map; short values (dates,
      // numbers, states) stay on one line.
      if (td.textContent.trim().length <= 24 && !td.querySelector('button, select, input, textarea')) td.classList.add('nw');
    });
  }
}
for (const table of document.querySelectorAll('table')) {
  const body = table.querySelector('tbody');
  if (body) new MutationObserver(() => labelCells(table)).observe(body, { childList: true });
}

// ---------- install as an app ----------
//
// Browsers only offer installation over a trusted certificate (port 8446
// with Let's Encrypt). Chrome and Edge raise beforeinstallprompt; iPhones
// and iPads install from Safari's Share menu.

let installPrompt = null;
const standalone = () => window.matchMedia('(display-mode: standalone)').matches || navigator.standalone === true;
const isIOS = /iPad|iPhone|iPod/.test(navigator.userAgent) || (navigator.platform === 'MacIntel' && navigator.maxTouchPoints > 1);

if ('serviceWorker' in navigator && window.isSecureContext) {
  navigator.serviceWorker.register('sw.js').catch(() => { /* e.g. an untrusted certificate */ });
}
window.addEventListener('beforeinstallprompt', (e) => {
  e.preventDefault();
  installPrompt = e;
  $('#install-app').hidden = false;
});
window.addEventListener('appinstalled', () => {
  installPrompt = null;
  $('#install-app').hidden = true;
  toast('EdgeTAK is installed as an app');
});
if (isIOS && !standalone() && window.isSecureContext) $('#install-app').hidden = false;

$('#install-app').addEventListener('click', async () => {
  if (installPrompt) {
    installPrompt.prompt();
    const { outcome } = await installPrompt.userChoice;
    if (outcome === 'accepted') $('#install-app').hidden = true;
    installPrompt = null;
  } else if (isIOS) {
    toast('In Safari, tap Share, then "Add to Home Screen"');
  }
});

// ---------- device profiles ----------

let profiles = [];
let editingProfile = null; // id, or null for a new one
let profileUsers = []; // the dialog's chosen users
let profileDevices = []; // and devices
let knownDevices = []; // [{uid, user, callsign, connected}]
let profileUserNames = [];

const PREF_TYPES = [['string', 'text'], ['boolean', 'true / false'], ['integer', 'whole number'], ['long', 'long number'], ['float', 'decimal']];

function deviceLabel(uid) {
  const d = knownDevices.find((x) => x.uid === uid);
  return d ? `${d.callsign || uid} (${d.user})` : uid;
}

function audiencePills(p) {
  const out = [];
  if (p.groups.length) out.push(groupPills(p.groups));
  for (const u of p.users || []) out.push(`<span class="pill" title="User"><span aria-hidden="true">👤</span> <span data-no-i18n>${esc(u)}</span></span>`);
  for (const d of p.devices || []) out.push(`<span class="pill" title="Device ${esc(d)}"><span aria-hidden="true">📱</span> <span data-no-i18n>${esc(deviceLabel(d))}</span></span>`);
  return out.join(' ') || '<span class="muted">every user</span>';
}

async function loadProfiles() {
  const [list, groups, devices, users] = await Promise.all([api('GET', 'api/profiles'), api('GET', 'api/groups'),
    api('GET', 'api/profiles/devices'), api('GET', 'api/users')]);
  profiles = list;
  allGroups = groups;
  knownDevices = devices;
  profileUserNames = users.map((u) => u.username);
  $('#profiles-table tbody').innerHTML = profiles.map((p) => {
    const when = [p.on_enrollment && 'on enrollment', p.on_connect && 'on connect'].filter(Boolean);
    const contents = [p.prefs.length && plural(p.prefs.length, 'setting'), p.files.length && plural(p.files.length, 'file')].filter(Boolean).join(', ') || '<span class="muted">empty</span>';
    return `<tr class="${p.active ? '' : 'dim'}">
      <td><strong>${esc(p.name)}</strong>${p.active ? '' : ' <span class="pill">off</span>'}<div class="muted">updated ${esc(date(p.updated))}</div></td>
      <td>${audiencePills(p)}</td>
      <td>${when.map((w) => `<span class="pill">${w}</span>`).join(' ') || '<span class="muted">only with Send now</span>'}</td>
      <td>${contents}${p.files.length ? `<div class="muted">${esc(p.files.map((f) => f.name).join(', '))}</div>` : ''}</td>
      <td>${p.reach || !(p.devices || []).length ? plural(p.reach, 'user') : plural(p.devices.length, 'device')}<div class="muted">${plural(p.connected, 'device')} connected now</div></td>
      <td class="actions">
        <button class="small" data-prof="edit" data-id="${esc(p.id)}">Edit</button>
        <button class="small primary" data-prof="send" data-id="${esc(p.id)}"${p.active && p.connected ? '' : ' disabled'} title="${!p.active ? 'Turn the profile on first' : p.connected ? 'Send to the connected devices of its users now' : 'None of its users have a device connected'}">Send now</button>
        <a class="button small" href="api/profiles/${encodeURIComponent(p.id)}/package" title="The package devices receive">Download</a>
        <a class="button small" href="api/profiles/${encodeURIComponent(p.id)}/export" title="Save it to import on another EdgeTAK">Export</a>
        <button class="small danger" data-prof="delete" data-id="${esc(p.id)}">Delete</button>
      </td></tr>`;
  }).join('') || emptyRow(6, 'No device profiles yet');
}

function prefRow(pr = { key: '', type: 'string', value: '' }) {
  return `<div class="pref-row">
    <input name="pref-key" placeholder="setting, e.g. locationTeam" value="${esc(pr.key)}" aria-label="Setting">
    <select name="pref-type" aria-label="Type">${PREF_TYPES.map(([v, t]) => `<option value="${v}"${v === pr.type ? ' selected' : ''}>${t}</option>`).join('')}</select>
    <input name="pref-value" placeholder="value" value="${esc(pr.value)}" aria-label="Value">
    <button type="button" class="small ghost" data-pref-remove title="Remove">✕</button>
  </div>`;
}

function renderProfileFiles(p) {
  $('#profile-files').innerHTML = p?.files.length ? p.files.map((f) => `<div class="profile-file">
      <span><strong>${esc(f.name)}</strong> <span class="muted">${fmtSize(f.size)}</span></span>
      <span><a class="button small" href="api/profiles/${encodeURIComponent(p.id)}/files/${encodeURIComponent(f.name)}">Download</a>
      <button type="button" class="small danger" data-file-remove="${esc(f.name)}">Remove</button></span>
    </div>`).join('') : '<p class="muted">No files yet.</p>';
}

function openProfileDialog(p) {
  editingProfile = p?.id || null;
  const f = $('#profile-form');
  f.reset();
  $('#profile-error').textContent = '';
  $('#profile-upload-state').textContent = '';
  $('#profile-dialog-title').textContent = p ? `Edit ${p.name}` : 'New profile';
  f.name.value = p?.name || '';
  f.active.checked = p ? p.active : true;
  f.on_enrollment.checked = p ? p.on_enrollment : true;
  f.on_connect.checked = p ? p.on_connect : true;
  renderChips('#profile-groups', p?.groups || []);
  profileUsers = [...(p?.users || [])];
  profileDevices = [...(p?.devices || [])];
  $('#profile-user-input').value = '';
  $('#profile-device-input').value = '';
  $('#profile-user-list').innerHTML = profileUserNames.map((u) => `<option value="${esc(u)}">`).join('');
  $('#profile-device-list').innerHTML = knownDevices.map((d) => `<option value="${esc(d.uid)}">${esc(`${d.callsign || d.uid} · ${d.user}`)}</option>`).join('');
  renderProfileAudience();
  $('#profile-prefs').innerHTML = (p?.prefs || []).map(prefRow).join('');
  $('#profile-files-wrap').hidden = !p;
  $('#profile-files-later').hidden = !!p;
  renderProfileFiles(p);
  $('#profile-dialog').showModal();
}

function renderProfileAudience() {
  const pill = (kind, v, label) => `<span class="pill"><span data-no-i18n>${esc(label)}</span> <button type="button" class="link-button" data-${kind}-remove="${esc(v)}" title="Remove" aria-label="Remove">✕</button></span>`;
  $('#profile-users').innerHTML = profileUsers.map((u) => pill('user', u, u)).join('') || '<span class="muted">None</span>';
  $('#profile-devices').innerHTML = profileDevices.map((d) => pill('device', d, deviceLabel(d))).join('') || '<span class="muted">None</span>';
}

function addProfileAudience(input, list, known) {
  const v = $(input).value.trim();
  if (!v) return;
  if (known && !known.includes(v)) {
    toast(`There is no user ${v}`);
    return;
  }
  if (!list.includes(v)) list.push(v);
  $(input).value = '';
  renderProfileAudience();
}

$('#profile-user-add').addEventListener('click', () => addProfileAudience('#profile-user-input', profileUsers, profileUserNames));
$('#profile-device-add').addEventListener('click', () => addProfileAudience('#profile-device-input', profileDevices, null));
for (const [input, button] of [['#profile-user-input', '#profile-user-add'], ['#profile-device-input', '#profile-device-add']]) {
  $(input).addEventListener('keydown', (e) => {
    if (e.key === 'Enter') { e.preventDefault(); $(button).click(); }
  });
}
for (const [sel, kind] of [['#profile-users', 'user'], ['#profile-devices', 'device']]) {
  $(sel).addEventListener('click', (e) => {
    const b = e.target.closest(`[data-${kind}-remove]`);
    if (!b) return;
    const list = kind === 'user' ? profileUsers : profileDevices;
    list.splice(list.indexOf(b.dataset[`${kind}Remove`]), 1);
    renderProfileAudience();
  });
}

function profileBody() {
  const f = $('#profile-form');
  const prefs = [...document.querySelectorAll('#profile-prefs .pref-row')].map((r) => ({
    key: r.querySelector('[name=pref-key]').value, type: r.querySelector('[name=pref-type]').value, value: r.querySelector('[name=pref-value]').value,
  })).filter((p) => p.key.trim());
  return { name: f.name.value, active: f.active.checked, on_enrollment: f.on_enrollment.checked, on_connect: f.on_connect.checked, groups: checkedIn('#profile-groups'), users: profileUsers, devices: profileDevices, prefs };
}

$('#profile-add').addEventListener('click', () => openProfileDialog(null));
$('#profile-pref-add').addEventListener('click', () => {
  $('#profile-prefs').insertAdjacentHTML('beforeend', prefRow());
  $('#profile-prefs .pref-row:last-child [name=pref-key]').focus();
});
$('#profile-prefs').addEventListener('click', (e) => { if (e.target.closest('[data-pref-remove]')) e.target.closest('.pref-row').remove(); });

$('#profile-form').addEventListener('submit', async (e) => {
  if (e.submitter?.value !== 'save') return;
  e.preventDefault();
  $('#profile-error').textContent = '';
  try {
    const p = await api(editingProfile ? 'PUT' : 'POST', editingProfile ? `api/profiles/${encodeURIComponent(editingProfile)}` : 'api/profiles', profileBody());
    toast('Profile saved');
    await loadProfiles();
    if (!editingProfile) { // a new profile can take files now
      openProfileDialog(profiles.find((x) => x.id === p.id) || p);
      return;
    }
    $('#profile-dialog').close();
  } catch (ex) {
    $('#profile-error').textContent = ex.message;
  }
});

$('#profile-upload').addEventListener('click', guard(async () => {
  const input = $('#profile-file');
  if (!editingProfile || !input.files.length) throw new Error('Choose a file first');
  const file = input.files[0];
  const fd = new FormData();
  fd.append('file', file);
  $('#profile-upload-state').textContent = `Uploading ${file.name} (${fmtSize(file.size)})…`;
  try {
    const p = await api('POST', `api/profiles/${encodeURIComponent(editingProfile)}/files`, fd);
    input.value = '';
    $('#profile-upload-state').textContent = `${file.name} added`;
    renderProfileFiles(p);
    loadProfiles();
  } catch (ex) {
    $('#profile-upload-state').textContent = '';
    throw ex;
  }
}));

$('#profile-files').addEventListener('click', guard(async (e) => {
  const name = e.target.closest('[data-file-remove]')?.dataset.fileRemove;
  if (!name || !confirm(`Remove ${name} from the profile? Devices that already have it keep it.`)) return;
  const p = await api('DELETE', `api/profiles/${encodeURIComponent(editingProfile)}/files/${encodeURIComponent(name)}`);
  renderProfileFiles(p);
  loadProfiles();
}));

$('#profiles-table').addEventListener('click', guard(async (e) => {
  const b = e.target.closest('[data-prof]');
  if (!b) return;
  const p = profiles.find((x) => x.id === b.dataset.id);
  switch (b.dataset.prof) {
    case 'edit':
      return openProfileDialog(p);
    case 'send': {
      if (!confirm(`Send ${p.name} to ${plural(p.connected, 'connected device')} now? ATAK imports it as soon as it arrives.`)) return;
      const r = await api('POST', `api/profiles/${encodeURIComponent(p.id)}/send`);
      toast(`Sent to ${plural(r.delivered, 'device')}`);
      return;
    }
    case 'delete':
      if (!confirm(`Delete the profile ${p.name}? Devices keep the settings and files they already received.`)) return;
      await api('DELETE', `api/profiles/${encodeURIComponent(p.id)}`);
      toast('Profile deleted');
      return loadProfiles();
  }
}));

// Import an exported profile; it arrives turned off.
$('#profile-import').addEventListener('click', () => $('#profile-import-file').click());
$('#profile-import-file').addEventListener('change', guard(async (e) => {
  const file = e.target.files[0];
  e.target.value = '';
  if (!file) return;
  const fd = new FormData();
  fd.append('file', file);
  toast(`Importing ${file.name}…`);
  const r = await api('POST', 'api/profiles/import', fd);
  await loadProfiles();
  const left = r.left_out?.length ? `\n\nLeft out because this server doesn't have them: ${r.left_out.join(', ')}` : '';
  alert(`Imported ${r.profile.name}. It is turned off: check it, then turn it on.${left}`);
}));

// Preview what one user's device receives.
function previewQuery() {
  const f = $('#profile-preview-form');
  return new URLSearchParams({ user: f.user.value, device: f.device.value, kind: f.kind.value });
}

function renderPreviewDevices() {
  const f = $('#profile-preview-form');
  const mine = knownDevices.filter((d) => d.user === f.user.value);
  f.device.innerHTML = '<option value="">any of their devices</option>'
    + mine.map((d) => `<option value="${esc(d.uid)}" data-no-i18n>${esc(d.callsign ? `${d.callsign} (${d.uid})` : d.uid)}</option>`).join('');
}

async function runPreview() {
  const f = $('#profile-preview-form');
  $('#profile-preview-error').textContent = '';
  $('#profile-preview-download').href = `api/profiles/preview?${previewQuery()}&download=1`;
  try {
    const r = await api('GET', `api/profiles/preview?${previewQuery()}`);
    const files = r.files.map((x) => `<tr>
        <td><strong data-no-i18n>${esc(x.name)}</strong></td>
        <td>${esc(x.from)}</td>
        <td>${fmtSize(x.size)}</td>
        <td>${x.settings?.length ? `<details><summary>${plural(x.settings.length, 'setting')}</summary><div class="preview-settings" data-no-i18n>${x.settings.map((st) => `<div><code>${esc(st.key)}</code> = ${esc(st.value)}</div>`).join('')}</div></details>` : ''}</td>
      </tr>`).join('');
    $('#profile-preview-result').innerHTML = `<p>${r.profiles.length ? `<span>Device profiles:</span> <span data-no-i18n>${esc(r.profiles.join(', '))}</span>` : '<span class="muted">No device profiles are meant for this device.</span>'}</p>
      <div class="table-wrap"><table><thead><tr><th>File</th><th>From</th><th>Size</th><th>Settings</th></tr></thead><tbody>${files}</tbody></table></div>
      <p class="muted"><span>Server address in it:</span> <span data-no-i18n>${esc(r.host)}</span></p>`;
  } catch (ex) {
    $('#profile-preview-result').innerHTML = '';
    $('#profile-preview-error').textContent = ex.message;
  }
}

$('#profile-preview-open').addEventListener('click', guard(async () => {
  if (!profileUserNames.length) await loadProfiles();
  const f = $('#profile-preview-form');
  const keep = f.user.value;
  f.user.innerHTML = profileUserNames.map((u) => `<option value="${esc(u)}">${esc(u)}</option>`).join('');
  if (keep && profileUserNames.includes(keep)) f.user.value = keep;
  renderPreviewDevices();
  $('#profile-preview-dialog').showModal();
  runPreview();
}));
$('#profile-preview-form').user.addEventListener('change', () => { renderPreviewDevices(); runPreview(); });
$('#profile-preview-form').device.addEventListener('change', runPreview);
$('#profile-preview-form').kind.addEventListener('change', runPreview);

// ---------- federation ----------

let fed = null;
let editingFederate = null; // the federate being edited, or null
const openRecent = new Set(); // federates whose recent messages are expanded

const FED_STATE = { connected: 'ok', connecting: 'warn', disconnected: 'bad' };

async function loadFederation() {
  fed = await api('GET', 'api/federation');
  if (!allGroups.length) allGroups = await api('GET', 'api/groups');
  const id = fed.identity;
  $('#fed-identity').innerHTML = [
    ['Name', id.server_name], ['Server ID', id.node_id],
    ['Certificate', id.cert_subject], ['Certificate fingerprint', id.cert_fingerprint],
    ['CA', id.ca_subject], ['CA fingerprint', id.ca_fingerprint],
  ].map(([k, v]) => `<dt>${esc(k)}</dt><dd class="${k.includes('fingerprint') || k === 'Server ID' ? 'mono fp' : ''}">${esc(v || '—')}</dd>`).join('');
  const lf = $('#fed-listener-form');
  if (!lf.contains(document.activeElement)) {
    lf.enabled.checked = fed.listener.enabled;
    lf.port.value = fed.listener.port;
  }
  $('#fed-listener-state').innerHTML = !fed.listener.enabled ? '<span class="pill">off</span>'
    : fed.listener.running ? `<span class="pill ok">listening on ${fed.listener.port}</span>` : `<span class="pill bad" title="${esc(fed.listener.error || '')}">not running: ${esc(fed.listener.error || 'starting')}</span>`;

  $('#fed-pending-card').hidden = !fed.pending.length;
  $('#fed-pending tbody').innerHTML = fed.pending.map((p) => `<tr>
      <td><strong>${esc(p.common_name || 'unknown')}</strong><div class="muted">${esc(p.issuer)}</div></td>
      <td class="mono fp">${esc(p.fingerprint.match(/.{2}/g).join(':'))}</td>
      <td class="mono">${esc(p.remote)}</td>
      <td>${esc(ago(p.last_seen))}</td>
      <td class="actions"><button class="small primary" data-fed="approve" data-fp="${esc(p.fingerprint)}">Approve</button>
        <button class="small" data-fed="dismiss" data-fp="${esc(p.fingerprint)}">Dismiss</button></td>
    </tr>`).join('');

  $('#fed-list').innerHTML = fed.federates.map((f) => {
    const st = f.status || { state: f.enabled ? 'starting' : 'off', recent: [], remote_groups: [] };
    const where = f.direction === 'outbound' ? `${esc(f.address)}:${f.port} · ${f.auth_mode === 'token' ? 'token' : 'certificate'}`
      : f.fingerprint ? `fingerprint ${esc(f.fingerprint.slice(0, 16))}…` : `common name ${esc(f.client_cn)}`;
    const share = (f.send_mode === 'groups' ? `shares ${groupPills(f.outbound_groups)}` : 'shares everything') + (f.no_packages ? ', no data packages' : '');
    const into = f.inbound_groups.length ? `delivers to ${groupPills(f.inbound_groups)}` : 'delivers to every device';
    const recent = (st.recent || []).map((m) => `<tr><td>${esc(new Date(m.time).toLocaleTimeString())}</td><td>${m.direction === 'in' ? '⬇ in' : '⬆ out'}</td>
        <td class="mono">${esc(m.type)}</td><td>${esc(m.name || m.uid)}</td><td class="muted">${esc(m.route || '')}</td></tr>`).join('');
    // Sending for a minute with nothing back is usually TAK Server routing nothing to a federate without its devices' group.
    const quiet = f.enabled && st.state === 'connected' && st.out > 0 && !st.in && st.since && Date.now() - new Date(st.since) > 60000
      ? 'Sending, but nothing has come back from this server. If it has devices online, a TAK Server needs this federate given the group its devices are in (e.g. __ANON__): edit it and use "Make the TAK Server trust EdgeTAK", or Manage Groups in its Federation Manager, then disable and enable it here to reconnect.'
      : '';
    return `<div class="fed-item${f.enabled ? '' : ' dim'}" data-fed-item="${esc(f.id)}">
      <div class="fed-head">
        <div><strong>${esc(f.name)}</strong> <span class="pill">${f.direction === 'outbound' ? 'outbound' : 'inbound'}</span>
          ${f.enabled ? `<span class="pill ${FED_STATE[st.state] || ''}">${esc(st.state)}</span>${st.since ? ` <span class="muted">since ${esc(new Date(st.since).toLocaleTimeString())}</span>` : ''}` : '<span class="pill">disabled</span>'}
          <div class="muted">${where}${st.remote_name ? ` · ${esc(st.remote_name)}` : ''}</div></div>
        <div class="actions">
          <button class="small" data-fed="edit" data-id="${esc(f.id)}">Edit</button>
          <button class="small" data-fed="toggle" data-id="${esc(f.id)}">${f.enabled ? 'Disable' : 'Enable'}</button>
          <button class="small danger" data-fed="delete" data-id="${esc(f.id)}">Delete</button>
        </div>
      </div>
      ${st.last_error ? `<div class="issue critical"><span class="status-icon critical" aria-hidden="true">✖</span> <span>${esc(st.last_error)}</span></div>` : ''}
      ${st.warning || quiet ? `<div class="issue warning"><span class="status-icon warning" aria-hidden="true">▲</span> <span>${esc(st.warning || quiet)}</span></div>` : ''}
      <div class="fed-meta muted">${share} · ${into}${st.remote_groups?.length ? ` · its groups ${groupPills(st.remote_groups)}` : ''}</div>
      ${f.enabled ? `<div class="fed-meta muted">${st.in ?? 0} in · ${st.out ?? 0} out${st.dropped ? ` · <span class="error">${st.dropped} dropped</span>` : ''} · ${plural(st.remote_contacts || 0, 'remote contact')}${st.last_health ? ` · last health check ${esc(ago(st.last_health))}` : ''}</div>` : ''}
      ${recent ? `<details data-recent="${esc(f.id)}"${openRecent.has(f.id) ? ' open' : ''}><summary>Recent messages</summary><div class="table-wrap"><table class="fed-recent"><tbody>${recent}</tbody></table></div></details>` : ''}
    </div>`;
  }).join('') || '<p class="muted">No federates yet. Connect to a TAK Server or another EdgeTAK, or let them connect here.</p>';
  renderFedMap();
}

$('#fed-list').addEventListener('toggle', (e) => {
  const id = e.target.dataset?.recent;
  if (id) e.target.open ? openRecent.add(id) : openRecent.delete(id);
}, true);

$('#fed-listener-form').addEventListener('submit', guard(async (e) => {
  e.preventDefault();
  const f = e.target;
  fed = await api('PUT', 'api/federation/listener', { enabled: f.enabled.checked, port: Number(f.port.value) || 9001 });
  f.querySelector('button').focus();
  toast(f.enabled.checked ? `Other servers can connect on port ${f.port.value}` : 'Inbound federation is off');
  loadFederation();
}));

function syncFedForm() {
  const f = $('#fed-form');
  const outbound = f.direction.value === 'outbound';
  $('#fed-outbound').hidden = !outbound;
  $('#fed-inbound').hidden = outbound;
  const token = f.auth_mode.value === 'token';
  $('#fed-token-wrap').hidden = !token;
  $('#fed-tak-token-row').hidden = !token;
  $('#fed-tak-trust-row').hidden = token;
  $('#fed-tak-hint').textContent = token ? 'Get a federation token from the TAK Server.' : 'Upload EdgeTAK\'s CA to the TAK Server as a federate CA, with the groups EdgeTAK may use.';
  f.port.placeholder = token ? '9002' : '9001';
  $('#fed-out-groups').hidden = f.send_mode.value !== 'groups';
}

function openFedDialog(fd, pending) {
  editingFederate = fd || null;
  const f = $('#fed-form');
  f.reset();
  $('#fed-error').textContent = '';
  $('#fed-fetched').hidden = true;
  $('#fed-fetch-state').textContent = '';
  $('#fed-tak-state').textContent = '';
  $('#fed-dialog-title').textContent = pending ? `Approve ${pending.common_name || 'server'}` : fd ? `Edit ${fd.name}` : 'Connect to a server';
  f.name.value = fd?.name || pending?.common_name || '';
  f.direction.value = fd?.direction || (pending ? 'inbound' : 'outbound');
  for (const r of f.querySelectorAll('[name=direction]')) r.disabled = !!pending;
  f.enabled.checked = fd ? fd.enabled : true;
  f.address.value = fd?.address || '';
  f.auth_mode.value = fd?.auth_mode || 'certificate';
  f.port.value = fd?.port || '';
  f.ca_pem.value = fd?.direction === 'outbound' ? fd.ca_pem || '' : '';
  f.tls_server_name.value = fd?.tls_server_name || '';
  f.token.value = '';
  f.token.placeholder = fd?.has_token ? 'unchanged (paste a new token to replace it)' : 'paste a token, or get one below';
  f.use_tls.checked = fd ? fd.use_tls !== false : true;
  f.fingerprint.value = fd?.fingerprint || pending?.fingerprint || '';
  f.fingerprint.readOnly = !!pending;
  f.client_cn.value = fd?.client_cn || '';
  f.in_ca_pem.value = fd?.direction === 'inbound' ? fd.ca_pem || '' : '';
  f.send_mode.value = fd?.send_mode || 'all';
  f.map_remote_groups.checked = !!fd?.map_remote_groups;
  f.share_packages.checked = !fd?.no_packages;
  renderChips('#fed-out-groups', fd?.outbound_groups || []);
  renderChips('#fed-in-groups', fd?.inbound_groups || []);
  f.dataset.pending = pending?.fingerprint || '';
  syncFedForm();
  $('#fed-dialog').showModal();
}

$('#fed-form').addEventListener('change', (e) => { if (['direction', 'auth_mode', 'send_mode'].includes(e.target.name)) syncFedForm(); });
$('#fed-add').addEventListener('click', () => openFedWizard());
$('#fed-add-form').addEventListener('click', () => openFedDialog(null));

function fedBody() {
  const f = $('#fed-form');
  const outbound = f.direction.value === 'outbound';
  return {
    name: f.name.value, direction: f.direction.value, enabled: f.enabled.checked,
    address: f.address.value, port: Number(f.port.value) || 0, auth_mode: f.auth_mode.value, tls_server_name: f.tls_server_name.value,
    token: f.token.value, token_expiration: Number(f.dataset.tokenExpiration || editingFederate?.token_expiration || 0), use_tls: f.use_tls.checked,
    ca_pem: outbound ? f.ca_pem.value : f.in_ca_pem.value, fingerprint: f.fingerprint.value, client_cn: f.client_cn.value,
    send_mode: f.send_mode.value, outbound_groups: checkedIn('#fed-out-groups'), inbound_groups: checkedIn('#fed-in-groups'),
    map_remote_groups: f.map_remote_groups.checked, no_packages: !f.share_packages.checked,
  };
}

$('#fed-form').addEventListener('submit', async (e) => {
  if (e.submitter?.value !== 'save') return;
  e.preventDefault();
  const f = e.target;
  $('#fed-error').textContent = '';
  try {
    if (f.dataset.pending) await api('POST', `api/federation/pending/${encodeURIComponent(f.dataset.pending)}/approve`, fedBody());
    else if (editingFederate) await api('PUT', `api/federation/federates/${encodeURIComponent(editingFederate.id)}`, fedBody());
    else await api('POST', 'api/federation/federates', fedBody());
    delete f.dataset.tokenExpiration;
    $('#fed-dialog').close();
    toast('Federate saved');
    loadFederation();
  } catch (ex) {
    $('#fed-error').textContent = ex.message;
  }
});

$('#fed-fetch-ca').addEventListener('click', async () => {
  const f = $('#fed-form');
  const port = Number(f.port.value) || (f.auth_mode.value === 'token' ? 9002 : 9001);
  $('#fed-fetch-state').textContent = 'Connecting…';
  try {
    // The web port can use another certificate; ask it too when its admin login is used.
    const ports = $('.fed-tak').open ? [port, Number(f.tak_port.value) || 8446] : [port];
    const r = await api('POST', 'api/federation/fetch-ca', { address: f.address.value, ports });
    $('#fed-fetch-state').textContent = '';
    const box = $('#fed-fetched');
    box.hidden = false;
    box.innerHTML = `<p><strong>Check these fingerprints with the other server's admin before trusting them.</strong></p>` +
      r.cas.map((c) => `<div class="fed-ca"><div>${esc(c.subject)} <span class="muted">(ports ${c.ports.join(', ')})</span></div><div class="mono fp">${esc(c.fingerprint.match(/.{2}/g).join(':'))}</div></div>`).join('') +
      (r.suggested_tls_server_name ? `<p class="muted">Its certificate names ${esc(r.server_names.join(', '))}.</p>` : '') +
      `<button type="button" class="small primary" id="fed-trust-fetched">Trust ${r.cas.length > 1 ? 'these' : 'this'} CA</button>`;
    $('#fed-trust-fetched').onclick = () => {
      f.ca_pem.value = r.ca_pem;
      box.hidden = true;
      $('#fed-fetch-state').textContent = `CA saved in the form (${plural(r.cas.length, 'certificate')})`;
    };
  } catch (ex) {
    $('#fed-fetch-state').textContent = ex.message;
  }
});

function takLogin() {
  const f = $('#fed-form');
  return { address: f.address.value, port: Number(f.tak_port.value) || 8446, ca_pem: f.ca_pem.value, username: f.tak_user.value, password: f.tak_password.value };
}

$('#fed-tak-token').addEventListener('click', async () => {
  const f = $('#fed-form');
  $('#fed-tak-state').textContent = 'Signing in to the TAK Server…';
  try {
    const r = await api('POST', 'api/federation/tak/token', { ...takLogin(), name: fed.identity.server_name, days: Number(f.tak_days.value) || 0 });
    f.token.value = r.token;
    f.dataset.tokenExpiration = r.expiration;
    f.tak_password.value = '';
    $('#fed-tak-state').textContent = `Token received${r.expiration > 0 ? `, valid until ${new Date(r.expiration).toLocaleDateString()}` : ''}. Save to use it.`;
  } catch (ex) {
    $('#fed-tak-state').textContent = ex.message;
  }
});

$('#fed-tak-trust').addEventListener('click', async () => {
  const f = $('#fed-form');
  const groups = f.tak_groups.value.split(',').map((g) => g.trim()).filter(Boolean);
  if (!groups.length && !confirm('No TAK Server groups entered. The TAK Server only passes traffic between EdgeTAK and devices in the same group, so without one nothing is shared. Find your TAK devices\' group (e.g. __ANON__, or an LDAP group) under Connected Clients on the TAK Server.\n\nContinue without groups?')) return;
  $('#fed-tak-state').textContent = 'Signing in to the TAK Server…';
  try {
    const r = await api('POST', 'api/federation/tak/trust', { ...takLogin(), groups });
    f.tak_password.value = '';
    if (r.server === 'OpenTAKServer') {
      $('#fed-tak-state').textContent = `OpenTAKServer's federation plugin ${r.uploaded ? 'now accepts' : 'already had'} EdgeTAK, delivering to ${r.groups.join(', ')}.` +
        (r.listener_off ? ` Its federation listener is off: turn it on in the plugin's settings (port ${r.listener_port || 9001}) and open that port, so EdgeTAK can connect.` : '');
      return;
    }
    $('#fed-tak-state').textContent = `${r.uploaded ? 'EdgeTAK\'s CA was added to the TAK Server' : 'The TAK Server already trusted EdgeTAK\'s CA'}` +
      (r.groups?.length ? `, with groups ${r.groups.join(', ')}` : '') +
      (r.federate_found ? `. The existing EdgeTAK federate there has groups: ${(r.federate_groups || []).join(', ') || 'none (nothing will be shared until it has one)'}. Disable and enable this federate to reconnect so the TAK Server applies them.` : '. The TAK Server adds EdgeTAK as a federate when it first connects.');
  } catch (ex) {
    $('#fed-tak-state').textContent = ex.message;
  }
});

$('#tab-federation').addEventListener('click', guard(async (e) => {
  const b = e.target.closest('[data-fed]');
  if (!b) return;
  const f = fed.federates.find((x) => x.id === b.dataset.id);
  switch (b.dataset.fed) {
    case 'edit':
      return openFedDialog(f);
    case 'toggle':
      await api('PUT', `api/federation/federates/${encodeURIComponent(f.id)}`, { ...f, enabled: !f.enabled, token: '' });
      return loadFederation();
    case 'delete':
      if (!confirm(`Delete the federate ${f.name}? EdgeTAK stops sharing with it.`)) return;
      await api('DELETE', `api/federation/federates/${encodeURIComponent(f.id)}`);
      toast('Federate deleted');
      return loadFederation();
    case 'approve':
      return openFedDialog(null, fed.pending.find((p) => p.fingerprint === b.dataset.fp));
    case 'dismiss':
      await api('DELETE', `api/federation/pending/${encodeURIComponent(b.dataset.fp)}`);
      return loadFederation();
  }
}));

// ---------- federation map ----------
//
// This server in the middle, its federates around it: a line per
// connection, its arrow pointing at the server that is connected to,
// coloured and labelled by state.

const FED_MAP_STATES = {
  connected: { cls: 'ok', icon: '✔', label: 'connected' },
  connecting: { cls: 'warn', icon: '…', label: 'connecting' },
  starting: { cls: 'warn', icon: '…', label: 'starting' },
  disconnected: { cls: 'bad', icon: '✖', label: 'disconnected' },
  off: { cls: 'off', icon: '–', label: 'disabled' },
  pending: { cls: 'pending', icon: '?', label: 'waiting for approval' },
};

function fedMapNodes() {
  const nodes = fed.federates.map((f) => {
    const st = f.status || {};
    const state = !f.enabled ? 'off' : FED_MAP_STATES[st.state] ? st.state : 'starting';
    return {
      id: f.id, name: f.name, state, outbound: f.direction === 'outbound',
      sub: f.direction === 'outbound' ? `${f.address}:${f.port}` : st.remote_name || (f.fingerprint ? `${f.fingerprint.slice(0, 12)}…` : f.client_cn),
      in: st.in || 0, out: st.out || 0, contacts: st.remote_contacts || 0, problem: st.last_error || st.warning || '',
    };
  });
  for (const p of fed.pending) {
    nodes.push({ id: `pending:${p.fingerprint}`, pending: p, name: p.common_name || 'unknown server', sub: p.remote, state: 'pending', outbound: false });
  }
  return nodes;
}

const clip = (s, n) => (s.length > n ? `${s.slice(0, n - 1)}…` : s);

// boxEdge is where a line from a box's centre towards (dx, dy) leaves it.
function boxEdge(dx, dy, w, h) {
  const t = Math.min(dx ? (w / 2) / Math.abs(dx) : Infinity, dy ? (h / 2) / Math.abs(dy) : Infinity);
  return [dx * t, dy * t];
}

function renderFedMap() {
  const nodes = fedMapNodes();
  const W = 760, n = nodes.length;
  const H = n === 0 ? 110 : n <= 2 ? 200 : n <= 4 ? 320 : 400;
  const bw = 160, bh = 48, cw = 180, ch = 56;
  const cx = n === 1 ? W / 2 - 130 : W / 2, cy = H / 2; // one federate: the pair centred
  const angle = (i) => (n === 1 ? 0 : n === 2 ? (i ? Math.PI : 0) : -Math.PI / 2 + (2 * Math.PI * i) / n);
  const rx = n === 1 ? 260 : W / 2 - bw / 2 - 10, ry = H / 2 - bh / 2 - 6;
  const lines = [], boxes = [], labels = [];
  nodes.forEach((d, i) => {
    const a = angle(i);
    d.x = cx + rx * Math.cos(a);
    d.y = cy + ry * Math.sin(a);
    const dx = d.x - cx, dy = d.y - cy, len = Math.hypot(dx, dy) || 1;
    const [sx, sy] = boxEdge(dx, dy, cw, ch);
    const [ex, ey] = boxEdge(dx, dy, bw, bh);
    const gap = (v) => (v / len) * 6;
    const a1 = [cx + sx + gap(dx), cy + sy + gap(dy)], a2 = [d.x - ex - gap(dx), d.y - ey - gap(dy)];
    const [from, to] = d.outbound ? [a1, a2] : [a2, a1];
    const s = FED_MAP_STATES[d.state];
    lines.push(`<line class="fed-link ${s.cls}" x1="${from[0].toFixed(1)}" y1="${from[1].toFixed(1)}" x2="${to[0].toFixed(1)}" y2="${to[1].toFixed(1)}" marker-end="url(#fed-arrow-${s.cls})"/>`);
    const mx = (a1[0] + a2[0]) / 2, my = (a1[1] + a2[1]) / 2;
    const counts = d.state === 'off' || d.state === 'pending' ? '' : `↓${d.in} ↑${d.out}`;
    labels.push(`<text class="fed-link-label ${s.cls}" x="${mx.toFixed(1)}" y="${(my - (counts ? 4 : -4)).toFixed(1)}" text-anchor="middle"><tspan aria-hidden="true">${s.icon}</tspan> <tspan>${esc(s.label)}</tspan></text>`
      + (counts ? `<text class="fed-link-count" x="${mx.toFixed(1)}" y="${(my + 12).toFixed(1)}" text-anchor="middle" data-no-i18n>${counts}</text>` : ''));
    const tip = [d.name, d.sub, s.label, d.outbound ? 'EdgeTAK connects to it' : 'It connects to EdgeTAK', d.contacts ? plural(d.contacts, 'remote contact') : '', d.problem].filter(Boolean).join('\n');
    boxes.push(`<g class="fed-node ${s.cls}" data-node="${esc(d.id)}" tabindex="0" role="button" aria-label="${esc(`${d.name}: ${s.label}`)}">
      <title data-no-i18n>${esc(tip)}</title>
      <rect x="${(d.x - bw / 2).toFixed(1)}" y="${(d.y - bh / 2).toFixed(1)}" width="${bw}" height="${bh}" rx="8"/>
      <text x="${d.x.toFixed(1)}" y="${(d.y - 3).toFixed(1)}" text-anchor="middle" class="fed-node-name" data-no-i18n>${esc(clip(d.name, 20))}</text>
      <text x="${d.x.toFixed(1)}" y="${(d.y + 14).toFixed(1)}" text-anchor="middle" class="fed-node-sub" data-no-i18n>${esc(clip(d.sub || '', 24))}</text>
    </g>`);
  });
  const l = fed.listener;
  const listen = !l.enabled ? 'not listening' : l.running ? `listening on ${l.port}` : 'listener not running';
  const markers = ['ok', 'warn', 'bad', 'off', 'pending'].map((c) => `<marker id="fed-arrow-${c}" class="fed-arrow ${c}" viewBox="0 0 10 10" refX="9" refY="5" markerWidth="7" markerHeight="7" orient="auto-start-reverse"><path d="M0,0 L10,5 L0,10 z"/></marker>`).join('');
  $('#fed-map').innerHTML = `<svg viewBox="0 0 ${W} ${H}" role="img" aria-label="Federation connections">
    <defs>${markers}</defs>
    ${lines.join('')}
    <g class="fed-node self">
      <rect x="${cx - cw / 2}" y="${cy - ch / 2}" width="${cw}" height="${ch}" rx="10"/>
      <text x="${cx}" y="${cy - 4}" text-anchor="middle" class="fed-node-name" data-no-i18n>${esc(clip(fed.identity.server_name || 'EdgeTAK', 24))}</text>
      <text x="${cx}" y="${cy + 14}" text-anchor="middle" class="fed-node-sub">${esc(listen)}</text>
    </g>
    ${boxes.join('')}
    ${labels.join('')}
    ${n ? '' : `<text x="${cx}" y="${cy + ch / 2 + 22}" text-anchor="middle" class="fed-node-sub">No federates yet</text>`}
  </svg>`;
  const count = (...st) => nodes.filter((d) => st.includes(d.state)).length;
  $('#fed-map-summary').textContent = [
    count('connected') && `${count('connected')} connected`,
    count('connecting', 'starting') && `${count('connecting', 'starting')} connecting`,
    count('disconnected') && `${count('disconnected')} disconnected`,
    count('off') && `${count('off')} disabled`,
    count('pending') && `${count('pending')} waiting for approval`,
  ].filter(Boolean).join(' · ');
}

function openFedNode(id) {
  if (id.startsWith('pending:')) {
    const p = fed.pending.find((x) => `pending:${x.fingerprint}` === id);
    if (p) openFedDialog(null, p);
    return;
  }
  const el = document.querySelector(`[data-fed-item="${CSS.escape(id)}"]`);
  if (!el) return;
  el.scrollIntoView({ behavior: 'smooth', block: 'center' });
  el.classList.remove('flash');
  void el.offsetWidth; // restart the animation
  el.classList.add('flash');
}

$('#fed-map').addEventListener('click', (e) => {
  const g = e.target.closest('[data-node]');
  if (g) openFedNode(g.dataset.node);
});
$('#fed-map').addEventListener('keydown', (e) => {
  const g = e.target.closest('[data-node]');
  if (g && (e.key === 'Enter' || e.key === ' ')) {
    e.preventDefault();
    openFedNode(g.dataset.node);
  }
});

// ---------- federation connect wizard ----------

let wiz = null;
let wizTimer = null;

const WIZ_KINDS = [
  ['tak', 'A TAK Server', 'The official TAK Server. EdgeTAK connects to its federation port.'],
  ['edgetak', 'Another EdgeTAK', 'EdgeTAK connects to it, and its admin approves this server.'],
  ['ots', 'OpenTAKServer', 'With its federation plugin. EdgeTAK connects to it.'],
  ['inbound', 'A server that connects here', 'The other server makes the connection: EdgeTAK listens for it, and you approve it.'],
];
const WIZ_TITLES = { kind: 'Server', address: 'Address and trust', access: 'Access', listen: 'Listen', wait: 'Approve', share: 'Sharing', done: 'Connect' };
const PORT_NAMES = { 9001: 'federation, certificate', 9002: 'federation, token', 8446: 'TAK Server web admin', 443: 'web' };

const wizSteps = () => (wiz.kind === 'inbound' ? ['kind', 'listen', 'wait', 'share', 'done'] : ['kind', 'address', 'access', 'share', 'done']);
const wizStep = () => wizSteps()[wiz.step];
// The federation ports the federate will use: the CA they present is the
// one to trust (a web port's CA, often a public one, must not be).
const fedPorts = () => (Number(wiz.fedPort) ? [Number(wiz.fedPort)] : [9001, 9002]);
const fedCAs = () => (wiz.probe?.ca?.cas || []).filter((c) => c.ports.some((p) => fedPorts().includes(p)));
const fpPairs = (fp) => (fp || '').match(/.{2}/g)?.join(':') || '';
const cleanFP = (s) => (s || '').toUpperCase().replace(/[^0-9A-F]/g, '');

function openFedWizard() {
  clearInterval(wizTimer);
  wiz = {
    step: 0, kind: '', address: '', probe: null, confirmed: false, manualCA: '', auth: 'certificate', token: '', tokenExp: 0,
    fedPort: '', webPort: 8446, takUser: '', takGroups: '', takDays: 0, takState: [], pick: '', fingerprint: '', name: '',
    sendMode: 'all', outGroups: [], inGroups: [], mapRemote: false, packages: true, saved: null,
  };
  renderWiz();
  $('#fedwiz-dialog').showModal();
}

function wizRadio(name, value, label, desc, checked, note = '') {
  return `<label class="check wiz-choice"><input type="radio" name="${name}" value="${esc(value)}"${checked ? ' checked' : ''}>
    <span><strong>${esc(label)}</strong>${desc ? `<br><span class="muted">${esc(desc)}</span>` : ''}${note ? ` <span class="warn-text">${esc(note)}</span>` : ''}</span></label>`;
}

function probeHTML() {
  const p = wiz.probe;
  if (!p) return '';
  if (p.dns_error) return `<div class="issue critical"><span class="status-icon critical" aria-hidden="true">✖</span> <span>${esc(p.dns_error)}</span></div>`;
  const ports = p.ports.map((x) => `<div><span class="status-icon ${x.open ? 'ok' : 'critical'}" aria-hidden="true">${x.open ? '✔' : '✖'}</span>
      <span>Port</span> <span data-no-i18n>${x.port}</span> <span class="muted">(<span>${esc(x.port === Number(wiz.fedPort) ? 'federation' : PORT_NAMES[x.port] || 'other')}</span>)</span>:
      <span>${x.open ? 'open' : esc(x.error || 'closed')}</span></div>`).join('');
  const cas = fedCAs().length ? '<p><strong>Its CA certificate</strong></p>' + fedCAs().map((c) => `<div class="fed-ca"><div data-no-i18n>${esc(c.subject)} <span class="muted">(${esc(c.ports.join(', '))})</span></div>
      <div class="mono fp">${esc(fpPairs(c.fingerprint))}</div></div>`).join('')
    + `<label class="check"><input type="checkbox" data-w="confirmed"${wiz.confirmed ? ' checked' : ''}> I compared these fingerprints with the other server's admin, or with its CA file</label>`
    : p.ca_error ? `<div class="issue warning"><span class="status-icon warning" aria-hidden="true">▲</span> <span>${esc(p.ca_error)}</span></div>`
      : `<div class="issue warning"><span class="status-icon warning" aria-hidden="true">▲</span> <span>${esc('No federation port answered, so EdgeTAK has no CA certificate to trust. Check the address and port, or paste the CA.')}</span></div>`;
  return `<div class="wiz-probe">${p.addresses?.length ? `<div class="muted"><span>Resolves to</span> <span data-no-i18n>${esc(p.addresses.join(', '))}</span></div>` : ''}${ports}</div>${cas}`;
}

const takStateHTML = () => (wiz.takState || []).map((t) => `<span>${esc(t)}</span>`).join(' ');

function takLoginHTML(button, extra) {
  return `<div class="inline-form">
      <label>Web port <input type="number" class="days-input" data-w="webPort" value="${esc(wiz.webPort)}"></label>
      <label>Admin username <input data-w="takUser" autocomplete="off" value="${esc(wiz.takUser)}"></label>
      <label>Password <input type="password" id="fedwiz-password" autocomplete="new-password"></label>
    </div>${extra}
    <div class="inline-form"><button type="button" class="small" id="fedwiz-tak">${esc(button)}</button></div>
    <p class="muted" id="fedwiz-tak-state">${takStateHTML()}</p>`;
}

function wizBody() {
  const ident = fed.identity;
  switch (wizStep()) {
    case 'kind':
      return `<p>What are you connecting to?</p>${WIZ_KINDS.map(([v, l, d]) => wizRadio('kind', v, l, d, wiz.kind === v)).join('')}`;
    case 'address':
      return `<div class="inline-form">
          <label>Its address <input data-w="address" value="${esc(wiz.address)}" placeholder="tak.example.com" autocomplete="off"></label>
          <label>Federation port <input type="number" min="1" max="65535" class="days-input" data-w="fedPort" value="${esc(wiz.fedPort)}" placeholder="9001"></label>
        </div>
        <p class="muted">Leave the port empty for the standard one (9001; 9002 for a federation token).</p>
        <div class="inline-form"><button type="button" class="small" id="fedwiz-probe">Check the server</button><span class="muted" id="fedwiz-probe-state"></span></div>
        <p class="muted">EdgeTAK checks that the server answers on the federation ports, and gets the CA certificate it presents so EdgeTAK can trust it.</p>
        <div id="fedwiz-probe-result">${probeHTML()}</div>
        <details${wiz.manualCA ? ' open' : ''}><summary>Paste its CA certificate instead</summary>
          <p class="muted">${wiz.kind === 'tak' ? 'On a TAK Server it is <code>/opt/tak/certs/files/ca.pem</code>.' : 'Ask the other server\'s admin for it.'}</p>
          <textarea data-w="manualCA" rows="4" placeholder="-----BEGIN CERTIFICATE-----">${esc(wiz.manualCA)}</textarea>
        </details>`;
    case 'access': {
      const closed = (port) => wiz.probe && !wiz.probe.ports.find((x) => x.port === port)?.open;
      if (wiz.kind === 'edgetak') {
        return `<p>EdgeTAK connects to port ${esc(Number(wiz.fedPort) || 9001)} with its certificate. The other EdgeTAK must let servers connect (Federation → This server), and it turns this server away until its admin approves it.</p>
          <p>After you connect, this server appears there under <strong>Waiting for approval</strong>. Its admin should check that the fingerprint matches this server's certificate:</p>
          <div class="mono fp">${esc(fpPairs(ident.cert_fingerprint))}</div>`;
      }
      if (wiz.kind === 'ots') {
        return `<p>OpenTAKServer's federation plugin must trust EdgeTAK's CA. EdgeTAK can set that up with an OpenTAKServer admin login (it is not saved):</p>
          ${takLoginHTML('Make OpenTAKServer trust EdgeTAK', `<label>Deliver to its groups <input data-w="takGroups" value="${esc(wiz.takGroups)}" placeholder="e.g. __ANON__"></label>`)}
          <p class="muted">Or by hand: <a href="api/ca.pem">download EdgeTAK's CA</a> and add it in the federation plugin's settings.</p>`;
      }
      const cp = Number(wiz.fedPort) || 9001, tp = Number(wiz.fedPort) || 9002;
      const auth = wizRadio('auth', 'certificate', `Certificate (port ${cp})`, 'The standard way: the TAK Server trusts EdgeTAK\'s CA.', wiz.auth === 'certificate', closed(cp) ? `Port ${cp} did not answer.` : '')
        + wizRadio('auth', 'token', `Federation token (port ${tp})`, 'TAK Server 5.6 and later.', wiz.auth === 'token', closed(tp) ? `Port ${tp} did not answer.` : '');
      if (wiz.auth === 'token') {
        return `${auth}<label>Federation token <textarea data-w="token" rows="2" placeholder="paste a token, or get one below">${esc(wiz.token)}</textarea></label>
          <details open><summary>Get a token with a TAK Server admin login</summary>
            <p class="muted">EdgeTAK signs in to the TAK Server's web port once for this; the login is not saved.</p>
            ${takLoginHTML('Get a token', `<label class="inline-label">Valid for <input type="number" class="days-input" data-w="takDays" min="0" value="${esc(wiz.takDays)}"> days <span class="muted">(0 = no expiry)</span></label>`)}
          </details>`;
      }
      return `${auth}<p>The TAK Server must trust EdgeTAK's CA, and give EdgeTAK the groups its devices are in (otherwise it shares nothing). EdgeTAK can do both with a TAK Server admin login (it is not saved):</p>
        ${takLoginHTML('Make the TAK Server trust EdgeTAK', `<label>TAK Server groups for EdgeTAK <input data-w="takGroups" value="${esc(wiz.takGroups)}" placeholder="groups your TAK users are in, e.g. __ANON__"></label>`)}
        <p class="muted">Or by hand: <a href="api/ca.pem">download EdgeTAK's CA</a>, add it in the TAK Server's Federation Manager under Federated Certificate Authorities, and after EdgeTAK first connects, give the new federate groups.</p>`;
    }
    case 'listen': {
      const l = fed.listener;
      const host = fed.public_host || location.hostname;
      return `<p>The other server connects to EdgeTAK's federation port.</p>
        <div class="inline-form">
          <label class="check"><input type="checkbox" id="fedwiz-listen"${l.enabled ? ' checked' : ''}> Let other servers connect on port</label>
          <input type="number" id="fedwiz-listen-port" min="1" max="65535" class="days-input" value="${esc(l.port || 9001)}" aria-label="Port">
          <button type="button" class="small" id="fedwiz-listen-save">Save</button>
          ${!l.enabled ? '<span class="pill">off</span>' : l.running ? `<span class="pill ok">listening on ${l.port}</span>` : `<span class="pill bad">not running: ${esc(l.error || 'starting')}</span>`}
        </div>
        <p class="muted">Open the port in the firewall too (installer option <code>--federation</code>).</p>
        <p>Give the other server's admin:</p>
        <dl class="kv">
          <dt>Address</dt><dd data-no-i18n>${esc(host)}</dd>
          <dt>Port</dt><dd data-no-i18n>${esc(l.port || 9001)}</dd>
          <dt>CA certificate</dt><dd><a href="api/ca.pem">Download EdgeTAK CA (PEM)</a></dd>
          <dt>CA fingerprint</dt><dd class="mono fp">${esc(fpPairs(ident.ca_fingerprint))}</dd>
        </dl>
        <p class="muted">A TAK Server adds EdgeTAK's CA under Federated Certificate Authorities, then an outgoing connection to this address and port.</p>`;
    }
    case 'wait': {
      const list = fed.pending.map((p) => `<label class="check wiz-choice"><input type="radio" name="pick" value="${esc(p.fingerprint)}"${wiz.pick === p.fingerprint ? ' checked' : ''}>
          <span><strong data-no-i18n>${esc(p.common_name || '?')}</strong> <span class="muted" data-no-i18n>${esc(p.remote)}</span> <span class="muted">${esc(ago(p.last_seen))}</span>
          <br><span class="mono fp">${esc(fpPairs(p.fingerprint))}</span></span></label>`).join('');
      return `<p>${list ? 'These servers tried to connect. Choose the one you expect, after checking its fingerprint with its admin:' : 'Waiting for the server to try to connect… Start the connection on the other server now.'}</p>
        ${list}
        <details${wiz.fingerprint ? ' open' : ''}><summary>Enter its certificate fingerprint instead</summary>
          <label>SHA-256 fingerprint <input data-w="fingerprint" class="mono" value="${esc(wiz.fingerprint)}" placeholder="AB:CD:…"></label>
        </details>`;
    }
    case 'share':
      return `<label>Name <input data-w="name" maxlength="100" value="${esc(wiz.name)}"></label>
        <fieldset class="fed-section"><legend>What EdgeTAK sends</legend>
          ${wizRadio('sendMode', 'all', 'Everything EdgeTAK\'s devices send', '', wiz.sendMode === 'all')}
          ${wizRadio('sendMode', 'groups', 'Only what is sent to these groups', '', wiz.sendMode === 'groups')}
          <div id="fedwiz-out" class="group-picker"${wiz.sendMode === 'groups' ? '' : ' hidden'}></div>
        </fieldset>
        <fieldset class="fed-section"><legend>What it receives</legend>
          <div class="muted picker-label">Deliver what the other server sends to these groups (none selected = every device)</div>
          <div id="fedwiz-in" class="group-picker"></div>
          <label class="check"><input type="checkbox" data-w="mapRemote"${wiz.mapRemote ? ' checked' : ''}> Also deliver to EdgeTAK groups named like the other server's groups</label>
          <label class="check"><input type="checkbox" data-w="packages"${wiz.packages ? ' checked' : ''}> Share data packages both ways</label>
        </fieldset>`;
    case 'done':
      return '<div id="fedwiz-status"></div>';
  }
  return '';
}

function renderWiz() {
  const steps = wizSteps();
  $('#fedwiz-steps').innerHTML = steps.map((s, i) => `<li class="${i === wiz.step ? 'current' : i < wiz.step ? 'done' : ''}">${esc(WIZ_TITLES[s])}</li>`).join('');
  $('#fedwiz-body').innerHTML = wizBody();
  const step = wizStep();
  if (step === 'share') {
    renderChips('#fedwiz-out', wiz.outGroups);
    renderChips('#fedwiz-in', wiz.inGroups);
  }
  $('#fedwiz-back').hidden = wiz.step === 0 || step === 'done';
  $('#fedwiz-cancel').hidden = step === 'done';
  $('#fedwiz-next').textContent = step === 'share' ? 'Connect' : step === 'done' ? 'Close' : 'Next';
  $('#fedwiz-error').textContent = '';
  clearInterval(wizTimer);
  wizTimer = null;
  if (step === 'wait') wizTimer = setInterval(wizPoll, 3000);
  if (step === 'done') {
    renderWizStatus();
    wizTimer = setInterval(wizPoll, 2000);
  }
}

async function wizPoll() {
  if (!$('#fedwiz-dialog').open) {
    clearInterval(wizTimer);
    return;
  }
  try {
    fed = await api('GET', 'api/federation');
  } catch {
    return;
  }
  if (wizStep() === 'wait') {
    if (document.activeElement?.dataset?.w !== 'fingerprint') $('#fedwiz-body').innerHTML = wizBody();
  } else if (wizStep() === 'done') {
    renderWizStatus();
  }
  if (currentTab === 'federation') loadFederation();
}

function renderWizStatus() {
  const f = fed.federates.find((x) => x.id === wiz.saved);
  if (!f) {
    $('#fedwiz-status').innerHTML = '';
    return;
  }
  const st = f.status || { state: 'starting' };
  // Turned away until the other EdgeTAK approves: expected, not an error.
  const awaiting = wiz.kind === 'edgetak' && st.state !== 'connected' && /not been approved/.test(st.last_error || '');
  const s = awaiting ? FED_MAP_STATES.pending : FED_MAP_STATES[st.state] || FED_MAP_STATES.starting;
  let hint;
  if (st.state === 'connected') {
    hint = st.in || f.direction === 'inbound' ? 'Connected. What is shared now flows between the servers.'
      : 'Connected. If nothing comes back once the other server\'s devices are online, it hasn\'t given EdgeTAK their group yet.';
  } else if (wiz.kind === 'edgetak') {
    hint = 'Waiting for the other EdgeTAK\'s admin to approve this server (Federation → Waiting for approval).';
  } else if (wiz.kind === 'inbound') {
    hint = 'Approved. It connects the next time it tries; that can take a minute.';
  } else if (st.last_error) {
    hint = 'EdgeTAK keeps trying. Check that the other server trusts EdgeTAK\'s CA and that its federation port is open.';
  } else {
    hint = 'Connecting…';
  }
  $('#fedwiz-status').innerHTML = `<p><strong data-no-i18n>${esc(f.name)}</strong> <span class="pill ${s.cls === 'ok' ? 'ok' : s.cls === 'bad' ? 'bad' : ''}"><span aria-hidden="true">${s.icon}</span> <span>${esc(s.label)}</span></span></p>
    ${st.last_error && !awaiting ? `<div class="issue critical"><span class="status-icon critical" aria-hidden="true">✖</span> <span>${esc(st.last_error)}</span></div>` : ''}
    ${st.warning ? `<div class="issue warning"><span class="status-icon warning" aria-hidden="true">▲</span> <span>${esc(st.warning)}</span></div>` : ''}
    <p>${esc(hint)}</p>
    <p class="muted">You can close this: the connection keeps going, and the Federation page shows how it is doing.</p>`;
}

// The wizard's fields write themselves into wiz: data-w inputs by that
// name, radio buttons by theirs.
$('#fedwiz-body').addEventListener('input', (e) => {
  const k = e.target.dataset.w;
  if (k) wiz[k] = e.target.type === 'checkbox' ? e.target.checked : e.target.value;
});
$('#fedwiz-body').addEventListener('change', (e) => {
  if (e.target.type !== 'radio') return;
  const k = e.target.name;
  wiz[k] = e.target.value;
  if (k === 'kind') wiz.webPort = wiz.kind === 'ots' ? 443 : 8446;
  if (k === 'auth' || k === 'sendMode' || k === 'kind') {
    if (k === 'sendMode') wiz.inGroups = checkedIn('#fedwiz-in');
    wiz.outGroups = k === 'sendMode' ? checkedIn('#fedwiz-out') : wiz.outGroups;
    renderWiz();
  }
});

function wizCA() {
  if (wiz.manualCA.trim()) return wiz.manualCA.trim();
  return fedCAs().map((c) => c.pem).join('');
}

// loginCA is what the admin login trusts: every CA found, the web port's too.
function loginCA() {
  return [wiz.manualCA.trim(), wiz.probe?.ca?.ca_pem || ''].filter(Boolean).join('\n');
}

$('#fedwiz-body').addEventListener('click', guard(async (e) => {
  const id = e.target.id;
  if (id === 'fedwiz-probe') {
    if (!wiz.address.trim()) throw new Error('Enter the server\'s address');
    const state = $('#fedwiz-probe-state');
    state.textContent = 'Checking…';
    e.target.disabled = true;
    try {
      const extra = [Number(wiz.fedPort) || 0, wiz.kind === 'ots' ? 443 : 0].filter(Boolean);
      wiz.probe = await api('POST', 'api/federation/probe', { address: wiz.address.trim(), ports: extra });
      wiz.confirmed = false;
      $('#fedwiz-probe-result').innerHTML = probeHTML();
    } finally {
      e.target.disabled = false;
      state.textContent = '';
    }
  } else if (id === 'fedwiz-tak') {
    const login = { address: wiz.address.trim(), port: Number(wiz.webPort) || 8446, ca_pem: loginCA(), username: wiz.takUser, password: $('#fedwiz-password').value };
    const state = (...t) => {
      wiz.takState = t.filter(Boolean);
      $('#fedwiz-tak-state').innerHTML = takStateHTML();
    };
    state('Signing in…');
    try {
      if (wiz.kind === 'tak' && wiz.auth === 'token') {
        const r = await api('POST', 'api/federation/tak/token', { ...login, name: fed.identity.server_name, days: Number(wiz.takDays) || 0 });
        wiz.token = r.token;
        wiz.tokenExp = r.expiration;
        $('#fedwiz-body [data-w=token]').value = r.token;
        state(r.expiration > 0 ? `Token received, valid until ${new Date(r.expiration).toLocaleDateString()}.` : 'Token received.');
      } else {
        const groups = wiz.takGroups.split(',').map((g) => g.trim()).filter(Boolean);
        const r = await api('POST', 'api/federation/tak/trust', { ...login, groups });
        if (r.server === 'OpenTAKServer') {
          state(r.uploaded ? 'OpenTAKServer\'s federation plugin now accepts EdgeTAK.' : 'OpenTAKServer\'s federation plugin already had EdgeTAK.',
            r.listener_off && `Its federation listener is off: turn it on in the plugin's settings (port ${r.listener_port || 9001}).`);
        } else {
          state(r.uploaded ? 'The TAK Server now trusts EdgeTAK\'s CA.' : 'The TAK Server already trusted EdgeTAK\'s CA.',
            r.groups?.length ? `EdgeTAK's groups there: ${r.groups.join(', ')}` : 'It gave EdgeTAK no groups: nothing is shared until it has one.');
        }
      }
      $('#fedwiz-password').value = '';
    } catch (ex) {
      state(ex.message);
    }
  } else if (id === 'fedwiz-listen-save') {
    fed = await api('PUT', 'api/federation/listener', { enabled: $('#fedwiz-listen').checked, port: Number($('#fedwiz-listen-port').value) || 9001 });
    renderWiz();
    loadFederation();
  }
}));

// wizCheck says what's missing before the next step, or ''.
function wizCheck() {
  switch (wizStep()) {
    case 'kind':
      return wiz.kind ? '' : 'Choose what you are connecting to';
    case 'address':
      if (!wiz.address.trim()) return 'Enter the server\'s address';
      if (wiz.manualCA.trim()) return wiz.manualCA.includes('BEGIN CERTIFICATE') ? '' : 'The CA certificate must be PEM (-----BEGIN CERTIFICATE-----)';
      if (!wiz.probe) return 'Check the server first, or paste its CA certificate';
      if (!fedCAs().length) return 'EdgeTAK couldn\'t get its CA certificate: paste it instead';
      return wiz.confirmed ? '' : 'Confirm that you compared the fingerprints';
    case 'access':
      return wiz.kind === 'tak' && wiz.auth === 'token' && !wiz.token.trim() ? 'Paste a federation token, or get one with an admin login' : '';
    case 'listen':
      return fed.listener.enabled && fed.listener.running ? '' : 'Let other servers connect first';
    case 'wait':
      if (wiz.pick) return '';
      if (!wiz.fingerprint.trim()) return 'Choose the server, or enter its fingerprint';
      return cleanFP(wiz.fingerprint).length === 64 ? '' : 'The fingerprint must be 64 hex digits (SHA-256)';
    case 'share':
      if (!wiz.name.trim()) return 'Give it a name';
      return wiz.sendMode === 'groups' && !wiz.outGroups.length ? 'Choose the groups to share, or share everything' : '';
  }
  return '';
}

// wizDefaults fills in a step's choices from what came before.
function wizDefaults() {
  const step = wizStep();
  if (step === 'access' && wiz.kind === 'tak' && wiz.probe) {
    const open = (port) => wiz.probe.ports.find((x) => x.port === port)?.open;
    if (!wiz.fedPort && !open(9001) && open(9002)) wiz.auth = 'token';
  }
  if (step === 'share' && !wiz.name) {
    const pending = fed.pending.find((p) => p.fingerprint === wiz.pick);
    wiz.name = wiz.kind === 'inbound' ? pending?.common_name || 'Federate' : wiz.probe?.ca?.server_names?.[0] || wiz.address.trim();
  }
}

async function wizSave() {
  const outbound = wiz.kind !== 'inbound';
  const body = {
    name: wiz.name.trim(), direction: outbound ? 'outbound' : 'inbound', enabled: true,
    send_mode: wiz.sendMode, outbound_groups: wiz.outGroups, inbound_groups: wiz.inGroups,
    map_remote_groups: wiz.mapRemote, no_packages: !wiz.packages,
  };
  if (outbound) {
    const token = wiz.kind === 'tak' && wiz.auth === 'token';
    Object.assign(body, {
      address: wiz.address.trim(), auth_mode: token ? 'token' : 'certificate', port: Number(wiz.fedPort) || (token ? 9002 : 9001), ca_pem: wizCA(),
      tls_server_name: wiz.probe?.ca?.suggested_tls_server_name || '', token: token ? wiz.token.trim() : '', token_expiration: Number(wiz.tokenExp) || 0, use_tls: true,
    });
  } else {
    body.fingerprint = wiz.pick || cleanFP(wiz.fingerprint);
  }
  const before = new Set(fed.federates.map((f) => f.id));
  fed = wiz.pick && fed.pending.some((p) => p.fingerprint === wiz.pick)
    ? await api('POST', `api/federation/pending/${encodeURIComponent(wiz.pick)}/approve`, body)
    : await api('POST', 'api/federation/federates', body);
  wiz.saved = fed.federates.find((f) => !before.has(f.id))?.id || null;
  toast('Federate saved');
  loadFederation();
}

$('#fedwiz-next').addEventListener('click', guard(async () => {
  const step = wizStep();
  if (step === 'done') {
    $('#fedwiz-dialog').close();
    return;
  }
  if (step === 'share') {
    wiz.outGroups = checkedIn('#fedwiz-out');
    wiz.inGroups = checkedIn('#fedwiz-in');
  }
  const why = wizCheck();
  if (why) {
    $('#fedwiz-error').textContent = why;
    return;
  }
  if (step === 'share') {
    try {
      await wizSave();
    } catch (ex) {
      $('#fedwiz-error').textContent = ex.message;
      return;
    }
  }
  wiz.step++;
  wizDefaults();
  renderWiz();
}));
$('#fedwiz-back').addEventListener('click', () => {
  if (wizStep() === 'share') {
    wiz.outGroups = checkedIn('#fedwiz-out');
    wiz.inGroups = checkedIn('#fedwiz-in');
  }
  wiz.step = Math.max(0, wiz.step - 1);
  renderWiz();
});
$('#fedwiz-dialog').addEventListener('close', () => {
  clearInterval(wizTimer);
  wizTimer = null;
});

// ---------- emergency alerts ----------
//
// Checked every few seconds on every tab: a red banner, an alarm until an
// admin acknowledges the alert, a desktop notification, and a marker on the
// map.

let emergencies = [];
let emergencyUIDs = new Set();
const notifiedEmergencies = new Set();
let emergencyLayer = null;
let audioCtx = null;
let alarmTimer = null;
const baseTitle = document.title;

function ensureAudio() {
  try { audioCtx ||= new (window.AudioContext || window.webkitAudioContext)(); } catch { return; }
  if (audioCtx.state === 'suspended') audioCtx.resume().catch(() => {});
}
// Browsers only allow sound after the page has been clicked once.
document.addEventListener('pointerdown', () => { if (audioCtx?.state === 'suspended') audioCtx.resume().then(renderEmergencies).catch(() => {}); });

function beep() {
  if (!audioCtx || audioCtx.state !== 'running') return;
  const t = audioCtx.currentTime;
  for (const [freq, at] of [[988, 0], [740, 0.28]]) {
    const osc = audioCtx.createOscillator(), gain = audioCtx.createGain();
    osc.type = 'square';
    osc.frequency.value = freq;
    gain.gain.setValueAtTime(0.0001, t + at);
    gain.gain.exponentialRampToValueAtTime(0.2, t + at + 0.02);
    gain.gain.exponentialRampToValueAtTime(0.0001, t + at + 0.26);
    osc.connect(gain).connect(audioCtx.destination);
    osc.start(t + at);
    osc.stop(t + at + 0.27);
  }
}

// setAlarm sounds the alarm: "urgent" (emergencies) every 1.4 s, "gentle"
// (lost contact) every 8 s, or nothing.
let alarmMode = '';
function setAlarm(mode) {
  if (!mode || !prefs.get('alerts.sound', true)) mode = '';
  if (mode === alarmMode) return;
  clearInterval(alarmTimer);
  alarmTimer = null;
  alarmMode = mode;
  if (!mode) return;
  ensureAudio();
  beep();
  alarmTimer = setInterval(beep, mode === 'urgent' ? 1400 : 8000);
}

const isLost = (e) => e.kind === 'lost';
const isFence = (e) => e.kind === 'geofence';
const isNotice = (e) => isLost(e) || isFence(e); // amber, gentle alarm
const noticeIcon = (e) => (isFence(e) ? '🚧' : isLost(e) ? '📡' : '🚨');

const minutesAgo = (iso) => Math.max(0, Math.round((Date.now() - new Date(iso)) / 60000));

async function pollEmergencies() {
  const r = await api('GET', 'api/emergencies?active=1');
  emergencies = r.active;
  emergencyUIDs = new Set(emergencies.map((e) => e.device_uid));
  for (const e of emergencies) {
    if (e.acked || notifiedEmergencies.has(e.id)) continue;
    notifiedEmergencies.add(e.id);
    if (window.Notification?.permission === 'granted') {
      try {
        const n = new Notification(isNotice(e) ? `${e.type.toUpperCase()}: ${e.callsign}` : `EMERGENCY: ${e.type}`, { body: `${e.callsign}${e.username ? ` (${e.username})` : ''} at ${new Date(e.started).toLocaleTimeString()}`, tag: e.id, requireInteraction: true });
        n.onclick = () => { window.focus(); n.close(); };
      } catch { /* notifications unavailable */ }
    }
  }
  renderEmergencies();
}

function renderEmergencies() {
  const banner = $('#emergency-banner');
  const unacked = emergencies.filter((e) => !e.acked);
  const urgent = unacked.some((e) => !isNotice(e));
  banner.hidden = !emergencies.length;
  document.title = urgent ? `🚨 EMERGENCY · ${baseTitle}`
    : unacked.length ? `${noticeIcon(unacked[0])} ${isFence(unacked[0]) ? 'GEOFENCE' : 'LOST CONTACT'} · ${baseTitle}` : baseTitle;
  setAlarm(urgent ? 'urgent' : unacked.length ? 'gentle' : '');
  const muted = unacked.length && prefs.get('alerts.sound', true) && audioCtx?.state !== 'running';
  banner.classList.toggle('acked', !unacked.length);
  banner.classList.toggle('lost-only', emergencies.every(isNotice));
  banner.innerHTML = emergencies.map((e) => {
    const pos = e.lat || e.lon ? `${e.lat.toFixed(5)}, ${e.lon.toFixed(5)}` : 'no position';
    const since = isFence(e) ? 'at' : isLost(e) ? (e.type === 'No position' ? 'no position since' : 'last heard') : 'since';
    return `<div class="emergency-item${e.acked ? ' acked' : ''}${isNotice(e) ? ' lost' : ''}">
      <span class="em-icon" aria-hidden="true">${noticeIcon(e)}</span>
      <div class="em-text">
        <strong>${esc(e.type.toUpperCase())} · ${esc(e.callsign)}</strong>
        <span>${e.username ? esc(e.username) + ' · ' : ''}${since} ${esc(new Date(e.started).toLocaleTimeString())} (${minutesAgo(e.started)} min) · ${isLost(e) ? 'last position ' : ''}${esc(pos)}${e.acked ? ` · acknowledged by ${esc(e.acked_by)}` : ''}</span>
      </div>
      <div class="em-actions">
        ${e.lat || e.lon ? `<button type="button" class="small" data-em="map" data-id="${esc(e.id)}">Show on map</button>` : ''}
        ${e.acked ? '' : `<button type="button" class="small primary" data-em="ack" data-id="${esc(e.id)}">Acknowledge</button>`}
        <button type="button" class="small" data-em="dismiss" data-id="${esc(e.id)}" title="Close an alert the device can no longer cancel">Dismiss</button>
      </div>
    </div>`;
  }).join('') + (muted ? '<div class="em-sound">🔇 Click anywhere on the page to hear the alarm.</div>' : '');
  if (currentTab === 'settings') renderLostList();
  renderEmergencyMarkers();
}

function renderEmergencyMarkers() {
  if (!map) return;
  if (!emergencyLayer) emergencyLayer = L.layerGroup().addTo(map);
  emergencyLayer.clearLayers();
  for (const e of emergencies) {
    if (!e.lat && !e.lon) continue;
    const icon = L.divIcon({ className: `emergency-icon${isNotice(e) ? ' lost' : ''}`, html: '<span class="em-pulse"></span><span class="em-dot"></span>', iconSize: [28, 28], iconAnchor: [14, 14] });
    L.marker([e.lat, e.lon], { icon, zIndexOffset: 2000 })
      .bindTooltip(`${noticeIcon(e)} ${esc(e.callsign)} · ${esc(e.type)}`, { permanent: true, direction: 'right', className: `em-tooltip${isNotice(e) ? ' lost' : ''}` })
      .addTo(emergencyLayer);
  }
}

function showEmergencyOnMap(e) {
  initMap();
  if (!map) return;
  setMapVisible(true, false);
  map.invalidateSize();
  fittedOnce = true;
  renderEmergencyMarkers();
  map.setView([e.lat, e.lon], Math.max(map.getZoom(), 15));
}

$('#emergency-banner').addEventListener('click', guard(async (ev) => {
  const b = ev.target.closest('[data-em]');
  if (!b) return;
  const e = emergencies.find((x) => x.id === b.dataset.id);
  if (!e) return;
  switch (b.dataset.em) {
    case 'map':
      return showEmergencyOnMap(e);
    case 'ack':
      await api('POST', `api/emergencies/${encodeURIComponent(e.id)}/ack`);
      break;
    case 'dismiss':
      if (!confirm(isFence(e) ? `Dismiss the alert "${e.type}" for ${e.callsign}? It also ends by itself when the device crosses back.`
        : isLost(e) ? `Dismiss the ${e.type.toLowerCase()} alert for ${e.callsign}? It won't alert again until the device is back in contact.`
        : `Dismiss the ${e.type} from ${e.callsign}? Do this only when the device can't cancel it itself (for example it is off). The device's own alert is not changed.`)) return;
      await api('POST', `api/emergencies/${encodeURIComponent(e.id)}/dismiss`);
      toast('Alert dismissed');
      break;
  }
  await pollEmergencies();
  if (currentTab === 'settings') loadEmergencyCard();
}));

// The Settings tab: this browser's alarm options and the alert log.
async function loadEmergencyCard() {
  const r = await api('GET', 'api/emergencies');
  $('#emergency-state').innerHTML = r.active.length ? `<span class="pill bad">${plural(r.active.length, 'active alert')}</span>` : '<span class="pill ok">no active alerts</span>';
  $('#alarm-sound').checked = prefs.get('alerts.sound', true);
  const N = window.Notification;
  $('#alarm-notify').hidden = !N || N.permission !== 'default';
  $('#alarm-notify-state').textContent = !N ? 'Desktop notifications are not available in this browser.'
    : N.permission === 'granted' ? 'Desktop notifications are on.'
    : N.permission === 'denied' ? 'Desktop notifications are blocked in this browser\'s site settings.' : '';
  $('#emergency-log tbody').innerHTML = r.log.map((e) => `<tr>
      <td>${esc(date(e.started))}</td>
      <td>${e.ended ? '' : '<span class="pill bad">active</span> '}${esc(e.type)}</td>
      <td><strong>${esc(e.callsign)}</strong>${e.username ? `<div class="muted">${esc(e.username)}</div>` : ''}</td>
      <td class="mono">${e.lat || e.lon ? `${e.lat.toFixed(5)}, ${e.lon.toFixed(5)}` : '—'}</td>
      <td>${e.acked ? `${esc(new Date(e.acked).toLocaleTimeString())} <span class="muted">by ${esc(e.acked_by)}</span>` : '—'}</td>
      <td>${e.ended ? `${esc(new Date(e.ended).toLocaleTimeString())} <span class="muted">${e.ended_by === 'device' ? (isFence(e) ? 'crossed back' : isLost(e) ? 'back in contact' : 'cancelled on the device') : 'dismissed by ' + esc(e.ended_by)}</span>` : '—'}</td>
    </tr>`).join('') || emptyRow(6, 'No emergency alerts yet');
}

$('#alarm-sound').addEventListener('change', (e) => {
  prefs.set('alerts.sound', e.target.checked);
  renderEmergencies();
});
$('#alarm-test').addEventListener('click', () => {
  ensureAudio();
  setTimeout(beep, 50);
  setTimeout(beep, 1450);
});
$('#alarm-notify').addEventListener('click', guard(async () => {
  const p = await Notification.requestPermission();
  if (p === 'granted') new Notification('EdgeTAK', { body: 'Emergency alerts will show here.' });
  loadEmergencyCard();
}));

// ---------- geofences ----------
//
// Areas drawn on the map. Drawing: an area is clicked corner by corner and
// finished with Finish (or a double-click); a circle is a click on its
// center and one on its edge.

function fenceLayerOf(g) {
  const style = { color: g.color, weight: 2, fillOpacity: 0.12, dashArray: g.off ? '6 6' : null };
  const l = g.shape === 'circle' ? L.circle(g.center, { ...style, radius: g.radius }) : L.polygon(g.points, style);
  return l.bindTooltip(`🚧 ${esc(g.name)}`, { sticky: true });
}

// fitShape zooms to a shape (a circle can only be measured on the map).
function fitShape(l) {
  l.addTo(map);
  const b = l.getBounds();
  l.remove();
  map.fitBounds(b, { padding: [30, 30] });
}

function drawFences() {
  if (!fenceLayer) return;
  fenceLayer.clearLayers();
  for (const g of geofences) fenceLayerOf(g).addTo(fenceLayer);
}

function renderGeofences(list) {
  geofences = list;
  drawFences();
  const trig = { enter: 'entering', exit: 'leaving', both: 'entering or leaving' };
  $('#fence-list tbody').innerHTML = list.map((g) => `<tr>
    <td><span class="fence-swatch" style="background:${esc(g.color)}"></span> <strong>${esc(g.name)}</strong>${g.off ? ' <span class="pill">alerts off</span>' : ''}</td>
    <td>${g.shape === 'circle' ? `circle, ${g.radius >= 1000 ? (g.radius / 1000).toFixed(1) + ' km' : Math.round(g.radius) + ' m'}` : `area, ${g.points.length} corners`}</td>
    <td>${esc(trig[g.trigger])}</td>
    <td>${g.groups.length ? groupPills(g.groups) : '<span class="muted">every device</span>'}</td>
    <td>${g.inside}</td>
    <td>${g.devices ? 'yes' : 'no'}</td>
    <td class="actions"><button class="small" data-fence-show="${esc(g.id)}">Show</button>
      <button class="small" data-fence-edit="${esc(g.id)}">Edit</button>
      <button class="small danger" data-fence-del="${esc(g.id)}">Delete</button></td></tr>`).join('')
    || emptyRow(7, 'No geofences yet: draw one on the map');
}

async function loadGeofences() {
  if (!allGroups.length) allGroups = await api('GET', 'api/groups');
  renderGeofences(await api('GET', 'api/geofences'));
}

let drawing = null; // { shape, points, center, preview, hint }

function stopDrawing() {
  if (!drawing) return;
  map.off('click', drawing.onClick).off('mousemove', drawing.onMove).off('dblclick', drawing.onDbl);
  map.doubleClickZoom.enable();
  drawing.preview?.remove();
  drawing.hint.remove();
  $('#map').classList.remove('drawing');
  drawing = null;
}

function startDrawing(shape, done = openFenceDialog) {
  setMapVisible(true);
  if (!map) return;
  stopDrawing();
  if (done === openFenceDialog) fenceLayer.addTo(map);
  else drawingLayer.addTo(map);
  const hint = L.control({ position: 'topleft' });
  hint.onAdd = () => {
    const d = L.DomUtil.create('div', 'draw-hint');
    const cancel = '<button type="button" class="small" data-draw="cancel">Cancel</button>';
    const finishUndo = '<button type="button" class="small primary" data-draw="finish">Finish</button> <button type="button" class="small" data-draw="undo">Undo</button> ';
    d.innerHTML = shape === 'circle' ? `<span>Click the center, then the edge of the circle.</span> ${cancel}`
      : shape === 'marker' ? `<span>Click where the marker goes.</span> ${cancel}`
      : shape === 'route' ? `<span>Click the route's points in order.</span> ${finishUndo}${cancel}`
      : `<span>Click the corners of the area.</span> ${finishUndo}${cancel}`;
    L.DomEvent.disableClickPropagation(d);
    d.addEventListener('click', (ev) => {
      const act = ev.target.dataset.draw;
      if (act === 'cancel') stopDrawing();
      if (act === 'undo') { drawing.points.pop(); redraw(); }
      if (act === 'finish') finish();
    });
    return d;
  };
  hint.addTo(map);
  map.doubleClickZoom.disable();
  $('#map').classList.add('drawing');
  const style = { color: '#F29900', weight: 2, dashArray: '4 4', fillOpacity: 0.1 };
  const redraw = (cursor) => {
    drawing.preview?.remove();
    if (shape === 'circle') {
      if (drawing.center && cursor) drawing.preview = L.circle(drawing.center, { ...style, radius: map.distance(drawing.center, cursor) }).addTo(map);
      return;
    }
    if (shape === 'marker') return;
    const pts = cursor ? [...drawing.points, cursor] : drawing.points;
    if (pts.length) drawing.preview = (pts.length > 2 && shape !== 'route' ? L.polygon(pts, style) : L.polyline(pts, style)).addTo(map);
  };
  const finish = (edge) => {
    if (shape === 'circle') {
      const radius = map.distance(drawing.center, edge);
      const center = [drawing.center.lat, drawing.center.lng];
      stopDrawing();
      done({ shape: 'circle', center, radius });
      return;
    }
    if (shape === 'marker') {
      stopDrawing();
      done({ shape: 'marker', center: [edge.lat, edge.lng] });
      return;
    }
    const least = shape === 'route' ? 2 : 3;
    if (drawing.points.length < least) { toast(shape === 'route' ? 'A route needs at least 2 points' : 'An area needs at least 3 corners', true); return; }
    const points = drawing.points.map((p) => [p.lat, p.lng]);
    stopDrawing();
    done({ shape, points });
  };
  drawing = {
    shape, points: [], center: null, preview: null, hint,
    onClick: (ev) => {
      if (shape === 'marker') { finish(ev.latlng); return; }
      if (shape === 'circle') {
        if (!drawing.center) drawing.center = ev.latlng;
        else finish(ev.latlng);
        return;
      }
      drawing.points.push(ev.latlng);
      redraw();
    },
    onMove: (ev) => redraw(ev.latlng),
    onDbl: () => { if (shape !== 'circle') finish(); },
  };
  map.on('click', drawing.onClick).on('mousemove', drawing.onMove).on('dblclick', drawing.onDbl);
}

let editingFence = null;

function openFenceDialog(g) {
  editingFence = g;
  const f = $('#fence-form');
  $('#fence-dialog-title').textContent = g.id ? `Edit ${g.name}` : 'New geofence';
  f.name.value = g.name || '';
  f.trigger.value = g.trigger || 'exit';
  f.color.value = g.color || '#F29900';
  f.devices.checked = g.id ? g.devices : true;
  f.alerts.checked = !g.off;
  renderChips('#fence-groups', g.groups || []);
  $('#fence-error').textContent = '';
  $('#fence-dialog').showModal();
}

$('#fence-form').addEventListener('submit', async (e) => {
  if (e.submitter?.value !== 'save') return;
  e.preventDefault();
  const f = e.target, g = editingFence;
  const body = { ...g, name: f.name.value, trigger: f.trigger.value, color: f.color.value, devices: f.devices.checked, off: !f.alerts.checked, groups: checkedIn('#fence-groups') };
  try {
    renderGeofences(await api(g.id ? 'PUT' : 'POST', g.id ? `api/geofences/${encodeURIComponent(g.id)}` : 'api/geofences', body));
    $('#fence-dialog').close();
    toast(g.id ? 'Geofence saved' : 'Geofence added');
  } catch (ex) {
    $('#fence-error').textContent = ex.message;
  }
});

$('#fence-draw-area').addEventListener('click', () => startDrawing('polygon'));
$('#fence-draw-circle').addEventListener('click', () => startDrawing('circle'));

$('#fence-list').addEventListener('click', guard(async (e) => {
  const { fenceShow, fenceEdit, fenceDel } = e.target.dataset;
  const g = geofences.find((x) => x.id === (fenceShow || fenceEdit || fenceDel));
  if (!g) return;
  if (fenceShow) {
    setMapVisible(true);
    if (!map) return;
    fenceLayer.addTo(map);
    fitShape(fenceLayerOf(g));
  }
  if (fenceEdit) openFenceDialog(g);
  if (fenceDel && confirm(`Delete the geofence ${g.name}? Its open alerts end, and it is removed from devices' maps.`)) {
    renderGeofences(await api('DELETE', `api/geofences/${encodeURIComponent(g.id)}`));
  }
}));

// ---------- drawings ----------
//
// Markers, routes, areas and circles drawn here and kept on devices' maps.

const MARKER_TYPES = { 'a-f-G': 'Friendly', 'a-h-G': 'Hostile', 'a-n-G': 'Neutral', 'a-u-G': 'Unknown', 'b-m-p-s-m': 'Spot (colored dot)' };

function drawingLayerOf(d) {
  const style = { color: d.color, weight: 3, fillOpacity: 0.12 };
  let l;
  if (d.kind === 'marker') {
    const detail = new DOMParser().parseFromString(`<detail><color argb="${parseInt(d.color.slice(1), 16) - 0x1000000}"/></detail>`, 'text/xml').documentElement;
    l = cotPointMarker(d.center, d.type, detail);
  } else if (d.kind === 'circle') l = L.circle(d.center, { ...style, radius: d.radius });
  else if (d.kind === 'route') l = L.polyline(d.points, { ...style, dashArray: '8 6' });
  else l = L.polygon(d.points, style);
  return l.bindTooltip(`${esc(d.name)}${d.remarks ? `<br><span class="muted">${esc(d.remarks)}</span>` : ''}`, { sticky: d.kind !== 'marker', direction: 'right' });
}

function drawDrawings() {
  if (!drawingLayer) return;
  // Military symbols need their library, loaded on first use.
  if (!window.ms && drawings.some((d) => d.kind === 'marker' && d.type.startsWith('a-'))) {
    loadMilsymbol().then(drawDrawings).catch(() => {});
  }
  drawingLayer.clearLayers();
  for (const d of drawings) drawingLayerOf(d).addTo(drawingLayer);
}

function renderDrawings(list) {
  drawings = list;
  drawDrawings();
  const kind = (d) => d.kind === 'marker' ? MARKER_TYPES[d.type] + ' marker' : d.kind === 'route' ? `route, ${d.points.length} points`
    : d.kind === 'circle' ? `circle, ${d.radius >= 1000 ? (d.radius / 1000).toFixed(1) + ' km' : Math.round(d.radius) + ' m'}` : `area, ${d.points.length} corners`;
  $('#drawing-list tbody').innerHTML = list.map((d) => `<tr>
    <td><span class="fence-swatch" style="background:${esc(d.color)}"></span> <strong>${esc(d.name)}</strong>${d.remarks ? `<div class="muted">${esc(d.remarks)}</div>` : ''}</td>
    <td>${esc(kind(d))}</td>
    <td>${d.groups.length ? groupPills(d.groups) : '<span class="muted">every device</span>'}</td>
    <td>${esc(date(d.updated))}<div class="muted">${esc(d.author)}</div></td>
    <td class="actions"><button class="small" data-draw-show="${esc(d.id)}">Show</button>
      <button class="small" data-draw-edit="${esc(d.id)}">Edit</button>
      <button class="small danger" data-draw-del="${esc(d.id)}">Delete</button></td></tr>`).join('')
    || emptyRow(5, 'Nothing drawn yet');
}

async function loadDrawings() {
  if (!allGroups.length) allGroups = await api('GET', 'api/groups');
  renderDrawings(await api('GET', 'api/drawings'));
}

let editingDrawing = null;

function openDrawingDialog(geom) {
  const d = geom.id ? geom : { kind: geom.shape === 'polygon' ? 'area' : geom.shape, points: geom.points, center: geom.center, radius: geom.radius };
  editingDrawing = d;
  const f = $('#drawing-form');
  $('#drawing-dialog-title').textContent = d.id ? `Edit ${d.name}` : `New ${d.kind}`;
  f.name.value = d.name || '';
  f.remarks.value = d.remarks || '';
  f.mtype.value = d.type || 'a-f-G';
  f.color.value = d.color || (d.kind === 'marker' ? '#FFD24C' : '#F29900');
  $('#drawing-type-row').hidden = d.kind !== 'marker';
  renderChips('#drawing-groups', d.groups || []);
  $('#drawing-error').textContent = '';
  $('#drawing-dialog').showModal();
}

$('#drawing-form').addEventListener('submit', async (e) => {
  if (e.submitter?.value !== 'save') return;
  e.preventDefault();
  const f = e.target, d = editingDrawing;
  const body = { ...d, name: f.name.value, remarks: f.remarks.value, color: f.color.value, groups: checkedIn('#drawing-groups'),
    type: d.kind === 'marker' ? f.mtype.value : '' };
  try {
    renderDrawings(await api(d.id ? 'PUT' : 'POST', d.id ? `api/drawings/${encodeURIComponent(d.id)}` : 'api/drawings', body));
    $('#drawing-dialog').close();
    toast(d.id ? 'Saved; devices get the change' : 'Sent to devices');
  } catch (ex) {
    $('#drawing-error').textContent = ex.message;
  }
});

for (const [btn, shape] of [['#draw-marker', 'marker'], ['#draw-route', 'route'], ['#draw-area', 'polygon'], ['#draw-circle', 'circle']]) {
  $(btn).addEventListener('click', () => startDrawing(shape, openDrawingDialog));
}

$('#drawing-list').addEventListener('click', guard(async (e) => {
  const { drawShow, drawEdit, drawDel } = e.target.dataset;
  const d = drawings.find((x) => x.id === (drawShow || drawEdit || drawDel));
  if (!d) return;
  if (drawShow) {
    setMapVisible(true);
    if (!map) return;
    drawingLayer.addTo(map);
    if (d.kind === 'marker') map.setView(d.center, Math.max(map.getZoom(), 15));
    else fitShape(drawingLayerOf(d));
  }
  if (drawEdit) openDrawingDialog(d);
  if (drawDel && confirm(`Delete ${d.name}? It is removed from devices' maps too.`)) {
    renderDrawings(await api('DELETE', `api/drawings/${encodeURIComponent(d.id)}`));
  }
}));

// ---------- overlays ----------

let overlays = [];

function renderOverlays(list) {
  overlays = list;
  // A replaced overlay's old version comes off the console map.
  overlaysByHash = Object.fromEntries(list.map((o) => [o.hash, { name: `${o.name}.zip`, label: `Overlay: ${o.name}` }]));
  for (const [hash, p] of packageLayers) {
    if (p.name.startsWith('Overlay: ') && !list.some((o) => o.hash === hash)) forgetPackage(hash);
  }
  const fmt = { kml: 'KML', kmz: 'KMZ', geojson: 'GeoJSON (sent as KML)' };
  $('#overlay-table tbody').innerHTML = list.map((o) => `<tr${o.paused ? ' class="dim"' : ''}>
    <td><div><strong>${esc(o.name)}</strong>${o.paused ? ' <span class="pill warn">not sent</span>' : ''}
      <div class="muted">${esc(fmt[o.format] || o.format)} · ${plural(o.items, 'item')} · ${bytes(o.size)}</div>
      <div class="muted">version ${o.version}, ${esc(date(o.updated))} by ${esc(o.author)}</div>
      <div class="muted mono">${esc(o.file_name)}</div></div></td>
    <td>${o.groups.length ? o.groups.map((g) => `<span class="pill">${esc(g)}</span>`).join(' ') : '<span class="muted">every device</span>'}</td>
    <td>${o.delivered} sent${o.waiting ? ` · <span class="pill warn" title="Connected devices that should have it and haven't been sent this version">${o.waiting} waiting</span>` : ''}</td>
    <td class="actions wrap-actions">
      <button class="small" data-ov-map="${esc(o.id)}">${packageLayers.has(o.hash) && map?.hasLayer(packageLayers.get(o.hash).layer) ? 'Hide on map' : 'Show on map'}</button>
      <button class="small" data-ov-edit="${esc(o.id)}">Edit</button>
      <button class="small" data-ov-file="${esc(o.id)}" title="Upload a new version of the file">Replace file</button>
      ${o.paused ? '' : `<button class="small" data-ov-send="${esc(o.id)}" title="Send it again to every connected device that should have it">Send again</button>`}
      <button class="small" data-ov-pause="${esc(o.id)}">${o.paused ? 'Resume sending' : 'Stop sending'}</button>
      <a class="button small" href="api/overlays/${esc(o.id)}/file">Download</a>
      <button class="small danger" data-ov-del="${esc(o.id)}">Delete</button></td></tr>`).join('') || emptyRow(4, 'No overlays yet');
}

async function loadOverlays() {
  const [list, groups] = await Promise.all([api('GET', 'api/overlays'), allGroups.length ? allGroups : api('GET', 'api/groups')]);
  allGroups = groups;
  if (!$('#overlay-groups').children.length) renderChips('#overlay-groups', []);
  renderOverlays(list);
}

$('#overlay-form').addEventListener('submit', guard(async (e) => {
  e.preventDefault();
  const f = e.target;
  const file = f.file.files[0];
  if (!file) return;
  const fd = new FormData();
  if (f.name.value.trim()) fd.append('name', f.name.value.trim());
  fd.append('groups', JSON.stringify(checkedIn('#overlay-groups')));
  fd.append('file', file, file.name);
  $('#overlay-state').textContent = 'Importing…';
  try {
    renderOverlays(await api('POST', 'api/overlays', fd));
    f.reset();
    renderChips('#overlay-groups', []);
    toast('Overlay imported and sent to connected devices');
  } finally {
    $('#overlay-state').textContent = '';
  }
}));

let editingOverlay = null;
let replacingOverlay = '';
const overlayPicker = Object.assign(document.createElement('input'), { type: 'file', accept: '.kml,.kmz,.geojson,.json' });
overlayPicker.addEventListener('change', guard(async () => {
  const file = overlayPicker.files[0];
  overlayPicker.value = '';
  if (!file || !replacingOverlay) return;
  const fd = new FormData();
  fd.append('file', file, file.name);
  renderOverlays(await api('PUT', `api/overlays/${encodeURIComponent(replacingOverlay)}/file`, fd));
  toast('New version sent to connected devices');
}));

$('#overlay-table').addEventListener('click', guard(async (e) => {
  const d = e.target.dataset;
  const o = overlays.find((x) => x.id === (d.ovMap || d.ovEdit || d.ovFile || d.ovSend || d.ovPause || d.ovDel));
  if (!o) return;
  if (d.ovMap) {
    const p = packageLayers.get(o.hash);
    if (p && map?.hasLayer(p.layer)) forgetPackage(o.hash);
    else await showPackage(o.hash);
    renderOverlays(overlays);
  }
  if (d.ovEdit) {
    editingOverlay = o;
    $('#overlay-dialog-title').textContent = `Edit ${o.name}`;
    $('#overlay-edit').name.value = o.name;
    renderChips('#overlay-edit-groups', o.groups);
    $('#overlay-dialog').showModal();
  }
  if (d.ovFile) {
    replacingOverlay = o.id;
    overlayPicker.click();
  }
  if (d.ovSend) {
    const r = await api('POST', `api/overlays/${encodeURIComponent(o.id)}/send`);
    renderOverlays(r.overlays);
    toast(r.sent ? `Sent to ${plural(r.sent, 'device')}` : 'No connected device should have it');
  }
  if (d.ovPause) {
    renderOverlays(await api('PATCH', `api/overlays/${encodeURIComponent(o.id)}`, { paused: !o.paused }));
    toast(o.paused ? 'Sending again' : 'No longer sent to devices');
  }
  if (d.ovDel && confirm(`Delete ${o.name}? It is no longer sent; devices that have it keep it until it is removed in ATAK.`)) {
    forgetPackage(o.hash);
    renderOverlays(await api('DELETE', `api/overlays/${encodeURIComponent(o.id)}`));
  }
}));

$('#overlay-edit').addEventListener('submit', guard(async (e) => {
  if (e.submitter?.value !== 'save') return;
  e.preventDefault();
  renderOverlays(await api('PATCH', `api/overlays/${encodeURIComponent(editingOverlay.id)}`,
    { name: e.target.name.value, groups: checkedIn('#overlay-edit-groups') }));
  $('#overlay-dialog').close();
  toast('Overlay saved');
}));

// ---------- login protection ----------

let guardMe = '';

function renderLoginGuard(v) {
  const f = $('#guard-form');
  if (!f.contains(document.activeElement)) {
    f.on.checked = !v.off;
    f.max.value = v.max_failures;
    f.window.value = v.window_minutes;
    f.block.value = v.block_minutes;
    f.allow.value = v.allow.join('\n');
    f.deny.value = v.deny.join('\n');
  }
  if (v.your_address) guardMe = v.your_address;
  $('#guard-state').innerHTML = v.off ? '<span class="pill warn">off</span>' : v.blocked.length ? `<span class="pill warn">${v.blocked.length} blocked</span>` : '<span class="pill ok">on</span>';
  $('#guard-me').innerHTML = guardMe ? `You are connecting from <code>${esc(guardMe)}</code>. <button type="button" class="small" id="guard-allow-me">Never block it</button>
    <button type="button" class="small" id="guard-allow-lan">Never block private networks</button>` : '';
  $('#guard-blocked tbody').innerHTML = v.blocked.map((b) => `<tr>
    <td class="mono">${esc(b.address)}</td><td>${b.failures}</td><td>${esc(b.last_user)}</td>
    <td>${esc(new Date(b.until).toLocaleTimeString([], { hour: '2-digit', minute: '2-digit' }))}<div class="muted">blocked ${esc(ago(b.since))}</div></td>
    <td class="actions"><button class="small" data-unblock="${esc(b.address)}">Unblock</button></td></tr>`).join('') || emptyRow(5, 'No address is blocked');
  $('#guard-recent tbody').innerHTML = v.recent.map((r) => `<tr>
    <td class="mono">${esc(r.address)}</td><td>${r.failures}</td><td>${esc(r.last_user)}</td><td>${esc(ago(r.last))}</td></tr>`).join('') || emptyRow(4, 'None in the last few minutes');
}

async function loadLoginGuard() {
  renderLoginGuard(await api('GET', 'api/login-protection'));
}

const guardLines = (t) => t.split(/[\s,]+/).map((x) => x.trim()).filter(Boolean);

$('#guard-form').addEventListener('submit', guard(async (e) => {
  e.preventDefault();
  const f = e.target;
  renderLoginGuard(await api('PUT', 'api/login-protection', { off: !f.on.checked, max_failures: Number(f.max.value) || 0,
    window_minutes: Number(f.window.value) || 0, block_minutes: Number(f.block.value) || 0, allow: guardLines(f.allow.value), deny: guardLines(f.deny.value) }));
  toast('Login protection saved');
}));

$('#guard-card').addEventListener('click', guard(async (e) => {
  const f = $('#guard-form');
  const add = (entries) => {
    const have = guardLines(f.allow.value);
    f.allow.value = [...have, ...entries.filter((x) => !have.includes(x))].join('\n');
    toast('Added; press Save to keep it');
  };
  if (e.target.id === 'guard-allow-me') add([guardMe]);
  if (e.target.id === 'guard-allow-lan') add(['10.0.0.0/8', '172.16.0.0/12', '192.168.0.0/16', 'fc00::/7']);
  if (e.target.dataset.unblock) {
    renderLoginGuard(await api('DELETE', `api/login-protection/blocked/${encodeURIComponent(e.target.dataset.unblock)}`));
    toast(`${e.target.dataset.unblock} unblocked`);
  }
}));

// ---------- audit log ----------

const AUDIT_PAGE = 100;
let auditOldest = null;

function auditQuery(before) {
  const f = $('#audit-filter');
  const q = new URLSearchParams({ limit: AUDIT_PAGE });
  if (f.q.value.trim()) q.set('q', f.q.value.trim());
  if (f.since.value) q.set('since', new Date(f.since.value + 'T00:00:00').toISOString());
  if (f.failed.checked) q.set('failed', '1');
  if (before) q.set('before', before);
  return q;
}

function auditRow(e) {
  return `<tr${e.failed ? ' class="warn-row"' : ''}>
    <td title="${esc(e.time)}">${esc(date(e.time))}</td>
    <td><div><strong>${esc(e.actor || '—')}</strong>${e.ip ? `<div class="muted mono">${esc(e.ip)}</div>` : ''}</div></td>
    <td><div><div>${esc(e.action)}${e.failed ? ` <span class="pill warn">${e.status ? 'refused ' + e.status : 'failed'}</span>` : ''}</div>${e.target ? `<div class="muted">${esc(e.target)}</div>` : ''}</div></td>
    <td class="muted">${esc(e.details || '')}</td></tr>`;
}

async function loadAudit(more = false) {
  const list = await api('GET', `api/audit?${auditQuery(more ? auditOldest : null)}`);
  const tbody = $('#audit-table tbody');
  const rows = list.map(auditRow).join('');
  if (more) tbody.insertAdjacentHTML('beforeend', rows);
  else tbody.innerHTML = rows || emptyRow(4, 'Nothing recorded matches');
  if (list.length) auditOldest = list[list.length - 1].time;
  $('#audit-more').hidden = list.length < AUDIT_PAGE;
  const q = auditQuery();
  q.delete('limit');
  $('#audit-csv').href = `api/audit.csv?${q}`;
}

let auditTimer = null;
$('#audit-filter').addEventListener('input', () => {
  clearTimeout(auditTimer);
  auditTimer = setTimeout(() => loadAudit().catch((ex) => toast(ex.message, true)), 300);
});
$('#audit-filter').addEventListener('submit', (e) => e.preventDefault());
$('#audit-more').addEventListener('click', guard(() => loadAudit(true)));
$('#audit-clear').addEventListener('click', guard(async () => {
  if (!confirm('Clear the audit log?\n\nEvery entry is deleted for good. Download a CSV first if you need them. The clearing itself is recorded as the first entry of the new log, and webhooks with Admin changes ticked hear about it.')) return;
  const r = await api('DELETE', 'api/audit');
  toast(`Audit log cleared (${r.removed} entries)`);
  await loadAudit();
}));

// ---------- webhooks ----------

let webhooks = [];
let editingHook = null;
const HOOK_FORMATS = { discord: 'Discord', slack: 'Slack', teams: 'Teams', ntfy: 'ntfy', json: 'JSON' };
const HOOK_EVENTS = { emergency: 'Emergencies', medevac: 'MEDEVAC requests', geofence: 'Geofence', lost_contact: 'Lost contact', ended: 'Ended', signup: 'Sign-ups', admin: 'Admin changes', server: 'Server health', security: 'Blocked sign-ins' };
// Setup steps for each service, shown on the page and in the dialog.
const HOOK_GUIDE = {
  discord: {
    name: 'Discord',
    steps: [
      'In Discord, open the server and hover over the channel the alerts should go to. Click the gear (Edit Channel).',
      'Go to <strong>Integrations → Webhooks</strong> and click <strong>New Webhook</strong> (you need the Manage Webhooks permission).',
      'Give it a name, e.g. <em>EdgeTAK</em>, and check the channel is right.',
      'Click <strong>Copy Webhook URL</strong>. It looks like <code>https://discord.com/api/webhooks/1234…/abcd…</code>.',
      'In EdgeTAK: <strong>Add webhook</strong>, Sends to <strong>Discord</strong>, paste the URL, choose the alerts, Save, then <strong>Send test</strong>.',
    ],
    note: 'Alerts arrive as coloured cards (red for emergencies) with a map link. Everyone in the channel gets Discord\'s usual notification.',
  },
  slack: {
    name: 'Slack',
    steps: [
      'Go to <strong>api.slack.com/apps</strong> and click <strong>Create New App → From scratch</strong>. Name it, e.g. <em>EdgeTAK</em>, and pick your workspace.',
      'Under <strong>Features</strong>, open <strong>Incoming Webhooks</strong> and switch <strong>Activate Incoming Webhooks</strong> on.',
      'Click <strong>Add New Webhook to Workspace</strong>, pick the channel and click <strong>Allow</strong>. (Some workspaces need an admin to approve the app.)',
      'Copy the <strong>Webhook URL</strong>. It looks like <code>https://hooks.slack.com/services/T…/B…/…</code>.',
      'In EdgeTAK: <strong>Add webhook</strong>, Sends to <strong>Slack</strong>, paste the URL, choose the alerts, Save, then <strong>Send test</strong>.',
    ],
    note: 'Each webhook posts to one channel; add another app webhook (and another EdgeTAK webhook) for a second channel.',
  },
  teams: {
    name: 'Microsoft Teams',
    steps: [
      'In Teams, go to the channel, click <strong>⋯</strong> (More options) next to its name and choose <strong>Workflows</strong>.',
      'Pick the template <strong>Post to a channel when a webhook request is received</strong>.',
      'Name the workflow, e.g. <em>EdgeTAK alerts</em>, click <strong>Next</strong>, check the team and channel, then <strong>Add workflow</strong>.',
      'Copy the URL Teams shows (it starts with <code>https://</code> and is long). If you missed it: Workflows app → the workflow → edit the first step, <em>When a Teams webhook request is received</em>.',
      'In EdgeTAK: <strong>Add webhook</strong>, Sends to <strong>Microsoft Teams</strong>, paste the URL, choose the alerts, Save, then <strong>Send test</strong>.',
    ],
    note: 'Alerts arrive as cards with an Open map button. They are posted by the Workflows app as the person who made the workflow. The old "Incoming Webhook" connector is being retired by Microsoft; use Workflows.',
  },
  ntfy: {
    name: 'ntfy (phone notifications)',
    steps: [
      'Install the <strong>ntfy</strong> app on each phone (Google Play, F-Droid or the App Store).',
      'Make up a topic name nobody could guess, e.g. <code>acme-sar-alerts-7f3k9q</code>: on the public ntfy.sh server, anyone who knows a topic can read it.',
      'In the app tap <strong>+</strong>, enter the topic and subscribe. Everyone who should get alerts does the same.',
      'In EdgeTAK: <strong>Add webhook</strong>, Sends to <strong>ntfy</strong>, URL <code>https://ntfy.sh/</code> followed by the topic, choose the alerts, Save, then <strong>Send test</strong>.',
      'Running your own ntfy server? Use its address instead, e.g. <code>https://ntfy.example.org/alerts</code>; if it needs a login, <code>https://user:password@ntfy.example.org/alerts</code>.',
    ],
    note: 'Emergencies are sent at ntfy\'s highest priority (5), which rings even when other notifications are quiet; tap a notification to open the position on a map. In the app you can set how each priority sounds, or let priority 5 override Do Not Disturb (Android).',
  },
  json: {
    name: 'Any URL (JSON)',
    steps: [
      'For your own system or an automation tool (Node-RED, n8n, Zapier, Home Assistant, a script): create an endpoint that accepts a POST with a JSON body.',
      'In EdgeTAK: <strong>Add webhook</strong>, Sends to <strong>Any URL (JSON)</strong>, paste the endpoint\'s URL, and optionally set a <strong>signing secret</strong>.',
      'Each alert is posted as JSON: <code>{"event":"emergency","title":"911 Alert","callsign":"ALPHA","username":"alpha","text":"","lat":39.74,"lon":-104.99,"map_url":"https://…","time":"2026-10-22T14:00:00Z","server":"EdgeTAK"}</code>. <code>event</code> is one of emergency, medevac, geofence, lost_contact, ended, signup, admin, server or test; the header <code>X-EdgeTAK-Event</code> repeats it.',
      'With a secret, check <code>X-EdgeTAK-Signature</code>: it is <code>sha256=</code> followed by the hex HMAC-SHA256 of the raw body, keyed with the secret. Reject requests where it doesn\'t match.',
      'Answer with any 2xx status. Other answers count as failures; 429 and 5xx are retried twice.',
    ],
    note: 'Most automation tools have a "webhook" trigger that gives you such a URL; services that expect their own format need a small relay in between.',
  },
};

function hookSteps(key) {
  const g = HOOK_GUIDE[key];
  return `<ol>${g.steps.map((x) => `<li>${x}</li>`).join('')}</ol><p class="muted">${g.note}</p>`;
}

$('#hook-guide').innerHTML = Object.keys(HOOK_GUIDE).map((k) => `<details><summary>${HOOK_GUIDE[k].name}</summary>${hookSteps(k)}</details>`).join('');

function renderWebhooks(list) {
  webhooks = list;
  $('#hook-table tbody').innerHTML = list.map((h) => `<tr${h.off ? ' class="dim"' : ''}>
    <td><div><strong>${esc(h.name)}</strong> <span class="pill">${esc(HOOK_FORMATS[h.format] || h.format)}</span>${h.off ? ' <span class="pill warn">off</span>' : ''}
      <div class="muted mono">${esc(h.url)}</div></div></td>
    <td>${h.events.map((e) => `<span class="pill">${esc(HOOK_EVENTS[e] || e)}</span>`).join(' ')}</td>
    <td>${h.groups.length ? h.groups.map((g) => `<span class="pill">${esc(g)}</span>`).join(' ') : '<span class="muted">all</span>'}</td>
    <td>${h.last_sent ? `<div>${esc(ago(h.last_sent))} ${h.last_ok ? '<span class="pill ok">ok</span>' : '<span class="pill warn">failed</span>'}</div>` : '<span class="muted">never</span>'}
      ${h.last_error ? `<div class="muted" title="${esc(h.last_error)}">${esc(truncateText(h.last_error, 80))}</div>` : ''}
      ${h.sent || h.failed ? `<div class="muted">${h.sent} sent${h.failed ? `, ${h.failed} failed` : ''}</div>` : ''}</td>
    <td class="actions wrap-actions">
      <button class="small" data-hook-test="${esc(h.id)}">Send test</button>
      <button class="small" data-hook-edit="${esc(h.id)}">Edit</button>
      <button class="small" data-hook-off="${esc(h.id)}">${h.off ? 'Turn on' : 'Turn off'}</button>
      <button class="small danger" data-hook-del="${esc(h.id)}">Delete</button></td></tr>`).join('') || emptyRow(5, 'No webhooks yet');
}

const truncateText = (s, n) => (s.length > n ? s.slice(0, n) + '…' : s);

async function loadWebhooks() {
  const [list, groups] = await Promise.all([api('GET', 'api/webhooks'), allGroups.length ? allGroups : api('GET', 'api/groups')]);
  allGroups = groups;
  renderWebhooks(list);
}

function hookFormatChanged() {
  const f = $('#hook-form');
  $('#hook-help').innerHTML = `<details><summary>How to get the ${HOOK_GUIDE[f.format.value].name} URL</summary>${hookSteps(f.format.value)}</details>`;
  $('#hook-secret-row').hidden = f.format.value !== 'json';
}

function openHookDialog(h) {
  editingHook = h;
  const f = $('#hook-form');
  $('#hook-dialog-title').textContent = h ? `Edit ${h.name}` : 'Add webhook';
  f.name.value = h?.name || '';
  f.format.value = h?.format || 'discord';
  f.url.value = '';
  f.url.required = !h;
  f.url.placeholder = h ? `${h.url} (leave blank to keep)` : 'https://';
  f.secret.value = '';
  f.secret.placeholder = h?.has_secret ? 'set (leave blank to keep)' : 'signs each body: X-EdgeTAK-Signature: sha256=…';
  for (const c of $('#hook-events').querySelectorAll('input')) c.checked = h ? h.events.includes(c.value) : ['emergency', 'medevac', 'geofence', 'lost_contact'].includes(c.value);
  renderChips('#hook-groups', h?.groups || []);
  $('#hook-error').textContent = '';
  hookFormatChanged();
  $('#hook-dialog').showModal();
}

$('#hook-add').addEventListener('click', guard(async () => {
  if (!allGroups.length) allGroups = await api('GET', 'api/groups');
  openHookDialog(null);
}));
$('#hook-form').format.addEventListener('change', hookFormatChanged);

$('#hook-form').addEventListener('submit', async (e) => {
  if (e.submitter?.value !== 'save') return;
  e.preventDefault();
  const f = e.target;
  const body = { name: f.name.value, format: f.format.value, url: f.url.value.trim(), secret: f.secret.value,
    events: checkedIn('#hook-events'), groups: checkedIn('#hook-groups'), off: editingHook?.off || false };
  try {
    renderWebhooks(await api(editingHook ? 'PUT' : 'POST', editingHook ? `api/webhooks/${encodeURIComponent(editingHook.id)}` : 'api/webhooks', body));
    $('#hook-dialog').close();
    toast(editingHook ? 'Webhook saved' : 'Webhook added: use Send test to check it');
  } catch (ex) {
    $('#hook-error').textContent = ex.message;
  }
});

$('#hook-table').addEventListener('click', guard(async (e) => {
  const d = e.target.dataset;
  const h = webhooks.find((x) => x.id === (d.hookTest || d.hookEdit || d.hookOff || d.hookDel));
  if (!h) return;
  if (d.hookTest) {
    e.target.disabled = true;
    try {
      renderWebhooks(await api('POST', `api/webhooks/${encodeURIComponent(h.id)}/test`));
      toast(`Test sent to ${h.name}`);
    } finally {
      loadWebhooks().catch(() => {});
    }
  }
  if (d.hookEdit) openHookDialog(h);
  if (d.hookOff) {
    renderWebhooks(await api('PUT', `api/webhooks/${encodeURIComponent(h.id)}`, { ...h, url: '', secret: '', off: !h.off }));
    toast(h.off ? `${h.name} is on` : `${h.name} is off`);
  }
  if (d.hookDel && confirm(`Delete the webhook ${h.name}?`)) renderWebhooks(await api('DELETE', `api/webhooks/${encodeURIComponent(h.id)}`));
}));

// ---------- AI ----------

let aiState = null;

async function loadAI() {
  const [v, groups, sums] = await Promise.all([api('GET', 'api/ai'), api('GET', 'api/groups'), api('GET', 'api/ai/summaries')]);
  allGroups = groups;
  aiState = v;
  const f = $('#ai-form');
  f.provider.value = v.provider;
  f.model.value = v.model || '';
  f.base_url.value = v.base_url || '';
  f.api_key.value = '';
  f.api_key.placeholder = v.has_key ? 'saved (leave empty to keep it)' : '';
  aiLocalSaved = v.local || {};
  aiProviderFields();
  $('#ai-state').innerHTML = v.provider ? `<span class="pill ok">${v.provider === 'anthropic' ? 'Claude' : v.provider === 'local' ? 'on this server' : 'local model'}</span>` : '<span class="pill">off</span>';
  $('#ai-summary-card').hidden = $('#ai-bot-card').hidden = !v.provider;
  $('#ai-sources').innerHTML = [v.cot_history ? 'CoT history is on.' : 'CoT history is off: map events and movements are left out.',
    v.chat_log ? 'The chat log is on.' : 'The chat log is off: chat is left out.'].map((x) => `<span>${x}</span>`).join(' ');
  $('#ai-schedule-form').every.value = String(v.summary_every_hours || 0);
  $('#ai-summary-go').disabled = !!v.summarizing;
  const b = $('#ai-bot-form');
  b.enabled.checked = v.bot.enabled;
  b.callsign.value = v.bot.callsign || '';
  b.lat.value = v.bot.lat || '';
  b.lon.value = v.bot.lon || '';
  b.per_hour.value = v.bot.per_hour;
  renderChips('#ai-bot-groups', v.bot.groups || []);
  renderAISummaries(sums);
  $('#ai-recent tbody').innerHTML = v.recent.length ? v.recent.map((q) => `<tr>
    <td>${esc(date(q.time))}</td>
    <td data-no-i18n>${esc(q.callsign)}${q.username ? `<div class="muted">${esc(q.username)}</div>` : ''}</td>
    <td class="wrap" data-no-i18n>${esc(q.question)}</td>
    <td class="wrap"><span data-no-i18n>${esc(q.answer)}</span>${q.error ? `<div class="error" data-no-i18n>${esc(q.error)}</div>` : ''}</td></tr>`).join('')
    : '<tr><td colspan="4" class="muted">No questions yet</td></tr>';
}

function aiProviderFields() {
  const p = $('#ai-form').provider.value;
  for (const el of document.querySelectorAll('#ai-form .ai-any')) el.hidden = !p;
  for (const el of document.querySelectorAll('#ai-form .ai-openai')) el.hidden = p !== 'openai';
  for (const el of document.querySelectorAll('#ai-form .ai-anthropic')) el.hidden = p !== 'anthropic';
  for (const el of document.querySelectorAll('#ai-form .ai-any')) if (p === 'local') el.hidden = true;
  $('#ai-local').hidden = p !== 'local';
  $('#ai-form').model.placeholder = p === 'openai' ? 'llama3.1:8b' : 'claude-opus-5-5';
  if (p === 'local') loadAILocal().catch((ex) => toast(ex.message));
  else clearTimeout(aiLocalTimer);
}

// ---- a local model (llama.cpp on this server) ----

let aiLocalSaved = {};
let aiLocal = null;
let aiLocalTimer = null;
let aiLocalPicked = false; // the admin changed the model, threads or context

async function loadAILocal() {
  renderAILocal(await api('GET', 'api/ai/local'));
}

function gb(n) { return `${(n / 2 ** 30).toFixed(1)} GB`; }

// aiFit says how a model of size bytes fits this server's memory.
function aiFit(size, name) {
  const total = aiLocal?.mem_total;
  if (!total) return null;
  // As the server reckons: the file, its working memory and the context's cache.
  const ctx = +$('#ai-form').context.value || 8192;
  const need = size * 1.2 + ctx * 65536 + 256 * 2 ** 20;
  let free = total - (aiLocal.mem_used || 0);
  if (aiLocal.status.running && aiLocal.status.model === name) free += need; // its memory is in use already
  if (need > free) return { level: 'bad', text: `needs about ${gb(need)}; only ${gb(free)} of memory is free` };
  if (need > total * 0.5) return { level: 'warn', text: `needs about ${gb(need)} of the server's ${gb(total)}` };
  return { level: 'ok', text: `needs about ${gb(need)}` };
}

function renderAILocal(v) {
  aiLocal = v;
  const st = v.status;
  const f = $('#ai-form');
  $('#ai-local-unsupported').hidden = st.supported;
  $('#ai-local-unsupported').textContent = st.unsupported || '';
  const dl = st.download;
  const llamaDl = dl && dl.what === 'llama.cpp';
  $('#ai-llama-row').hidden = !st.supported;
  $('#ai-llama-state').innerHTML = st.installed ? `<span class="pill ok">llama.cpp ${esc(st.build)}</span>`
    : llamaDl ? `<span class="pill">downloading llama.cpp…</span>` : `<span class="pill warn">llama.cpp isn't downloaded</span> <span class="muted">(about 20 MB from github.com/ggml-org/llama.cpp, checked against its published checksum)</span>`;
  $('#ai-llama-install').hidden = st.installed || !!dl;
  $('#ai-local-mem').textContent = v.mem_total
    ? `This server has ${gb(v.mem_total)} of memory (${gb(v.mem_total - v.mem_used)} free) and ${st.cpus} CPU cores.`
    : `This server has ${st.cpus} CPU cores.`;
  // Models.
  const cur = f.local_model.value || aiLocalSaved.model || '';
  f.local_model.innerHTML = st.models.length ? st.models.map((m) => `<option value="${esc(m.name)}" data-no-i18n>${esc(m.name)}</option>`).join('')
    : '<option value="">(add a model first)</option>';
  f.local_model.value = st.models.some((m) => m.name === cur) ? cur : (st.models[0]?.name || '');
  $('#ai-local-models tbody').innerHTML = st.models.length ? st.models.map((m) => {
    const fit = aiFit(m.size, m.name);
    const using = aiState?.provider === 'local' && aiLocalSaved.model === m.name;
    return `<tr><td data-no-i18n>${esc(m.name)}${using ? ' <span class="pill ok">in use</span>' : ''}</td>
      <td>${gb(m.size)}${fit ? ` <span class="pill ${fit.level === 'ok' ? '' : fit.level === 'warn' ? 'warn' : 'bad'}" title="${esc(fit.text)}">${fit.level === 'ok' ? 'fits' : fit.level === 'warn' ? 'large for this server' : 'too big'}</span>` : ''}</td>
      <td class="actions"><button type="button" class="small danger" data-ai-model-del="${esc(m.name)}">Delete</button></td></tr>`;
  }).join('') : '<tr><td colspan="3" class="muted">No models yet: upload a GGUF file or download one from a link</td></tr>';
  // Download progress.
  $('#ai-local-progress').hidden = !dl;
  if (dl) {
    $('#ai-local-progress progress').value = dl.total > 0 ? dl.done / dl.total : 0;
    if (!(dl.total > 0)) $('#ai-local-progress progress').removeAttribute('value');
    $('#ai-local-progress span').textContent = `${dl.what}: ${gb(dl.done)}${dl.total > 0 ? ` of ${gb(dl.total)}` : ''}`;
  }
  $('#ai-local-dlerr').hidden = !st.download_error;
  $('#ai-local-dlerr').textContent = st.download_error || '';
  $('#ai-model-dl').disabled = !!dl;
  // Threads and context.
  if (!aiLocalPicked) {
    const def = v.default_threads;
    f.threads.innerHTML = `<option value="0">automatic (${def})</option>` + Array.from({ length: st.cpus }, (_, i) => i + 1).map((n) => `<option value="${n}">${n}${n === st.cpus ? ' (all: EdgeTAK gets none to itself)' : ''}</option>`).join('');
    f.threads.value = String(aiLocalSaved.threads || 0);
    f.context.value = String(aiLocalSaved.context || 8192);
  }
  // The server.
  let run = '';
  if (aiState?.provider === 'local') {
    if (st.ready) run = `<span class="pill ok">ready</span> <span class="muted" data-no-i18n>${esc(st.model)}</span>`;
    else if (st.running) run = `<span class="pill">loading the model…</span> <span class="muted">this can take a few minutes on a slow disk</span>`;
    else if (st.problem) run = `<span class="pill bad">not running</span> <span class="error">${esc(st.problem)}</span>`;
    else run = '<span class="pill">starting…</span>';
  }
  $('#ai-local-run').innerHTML = run;
  $('#ai-local-retry').hidden = !st.problem || aiState?.provider !== 'local';
  $('#ai-local-logbox').hidden = !st.log.length;
  $('#ai-local-log').textContent = st.log.join('\n');
  // Poll while something is happening.
  clearTimeout(aiLocalTimer);
  const busy = dl || (aiState?.provider === 'local' && !st.ready && !st.gave_up);
  if (busy && !$('#tab-ai').hidden) aiLocalTimer = setTimeout(() => loadAILocal().catch(() => {}), 2000);
}

for (const n of ['local_model', 'threads', 'context']) $('#ai-form')[n].addEventListener('change', () => { aiLocalPicked = true; if (aiLocal) renderAILocal(aiLocal); });

$('#ai-llama-install').addEventListener('click', guard(async () => {
  renderAILocal(await api('POST', 'api/ai/local/install'));
}));

$('#ai-local-retry').addEventListener('click', guard(async () => {
  renderAILocal(await api('POST', 'api/ai/local/retry'));
}));

$('#ai-dl-cancel').addEventListener('click', guard(async () => {
  renderAILocal(await api('DELETE', 'api/ai/local/download'));
}));

$('#ai-model-dl').addEventListener('click', guard(async () => {
  const url = $('#ai-model-url').value.trim();
  if (!url) throw new Error('Paste a link to a .gguf file first');
  renderAILocal(await api('POST', 'api/ai/local/models/download', { url }));
  $('#ai-model-url').value = '';
}));

$('#ai-local').addEventListener('click', (e) => {
  if (e.target.dataset.aiPreset) {
    $('#ai-model-url').value = e.target.dataset.aiPreset;
    $('#ai-model-url').focus();
  }
});

$('#ai-local-models').addEventListener('click', guard(async (e) => {
  const name = e.target.dataset.aiModelDel;
  if (!name || !confirm(`Delete the model ${name}?`)) return;
  renderAILocal(await api('DELETE', `api/ai/local/models/${encodeURIComponent(name)}`));
}));

// Upload: the file is the request body, with progress (models are gigabytes).
$('#ai-model-upload').addEventListener('click', guard(async () => {
  const file = $('#ai-model-file').files[0];
  if (!file) throw new Error('Choose a .gguf file first');
  if (!/\.gguf$/i.test(file.name)) throw new Error('A model file ends in .gguf');
  const name = file.name.replace(/[^A-Za-z0-9._+-]/g, '_').replace(/^[^A-Za-z0-9]+/, '');
  const btn = $('#ai-model-upload');
  btn.disabled = true;
  $('#ai-local-progress').hidden = false;
  const bar = $('#ai-local-progress progress');
  const label = $('#ai-local-progress span');
  try {
    const v = await new Promise((resolve, reject) => {
      const x = new XMLHttpRequest();
      x.open('PUT', `api/ai/local/models/${encodeURIComponent(name)}`);
      x.setRequestHeader('X-EdgeTAK', '1');
      x.upload.onprogress = (ev) => {
        if (!ev.lengthComputable) return;
        bar.value = ev.loaded / ev.total;
        label.textContent = `${name}: ${gb(ev.loaded)} of ${gb(ev.total)}`;
      };
      x.onload = () => {
        let body = {};
        try { body = JSON.parse(x.responseText); } catch { /* not JSON */ }
        if (x.status >= 200 && x.status < 300) resolve(body);
        else reject(new Error(body.error || `HTTP ${x.status}`));
      };
      x.onerror = () => reject(new Error('The upload failed'));
      $('#ai-dl-cancel').onclick = () => { x.abort(); reject(new Error('Upload cancelled')); };
      x.send(file);
    });
    $('#ai-model-file').value = '';
    toast(`${name} added`);
    renderAILocal(v);
  } finally {
    btn.disabled = false;
    $('#ai-dl-cancel').onclick = null;
    loadAILocal().catch(() => {});
  }
}));

function renderAISummaries(list) {
  $('#ai-summary-list').innerHTML = list.map((m, i) => `<details class="ai-summary"${i === 0 ? ' open' : ''}>
    <summary><strong>${esc(date(m.from))} – ${esc(date(m.to))}</strong> <span class="muted">${m.by === 'schedule' ? 'scheduled' : `<span data-no-i18n>${esc(m.by)}</span>`}${m.model ? ` · <span data-no-i18n>${esc(m.model)}</span>` : ''}</span></summary>
    <div class="chat-text" data-no-i18n>${esc(m.text)}</div>
    <div class="inline-form"><button type="button" class="small" data-ai-copy="${esc(m.id)}">Copy</button><button type="button" class="small danger" data-ai-del="${esc(m.id)}">Delete</button></div>
  </details>`).join('') || '<p class="muted">No summaries yet</p>';
  $('#ai-summary-list').summaries = list;
}

$('#ai-form').provider.addEventListener('change', aiProviderFields);

$('#ai-form').addEventListener('submit', guard(async (e) => {
  e.preventDefault();
  const f = e.target;
  const body = { provider: f.provider.value, model: f.model.value.trim(), base_url: f.base_url.value.trim(), summary_every_hours: +$('#ai-schedule-form').every.value };
  if (f.api_key.value.trim()) body.api_key = f.api_key.value.trim();
  if (body.provider === 'local') {
    body.local = { model: f.local_model.value, threads: +f.threads.value, context: +f.context.value };
    const m = aiLocal?.status.models.find((x) => x.name === body.local.model);
    const fit = m && aiFit(m.size, m.name);
    const first = aiState?.provider !== 'local';
    if (fit?.level === 'bad' && !confirm(`${body.local.model} ${fit.text}. Running it may make the server swap or stop EdgeTAK. Turn it on anyway?`)) return;
    if (first && fit?.level !== 'bad' && !confirm('Run this model on this server? It uses a lot of memory and CPU while it is on, and EdgeTAK may react more slowly. Watch Health afterwards, and turn it off if the server struggles.')) return;
  }
  await api('PUT', 'api/ai', body);
  toast('AI settings saved');
  aiLocalPicked = false;
  loadAI();
}));

$('#ai-test').addEventListener('click', guard(async (e) => {
  const btn = e.currentTarget;
  btn.disabled = true;
  try {
    const r = await api('POST', 'api/ai/test');
    toast(`The model answered: ${r.text}`);
  } finally {
    btn.disabled = false;
  }
}));

$('#ai-schedule-form').every.addEventListener('change', guard(async () => {
  const f = $('#ai-form');
  await api('PUT', 'api/ai', { provider: aiState.provider, model: f.model.value.trim(), base_url: f.base_url.value.trim(), summary_every_hours: +$('#ai-schedule-form').every.value });
  toast('Schedule saved');
}));

$('#ai-summary-form').addEventListener('submit', guard(async (e) => {
  e.preventDefault();
  const btn = $('#ai-summary-go');
  btn.disabled = true;
  btn.textContent = 'Writing…';
  try {
    await api('POST', 'api/ai/summaries', { hours: +e.target.hours.value });
    toast('Summary written');
  } finally {
    btn.disabled = false;
    btn.textContent = 'Write summary';
  }
  renderAISummaries(await api('GET', 'api/ai/summaries'));
}));

$('#ai-summary-list').addEventListener('click', guard(async (e) => {
  const list = $('#ai-summary-list').summaries || [];
  if (e.target.dataset.aiCopy) {
    const m = list.find((x) => x.id === e.target.dataset.aiCopy);
    await navigator.clipboard.writeText(m.text);
    toast('Copied');
  } else if (e.target.dataset.aiDel) {
    if (!confirm('Delete this summary?')) return;
    await api('DELETE', `api/ai/summaries/${encodeURIComponent(e.target.dataset.aiDel)}`);
    renderAISummaries(await api('GET', 'api/ai/summaries'));
  }
}));

$('#ai-bot-here').addEventListener('click', () => {
  const c = map.getCenter();
  $('#ai-bot-form').lat.value = c.lat.toFixed(6);
  $('#ai-bot-form').lon.value = c.lng.toFixed(6);
});

$('#ai-bot-form').addEventListener('submit', guard(async (e) => {
  e.preventDefault();
  const f = e.target;
  await api('PUT', 'api/ai/bot', { enabled: f.enabled.checked, callsign: f.callsign.value.trim(), lat: +f.lat.value || 0, lon: +f.lon.value || 0,
    groups: checkedIn('#ai-bot-groups'), per_hour: +f.per_hour.value || 0 });
  toast('Chat bot saved');
  loadAI();
}));

// ---------- API keys ----------

let apiKeys = [];

function renderAPIKeys(list) {
  apiKeys = list;
  const state = { expired: '<span class="pill warn">expired</span>', 'no user': '<span class="pill warn">user deleted or disabled</span>' };
  $('#apikey-table tbody').innerHTML = list.map((k) => `<tr${k.state !== 'active' ? ' class="dim"' : ''}>
    <td class="pkg-name"><div><strong>${esc(k.name)}</strong> <span class="pill">${esc(k.username)}</span>
      ${k.read_only ? '<span class="pill">read-only</span>' : ''} ${state[k.state] || ''}</div>
      <div class="muted mono">${esc(k.prefix)}…</div>
      <div class="muted"><span>made ${esc(date(k.created))} by ${esc(k.created_by)}</span>${k.expires ? ` · <span>expires ${esc(date(k.expires))}</span>` : ''}</div>
      <div class="row-actions"><button class="small danger" data-apikey-del="${esc(k.id)}">Delete</button></div></td>
    <td>${k.last_used ? `<div title="${esc(date(k.last_used))}">${esc(ago(k.last_used))}</div><div class="muted mono">${esc(k.last_ip || '')}</div>` : '<span class="muted">never</span>'}</td></tr>`).join('')
    || emptyRow(2, 'No API keys yet');
}

async function loadAPIKeys() {
  const [list, users] = await Promise.all([api('GET', 'api/api-keys'), api('GET', 'api/users')]);
  const sel = $('#apikey-form').username;
  const keep = sel.value || $('#me').textContent;
  sel.length = 0;
  for (const u of users.filter((x) => !x.disabled).sort((a, b) => a.username.localeCompare(b.username))) {
    sel.add(new Option(u.username + (u.admin ? ' (admin)' : ''), u.username));
  }
  if ([...sel.options].some((o) => o.value === keep)) sel.value = keep;
  renderAPIKeys(list);
  $('#metrics-config').textContent = `scrape_configs:
  - job_name: edgetak
    scheme: https
    metrics_path: /metrics
    authorization:
      credentials: etk_…   # the read-only key
    tls_config:
      ca_file: edgetak-ca.pem
    static_configs:
      - targets: ['${location.host}']`;
}

$('#apikey-form').addEventListener('submit', guard(async (e) => {
  e.preventDefault();
  const f = e.target;
  const r = await api('POST', 'api/api-keys', { name: f.name.value.trim(), username: f.username.value, read_only: f.read_only.checked, days: Number(f.days.value) || 0 });
  renderAPIKeys(r.keys);
  $('#apikey-value').textContent = r.key;
  $('#apikey-example').textContent = `curl -H "Authorization: Bearer ${r.key}" ${location.origin}/admin/api/status`;
  $('#apikey-new').hidden = false;
  f.name.value = '';
}));

$('#apikey-copy').addEventListener('click', guard(async () => {
  await navigator.clipboard.writeText($('#apikey-value').textContent);
  toast('Key copied');
}));

$('#apikey-done').addEventListener('click', () => {
  $('#apikey-new').hidden = true;
  $('#apikey-value').textContent = $('#apikey-example').textContent = '';
});

$('#apikey-table').addEventListener('click', guard(async (e) => {
  const k = apiKeys.find((x) => x.id === e.target.dataset.apikeyDel);
  if (k && confirm(`Delete the API key ${k.name}?

Scripts using it stop working at once.`)) {
    renderAPIKeys(await api('DELETE', `api/api-keys/${encodeURIComponent(k.id)}`));
  }
}));

// ---------- simulator ----------

function simCenter() {
  if (map) {
    const c = map.getCenter();
    return [c.lat, c.lng];
  }
  const v = prefs.get('map.view', null);
  return v ? [v.lat, v.lon] : null;
}

function renderSim(v) {
  const st = v.stats, srv = v.server || {};
  $('#sim-start').hidden = v.running;
  $('#sim-stop').hidden = !v.running;
  for (const el of $('#sim-form').elements) if (el.name) el.disabled = v.running;
  $('#sim-state').innerHTML = v.running ? '<span class="pill warn">running</span>' : '';
  const c = simCenter();
  $('#sim-center').textContent = c ? `Devices walk around the map's centre (${c[0].toFixed(4)}, ${c[1].toFixed(4)}); move the map to change it.` : 'Open the map and centre it where the devices should be.';
  $('#sim-results').hidden = !st;
  if (!st) return;
  $('#sim-results-title').textContent = v.running ? `Running for ${Math.round(st.elapsed)} s` : `Last run: ${Math.round(st.elapsed)} s${v.by ? ' by ' + v.by : ''}`;
  const ms = (x) => (st.latency_samples ? `${Math.round(x)} ms` : '—');
  const tiles = [
    ['Connected', `${st.connected} / ${st.devices}`],
    ['Events sent', v.running ? `${Math.round(st.sent_per_sec)}/s` : String(st.sent)],
    ['Events received', v.running ? `${Math.round(st.received_per_sec)}/s` : String(st.received)],
    ['Relay time (median)', ms(st.latency_p50_ms)],
    ['Relay time (95%)', ms(st.latency_p95_ms)],
    ['Relay time (worst)', ms(st.latency_max_ms)],
    ['Failed / dropped', `${st.failed} / ${st.dropped}`],
    ['Server CPU', srv.cpu >= 0 ? `${Math.round(srv.cpu)} %` : '—'],
    ['Server memory', srv.heap ? fmtSize(srv.heap) : '—'],
    ['Connections', String(srv.clients ?? '—')],
  ];
  $('#sim-stats').innerHTML = tiles.map(([k, val]) => `<div class="stat"><div class="v">${esc(val)}</div><div class="k">${esc(k)}</div></div>`).join('');
  $('#sim-note').textContent = [
    `In total: ${st.sent} events sent (${fmtSize(st.bytes_out)}), ${st.received} received (${fmtSize(st.bytes_in)}).`,
    srv.dropped ? `The server has dropped ${srv.dropped} events for clients that couldn't keep up.` : '',
    st.last_error ? `Last error: ${st.last_error}` : '',
  ].filter(Boolean).join(' ');
}

async function loadSim() {
  const v = await api('GET', 'api/sim');
  renderSim(v);
  const host = location.hostname;
  $('#sim-cli').textContent = `edgetak sim -server ${host} -user loadtest -lat ${(simCenter() || [0, 0])[0].toFixed(4)} -lon ${(simCenter() || [0, 0])[1].toFixed(4)} -devices 500 -duration 5m`;
}

$('#sim-form').addEventListener('submit', guard(async (e) => {
  e.preventDefault();
  const f = e.target;
  const center = simCenter();
  if (!center) throw new Error('Open the map and centre it where the devices should be');
  const n = Number(f.devices.value);
  if (n > 500 && !confirm(`Start ${n} simulated devices? This loads the server heavily while it runs.`)) return;
  await api('POST', 'api/sim/start', { devices: n, ramp: Number(f.ramp.value), interval: Number(f.interval.value), chat_every: Number(f.chat.value),
    minutes: Number(f.minutes.value), group: f.group.value.trim(), center, radius: Number(f.radius.value) });
  toast(`Simulating ${n} devices`);
  await loadSim();
}));

$('#sim-stop').addEventListener('click', guard(async () => {
  renderSim(await api('POST', 'api/sim/stop'));
  toast('Simulation stopped');
}));

// ---------- events ----------

let events = [];

function timeLeft(iso) {
  const ms = new Date(iso) - Date.now();
  if (ms <= 0) return 'now';
  const h = Math.floor(ms / 3600000), m = Math.floor((ms % 3600000) / 60000);
  return h >= 48 ? `${Math.round(h / 24)} days` : h ? `${h} h ${m} min` : `${m} min`;
}

function renderEvents(list) {
  events = list;
  $('#event-list tbody').innerHTML = list.map((e) => {
    const ended = !!e.ended;
    return `<tr${ended ? ' class="dim"' : ''}>
      <td><strong>${esc(e.name)}</strong>${ended ? ' <span class="pill">ended</span>' : ' <span class="pill ok">active</span>'}
        <div class="muted">group ${esc(e.group)}${e.mission ? ` · mission ${esc(e.mission)}` : ''}</div></td>
      <td>${e.mode === 'shared' ? `shared account <span class="mono">${esc(e.account)}</span>` : `each person signs up${e.max_people ? ` (at most ${e.max_people})` : ''}`}</td>
      <td>${ended ? `${e.removed} erased` : `${e.joined} ${e.mode === 'shared' ? 'account' : 'joined'}${e.online ? ` · <span class="pill ok">${e.online} online</span>` : ''}`}</td>
      <td>${ended ? `ended ${esc(date(e.ended))}<div class="muted">${e.ended_by === 'expired' ? 'expired' : 'by ' + esc(e.ended_by)}</div>` : `${esc(date(e.expires))}<div class="muted">in ${esc(timeLeft(e.expires))}</div>`}</td>
      <td class="actions">${ended ? `<button class="small" data-event-del="${esc(e.id)}">Delete</button>` : `
        <button class="small primary" data-event-qr="${esc(e.id)}">Join QR</button>
        ${e.mode === 'shared' ? `<button class="small" data-event-pkg="${esc(e.account)}" title="Connection data package for the shared account">Package</button>` : ''}
        <button class="small" data-event-extend="${esc(e.id)}">Change end</button>
        <button class="small danger" data-event-end="${esc(e.id)}">End now</button>`}</td></tr>`;
  }).join('') || emptyRow(5, 'No events yet');
}

async function loadEvents() {
  renderEvents(await api('GET', 'api/events'));
}

const localInput = (d) => new Date(d.getTime() - d.getTimezoneOffset() * 60000).toISOString().slice(0, 16);

$('#event-form').addEventListener('change', (e) => {
  if (e.target.name === 'mode') $('#event-max').hidden = e.target.value === 'shared';
});

$('#event-form').addEventListener('submit', guard(async (e) => {
  e.preventDefault();
  const f = e.target;
  const list = await api('POST', 'api/events', { name: f.name.value, mode: f.mode.value, expires: new Date(f.expires.value).toISOString(),
    max_people: Number(f.max.value) || 0, mission: f.mission.checked });
  renderEvents(list);
  f.name.value = '';
  toast('Event created');
  const created = list.find((x) => !x.ended);
  if (created) showEventQR(created);
}));

let qrEvent = null;

function showEventQR(e) {
  qrEvent = e;
  const link = e.mode === 'shared' ? e.enroll_link : e.join_url;
  $('#event-qr-title').textContent = `Join ${e.name}`;
  const box = $('#event-qr');
  box.innerHTML = '';
  if (window.QRCode) new QRCode(box, { text: link, width: 260, height: 260, correctLevel: QRCode.CorrectLevel.M });
  $('#event-qr-text').textContent = e.mode === 'shared'
    ? `Scan with the phone's camera (ATAK installed): ATAK connects as ${e.account}. Until ${date(e.expires)}.`
    : `Scan with the phone's camera: a sign-up page opens; pick a name and password, then scan the ATAK code it shows. Until ${date(e.expires)}.`;
  $('#event-qr-dialog').showModal();
}

$('#event-qr-close').addEventListener('click', () => $('#event-qr-dialog').close());
$('#event-copy').addEventListener('click', guard(async () => {
  await navigator.clipboard.writeText(qrEvent.mode === 'shared' ? qrEvent.enroll_link : qrEvent.join_url);
  toast('Link copied');
}));

// A printable sheet to post at the check-in point.
$('#event-print').addEventListener('click', () => {
  const e = qrEvent;
  const img = $('#event-qr img')?.src || $('#event-qr canvas')?.toDataURL();
  const steps = e.mode === 'shared'
    ? ['Install ATAK (or iTAK) on your phone.', 'Scan this code with the phone\'s camera.', 'ATAK opens and connects you.']
    : ['Install ATAK (or iTAK) on your phone.', 'Scan this code with the phone\'s camera.', 'Pick a username and password on the page that opens.', 'Scan the ATAK code it shows: ATAK connects you.'];
  const w = window.open('', '_blank');
  w.document.write(`<!doctype html><html><head><meta charset="utf-8"><title>${esc(e.name)}</title>
    <style>body{font:16px system-ui,sans-serif;text-align:center;padding:32px;color:#111}h1{margin:0 0 6px}img{width:320px;height:320px;margin:20px}ol{display:inline-block;text-align:left;font-size:18px}.muted{color:#555}img.print-logo{display:block;width:auto;height:72px;max-width:280px;margin:0 auto 16px}</style></head>
    <body>${printLogo()}<h1>${esc(e.name)}</h1><div class="muted">Join the team map</div><img src="${img}" alt="QR code"><ol>${steps.map((s) => `<li>${esc(s)}</li>`).join('')}</ol>
    <p class="muted">Access ends ${esc(date(e.expires))}.</p><script>onload=()=>print()<\/script></body></html>`);
  w.document.close();
  window.translateDOM?.(w.document.body);
});

$('#event-list').addEventListener('click', guard(async (ev) => {
  const d = ev.target.dataset;
  const e = events.find((x) => x.id === (d.eventQr || d.eventExtend || d.eventEnd || d.eventDel));
  if (d.eventPkg) {
    connectPick = d.eventPkg; // the Connect page builds packages; preselect the shared account
    selectTab('connect');
    return;
  }
  if (!e) return;
  if (d.eventQr) showEventQR(e);
  if (d.eventExtend) {
    const v = prompt(`New end for ${e.name} (YYYY-MM-DD HH:MM)`, localInput(new Date(e.expires)).replace('T', ' '));
    if (!v) return;
    renderEvents(await api('PATCH', `api/events/${encodeURIComponent(e.id)}`, { expires: new Date(v.replace(' ', 'T')).toISOString() }));
    toast('End changed');
  }
  if (d.eventEnd && confirm(`End ${e.name} now? Its ${e.joined} account(s) are erased and disconnected, and its group removed. Its mission is kept.`)) {
    renderEvents(await api('POST', `api/events/${encodeURIComponent(e.id)}/end`));
    toast('Event ended');
  }
  if (d.eventDel && confirm(`Delete the record of ${e.name}? Its mission stays.`)) renderEvents(await api('DELETE', `api/events/${encodeURIComponent(e.id)}`));
}));

// The end defaults to tomorrow at this time.
$('#event-form').expires.value = localInput(new Date(Date.now() + 86400000));

// ---------- directory sign-in (LDAP / Active Directory) ----------

function ldapForm() {
  const f = $('#ldap-form');
  return {
    enabled: f.enabled.checked, url: f.url.value, start_tls: f.start_tls.checked, skip_verify: f.skip_verify.checked, ca_pem: f.ca_pem.value,
    bind_dn: f.bind_dn.value, bind_password: f.bind_password.value, base_dn: f.base_dn.value, user_filter: f.user_filter.value,
    group_base_dn: f.group_base_dn.value, groups: f.groups.value.split(',').map((g) => g.trim()).filter(Boolean),
    admin_group: f.admin_group.value, required_group: f.required_group.value,
  };
}

function renderLDAP(r) {
  const f = $('#ldap-form'), s = r.settings;
  f.enabled.checked = s.enabled;
  f.url.value = s.url || '';
  f.start_tls.checked = !!s.start_tls;
  f.skip_verify.checked = !!s.skip_verify;
  f.ca_pem.value = s.ca_pem || '';
  f.bind_dn.value = s.bind_dn || '';
  f.bind_password.value = '';
  f.bind_password.placeholder = r.has_bind_password ? 'unchanged' : '';
  f.base_dn.value = s.base_dn || '';
  f.user_filter.value = s.user_filter || '';
  f.user_filter.placeholder = r.default_filter;
  f.group_base_dn.value = s.group_base_dn || '';
  f.groups.value = s.groups.join(', ');
  f.admin_group.value = s.admin_group || '';
  f.required_group.value = s.required_group || '';
  $('#ldap-fields').hidden = !s.enabled;
  $('#ldap-sync').hidden = !s.enabled;
  $('#ldap-state').innerHTML = s.enabled ? `<span class="pill ok">on</span> <span class="muted">${plural(r.users, 'directory user')}</span>` : '<span class="pill">off</span>';
}

async function loadLDAP() {
  renderLDAP(await api('GET', 'api/ldap'));
}

$('#ldap-form').addEventListener('submit', guard(async (e) => {
  e.preventDefault();
  renderLDAP(await api('PUT', 'api/ldap', ldapForm()));
  toast('Directory sign-in saved');
}));

// The settings show once directory sign-in is ticked.
$('#ldap-form').enabled.addEventListener('change', (e) => { $('#ldap-fields').hidden = !e.target.checked; });

$('#ldap-test').addEventListener('click', async () => {
  const f = $('#ldap-form'), out = $('#ldap-test-result');
  out.className = 'muted';
  out.textContent = 'Testing…';
  try {
    const r = await api('POST', 'api/ldap/test', { settings: ldapForm(), username: f.test_user.value, password: f.test_password.value });
    f.test_password.value = '';
    if (!r.user) {
      out.textContent = 'Connected, and the search account signed in. Enter a user to test a sign-in.';
      return;
    }
    const u = r.user;
    out.innerHTML = `${u.allowed ? '✔ Signed in' : '✖ Password right, but not in the required group'} as <span class="mono">${esc(u.dn)}</span>. `
      + `Directory groups: ${u.all_groups?.length ? esc(u.all_groups.join(', ')) : 'none'}. `
      + `EdgeTAK groups: ${u.groups?.length ? esc(u.groups.join(', ')) : 'none (the anonymous group)'}. ${u.admin ? 'Admin.' : ''}`;
  } catch (ex) {
    out.className = 'error';
    out.textContent = ex.message;
  }
});

$('#ldap-sync').addEventListener('click', guard(async () => {
  renderLDAP(await api('POST', 'api/ldap/sync'));
  loadUsers();
  toast('Directory users synced');
}));

// ---------- lost contact ----------

let lostView = { offline: [] };

async function loadLostContact() {
  if (!allGroups.length) allGroups = await api('GET', 'api/groups');
  lostView = await api('GET', 'api/lost-contact');
  const f = $('#lost-form'), set = lostView.settings;
  f.on.checked = !set.off;
  lostOnChanged();
  f.grace.value = set.grace_minutes;
  f.nopos.value = set.no_position_minutes > 0 ? set.no_position_minutes : 0;
  renderChips('#lost-groups', set.groups);
  renderLostList();
}

function renderLostList() {
  const alerted = new Set(emergencies.filter(isLost).map((e) => e.device_uid));
  $('#lost-list tbody').innerHTML = lostView.offline.map((d) => `<tr>
    <td><strong>${esc(d.callsign)}</strong>${d.username ? `<div class="muted">${esc(d.username)}</div>` : ''}</td>
    <td>${d.signed_off ? '<span class="pill">signed off</span>' : alerted.has(d.uid) ? '<span class="pill warn">lost contact</span>' : '<span class="pill">connection dropped</span>'}</td>
    <td>${esc(date(d.last_seen))} <span class="muted">(${esc(ago(d.last_seen))})</span></td>
    <td class="mono">${d.lat || d.lon ? `${d.lat.toFixed(5)}, ${d.lon.toFixed(5)}` : '—'}</td>
    <td class="actions">${d.lat || d.lon ? `<button class="small" data-lost-map="${esc(d.uid)}">Show on map</button>` : ''}</td></tr>`).join('')
    || emptyRow(5, 'Every device that has connected is still connected');
}

// Off: the options don't apply, and the card says so.
function lostOnChanged() {
  const on = $('#lost-form').on.checked;
  $('#lost-options').disabled = !on;
  $('#lost-options').classList.toggle('dim', !on);
  $('#lost-state').innerHTML = on ? '<span class="pill ok">on</span>' : '<span class="pill">off</span>';
}
$('#lost-form').on.addEventListener('change', lostOnChanged);

$('#lost-form').addEventListener('submit', guard(async (e) => {
  e.preventDefault();
  const f = e.target;
  lostView = await api('PUT', 'api/lost-contact', { off: !f.on.checked, grace_minutes: Number(f.grace.value) || 5,
    no_position_minutes: Number(f.nopos.value) || 0, groups: checkedIn('#lost-groups') });
  renderLostList();
  lostOnChanged();
  toast(f.on.checked ? 'Lost contact settings saved' : 'Lost contact alerts are off; any open ones have ended');
  pollEmergencies().catch(() => {}); // the ended alerts leave the banner and map
}));

// ---------- reports ----------
//
// The ATAK Reports plugin's reports: a filtered list, the details of each
// (the form's answers and attachments), and a Reports layer on the map.

let reports = [];

async function loadReportList() {
  reports = await api('GET', 'api/reports');
  drawReports();
  return reports;
}

async function loadReports() {
  await loadReportList();
  const fill = (sel, values, first) => {
    const el = $(sel), cur = el.value;
    const opts = [...new Set(values.filter(Boolean))].sort((a, b) => a.localeCompare(b));
    el.innerHTML = `<option value="">${esc(first)}</option>` + opts.map((v) => `<option value="${esc(v)}">${esc(v)}</option>`).join('');
    el.value = opts.includes(cur) ? cur : '';
  };
  fill('#report-type', reports.map((r) => r.type), 'All types');
  fill('#report-status', reports.map((r) => r.status), 'Any status');
  $('#report-filters').hidden = !reports.length;
  renderReportRows();
}

function renderReportRows() {
  const q = $('#report-filter').value.trim().toLowerCase(), type = $('#report-type').value, status = $('#report-status').value;
  const shown = reports.filter((r) => (!type || r.type === type) && (!status || r.status === status) &&
    (!q || [r.title, r.callsign, r.description, r.location_description, r.type, r.submitter, ...r.fields.map((f) => f.value)].some((v) => (v || '').toLowerCase().includes(q))));
  $('#report-count').textContent = reports.length && shown.length !== reports.length ? `${shown.length} of ${reports.length} shown` : '';
  $('#report-table tbody').innerHTML = shown.map((r) => `<tr>
    <td><div data-no-i18n><strong>${esc(r.title || r.type || r.id)}</strong>${r.type && r.title ? `<div class="muted">${esc(r.type)}</div>` : ''}</div>
      <div class="row-actions">
        <button class="small" data-report="${esc(r.id)}">Details</button>
        ${r.lat != null ? `<button class="small" data-report-map="${esc(r.id)}">Show on map</button>` : ''}
        <a class="button small" href="/Marti/api/citrap/${encodeURIComponent(r.id)}" download>Download</a>
        <button class="small danger" data-report-del="${esc(r.id)}">Delete</button>
      </div></td>
    <td>${esc(date(r.date_time))}${r.attachments.length ? `<div class="muted">📎 ${r.attachments.length}</div>` : ''}</td>
    <td data-no-i18n>${esc(r.callsign)}${r.submitter && r.submitter !== r.callsign ? `<div class="muted">${esc(r.submitter)}</div>` : ''}</td>
    <td data-no-i18n>${r.status ? `<span class="pill">${esc(r.status)}</span>` : ''}${r.importance ? `<div class="muted">${esc(r.importance)}</div>` : ''}</td>
    <td>${groupPills(r.groups)}</td></tr>`).join('') || emptyRow(5, reports.length ? 'Nothing matches the filter' : 'No reports yet');
}

for (const id of ['#report-filter', '#report-type', '#report-status']) $(id).addEventListener('input', renderReportRows);

function drawReports() {
  if (!reportLayer) return;
  reportLayer.clearLayers();
  for (const r of reports) {
    if (r.lat == null) continue;
    L.circleMarker([r.lat, r.lon], { radius: 8, weight: 2, color: '#fff', fillColor: '#7c4dff', fillOpacity: 0.9 })
      .bindTooltip(`<span data-no-i18n>📋 ${esc(r.title || r.type)}</span>`, { direction: 'right' })
      .on('click', () => showReport(r.id))
      .addTo(reportLayer);
  }
}

function showReport(id) {
  const r = reports.find((x) => x.id === id);
  if (!r) return;
  const url = (a) => `api/reports/${encodeURIComponent(r.id)}/files/${a.name.split('/').map(encodeURIComponent).join('/')}`;
  const isImage = (n) => /\.(jpe?g|png|gif|webp|bmp)$/i.test(n);
  const row = (k, v) => (v ? `<dt>${esc(k)}</dt><dd data-no-i18n>${v}</dd>` : '');
  let section = null;
  const fields = r.fields.map((f) => {
    const head = f.section !== section ? `<tr><th colspan="2">${esc(f.section || '')}</th></tr>` : '';
    section = f.section;
    return `${head}<tr><td class="muted">${esc(f.title)}</td><td>${esc(f.value)}</td></tr>`;
  }).join('');
  $('#report-dialog-title').textContent = r.title || r.type || r.id;
  $('#report-body').innerHTML = `<dl class="kv">
      ${row('Type', esc(r.type))}
      ${row('When', esc(date(r.date_time)) + (r.date_time_description ? ` <span class="muted">${esc(r.date_time_description)}</span>` : ''))}
      ${row('Callsign', esc(r.callsign))}
      ${row('Sent by', esc(r.submitter) + (r.creator_uid ? ` <span class="muted mono">${esc(r.creator_uid)}</span>` : ''))}
      ${row('Location', (r.lat != null ? `${r.lat.toFixed(5)}, ${r.lon.toFixed(5)}` : esc(r.location)) + (r.location_description ? ` <span class="muted">${esc(r.location_description)}</span>` : ''))}
      ${row('Scale', esc(r.event_scale))}
      ${row('Importance', esc(r.importance))}
      ${row('Status', esc(r.status))}
      ${row('Groups', groupPills(r.groups))}
      ${row('Changed', esc(date(r.updated)) + (r.versions > 1 ? ` <span class="muted">${r.versions} versions</span>` : ''))}
    </dl>
    ${r.description ? `<p data-no-i18n>${esc(r.description)}</p>` : ''}
    ${fields ? `<div class="table-wrap" data-no-i18n><table class="report-fields"><tbody>${fields}</tbody></table></div>` : ''}
    ${r.attachments.length ? `<h3>Attachments</h3><div class="report-files" data-no-i18n>${r.attachments.map((a) => isImage(a.name)
      ? `<a href="${url(a)}" target="_blank" rel="noopener"><img src="${url(a)}" alt="${esc(a.name)}" loading="lazy"></a>`
      : `<a class="button small" href="${url(a)}" download>${esc(a.name)} <span class="muted">${bytes(a.size)}</span></a>`).join('')}</div>` : ''}
    <div class="inline-form">
      ${r.lat != null ? `<button type="button" class="small" data-report-map="${esc(r.id)}">Show on map</button>` : ''}
      <a class="button small" href="/Marti/api/citrap/${encodeURIComponent(r.id)}" download>Download</a>
      <span class="spacer"></span>
      <button type="button" class="small danger" data-report-del="${esc(r.id)}">Delete</button>
    </div>`;
  const d = $('#report-dialog');
  if (!d.open) d.showModal();
}

function showReportOnMap(id) {
  const r = reports.find((x) => x.id === id);
  if (!r || r.lat == null) return;
  initMap();
  if (!map) return;
  drawReports();
  reportLayer.addTo(map);
  setMapVisible(true, false);
  map.invalidateSize();
  fittedOnce = true;
  map.setView([r.lat, r.lon], Math.max(map.getZoom(), 15));
}

const reportClick = guard(async (e) => {
  const b = e.target.closest('button');
  if (!b) return;
  if (b.dataset.report) return showReport(b.dataset.report);
  if (b.dataset.reportMap) {
    $('#report-dialog').close();
    return showReportOnMap(b.dataset.reportMap);
  }
  const id = b.dataset.reportDel;
  const r = reports.find((x) => x.id === id);
  if (!r || !confirm(`Delete the report "${r.title || r.type || r.id}"? It is removed from the server and from the plugin's search; copies already on devices stay.`)) return;
  await api('DELETE', `api/reports/${encodeURIComponent(id)}`);
  $('#report-dialog').close();
  toast('Report deleted');
  loadReports();
});
$('#report-table').addEventListener('click', reportClick);
$('#report-body').addEventListener('click', reportClick);

$('#lost-list').addEventListener('click', (e) => {
  const d = lostView.offline.find((x) => x.uid === e.target.dataset.lostMap);
  if (d) showEmergencyOnMap({ lat: d.lat, lon: d.lon });
});

let emergencyTimer = null;
function watchEmergencies() {
  clearInterval(emergencyTimer);
  pollEmergencies().catch(() => {});
  emergencyTimer = setInterval(() => pollEmergencies().catch(() => {}), 3000);
}

start();
