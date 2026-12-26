'use strict';

const $ = (sel, root = document) => root.querySelector(sel);
const $$ = (sel, root = document) => Array.from(root.querySelectorAll(sel));

const state = {
  token: localStorage.getItem('croon.token') || '',
  contentType: localStorage.getItem('croon.contentType') === 'music' ? 'music' : 'audiobook',
  musicTab: 'songs',
  musicQuery: '',
  musicSource: '',
  shelfQuery: '',
  playback: null,
  playQueue: null,
  queueIndex: -1,
  playMode: 'sequence',
  member: null,
  works: [],
  shelfSources: [],
  shelfSource: "",
  collections: [],
  editMode: false,
  selected: new Set(),
  current: null,
  currentDetail: null,
  tracks: [],
  readMarks: new Set(),
  chapterEdit: false,
  // 编辑章节时的草稿：顺序和标题先改在本地，点「完成」才提交。
  chapterDraft: null,
  detailCollections: [],
  index: 0,
  position: null,
  saveTimer: null,
  seeking: false,
  logTimer: null,
};

/* ---------- 工具 ---------- */

function esc(value) {
  return String(value ?? '').replace(/[&<>"']/g, (c) => ({
    '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#39;',
  }[c]));
}

function fmtDur(ms) {
  if (!ms || ms < 0) return '--:--';
  const total = Math.floor(ms / 1000);
  const h = Math.floor(total / 3600);
  const m = Math.floor((total % 3600) / 60);
  const s = total % 60;
  const pad = (n) => String(n).padStart(2, '0');
  return h > 0 ? `${h}:${pad(m)}:${pad(s)}` : `${m}:${pad(s)}`;
}

// 章节一律显示「第 N 集」，有总数时显示「第 N/总 集」，不再露出文件名。
function chapterNo(track, index) { return track && track.ordinal > 0 ? track.ordinal : index + 1; }
function chapterText(no, total) {
  if (!no || no <= 0) return '';
  return tr("第 {0} 集", total >= no ? no + '/' + total : no);
}
// 只折叠与演播字段一致的标题后缀，编辑、搜索和刮削仍使用原始标题。
function bookDisplayTitle(work) {
  const title = work.title || '';
  if (work.content_type === 'music' || !work.narrator?.trim()) return title;
  const suffix = title.match(/^(.+)\s*[-—–|｜丨]\s*(?:演播[：:]?\s*)?([^—–|｜丨]+)$/u);
  const normalize = value => value.replace(/[、,&，＆/\s]+/gu, '、').replace(/^、|、$/g, '');
  return suffix && normalize(suffix[2]) === normalize(work.narrator) ? suffix[1].trim() : title;
}

const creditIcons = {
  author: '<circle cx="12" cy="7" r="4"/><path d="M4 20v-1c0-4 5-6 8-6s8 2 8 6v1a1 1 0 0 1-1 1H5a1 1 0 0 1-1-1"/>',
  narrator: '<rect x="9" y="2" width="6" height="13" rx="3"/><path d="M5 11a7 7 0 0 0 14 0M12 18v4" fill="none" stroke="currentColor" stroke-width="2.2" stroke-linecap="round"/>',
  chapters: '<path d="M3 5h11v2H3zm0 5h11v2H3zm0 5h7v2H3zm14-10h5v3h-3v9a3.5 3.5 0 1 1-2-3.16z"/>',
  duration: '<path d="M12 3a9 9 0 1 0 0 18 9 9 0 0 0 0-18M12 7v5l3 2" fill="none" stroke="currentColor" stroke-width="2" stroke-linecap="round"/>',
};

function bookCredits(work, compact = false) {
  const parts = [];
  function add(icon, label, value) {
    if (!value) return;
    parts.push(`<span class="book-credit" title="${esc(label)} · ${esc(value)}">
      <svg viewBox="0 0 24 24" role="img" aria-label="${esc(label)}">${creditIcons[icon]}</svg>
      <span>${esc(value)}</span></span>`);
  }
  add('author', tr("作者"), work.author?.trim());
  add('narrator', tr("演播"), work.narrator?.trim());
  if (work.track_count != null) add('chapters', tr("章节"), tr("{0} 章", work.track_count));
  if (!compact && work.total_ms > 0) add('duration', tr("时长"), fmtDur(work.total_ms));
  return parts.length ? `<span class="book-credits${compact ? ' compact' : ''}">${parts.join('')}</span>` : '';
}

function playbackSource(pos) {
  const platform = pos?.platform?.trim() || '';
  const name = pos?.device_name?.trim() || '';
  const legacyVSCode = name.toLowerCase() === 'vs code';
  const type = pos?.client_type?.trim().toLowerCase() || (legacyVSCode ? 'vscode' : '');
  const device = [platform, legacyVSCode && type === 'vscode' ? '' : name].filter(Boolean).join(' · ');
  return { platform, type, device };
}

function playbackIcons({ platform, type, device }) {
  const paths = {
    windows: '<path d="M3 5l8-1v7H3zm10-1 8-1v8h-8zM3 13h8v7l-8-1zm10 0h8v8l-8-1z" fill="currentColor" stroke="none"/>',
    mac: '<rect x="5" y="5" width="14" height="11" rx="1.5"/><path d="M3 19h18"/>',
    android: '<path d="m8 7-2-3m10 3 2-3M4 18v-3a8 8 0 0 1 16 0v3zm4-4h.01m8 0h.01"/>',
    linux: '<rect x="4" y="5" width="16" height="11" rx="1.5"/><path d="M9 20h6M12 16v4"/>',
    web: '<circle cx="12" cy="12" r="8.5"/><path d="M3.5 12h17M12 3.5c2.5 2.5 2.5 14.5 0 17M12 3.5c-2.5 2.5-2.5 14.5 0 17"/>',
  };
  const key = platform.toLowerCase();
  const drawing = /^(iphone|ipad|ios|harmonyos)$/.test(key)
    ? '<rect x="7" y="3" width="10" height="18" rx="2.5"/><path d="M11 18h2"/>'
    : Object.hasOwn(paths, key) ? paths[key] : paths.linux;
  function glyph(label, drawing) {
    return `<svg class="device-icon" viewBox="0 0 24 24" role="img" aria-label="${esc(label)}"><title>${esc(label)}</title>${drawing}</svg>`;
  }
  const clients = {
    croon: ['沐声', 'icon.png'],
    vscode: ['VS Code', 'vscode.svg'],
    jetbrains: ['JetBrains', 'jetbrains.svg'],
  };
  const app = Object.hasOwn(clients, type) ? clients[type] : null;
  return glyph(device || tr("未知设备"), drawing) + (app
    ? `<img class="playback-client-icon" src="${app[1]}" alt="${app[0]}" title="${app[0]}">`
    : glyph(tr("未知播放应用"), '<rect x="4" y="4" width="6" height="6" rx="1"/><rect x="14" y="4" width="6" height="6" rx="1"/><rect x="4" y="14" width="6" height="6" rx="1"/><rect x="14" y="14" width="6" height="6" rx="1"/>'));
}

function durText(ms) {
  const min = Math.round((ms || 0) / 60000);
  return min >= 60 ? tr("{0} 小时 {1} 分钟", Math.floor(min / 60), min % 60) : tr("{0} 分钟", min);
}
// 保留日期间隔，连接实际有收听记录的日期。
function trendHTML(stats) {
  const days = (stats && stats.days) || [];
  const period = Math.min(90, Math.max(1, stats?.period_days || 30));
  const byDate = new Map(days.map((d) => [d.date, d.listened_ms || 0]));
  const today = new Date();
  const series = [];
  for (let i = period - 1; i >= 0; i--) {
    const d = new Date(today.getFullYear(), today.getMonth(), today.getDate() - i);
    const key = d.getFullYear() + '-' + String(d.getMonth() + 1).padStart(2, '0') + '-' + String(d.getDate()).padStart(2, '0');
    series.push({ key, ms: byDate.get(key) || 0 });
  }
  const max = Math.max(...series.map((p) => p.ms));
  if (!max) return `<p class="muted compact-empty">${htmlText("暂无收听统计")}</p>`;
  const W = 600, H = 120, pad = 6;
  const x = (i) => pad + (series.length === 1 ? (W - pad * 2) / 2 : (W - pad * 2) * i / (series.length - 1));
  const y = (ms) => H - pad - (H - pad * 2) * ms / max;
  const points = series.flatMap((p, i) => p.ms > 0
    ? [{ ...p, x: x(i).toFixed(1), y: y(p.ms).toFixed(1) }]
    : []);
  const path = points.map((p, i) => `${i ? 'L' : 'M'}${p.x} ${p.y}`).join(' ');
  const area = points.length > 1
    ? `<path fill="url(#home-trend-fill)" d="${path} L${points.at(-1).x} ${y(0)} L${points[0].x} ${y(0)} Z"/>`
    : '';
  const dots = points.map(p => `<circle cx="${p.x}" cy="${p.y}" r="3"><title>${esc(p.key + ' · ' + durText(p.ms))}</title></circle>`).join('');
  return `<figure class="trend"><svg viewBox="0 0 ${W} ${H}" preserveAspectRatio="none" role="img" aria-label="${htmlText("收听趋势")}">`
    + `<defs><linearGradient id="home-trend-fill" gradientUnits="userSpaceOnUse" x1="0" x2="0" y1="${pad}" y2="${y(0)}"><stop stop-color="var(--accent)" stop-opacity=".28"/><stop offset="1" stop-color="var(--accent)" stop-opacity="0"/></linearGradient></defs>`
    + [0, 1, 2].map((g) => `<line x1="0" x2="${W}" y1="${pad + (H - pad * 2) * g / 2}" y2="${pad + (H - pad * 2) * g / 2}"/>`).join('')
    + `${area}<path class="trend-stroke" d="${path}"/>${dots}</svg><figcaption><span>${esc(series[0].key.slice(5))}</span><span>${esc(series[series.length - 1].key.slice(5))}</span></figcaption></figure>`;
}

let toastTimer = null;
function toast(msg) {
  const el = $('#toast');
  el.textContent = msg;
  el.hidden = false;
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => { el.hidden = true; }, 2600);
}

/* ---------- 请求 ---------- */

async function api(path, opts = {}) {
  const headers = Object.assign({}, opts.headers);
  headers['Accept-Language'] = croonLanguage;
  if (state.token) headers.Authorization = 'Bearer ' + state.token;

  let body = opts.body;
  if (body && !(body instanceof FormData)) {
    headers['Content-Type'] = 'application/json';
    body = JSON.stringify(body);
  }

  // 相对路径：直连端口时从 / 解析，经 fnOS 网关时靠页面里的 <base> 解析到前缀下。
  const url = path.startsWith('/') ? path.slice(1) : path;
  const res = await fetch(url, { method: opts.method || 'GET', headers, body, signal: opts.signal });

  if (res.status === 401 && path !== '/session') {
    logout();
    throw new Error(tr("登录已过期"));
  }
  if (!res.ok) {
    let msg = tr("请求失败 ({0})", (res.status));
    try {
      const data = await res.json();
      if (data && data.error && data.error.message) msg = data.error.message;
    } catch (_) { /* 非 JSON 响应 */ }
    throw Object.assign(new Error(msg), { status: res.status });
  }
  if (res.status === 204) return null;

  const type = res.headers.get('content-type') || '';
  return type.includes('json') ? res.json() : res.text();
}

// apiRaw 发原始字节（上传 .wasm、封面用），不走 JSON.stringify。
async function apiRaw(path, method, body, contentType) {
  const url = path.startsWith('/') ? path.slice(1) : path;
  const headers = {
    Authorization: 'Bearer ' + state.token,
    'Accept-Language': croonLanguage,
  };
  // 交给浏览器自己带 multipart 边界。
  if (contentType) headers['Content-Type'] = contentType;
  const res = await fetch(url, {
    method,
    headers,
    body,
  });

  if (res.status === 401) {
    logout();
    throw new Error(tr("登录已过期"));
  }
  if (!res.ok) {
    let msg = tr("请求失败 ({0})", (res.status));
    try {
      const data = await res.json();
      if (data && data.error && data.error.message) msg = data.error.message;
    } catch (_) { /* 非 JSON 响应 */ }
    throw new Error(msg);
  }
  return res.status === 204 ? null : res.json();
}

/* ---------- 登录 ---------- */

function showLogin() {
  $('#shell').hidden = true;
  $('#player').hidden = true;
  $('#login-view').hidden = false;
  $('#handle').focus();
}

function logout() {
  musicLibraryAbort?.abort();
  musicSongsSnapshot = null;
  musicSourcesSnapshot = null;
  bookShelfSnapshot = null;
  musicTabSnapshots.clear();
  musicLibraryRevision = null;
  musicRevisionAvailable = true;
  artistListRoute = null;
  shelfScroll.clear();
  closePodcastPlayback();
  clearSleepTimer();
  $('#sleep-dialog')?.close();
  $('#now-playing')?.close();
  stopLogFollow();
  clearScrapeProgress();
  delete $('#view-plugins').dataset.activePane;
  delete $('#settings-content').dataset.activePane;
  history.replaceState(null, '');
  state.token = '';
  state.member = null;
  homeSelections.clear();
  state.current = null;
  state.currentDetail = null;
  state.tracks = [];
  state.playback = null;
  state.playQueue = null;
  ++playbackRequest;
  clearPendingPlayback();
  setPlayerLoading(false);
  localStorage.removeItem('croon.token');
  stopSaving();
  $('#audio').pause();
  $('#audio').removeAttribute('src');
  if (navigator.mediaSession) navigator.mediaSession.metadata = null;
  showLogin();
}

async function bootstrap() {
  if (!state.token) return showLogin();

  try {
    state.member = await api('/me');
  } catch (_) {
    return logout();
  }

  $('#login-view').hidden = true;
  $('#shell').hidden = false;
  $('#me-name').textContent = state.member.display_name || state.member.handle;
  $('#nav-library').hidden = !state.member.admin;
  $('#nav-plugins').hidden = !state.member.admin;

  try {
    const about = await api('/about');
    $('#me-version').textContent = 'v' + about.version;
  } catch (_) { /* 旧版服务端没有 /about，忽略 */ }

  const savedRoute = history.state?.croon;
  if (history.state?.playing) history.replaceState({ croon: savedRoute }, '');
  if (savedRoute) await restoreRoute(savedRoute);
  else await loadHome();
}

$('#login-form').addEventListener('submit', async (e) => {
  e.preventDefault();
  const err = $('#login-error');
  err.textContent = '';

  try {
    const data = await api('/session', {
      method: 'POST',
      body: { handle: $('#handle').value.trim(), secret: $('#secret').value },
    });
    state.token = data.token;
    localStorage.setItem('croon.token', data.token);
    $('#secret').value = '';
    await bootstrap();
  } catch (ex) {
    err.textContent = ex.message;
  }
});

$('#logout').addEventListener('click', logout);

/* ---------- 视图切换 ---------- */

let currentRoute;
let restoringRoute = false;
let pendingRoute;
let routeReplay = Promise.resolve();
const shelfScroll = new Map();

function shelfScrollKey(route) {
  if (route?.view !== 'shelf') return null;
  if (route.type === 'audiobook') return JSON.stringify([route.type, route.series, route.source, route.q || '']);
  if (route.tab === 'artists') return JSON.stringify([route.type, route.tab, route.source, route.q || '']);
  return null;
}

function restoreShelfScroll() {
  const top = shelfScroll.get(shelfScrollKey(currentRoute));
  if (top != null) window.scrollTo(0, top);
}

function sameRoute(a, b) {
  return JSON.stringify(a) === JSON.stringify(b);
}

function showView(name, params = {}) {
  const previousView = state.view;
  if (name !== 'shelf' || state.contentType !== 'music') musicLibraryAbort?.abort();
  for (const view of ['home', 'shelf', 'favorites', 'playlists', 'recent', 'detail', 'logs', 'diagnostics', 'podcasts', 'library', 'plugins', 'admin']) {
    $('#view-' + view).hidden = view !== name;
  }
  if (name !== 'logs') stopLogFollow();

  // 搜索只对内容页有意义：设置、管理、日志、诊断这些页面不该常驻一个搜索框。
  // 媒体库和播客都保留搜索框，切换内容类型时顶栏高度保持一致。
  const search = $('#search');
  const searchable = !['library', 'plugins', 'admin', 'logs', 'diagnostics'].includes(name);
  search.hidden = !searchable;
  $('#book-layout').hidden = name !== 'shelf' || state.contentType !== 'audiobook';
  syncBookLayoutButton();
  // 回到媒体库时把输入框回填成当前内容类型正在用的搜索词。
  if (name === 'shelf' &&
      (document.activeElement !== search || previousView !== name || currentRoute?.type !== state.contentType)) {
    search.value = (state.contentType === 'music' ? state.musicQuery : state.shelfQuery) || '';
  } else if (name === 'podcasts') {
    search.value = podcastQuery || '';
  }
  // 没有搜索栏的页面，吸顶标题要贴到最顶部，否则会留一条缝让内容钻出来。
  document.body.classList.toggle('no-topbar', !searchable);
  if (!searchable && document.activeElement === search) search.blur();

  $$('#nav button').forEach(b => b.classList.toggle('active', b.dataset.view === name));
  // 底部导航只有三格：首页、媒体库，其余都算在「设置」里。
  const navTab = name === 'home' ? 'home'
    : ['shelf', 'detail', 'podcasts'].includes(name) ? 'shelf' : 'more';
  $$('#mobile-nav button').forEach(b => b.classList.toggle('active', b.dataset.nav === navTab));
  state.view = name;
  // 切换视图时回到顶部，避免沿用上一个页面的滚动位置造成跳动。
  if (previousView && previousView !== name) window.scrollTo(0, 0);
  const route = { view: name, type: state.contentType, ...params };
  const previous = history.state?.croon;
  currentRoute = route;
  if (restoringRoute || sameRoute(previous, route)) return;
  const editSearch = route.q && previous?.q && route.view === previous.view && route.tab === previous.tab;
  if (!previous || editSearch) history.replaceState({ croon: route }, '');
  else history.pushState({ croon: route }, '');
}

async function restoreRoute(route) {
  if (!state.member) return;
  if (!state.member.admin && ['logs', 'diagnostics', 'library', 'plugins'].includes(route.view)) {
    route = { view: 'home', type: route.type };
  }
  if (sameRoute(route, currentRoute)) return;
  restoringRoute = true;
  try {
    state.contentType = route.type === 'music' ? 'music' : 'audiobook';
    state.shelfSource = route.source || '';
    if (state.contentType === 'music') state.musicSource = route.source || '';
    if (route.view === 'detail') await openWork(route.id, route.fromShelf);
    else if (route.view === 'shelf') {
      if (route.album) await openMusicAlbum(route.album, null, route.albumFrom);
      else if (route.series) {
        state.collections = (await api('/collections')).collections;
        await openSeries(route.series);
      } else if (state.contentType === 'music') {
        state.musicQuery = route.q || '';
        await loadMusicLibrary(route.tab || 'songs', route.artist ?? null, false, route.artistView);
        if (route.musicPlaylist) await openMusicPlaylist(route.musicPlaylist);
      } else if (route.q) await searchBooks(route.q);
      else await loadShelf();
    } else if (route.view === 'playlists') {
      await loadPlaylists();
      if (route.playlist) await openPlaylist(route.playlist);
    } else if (route.view === 'podcasts') await loadPodcasts(route.feedID, route.offset);
    else if (route.view === 'logs') loadLogs(route.category);
    else await (viewLoaders[route.view] || loadHome)();
    restoreShelfScroll();
  } catch (ex) {
    toast(ex.message);
    await loadHome();
  } finally {
    restoringRoute = false;
  }
  if (!sameRoute(history.state?.croon, currentRoute) && !pendingRoute) {
    history.replaceState({ croon: currentRoute }, '');
  }
}

const viewLoaders = {
  home: loadHome, shelf: loadShelf, favorites: loadFavorites, playlists: loadPlaylists,
  recent: loadRecent, podcasts: loadPodcasts, library: loadLibrary, plugins: loadPlugins, admin: loadAdmin,
  diagnostics: loadDiagnostics,
};

window.addEventListener('popstate', event => {
  if (!state.member) return;
  cancelGlobalSearch();
  pendingRoute = event.state || { croon: { view: 'home', type: state.contentType } };
  if (!event.state?.musicQueue && nowMusicQueue.open) nowMusicQueue.close();
  if (!event.state?.playing && nowPlaying.open) nowPlaying.close();
  routeReplay = routeReplay.catch(() => {}).then(async () => {
    if (!pendingRoute) return;
    const { croon, playing } = pendingRoute;
    pendingRoute = null;
    await restoreRoute(croon || { view: 'home', type: state.contentType });
    if (!pendingRoute && playing && history.state?.playing) {
      if (state.playback) {
        openNowPlaying();
        if (history.state?.musicQueue) showNowMusicQueue();
      } else history.replaceState({ croon: currentRoute }, '');
    }
  });
});

function activateView(view) {
  cancelGlobalSearch();
  ++recentRequest;
  ++musicLibraryRequest;
  musicLibraryAbort?.abort();
  viewLoaders[view]().catch(ex => toast(ex.message));
}

$$('#nav button').forEach(btn => {
  btn.addEventListener('click', () => activateView(btn.dataset.view));
});

/* ---------- 窄屏底部导航 ---------- */

// 窄屏底部只留首页、媒体库和设置；其余入口收进「设置」弹出的面板，
// 内容直接从侧栏按钮克隆，管理员可见性和翻译都不用再维护一份。
function openMoreSheet() {
  const sheet = $('#more-sheet');
  const list = $('#more-list');
  if (!sheet || !list) return;
  const items = $$('#nav button').filter(btn => !btn.hidden && !['home', 'shelf'].includes(btn.dataset.view));
  // 底部已经有一个「设置」，里面这一项是完整的设置页，换个名字免得重复。
  const label = (btn) => btn.dataset.view === 'admin'
    ? htmlText("系统设置")
    : esc(btn.querySelector('span')?.textContent ?? '');
  list.innerHTML = `
    <div class="more-sheet-head">
      <span>${state.member?.handle ? esc(state.member.handle) : htmlText("更多")}</span>
      <button type="button" class="ghost" data-action="logout">${htmlText("退出")}</button>
    </div>` + items.map(btn => `
    <button type="button" data-view="${btn.dataset.view}"${btn.classList.contains('active') ? ' class="active"' : ''}>
      ${btn.querySelector('svg')?.outerHTML ?? ''}<span>${label(btn)}</span>
    </button>`).join('');
  $$('button[data-view]', list).forEach(btn => {
    btn.addEventListener('click', () => {
      sheet.close();
      activateView(btn.dataset.view);
    });
  });
  $('button[data-action="logout"]', list).addEventListener('click', () => {
    if (!confirm(tr("确定退出登录？"))) return;
    sheet.close();
    logout();
  });
  sheet.showModal();
}

// 底部导航只在窄屏出现。面板开着时把窗口拉宽，桌面侧栏已经够用，
// 留着这个弹层只会挡住内容。
const wideWindow = window.matchMedia('(width >= 800px)');
wideWindow.addEventListener('change', () => {
  const sheet = $('#more-sheet');
  if (wideWindow.matches && sheet?.open) sheet.close();
});

$$('#mobile-nav button').forEach(btn => {
  btn.addEventListener('click', () => {
    if (btn.dataset.nav === 'more') return openMoreSheet();
    activateView(btn.dataset.nav);
  });
});

$('#more-sheet')?.addEventListener('click', event => {
  // 点面板外的遮罩关闭，和原生底部弹层手感一致。
  if (event.target === event.currentTarget) event.currentTarget.close();
});

// 点页面标题回到顶部。标题在桌面端是吸顶的，长列表滚下去以后
// 想回顶部不用一路往上拖。
document.addEventListener('click', event => {
  if (!event.target.closest?.('.page-heading h1')) return;
  window.scrollTo({ top: 0, behavior: 'smooth' });
});

/* ---------- 主页 ---------- */

async function listAll(path, key, params = {}, signal, expectedTotal = 0, onFirstPage) {
  const result = [];
  const trackIDs = key === 'tracks' ? new Set() : null;
  let offset = 0;
  while (true) {
    const query = new URLSearchParams({ ...params, limit: '200', offset: String(offset) });
    const data = await api(`${path}?${query}`, { signal });
    const rows = data[key] || [];
    const before = result.length;
    for (const row of rows) {
      if (trackIDs?.has(row.id)) continue;
      trackIDs?.add(row.id);
      result.push(row);
    }
    if (offset === 0 && rows.length) onFirstPage?.(result.slice());
    offset += rows.length;
    const total = Math.max(data.total || 0, expectedTotal);
    if (result.length === before || (total ? offset >= total : rows.length < 200)) return result;
  }
}

function modeSwitch() {
  const types = [['audiobook', "有声书"], ['music', "音乐"]];
  const selected = state.contentType;
  return `<div class="mode-switch" role="group" aria-label="${htmlText("内容类型")}">
    ${types.map(([type, label]) => `<button type="button" data-mode="${type}" class="${type === selected ? 'active' : ''}" aria-pressed="${type === selected}">${htmlText(label)}</button>`).join('')}
  </div>`;
}

function libraryHeading(selected = state.contentType) {
  const types = [['audiobook', "有声书"], ['music', "音乐"], ['podcasts', "播客"]];
  return `<div class="page-heading library-heading"><h1>${htmlText("媒体库")}</h1>
    <div class="mode-switch" role="group" aria-label="${htmlText("内容类型")}">${types.map(([type, label]) =>
      `<button type="button" data-mode="${type}" class="${type === selected ? 'active' : ''}" aria-pressed="${type === selected}">${htmlText(label)}</button>`).join('')}</div>
  </div>`;
}

function bindMode(root, load) {
  const selectMode = type => {
    if (type === 'podcasts') {
      loadPodcasts().catch(ex => toast(ex.message));
      return;
    }
    cancelGlobalSearch();
    state.contentType = type;
    localStorage.setItem('croon.contentType', state.contentType);
    window.scrollTo(0, 0);
    const request = root.id === 'view-shelf'
      ? loadShelf({ showCached: true })
      : (load || (state.view === 'home' ? loadHome : loadShelf))();
    request.catch(ex => toast(ex.message));
  };
  $$('[data-mode]', root).forEach(button => button.addEventListener('click', () => {
    if (button.getAttribute('aria-pressed') !== 'true') selectMode(button.dataset.mode);
  }));
}

function homeResumeHTML(item, music, chapter = '') {
  if (!item) return `<div class="home-empty"><strong>${htmlText("从喜欢的声音开始")}</strong><p>${htmlText("还没有播放记录，去媒体库看看吧。")}</p><button id="home-library" class="primary">${htmlText("浏览媒体库")}</button></div>`;
  const title = music ? item.song?.title || item.work.title : bookDisplayTitle(item.work);
  const subtitle = music ? item.song?.artist || item.work.author || tr("未知歌手")
    : chapter || item.work.author || tr("未知作者");
  return `<div class="home-continue">${recentCover(item, 'cover home-cover')}<div class="home-continue-body">
    <span class="home-kicker">${htmlText("{0} · 继续播放", music ? tr("音乐") : tr("有声书"))}</span>
    <h2>${esc(title)}</h2><p>${esc(subtitle)}</p><span>${htmlText("上次播放至 {0}", fmtDur(item.position?.offset_ms))}</span>
    </div><button id="resume-btn" class="home-play" aria-label="${htmlText("继续播放")}">▶</button></div>`;
}

const homeSelections = new Map();

function currentHomeItem(type) {
  const playback = displayedPlayback();
  if (playback?.work.content_type !== type) return null;
  const track = playback.tracks[playback.index];
  return {
    work: playback.work,
    song: type === 'music' ? playingSong(playback) : null,
    chapter_ordinal: track.ordinal,
    position: {offset_ms: pendingPlayback ? 0 : Math.round(audio.currentTime * 1000)},
  };
}

function currentHomeSong() { return currentHomeItem('music'); }

function syncHomeMusicButton() {
  if (state.contentType !== 'music') return;
  const button = $('#resume-btn', $('#view-home'));
  if (!button || !currentHomeSong()) return;
  button.disabled = pendingPlayback !== null;
  button.classList.toggle('is-loading', button.disabled);
  button.textContent = button.disabled || audio.paused ? '▶' : '⏸';
  button.setAttribute('aria-label', tr(button.disabled ? "加载中…" : audio.paused ? "继续播放" : "暂停"));
}

function updateHomePlayback() {
  if (currentRoute?.view !== 'home') return;
  const type = state.contentType;
  const music = type === 'music';
  const item = currentHomeItem(type) || homeSelections.get(type);
  const root = $('#view-home');
  const card = $('.home-continue, .home-empty', root);
  if (!card) return;
  card.outerHTML = homeResumeHTML(item, music, item ? chapterText(item.chapter_ordinal, item.work.track_count) : '');
  const resume = $('#resume-btn', root);
  if (resume) {
    resume.disabled = pendingPresentation?.work.content_type === type;
    resume.onclick = () => resumeItem(item);
  }
  $('#home-library', root)?.addEventListener('click', () => loadShelf().catch(ex => toast(ex.message)));
  const open = $('#home-open', root);
  if (item && open) open.onclick = () => openWork(item.work.id);
  syncHomeMusicButton();
}

// 首页问候语与随机文案；客户端使用同一套规则，保证两端显示一致。
const homeTaglines = [
  "沐声，听见喜欢。",
  "沐声，把世界调小一点。",
  "沐声，让喜欢有声。",
  "沐声，戴上耳机，放松一下。",
  "沐声，把时间留给自己。",
  "沐声，给心情放个假。",
];

function homeGreeting(hour = new Date().getHours()) {
  if (hour < 5 || hour >= 23) return tr("晚上好");
  if (hour < 11) return tr("早上好");
  if (hour < 13) return tr("中午好");
  if (hour < 18) return tr("下午好");
  return tr("晚上好");
}

async function loadHome() {
  const type = state.contentType;
  const [recent, works, songs, activity, stats, nextSeries] = await Promise.all([
    api(`/recent?limit=8&content_type=${type}`),
    api(`/works?limit=1&content_type=${type}`),
    type === 'music' ? api('/music/songs?limit=1') : Promise.resolve(null),
    // 带章节序号的收听记录；旧服务端没有这个接口时退回 /recent。
    type === 'music' ? Promise.resolve(null)
      : api('/history/activity?limit=6&group_by=work&content_type=audiobook').catch(() => null),
    api(`/history/statistics?content_type=${type}&days=30&utc_offset=${-new Date().getTimezoneOffset()}`).catch(() => null),
    type === "audiobook" ? api("/collections/continue").catch(() => null) : null,
  ]);
  if (type !== state.contentType) return;
  const chapters = new Map(((activity && activity.items) || []).map((row) => [row.work.id, row.chapter_ordinal]));
  const chapterOf = (row) => music ? '' : chapterText(row.chapter_ordinal || chapters.get(row.work.id), row.work.track_count);
  const root = $('#view-home');
  const music = type === 'music';
  const remote = (recent.items || [])[0];
  const remembered = homeSelections.get(type);
  if (!remembered || (remote?.position?.touched_at &&
      Date.parse(remote.position.touched_at) > (remembered.selectedAt || 0))) {
    homeSelections.set(type, remote);
  }
  const item = currentHomeItem(type) || homeSelections.get(type);
  const greeting = homeGreeting();
  const tagline = tr(homeTaglines[Math.floor(Math.random() * homeTaglines.length)]);
  root.innerHTML = `<div class="page-heading home-heading"><div class="home-greeting-block"><h1 class="home-greeting">${htmlText("{0}，欢迎回来", greeting)}</h1><p class="home-tagline">${esc(tagline)}</p></div>${modeSwitch()}</div>
    <div class="section-heading"><h2>${music ? tr("最近播放") : tr("继续收听")}</h2>${item ? "<button class=\"text-button\" id=\"home-open\">" + htmlText("打开作品 →") + "</button>" : ''}</div>
    <div class="home-feature">
      ${homeResumeHTML(item, music, item && !music ? chapterOf(item) : '')}
      <div class="home-summary"><h3>${htmlText("你的{0}", (music ? tr("音乐") : tr("有声书")))}</h3><strong>${music ? songs.total : works.total}</strong><span>${music ? tr("首歌曲") : tr("部作品")}</span><p>${music ? tr("{0} 张专辑", (works.total)) : tr("在媒体库中继续发现")}</p></div>
    </div>
    <div class="section-heading"><h2>${htmlText(music ? "最近播放" : "最近收听")}</h2><button class="text-button" id="home-recent">${htmlText("查看全部 →")}</button></div>
    ${recent.items.length ? `<div class="home-recent">${recent.items.slice(0, 3).map((row, index) => `<button class="recent-card" data-recent="${index}">${recentCover(row, 'cover recent-cover', 'span')}<span><strong>${esc(row.song?.title || bookDisplayTitle(row.work))}</strong><small>${esc(row.song ? recentCaption(row) : ([row.work.narrator, chapterOf(row)].filter(Boolean).join(' · ') || row.work.author || tr("未知作者")))}</small><small>${playbackIcons(playbackSource(row.position))}${fmtDur(row.position?.offset_ms)}</small></span></button>`).join('')}</div>` : "<p class=\"empty compact-empty\">" + htmlText("开始播放后，最近内容会显示在这里。") + "</p>"}
    ${nextSeries?.works?.length ? `<div class="section-heading"><h2>${htmlText("系列下一部")}</h2></div>
      <div class="home-recent">${nextSeries.works.map(work => `<button class="recent-card" data-work="${work.id}">${coverHTML(work, 'cover recent-cover')}<span><strong>${esc(bookDisplayTitle(work))}</strong><small>${esc(work.narrator || work.author)}</small></span></button>`).join('')}</div>` : ''}
    <div class="section-heading"><h2>${htmlText("收听统计")}</h2></div>
    <div class="home-trend">${trendHTML(stats)}</div>
    <div class="section-heading"><h2>${htmlText("继续探索")}</h2></div><div class="explore-grid"><button data-explore="audiobook"><strong>${htmlText("▦　我的有声书")}</strong><span>${htmlText("浏览作品与系列")}</span></button><button data-explore="music"><strong>${htmlText("♫　我的音乐")}</strong><span>${htmlText("浏览歌曲、专辑和歌手")}</span></button></div>`;
  bindMode(root);
  $('#home-recent', root).addEventListener('click', () => loadRecent().catch((ex) => toast(ex.message)));
  $('#home-library', root)?.addEventListener('click', () => loadShelf().catch((ex) => toast(ex.message)));
  const open = $('#home-open', root);
  if (open) open.onclick = () => openWork(item.work.id);
  $('#resume-btn', root)?.addEventListener('click', () => resumeItem(item));
  syncHomeMusicButton();
  $$('[data-work]', root).forEach((el) => el.addEventListener('click', () => openWork(Number(el.dataset.work))));
  bindRecentRows(root, recent.items);
  $$('[data-explore]', root).forEach((el) => el.addEventListener('click', () => { state.contentType = el.dataset.explore; localStorage.setItem('croon.contentType', state.contentType); loadShelf().catch((ex) => toast(ex.message)); }));
  showView('home');
}

let shelfRequest = 0;
let bookShelfSnapshot = null;

async function loadShelf({ navigate = true, q = navigate ? '' : state.shelfQuery, originRoute, showCached = false } = {}) {
  if (state.contentType === 'music') return loadMusicLibrary(undefined, null, false, undefined, null, showCached);
  const request = ++shelfRequest;
  const current = () => state.contentType === 'audiobook' && request === shelfRequest &&
    (!originRoute || (currentRoute === originRoute && $('#search').value.trim() === q));
  const cached = showCached && bookShelfSnapshot?.q === q ? bookShelfSnapshot : null;
  const showBooks = (works, loading = false) => {
    state.works = works;
    state.shelfQuery = q;
    state.editMode = false;
    state.selected = new Set();
    renderShelf(loading);
    if (navigate) showView('shelf', { source: state.shelfSource, q });
  };
  if (showCached) showBooks(cached?.works || [], !cached);
  const [works, colData, sourceData] = await Promise.all([
    listAll('/works', 'works', { content_type: 'audiobook', sort: 'recent', q }, undefined, 0,
      showCached && !cached ? rows => { if (current()) showBooks(rows, true); } : null),
    api('/collections').catch(() => ({ collections: [] })),
    api('/library/sources'),
  ]);
  if (!current()) return;
  state.shelfSources = sourceData.sources.filter(src => (src.content_type || 'audiobook') === 'audiobook');
  if (state.shelfSource && !state.shelfSources.some(src => String(src.id) === state.shelfSource)) state.shelfSource = '';
  state.collections = colData.collections;
  if (!q) bookShelfSnapshot = { q, works };
  showBooks(works);
}

let musicLibraryRequest = 0, musicLibraryAbort;
let artistListRoute;
let musicSongsSnapshot = null, musicSourcesSnapshot = null;
const musicTabSnapshots = new Map();
let musicLibraryRevision = null, musicRevisionAvailable = true;
let checkingMusicRevision = false, musicLibraryLoading = false;

async function refreshMusicLibraryIfChanged(force = false) {
  const route = currentRoute;
  if (!state.token || document.hidden || state.contentType !== 'music' ||
      route?.view !== 'shelf' || route.type !== 'music' ||
      checkingMusicRevision || musicLibraryLoading ||
      (!musicRevisionAvailable && !force) ||
      $('#view-shelf .song-list.is-selecting')) return;
  const request = musicLibraryRequest;
  const token = state.token;
  checkingMusicRevision = true;
  try {
    let revision;
    if (musicRevisionAvailable) {
      try {
        const data = await api('/music/revision');
        if (data.running && !force) return;
        revision = data.revision;
      } catch (error) {
        if (error.status !== 404) throw error;
        if (state.token !== token) return;
        musicRevisionAvailable = false;
        if (!force) return;
      }
    }
    if (state.token !== token || currentRoute !== route || request !== musicLibraryRequest ||
        $('#view-shelf .song-list.is-selecting')) return;
    if (!force && (revision == null || musicLibraryRevision === revision)) return;
    if (!force && musicLibraryRevision === null && revision === 0) {
      musicLibraryRevision = revision;
      return;
    }
    musicSongsSnapshot = null;
    const openAlbum = $('#view-shelf .artist-album[open]')?.dataset.albumKey;
    if (route.musicPlaylist) await openMusicPlaylist(route.musicPlaylist, route);
    else if (route.album) await openMusicAlbum(route.album, route);
    else await loadMusicLibrary(route.tab, route.artist ?? null, false, route.artistView, openAlbum);
    if (state.token === token) {
      musicLibraryRevision = revision;
      const playback = displayedPlayback();
      if (playback?.work.content_type === 'music') {
        loadPlayingSongMetadata(playback, playback.tracks[playback.index], true);
      }
    }
  } catch (_) {
    // Keep the visible list when the connection is temporarily unavailable.
  } finally {
    checkingMusicRevision = false;
  }
}
setInterval(refreshMusicLibraryIfChanged, 5000);

function bindSearch(input, update, delay) {
  let timer;
  let composing = false;
  const cancel = () => clearTimeout(timer);
  const schedule = () => {
    cancel();
    if (!composing) timer = setTimeout(() => {
      if (input.isConnected && !input.closest('[hidden]')) {
        Promise.resolve(update(input.value.trim())).catch(ex => toast(ex.message));
      }
    }, delay);
  };
  input.addEventListener('compositionstart', () => {
    composing = true;
    cancel();
  });
  input.addEventListener('compositionend', () => {
    composing = false;
    schedule();
  });
  input.addEventListener('input', event => {
    if (event.isComposing) cancel();
    else schedule();
  });
  return cancel;
}

async function loadMusicLibrary(tab = state.musicTab || 'songs', artist = null, reuse = false, artistView = 'songs', openAlbum = null, showCached = false) {
  if (tab === 'albums') {
    tab = artist === null ? 'artists' : 'songs';
    artistView = 'albums';
  }
  musicLibraryAbort?.abort();
  const controller = new AbortController();
  musicLibraryAbort = controller;
  musicLibraryLoading = true;
  try {
    await renderMusicLibrary(tab, artist, reuse, controller.signal, artistView, openAlbum, showCached);
  } catch (error) {
    if (!controller.signal.aborted) throw error;
  } finally {
    if (musicLibraryAbort === controller) musicLibraryLoading = false;
  }
}

async function renderMusicLibrary(tab, artist, reuse, signal, artistView, openAlbum, showCached) {
  const artistDetail = tab === 'songs' && artist !== null;
  state.musicTab = artistDetail ? 'artists' : tab;
  const request = ++musicLibraryRequest;
  const q = state.musicQuery || '';
  const cached = showCached && musicTabSnapshots.get(tab);
  const matchesCache = cached && cached.q === q && cached.source === state.musicSource;
  const current = () => !signal.aborted && request === musicLibraryRequest && state.contentType === 'music';
  if (showCached) paintMusicLibrary(tab, artist, artistView, openAlbum, q, state.musicSource,
    musicSourcesSnapshot || [], matchesCache ? cached.data : [], signal, !matchesCache);
  const sources = reuse && musicSourcesSnapshot !== null
    ? musicSourcesSnapshot
    : (await api('/library/sources', { signal })).sources.filter(source => source.content_type === 'music');
  if (request !== musicLibraryRequest || state.contentType !== 'music') return;
  musicSourcesSnapshot = sources;
  if (tab !== 'playlists' && !sources.some(source => String(source.id) === state.musicSource)) {
    state.musicSource = '';
  }
  const source = state.musicSource;
  const sourceQuery = source ? { source_id: source } : {};
  const firstPage = showCached && !matchesCache
    ? rows => {
        if (current()) paintMusicLibrary(tab, artist, artistView, openAlbum, q, source, sources, rows, signal, true);
      }
    : null;
  let data;
  if (tab === 'songs') {
    const snapshot = musicSongsSnapshot;
    data = reuse && artist === null && snapshot && snapshot.source === source && snapshot.q === q &&
        performance.now() - snapshot.loadedAt < 15000
      ? snapshot.songs
      : await listAll('/music/songs', 'songs', { q, ...sourceQuery, ...(artistDetail ? { primary_artist: artist } : {}) }, signal, 0, firstPage);
    if (signal.aborted) return;
    if (artist === null && data !== snapshot?.songs) {
      musicSongsSnapshot = { q, source, songs: data, loadedAt: performance.now() };
    }
  } else if (tab === 'artists') {
    data = await listAll('/music/artists', 'artists', { q, ...sourceQuery }, signal, 0, firstPage);
  } else {
    const { playlists } = await api('/playlists?content_type=music', { signal });
    data = playlists.filter(list => list.title.toLocaleLowerCase().includes(q.toLocaleLowerCase()));
  }
  if (!current()) return;
  if (!artistDetail) musicTabSnapshots.set(tab, {q, source, data});
  paintMusicLibrary(tab, artist, artistView, openAlbum, q, source, sources, data, signal);
}

function paintMusicLibrary(tab, artist, artistView, openAlbum, q, source, sources, data, signal, loading = false) {
  const root = $('#view-shelf');
  const artistDetail = tab === 'songs' && artist !== null;
  const names = { songs: "歌曲", artists: "歌手", playlists: "歌单" };
  const activeTab = artist === null ? tab : 'artists';
  const heading = artistDetail ? artist || tr("未知歌手") : tab === 'artists' ? tr("全部歌手") : '';
  const content = {
    songs: () => songsHTML(data),
    artists: () => `<div class="artist-grid">${data.map(artistCardHTML).join('')}</div>`,
    playlists: () => `<div class="music-list">${data.map(pl => `<button class="music-playlist-row" data-list="${pl.id}"><strong>${esc(pl.title)}</strong><span class="muted">${htmlText("{0} 首歌曲", pl.item_count)}</span><span aria-hidden="true">›</span></button>`).join('')}</div>`,
  };
  const artistSelect = `<select id="artist-view" aria-label="${htmlText("显示内容")}">
    <option value="songs">${htmlText("全部歌曲")}</option>
    <option value="albums">${htmlText("全部专辑")}</option>
  </select>`;
  const resultsHTML = `${heading ? `<div class="section-heading"><h2>${esc(heading)}</h2>${artistDetail ? artistSelect : `<span class="muted">${htmlText("{0} 位歌手", data.length)}</span>`}</div>` : ''}
    <div id="music-content">
      ${tab === 'playlists' ? `<div class="music-playlist-actions"><button id="create-music-playlist" type="button" class="ghost"><span aria-hidden="true">＋</span>${htmlText("新建歌单")}</button></div>` : ''}
      ${artistDetail ? '' : data.length ? content[tab]() : `<p class="empty${tab === 'playlists' ? ' music-playlist-empty' : ' compact-empty'}">${htmlText(loading ? "加载中…" : "暂无内容")}</p>`}
    </div>`;
  root.innerHTML = `${libraryHeading()}
      <div class="music-tabs music-library-toolbar" role="group" aria-label="${htmlText("音乐库")}">
        ${sources.length ? `<select id="music-source" aria-label="${htmlText("媒体源")}"${tab === 'playlists' ? ' disabled' : ''}><option value="">${htmlText("全部")}</option>${sources.map(item => `<option value="${item.id}"${tab !== 'playlists' && String(item.id) === source ? ' selected' : ''}>${esc(item.title)}</option>`).join('')}</select>` : ''}
        ${Object.entries(names).map(([key, label]) =>
        `<button data-tab="${key}" class="${activeTab === key ? 'active' : ''}" aria-pressed="${activeTab === key}">${htmlText(label)}</button>`).join('')}
      </div>
      <div id="music-results">${resultsHTML}</div>`;
  bindMode(root, loadShelf);
  $('#music-source', root)?.addEventListener('change', event => {
    state.musicSource = event.target.value;
    loadMusicLibrary(tab, artist, false, $('#artist-view', root)?.value).catch(ex => toast(ex.message));
  });
  $$('[data-tab]', root).forEach(el => el.addEventListener('click', () => {
    if (artistDetail && el.dataset.tab === 'artists' && artistListRoute) {
      state.musicQuery = artistListRoute.q || '';
      state.musicSource = artistListRoute.source || '';
      loadMusicLibrary('artists', null, true).then(restoreShelfScroll).catch(ex => toast(ex.message));
      return;
    }
    loadMusicLibrary(el.dataset.tab, null, true).catch(ex => toast(ex.message));
  }));
  $('#create-music-playlist', root)?.addEventListener('click', () => openPlaylistEditor('music', {
    afterCreate: () => loadMusicLibrary('playlists'),
  }).catch(ex => toast(ex.message)));
  if (artistDetail) {
    const view = $('#artist-view', root);
    const host = $('#music-content', root);
    const albumTracks = new Map();
    view.value = artistView === 'albums' ? 'albums' : 'songs';
    const renderArtistView = () => {
      if (!data.length) host.innerHTML = `<p class="empty compact-empty">${htmlText("暂无内容")}</p>`;
      else if (view.value === 'albums') renderArtistAlbums(host, data, source, signal, albumTracks, openAlbum);
      else {
        host.innerHTML = songsHTML(data);
        bindSongs(host, data);
      }
      showView('shelf', {tab, artist, artistView: view.value, q, source});
      openAlbum = null;
    };
    view.addEventListener('change', renderArtistView);
    renderArtistView();
  } else {
    if (tab === 'songs') bindSongs(root, data);
    showView('shelf', {tab, artist, q, source});
  }
  $$('[data-artist]', root).forEach(el => el.addEventListener('click', () => {
    artistListRoute = currentRoute;
    shelfScroll.set(shelfScrollKey(artistListRoute), window.scrollY);
    state.musicQuery = '';
    loadMusicLibrary('songs', data[Number(el.dataset.artist)].name)
      .then(() => { if (currentRoute?.artist != null) window.scrollTo(0, 0); })
      .catch(ex => toast(ex.message));
  }));
  if (tab === 'artists') loadVisibleArtistAvatars(root, signal);
  $$('[data-list]', root).forEach(el => el.addEventListener('click', () => {
    openMusicPlaylist(Number(el.dataset.list)).catch(ex => toast(ex.message));
  }));
}

async function openMusicPlaylist(id, expectedRoute) {
  const list = await api('/playlists/' + id);
  if (expectedRoute && currentRoute !== expectedRoute) return;
  const songs = list.songs || [];
  const root = $('#music-content');
  root.innerHTML = `<div class="section-heading"><h2>${esc(list.playlist.title)}</h2><button id="back-playlists">${htmlText("返回歌单")}</button></div>
    ${songs.length ? songsHTML(songs) : `<p class="empty">${htmlText("这个歌单还是空的。")} <button id="browse-playlist-songs">${htmlText("浏览歌曲")}</button></p>`}`;
  $('#back-playlists', root).onclick = () => loadMusicLibrary('playlists').catch(ex => toast(ex.message));
  $('#browse-playlist-songs', root)?.addEventListener('click', browsePlaylistSongs);
  bindSongs(root, songs);
  showView('shelf', { tab: 'playlists', musicPlaylist: id, source: state.musicSource });
}

async function openMusicAlbum(song, expectedRoute, savedPreviousRoute) {
  const album = { album_key: song.album_key || '', work_id: song.work_id, album_title: song.album_title };
  const from = savedPreviousRoute ?? (currentRoute?.view === 'shelf'
    ? currentRoute.album ? currentRoute.albumFrom : currentRoute
    : null);
  const visible = await loadMusicAlbumSongs(album, state.musicSource);
  if (expectedRoute && currentRoute !== expectedRoute) return;
  const first = visible[0];
  const cover = visible.find(row => row.cover_path) || first;
  const root = $('#view-shelf');
  root.innerHTML = `<div class="album-navigation"><button id="back-albums">${htmlText("← 返回媒体库")}</button><button id="open-album-source" class="ghost">${htmlText("打开来源目录")}</button></div>
    <div class="album-detail">${cover ? songCoverHTML(cover, 'cover album-detail-art') : ''}
      <div><h1>${esc(album.album_title || tr("未知专辑"))}</h1>
        <p class="muted">${esc(first?.album_artist || first?.artist || tr("未知歌手"))} · ${htmlText("{0} 首歌曲", visible.length)}</p>
      </div>
    </div>
    ${visible.length ? songsHTML(visible, { showAlbum: false }) : `<p class="empty">${htmlText("暂无内容")}</p>`}`;
  $('#back-albums', root).onclick = () => loadMusicLibrary(from?.tab || 'songs', from?.artist ?? null, true, from?.artistView).catch(ex => toast(ex.message));
  $('#open-album-source', root).onclick = () => openWork(album.work_id);
  bindSongs(root, visible);
  showView('shelf', { album, albumFrom: from, source: state.musicSource });
}

async function loadMusicAlbumSongs(album, source, signal) {
  const songs = await listAll('/music/songs', 'songs', {
    ...(album.album_key ? {album_key: album.album_key} : {album_id: album.work_id}),
    ...(source ? {source_id: source} : {}),
  }, signal);
  return album.album_key ? songs : songs.filter(row => !row.album_key);
}

function groupMusicAlbums(songs) {
  const albums = new Map();
  for (const song of songs) {
    const key = song.album_key || 'directory:' + song.work_id;
    if (!albums.has(key)) albums.set(key, { key, title: song.album_title, artist: song.album_artist || song.artist, songs: [] });
    albums.get(key).songs.push(song);
  }
  return [...albums.values()].map((album, index) => ({ ...album, index }));
}

function songCoverHTML(song, className, tag = 'div') {
  if (!song.track_cover) return coverHTML({id: song.work_id, title: song.album_title, cover_path: song.cover_path, cover_hash: song.cover_hash}, className, tag);
  return `<${tag} class="${className}"><img src="tracks/${song.id}/cover${coverQuery(song.cover_hash)}" alt=""></${tag}>`;
}

// 封面是内容寻址的：带上指纹，浏览器可以一直用本地缓存；指纹变了 URL 才变。
function coverQuery(hash) {
  const token = `token=${encodeURIComponent(state.token)}`;
  return hash ? `?${token}&v=${encodeURIComponent(hash)}` : `?${token}`;
}

function renderArtistAlbums(root, songs, source, signal, cache, openAlbum) {
  const albums = groupMusicAlbums(songs);
  root.innerHTML = albums.map(album => {
    const cover = album.songs.find(song => song.cover_path) || album.songs[0];
    return `<details class="artist-album" name="artist-albums" data-album-key="${esc(album.key)}">
      <summary>
        ${songCoverHTML(cover, 'cover artist-album-cover', 'span')}
        <span class="artist-card-info"><strong>${esc(album.title || tr("未知专辑"))}</strong>
          <small>${esc(album.artist || tr("未知歌手"))}</small>
        </span>
        <span class="artist-album-arrow" aria-hidden="true">⌄</span>
      </summary>
      <div class="artist-album-tracks"></div>
    </details>`;
  }).join('');
  const rows = $$('.artist-album', root);
  rows.forEach((row, index) => {
    const panel = $('.artist-album-tracks', row);
    async function load() {
      panel.innerHTML = `<p class="muted" role="status">${htmlText("加载中…")}</p>`;
      const loading = panel.firstElementChild;
      if (!cache.has(index)) cache.set(index, loadMusicAlbumSongs(albums[index].songs[0], source, signal));
      const request = cache.get(index);
      try {
        const tracks = await request;
        if (!row.open || !panel.isConnected || signal.aborted || panel.firstElementChild !== loading) return;
        panel.innerHTML = tracks.length ? songsHTML(tracks, {showAlbum: false}) : `<p class="empty">${htmlText("暂无内容")}</p>`;
        bindSongs(panel, tracks);
      } catch (error) {
        if (cache.get(index) === request) cache.delete(index);
        if (!row.open || !panel.isConnected || signal.aborted || panel.firstElementChild !== loading) return;
        panel.innerHTML = `<p class="muted">${esc(error.message)}</p><button type="button">${htmlText("重试")}</button>`;
        $('button', panel).onclick = load;
      }
    }
    row.addEventListener('toggle', () => {
      if (!row.open) return panel.replaceChildren();
      for (const other of rows) if (other !== row) other.open = false;
      void load();
    });
    if (row.dataset.albumKey === openAlbum) row.open = true;
  });
}

function artistCardHTML(artist, index) {
  const name = artist.display_name || artist.name || tr("未知歌手");
  const avatar = artist.name && artist.avatar_hash
    ? `<img data-src="${esc(`music/artists/avatar${coverQuery(artist.avatar_hash)}&name=${encodeURIComponent(artist.name)}`)}" alt="" fetchpriority="low" hidden>`
    : '';
  return `<button type="button" class="artist-card" data-artist="${index}"${artist.name && artist.name !== name ? ` title="${esc(artist.name)}"` : ''}>
    <span class="artist-initial" aria-hidden="true">${esc([...name][0])}${avatar}</span>
    <span class="artist-card-info"><strong>${esc(name)}</strong>
      <small>${htmlText("{0} 张专辑 · {1} 首歌曲", artist.album_count, artist.track_count)}</small></span>
    <span aria-hidden="true">›</span>
  </button>`;
}

function loadVisibleArtistAvatars(root, signal) {
  const images = $$('.artist-initial img[data-src]', root);
  const visible = new Set();
  const pending = new Set();
  function load() {
    if (signal.aborted) return;
    for (const image of visible) {
      if (pending.size >= 2) return;
      visible.delete(image);
      observer.unobserve(image.parentElement);
      pending.add(image);
      const finished = () => {
        pending.delete(image);
        load();
      };
      image.addEventListener('load', () => {
        image.hidden = false;
        finished();
      }, { once: true });
      image.addEventListener('error', finished, { once: true });
      image.src = image.dataset.src;
    }
  }
  const observer = new IntersectionObserver(entries => {
    for (const {target, isIntersecting} of entries) {
      const image = target.querySelector('img[data-src]');
      if (!image || pending.has(image)) continue;
      if (isIntersecting) visible.add(image);
      else visible.delete(image);
    }
    load();
  });
  images.forEach(image => observer.observe(image.parentElement));
  signal.addEventListener('abort', () => {
    observer.disconnect();
    pending.forEach(image => image.removeAttribute('src'));
    visible.clear();
  }, { once: true });
}

function songsHTML(songs, { showAlbum = true } = {}) {
  if (!songs.length) return '';
  return `<div class="song-selection">
    <button type="button" class="ghost" data-play-all>${htmlText("▶　播放全部")}</button>
    <span class="song-action-divider" aria-hidden="true"></span>
    <button type="button" data-song-select-all hidden>${htmlText("全选")}</button>
    <button type="button" class="ghost" data-song-select aria-pressed="false">${htmlText("选择")}</button>
    <button type="button" class="primary" data-add-selected hidden disabled>${htmlText("添加到歌单")}</button>
  </div><div class="music-list song-list${showAlbum ? '' : ' album-songs'}"><div class="song-row song-head">
    <span>${htmlText("歌曲")}</span><span class="song-artist">${htmlText("歌手")}</span>
    ${showAlbum ? `<span class="song-album">${htmlText("专辑")}</span>` : ''}
    <span class="song-duration">${htmlText("时长")}</span><span></span>
  </div>${songs.map((song, i) => `<div class="song-row" data-song-id="${song.id}">
    <label class="song-pick" hidden><input type="checkbox" data-pick-song="${i}" aria-label="${esc(song.title)}"></label>
    <button type="button" class="song-name" data-song="${i}">
      ${songCoverHTML(song, 'cover song-cover', 'span')}
      <span class="song-description"><strong title="${esc(song.title)}">${esc(song.title)}</strong></span>
    </button>
    <span class="song-artist" title="${esc(song.artist || '')}">${esc(song.artist || tr("未知歌手"))}</span>
    ${showAlbum ? `<button type="button" class="song-album song-album-link" data-album-song="${i}" title="${esc(song.album_title || tr("未知专辑"))}">${esc(song.album_title || tr("未知专辑"))}</button>` : ''}
    <span class="song-duration">${fmtDur(song.duration_ms)}</span>
    <button type="button" class="song-add" data-add-song="${i}" title="${htmlText("添加到歌单")}" aria-label="${htmlText("添加到歌单")} · ${esc(song.title)}"><span aria-hidden="true">＋</span></button>
  </div>`).join('')}</div>`;
}

function bindSongs(root, songs) {
  if (!songs.length) return;
  highlightCurrentSong(root);
  const playAll = $('[data-play-all]', root);
  playAll.addEventListener('click', () => playSong(songs[0], songs, { resume: true }));
  const toggle = $('[data-song-select]', root);
  const checkboxes = $$('[data-pick-song]', root);
  const addSelected = $('[data-add-selected]', root);
  const all = $('[data-song-select-all]', root);
  const list = $('.song-list', root);
  let selecting = false;
  const update = () => {
    const count = checkboxes.filter(box => box.checked).length;
    addSelected.disabled = count === 0;
    addSelected.textContent = count ? tr("添加到歌单") + ` (${count})` : tr("添加到歌单");
    all.textContent = tr(count === songs.length ? "取消全选" : "全选");
  };
  toggle.addEventListener('click', () => {
    selecting = !selecting;
    toggle.textContent = tr(selecting ? "完成" : "选择");
    toggle.setAttribute('aria-pressed', String(selecting));
    playAll.hidden = selecting;
    all.hidden = addSelected.hidden = !selecting;
    list.classList.toggle('is-selecting', selecting);
    for (const box of checkboxes) {
      box.closest('label').hidden = !selecting;
      box.checked = false;
    }
    update();
  });
  for (const box of checkboxes) box.addEventListener('change', update);
  all.addEventListener('click', () => {
    const check = checkboxes.some(box => !box.checked);
    for (const box of checkboxes) box.checked = check;
    update();
  });
  addSelected.addEventListener('click', () => {
    const selected = checkboxes.filter(box => box.checked).map(box => songs[Number(box.dataset.pickSong)]);
    if (selected.length) openPlaylistEditor('music', {
      songs: selected,
      afterCreate: () => { if (selecting && toggle.isConnected) toggle.click(); },
    }).catch(ex => toast(ex.message));
  });
  $$('[data-song]', root).forEach(el => el.addEventListener('click', () => {
    const index = Number(el.dataset.song);
    if (selecting) checkboxes[index].click();
    else playSong(songs[index], songs, { resume: true });
  }));
  $$('[data-album-song]', root).forEach(el => el.addEventListener('click', () => {
    if (selecting) checkboxes[Number(el.dataset.albumSong)].click();
    else openMusicAlbum(songs[Number(el.dataset.albumSong)]).catch(ex => toast(ex.message));
  }));
  $$('[data-add-song]', root).forEach(el => el.addEventListener('click', () => {
    openPlaylistEditor('music', { songs: [songs[Number(el.dataset.addSong)]] }).catch(ex => toast(ex.message));
  }));
}

async function playSong(song, queue, { alreadySaved = false, resume = false } = {}) {
  if (!song) return;
  const request = ++playbackRequest;
  showPendingPlayback(request, {
    work: {
      id: song.work_id, content_type: 'music', title: song.album_title || song.title,
      author: song.artist, cover_path: song.cover_path,
      cover_hash: song.track_cover ? '' : song.cover_hash,
    },
    tracks: [song], index: 0, song,
  });
  try {
    if (state.playback && !alreadySaved) await savePosition();
    const [detail, tracks, recent] = await Promise.all([
      api('/works/' + song.work_id),
      api('/works/' + song.work_id + '/tracks'),
      resume ? api('/recent?content_type=music&limit=100&track_id=' + song.id)
        .catch(() => null) : null,
    ]);
    if (request !== playbackRequest) return;
    const index = tracks.tracks.findIndex((track) => track.id === song.id);
    if (index < 0) throw new Error(tr("歌曲不可用"));
    const position = recent?.items.find(item => item.position?.track_id === song.id)?.position;
    const duration = tracks.tracks[index].duration_ms;
    const offset = position?.offset_ms || 0;
    const started = await startPlayback(index, duration > 0 && offset >= duration ? 0 : offset, false, { work: detail.work, tracks: tracks.tracks, position: detail.position, song }, true, request);
    if (!started || request !== playbackRequest) return;
    state.playQueue = queue;
    state.queueIndex = queue.findIndex((item) => item.id === song.id);
    try {
      localStorage.setItem(musicQueueKey(), JSON.stringify({ trackId: song.id, songs: queue }));
    } catch (_) { /* Playback still works when storage is full or disabled. */ }
    updateNowPlaying();
  } catch (ex) {
    if (request !== playbackRequest) return;
    restorePlaybackPresentation();
    toast(ex.message);
  }
}


function continueHTML(item) {
  const w = item.work;
  const pos = item.position || {};
  const pct = w.total_ms > 0
    ? Math.min(100, Math.round((pos.offset_ms / w.total_ms) * 100))
    : 0;

  return `
    <div class="continue-card">
      ${coverHTML(w, 'cover continue-cover')}
      <div class="continue-body">
        <span class="muted" style="font-size:12px">${htmlText("继续播放")}</span>
        <div class="continue-title">${esc(bookDisplayTitle(w))}</div>
        ${bookCredits(w, true)}
        <div class="progress-track" style="max-width:320px;margin-top:10px">
          <div class="progress-fill" style="width:${pct}%"></div>
        </div>
        <button class="primary" id="resume-btn" style="margin-top:14px">${htmlText("继续收听")}</button>
      </div>
    </div>`;
}

function recentCover(item, className, tag) {
  return item.song?.track_cover ? songCoverHTML(item.song, className, tag) : coverHTML(item.work, className, tag);
}

function recentCaption(item) {
  return (item.song
    ? [item.song.artist || item.work.author, item.song.album_title || item.work.title]
    : [item.work.narrator || item.work.author, chapterText(item.chapter_ordinal)]
  ).filter(Boolean).join(' · ');
}

function recentRowHTML(item, index) {
  const pos = item.position || {};
  const source = playbackSource(pos);
  const total = item.song?.duration_ms ?? item.work.total_ms;
  const duration = item.track_duration_ms ?? item.song?.duration_ms;
  const timing = pos.finished || (duration > 0 && pos.offset_ms >= duration)
    ? "结尾位置" : !pos.offset_ms ? "开头位置" : duration > 0 ? "中途位置" : "记录位置";
  const pct = total > 0 ? Math.min(100, Math.round(((pos.offset_ms || 0) / total) * 100)) : 0;

  return `
    <button type="button" class="list-row recent-list-row" data-recent="${index}">
      ${recentCover(item, 'cover recent-list-cover' + (item.song ? ' recent-song-cover' : ''), 'span')}
      <span class="grow recent-list-body">
        <strong>${esc(item.song?.title || bookDisplayTitle(item.work))}</strong>
        <span class="muted">${esc(recentCaption(item))}</span>
        <span class="muted">${playbackIcons(source)}${esc(source.device)}</span>
        <span class="progress-track" style="max-width:280px;margin-top:6px">
          <span class="progress-fill" style="width:${pct}%"></span>
        </span>
      </span>
      <span class="muted">${htmlText(timing)} · ${fmtDur(pos.offset_ms)}</span>
    </button>`;
}

function bindRecentRows(root, items) {
  const songs = items.map((item) => item.song).filter(Boolean);
  $$('[data-recent]', root).forEach((row) => {
    row.addEventListener('click', () => {
      const item = items[Number(row.dataset.recent)];
      if (item.song) void playSong(item.song, songs, { resume: true });
      else void openWork(item.work.id);
    });
  });
}

function musicQueueKey() {
  return `croon.musicQueue.${new URL(document.baseURI).pathname}.${state.member?.id}`;
}

async function resumeItem(item) {
  if (item.song) {
    if (currentHomeSong()?.song.id === item.song.id && !audio.ended) {
      $('#p-toggle').click();
      return;
    }
    let queue = [item.song];
    try {
      const stored = JSON.parse(localStorage.getItem(musicQueueKey()));
      if (stored?.trackId === item.song.id && Array.isArray(stored.songs) &&
          stored.songs.some(song => song?.id === item.song.id)) queue = stored.songs;
    } catch (_) { /* Fall back to the song in recent history. */ }
    return playSong(item.song, queue, { resume: true });
  }
  const request = ++playbackRequest;
  showPendingPlayback(request, {
    work: item.work, tracks: [{ ordinal: item.chapter_ordinal }], index: 0,
  });
  try {
    if (await openWork(item.work.id) && request === playbackRequest) {
      await resumeCurrentWork(item.work.id, request);
    }
  } finally {
    if (pendingPlayback === request) restorePlaybackPresentation();
  }
}

async function resumeCurrentWork(workId, request = ++playbackRequest) {
  const route = currentRoute;
  const currentIndex = state.tracks.findIndex(track => track.id === state.position?.track_id);
  showPendingPlayback(request, {
    work: state.current, tracks: state.tracks.length ? state.tracks : [{}], index: Math.max(0, currentIndex),
  });
  try {
    await savePosition();
    const pos = await api('/works/' + workId + '/position');
    if (request !== playbackRequest || currentRoute !== route || state.current?.id !== workId) return;
    state.position = pos;
    const next = pickResume(pos.track_id, pos.offset_ms || 0, pos.finished);
    await startPlayback(next.index, next.offset, false, null, true, request);
  } catch (ex) {
    if (request === playbackRequest) toast(ex.message);
  } finally {
    if (pendingPlayback === request) restorePlaybackPresentation();
  }
}

// pickResume 决定「继续收听」从哪一章开始。
// 上次听的那章没读完就原地续上；已经标记已读的话，跳到后面的第一个未读章节，
// 后面都读完了就往前找，整本都读完则从头开始。
function pickResume(savedTrackID, savedOffset, finished = false) {
  if (!state.tracks.length) return { index: 0, offset: 0 };

  const idx = state.tracks.findIndex((t) => t.id === savedTrackID);
  if (idx < 0 || finished) return { index: Math.max(0, state.tracks.findIndex(t => !state.readMarks.has(t.id))), offset: 0 };

  const duration = state.tracks[idx].duration_ms;
  if (!state.readMarks.has(state.tracks[idx].id) && !(duration > 0 && savedOffset >= duration)) {
    return { index: idx, offset: savedOffset || 0 };
  }

  for (let i = idx + 1; i < state.tracks.length; i++) {
    if (!state.readMarks.has(state.tracks[i].id)) return { index: i, offset: 0 };
  }
  for (let i = idx - 1; i >= 0; i--) {
    if (!state.readMarks.has(state.tracks[i].id)) return { index: i, offset: 0 };
  }
  return { index: 0, offset: 0 };
}

/* ---------- 书架 / 收藏 / 最近 ---------- */

let bookListMode = false;
try { bookListMode = localStorage.getItem('croon.bookListMode') === '1'; } catch (_) { /* Storage is optional. */ }

function syncBookLayoutButton() {
  const button = $('#book-layout');
  const label = tr(bookListMode ? "封面视图" : "列表视图");
  button.setAttribute('aria-pressed', String(bookListMode));
  button.setAttribute('aria-label', label);
  button.title = label;
}

function bookGridClass() {
  return `grid library-book-grid${bookListMode ? ' book-list-layout' : ''}`;
}

$('#book-layout').onclick = () => {
  bookListMode = !bookListMode;
  try { localStorage.setItem('croon.bookListMode', bookListMode ? '1' : '0'); } catch (_) { /* Storage is optional. */ }
  $('.library-book-grid', $('#view-shelf'))?.classList.toggle('book-list-layout', bookListMode);
  syncBookLayoutButton();
};

function bookReadBadge(hidden = false) {
  return `<span class="book-read-badge" title="${htmlText("已读")}" role="img" aria-label="${htmlText("已读")}"${hidden ? ' hidden' : ''}>✓</span>`;
}

function coverHTML(work, className = 'cover', tag = 'div', overlay = '') {
  if (work.cover_path) {
    return `<${tag} class="${className}"><img src="works/${work.id}/cover${coverQuery(work.cover_hash)}" alt="">${overlay}</${tag}>`;
  }
  const initial = esc((work.title || '?').slice(0, 1));
  return `<${tag} class="${className}">${initial}${overlay}</${tag}>`;
}

function cardHTML(work, progress, selectable = false) {
  progress ??= work.shelf_progress;
  const read = work.content_type !== 'music' && progress?.read_complete;

  return `
    <article class="card${selectable ? ' selectable' : ''}" data-id="${work.id}">
      ${selectable ? `<input type="checkbox" class="pick" data-pick="${work.id}">` : ''}
      ${coverHTML(work, 'cover shelf-cover', 'div', (read ? bookReadBadge() : '') + shelfProgressBar(work, progress))}
      <div class="card-body">
        <div class="card-title" title="${esc(bookDisplayTitle(work))}">${esc(bookDisplayTitle(work))}</div>
        <div class="card-meta">${work.content_type === 'music'
          ? `${esc(work.author || tr("未知作者"))} · ${htmlText("{0} 首歌曲", work.track_count)}`
          : bookCredits(work, true)}</div>
      </div>
    </article>`;
}

function shelfProgressBar(work, progress = work.shelf_progress) {
  if (!progress) return '';
  const pct = work.content_type === 'audiobook'
    ? (work.track_count > 0 ? Math.min(100, (progress.read_count || 0) / work.track_count * 100) : null)
    : progress.finished ? 100 : progress.chapter_ordinal > 0 && work.track_count > 0
      ? Math.min(100, progress.chapter_ordinal / work.track_count * 100) : null;
  return pct == null ? '' :
    `<div class="shelf-cover-progress">
      <span class="shelf-progress-percent" aria-hidden="true">${pct > 0 && pct < 1 ? '&lt;1%' : Math.floor(pct) + '%'}</span>
      <div class="progress-track" role="progressbar" aria-label="${htmlText("播放进度")}" aria-valuenow="${pct}"><div class="progress-fill" style="width:${pct}%"></div></div>
    </div>`;
}

function bindCards(root, { selectable = false } = {}) {
  $$('.card[data-id]', root).forEach((card) => {
    if (selectable) {
      card.addEventListener('click', () => {
        const pick = card.querySelector('.pick');
        if (pick) {
          pick.checked = !pick.checked;
          syncSelection();
        }
      });
      return;
    }
    card.addEventListener('click', () => openWork(Number(card.dataset.id)));
  });
}

// groupShelf 把作品按系列分开：属于系列的归到系列卡片，其余单列。
function groupShelf(works = state.works) {
  const bySeries = new Map();
  for (const c of state.collections) {
    bySeries.set(c.id, { collection: c, works: [] });
  }

  const loose = [];
  for (const w of works) {
    const group = w.collection_id ? bySeries.get(w.collection_id) : null;
    if (group) group.works.push(w);
    else loose.push(w);
  }

  return {
    series: [...bySeries.values()].filter((g) => g.works.length > 0),
    loose,
  };
}

function seriesCardHTML(group) {
  const first = group.works[0];
  const count = group.works.length;

  const cover = first.cover_path
    ? `<img src="works/${first.id}/cover${coverQuery(first.cover_hash)}" alt="">`
    : esc((group.collection.title || '?').slice(0, 1));

  return `
    <article class="card series-card" data-series="${group.collection.id}">
      <div class="cover series-cover shelf-cover">
        ${cover}
        ${shelfProgressBar(first)}
        <span class="series-chip" title="${htmlText("系列 · {0} 部", count)}">${htmlText("系列")}</span>
      </div>
      <div class="card-body">
        <div class="card-title" title="${esc(group.collection.title)}">${esc(group.collection.title)}</div>
        <div class="card-meta">${htmlText("{0} 部 · 系列", (count))}</div>
      </div>
    </article>`;
}

function shelfBarHTML() {
  if (!state.member.admin || !state.editMode) return '';

  return `<div class="shelf-bar">
    <span class="muted" id="sel-count">${htmlText("已选 0 部")}</span>
    <input id="series-name" placeholder="${htmlText("系列名称")}" style="width:150px">
    <button id="assign-series" class="primary">${htmlText("归入系列")}</button>
    <button id="remove-series">${htmlText("移出系列")}</button>
    <button id="auto-group" class="ghost">${htmlText("自动归组")}</button>
  </div>`;
}

function renderShelf(loading = false) {
  const root = $('#view-shelf');
  const visibleWorks = state.shelfSource ? state.works.filter(w => w.source_id === Number(state.shelfSource)) : state.works;
  const { series } = groupShelf(visibleWorks);
  const bySeries = new Map(series.map(group => [group.collection.id, group]));
  const cards = visibleWorks.flatMap(work => {
    const group = bySeries.get(work.collection_id);
    if (!group) return [cardHTML(work, null, state.editMode)];
    return group.works[0].id === work.id ? [seriesCardHTML(group)] : [];
  });

  root.innerHTML = `
    ${libraryHeading()}
    <div class="book-library-toolbar">
      <select id="shelf-source" aria-label="${htmlText("媒体源")}"><option value="">${htmlText("全部")}</option>${state.shelfSources.map(src => `<option value="${src.id}"${String(src.id) === state.shelfSource ? ' selected' : ''}>${esc(src.title)}</option>`).join('')}</select>
      ${state.member.admin ? `<button id="toggle-edit">${htmlText(state.editMode ? "完成" : "编辑")}</button>` : ''}
    </div>
    ${shelfBarHTML()}
    ${cards.length
      ? `<div class="${bookGridClass()}">${cards.join('')}</div>`
      : "<p class=\"empty\">" + htmlText(loading ? "加载中…" : "书库是空的。到「管理」里添加媒体源并扫描。") + "</p>"}
  `;

  bindMode(root);
  $('#shelf-source', root).addEventListener('change', e => { state.shelfSource = e.target.value; state.selected.clear(); renderShelf();
    currentRoute = { ...currentRoute, source: state.shelfSource };
    history.replaceState({ croon: currentRoute }, ''); });
  bindShelfBar(root);
  bindCards(root, { selectable: state.editMode });

  $$('[data-series]', root).forEach((card) => {
    card.addEventListener('click', () => openSeries(Number(card.dataset.series)));
  });
}

function bindShelfBar(root) {
  const toggle = $('#toggle-edit', root);
  if (toggle) {
    toggle.addEventListener('click', () => {
      state.editMode = !state.editMode;
      state.selected = new Set();
      renderShelf();
    });
  }

  const assign = $('#assign-series', root);
  if (assign) assign.addEventListener('click', assignToSeries);

  const remove = $('#remove-series', root);
  if (remove) remove.addEventListener('click', removeFromSeries);

  const auto = $('#auto-group', root);
  if (auto) {
    auto.addEventListener('click', async () => {
      auto.disabled = true;
      try {
        const r = await api('/collections/auto-group', { method: 'POST' });
        toast(tr("已归入 {0} 部作品，新建 {1} 个系列", (r.works), (r.collections)));
        await loadShelf();
      } catch (ex) {
        toast(ex.message);
        auto.disabled = false;
      }
    });
  }
}

function syncSelection() {
  const picked = $$('.pick').filter((el) => el.checked);
  state.selected = new Set(picked.map((el) => Number(el.dataset.pick)));

  const label = $('#sel-count');
  if (label) label.textContent = tr("已选 {0} 部", (state.selected.size));
}

async function assignToSeries() {
  const name = $('#series-name').value.trim();
  const ids = [...state.selected];

  if (!name) return toast(tr("先填系列名称"));
  if (!ids.length) return toast(tr("先勾选作品"));

  try {
    let collectionID = (state.collections.find((c) => c.title === name) || {}).id;
    if (!collectionID) {
      const created = await api('/collections', { method: 'POST', body: { title: name } });
      collectionID = created.id;
    }

    for (const id of ids) {
      await api('/works/' + id, { method: 'PATCH', body: { collection_id: collectionID } });
    }

    toast(tr("已把 {0} 部归入「{1}」", (ids.length), (name)));
    await loadShelf();
  } catch (ex) {
    toast(ex.message);
  }
}

async function removeFromSeries() {
  const ids = [...state.selected];
  if (!ids.length) return toast(tr("先勾选作品"));

  try {
    for (const id of ids) {
      await api('/works/' + id, { method: 'PATCH', body: { clear_collection: true } });
    }
    toast(tr("已把 {0} 部移出系列", (ids.length)));
    await loadShelf();
  } catch (ex) {
    toast(ex.message);
  }
}

async function openSeries(id) {
  const collection = state.collections.find((c) => c.id === id);
  const works = await listAll(`/collections/${id}/works`, 'works', {
    content_type: 'audiobook',
    ...(state.shelfSource ? { source_id: state.shelfSource } : {}),
  });

  const root = $('#view-shelf');
  root.innerHTML = `
    <div class="section-heading series-heading">
      <button id="back-shelf" class="ghost">${htmlText("← 书架")}</button>
      <strong style="font-size:16px">${esc(collection ? collection.title : '')}</strong>
      <span class="muted">${htmlText("{0} 部", works.length)}</span>
      ${state.member.admin && collection ? `<button id="edit-series" class="primary">${htmlText("编辑")}</button>` : ''}
    </div>
    ${works.length
      ? `<div class="${bookGridClass()}">${works.map((w) => cardHTML(w)).join('')}</div>`
      : "<p class=\"empty\">" + htmlText("这个系列下还没有作品") + "</p>"}`;

  $('#back-shelf').addEventListener('click', () => loadShelf().catch(ex => toast(ex.message)));
  $('#edit-series', root)?.addEventListener('click', () => renameSeries(collection, root));
  bindCards(root);
  showView('shelf', { series: id, source: state.shelfSource });
}

function renameSeries(collection, root) {
  showModal(`<form>
    <h2>${htmlText("编辑")}</h2>
    <label>${htmlText("系列名称")}<input name="title" value="${esc(collection.title)}" required></label>
    <div class="scrape-footer"><button type="button" data-cancel>${htmlText("取消")}</button>
      <button type="submit" class="primary">${htmlText("保存")}</button></div>
  </form>`, back => {
    const form = $('form', back);
    const input = $('input', form);
    const submit = $('button[type=submit]', form);
    $('[data-cancel]', form).onclick = () => back.remove();
    form.addEventListener('submit', async event => {
      event.preventDefault();
      const title = input.value.trim();
      if (submit.disabled || !title) return;
      submit.disabled = true;
      try {
        await api('/collections/' + collection.id, { method: 'PATCH', body: { title } });
        collection.title = title;
        back.remove();
        if (!root.hidden && currentRoute?.series === collection.id) {
          $('.series-heading strong', root).textContent = title;
        }
      } catch (ex) {
        toast(ex.message);
        submit.disabled = false;
      }
    });
    input.focus();
    input.select();
  });
}

async function loadFavorites() {
  const data = await api('/favorites?limit=120&content_type=' + state.contentType);
  const root = $('#view-favorites');
  root.innerHTML = data.works.length
    ? `<div class="grid">${data.works.map((w) => cardHTML(w)).join('')}</div>`
    : `<p class="empty">${htmlText("还没有收藏。")}</p>`;

  bindCards(root);
  showView('favorites');
}

let recentRequest = 0;

async function loadRecent() {
  const type = state.contentType;
  const request = ++recentRequest;
  const music = type === 'music';
  const [data, summary] = await Promise.all([
    (music ? Promise.resolve(null)
      : api('/history/activity?limit=100&group_by=work&content_type=audiobook').catch(() => null))
      .then(grouped => grouped?.items.length ? grouped : api('/recent?limit=100&content_type=' + type)),
    music ? null : api('/history/summary?content_type=' + type).catch(() => null),
  ]);
  if (request !== recentRequest || type !== state.contentType) return;

  const root = $('#view-recent');
  root.innerHTML = `
    <div class="page-heading"><h1>${htmlText("最近收听")}</h1>${modeSwitch()}</div>
    ${summary ? `<div class="stat-row">
      <div class="stat"><strong>${summary.books}</strong><span>${htmlText("听过的作品")}</span></div>
      <div class="stat"><strong>${summary.chapters}</strong><span>${htmlText("已读章节")}</span></div>
    </div>` : ''}
    ${data.items.length
      ? `<div class="list">${data.items.map(recentRowHTML).join('')}</div>`
      : `<p class="empty">${htmlText("还没有收听记录。")}</p>`}
  `;

  bindMode(root, loadRecent);
  bindRecentRows(root, data.items);
  showView('recent');
}

function browsePlaylistSongs() {
  state.contentType = 'music';
  state.musicQuery = '';
  localStorage.setItem('croon.contentType', 'music');
  loadMusicLibrary('songs').catch(ex => toast(ex.message));
}

async function openPlaylistEditor(type, { songs = [], afterCreate } = {}) {
  if ($('.playlist-editor')) return;
  const music = type === 'music';
  const adding = songs.length > 0;
  const playlists = adding ? (await api('/playlists?content_type=music')).playlists : [];
  if ($('.playlist-editor')) return;
  const dialog = document.createElement('dialog');
  dialog.className = 'modal playlist-editor';
  dialog.setAttribute('aria-labelledby', 'playlist-editor-title');
  const nameLabel = music ? "歌单名称" : "书单名称";
  const createLabel = music ? "新建歌单" : "新建书单";
  dialog.innerHTML = `<form>
    <h2 id="playlist-editor-title">${htmlText(adding ? "添加到歌单" : createLabel)}</h2>
    ${adding ? `<p class="muted playlist-song-title">${songs.length === 1 ? esc(songs[0].title) : htmlText("{0} 首歌曲", songs.length)}</p>` : ''}
    ${adding ? `<label>${htmlText("歌单")}<select name="playlist">${playlists.map(list => `<option value="${list.id}">${esc(list.title)}</option>`).join('')}<option value="">${htmlText(createLabel)}</option></select></label>` : ''}
    <label class="playlist-name">${htmlText(nameLabel)}<input name="title" maxlength="80"></label>
    <p class="playlist-error" role="alert" hidden></p>
    <div class="scrape-footer"><button type="button" data-cancel>${htmlText("取消")}</button><button type="submit" class="primary">${htmlText(adding ? "添加" : "新建")}</button></div>
  </form>`;
  const form = $('form', dialog);
  const choice = $('select', form);
  const title = $('input', form);
  const submit = $('button[type="submit"]', form);
  const cancel = $('[data-cancel]', form);
  const error = $('.playlist-error', form);
  const syncName = () => {
    title.required = !choice?.value;
    title.closest('label').hidden = !title.required;
  };
  choice?.addEventListener('change', () => {
    syncName();
    if (title.required) title.focus();
  });
  syncName();
  cancel.addEventListener('click', () => dialog.close());
  dialog.addEventListener('cancel', e => { if (submit.disabled) e.preventDefault(); });
  dialog.addEventListener('close', () => dialog.remove(), { once: true });
  form.addEventListener('submit', async e => {
    e.preventDefault();
    if (submit.disabled) return;
    let id = choice?.value;
    const name = title.value.trim();
    if (!id && !name) return title.focus();
    submit.disabled = cancel.disabled = true;
    error.hidden = true;
    try {
      if (!id) {
        const list = await api('/playlists', { method: 'POST', body: { title: name, content_type: type } });
        id = list.id;
        if (choice) {
          choice.add(new Option(list.title, id), choice.options.length - 1);
          choice.value = id;
          syncName();
        }
      }
      for (const trackId of new Set(songs.map(song => song.id))) {
        await api('/playlists/' + id + '/tracks/' + trackId, { method: 'PUT' });
      }
    } catch (ex) {
      error.textContent = ex.message;
      error.hidden = false;
      submit.disabled = cancel.disabled = false;
      return;
    }
    dialog.close();
    toast(tr(adding ? "已添加到歌单" : music ? "歌单已创建" : "书单已创建"));
    if (afterCreate) await Promise.resolve().then(afterCreate).catch(ex => toast(ex.message));
  });
  document.body.append(dialog);
  dialog.showModal();
  (title.required ? title : choice).focus();
}

// 按歌名批量创建歌单：逗号、顿号或换行分隔。
async function openPlaylistSongsEditor() {
  if ($('.playlist-editor')) return;
  const dialog = document.createElement('dialog');
  dialog.className = 'modal playlist-editor';
  dialog.setAttribute('aria-labelledby', 'playlist-editor-title');
  dialog.innerHTML = `<form>
    <h2 id="playlist-editor-title">${htmlText("按歌名新建歌单")}</h2>
    <label class="playlist-name">${htmlText("歌单名称")}<input name="title" maxlength="80" required></label>
    <label>${htmlText("歌曲列表")}<textarea name="songs" rows="8" placeholder="${htmlText("每行一首，或用逗号分隔")}" required></textarea></label>
    <p class="playlist-error" role="alert" hidden></p>
    <div class="scrape-footer"><button type="button" data-cancel>${htmlText("取消")}</button><button type="submit" class="primary">${htmlText("创建")}</button></div>
  </form>`;
  const form = $('form', dialog);
  const title = $('input[name="title"]', form);
  const songs = $('textarea[name="songs"]', form);
  const submit = $('button[type="submit"]', form);
  const cancel = $('[data-cancel]', form);
  const error = $('.playlist-error', form);
  cancel.addEventListener('click', () => dialog.close());
  dialog.addEventListener('cancel', e => { if (submit.disabled) e.preventDefault(); });
  dialog.addEventListener('close', () => dialog.remove(), { once: true });
  form.addEventListener('submit', async e => {
    e.preventDefault();
    if (submit.disabled) return;
    const name = title.value.trim();
    const names = songs.value.split(/[,，、\n]/).map(value => value.trim()).filter(Boolean);
    if (!name) return title.focus();
    if (!names.length) return songs.focus();
    submit.disabled = cancel.disabled = true;
    error.hidden = true;
    try {
      const result = await api('/playlists', { method: 'POST', body: { title: name, content_type: 'music', songs: names } });
      const unmatched = result?.unmatched || [];
      const added = result?.item_count ?? 0;
      dialog.close();
      toast(unmatched.length ? tr("已添加 {0} 首歌曲，未找到：{1}", (added), (unmatched.join("、"))) : tr("已添加 {0} 首歌曲", (added)));
      await loadPlaylists();
    } catch (ex) {
      error.textContent = ex.message;
      error.hidden = false;
      submit.disabled = cancel.disabled = false;
    }
  });
  document.body.append(dialog);
  dialog.showModal();
  title.focus();
}

async function loadPlaylists() {
  const root = $('#view-playlists');
  const type = state.contentType;
  const music = type === 'music';
  const data = await api('/playlists?content_type=' + type);
  if (type !== state.contentType) return;

  const rows = data.playlists.map(pl => `
    <div class="row">
      <span class="grow playlist-name"><strong>${esc(pl.title)}</strong>
        <span class="muted"> ${htmlText(music ? "{0} 首歌曲" : "{0} 部作品", pl.item_count)}</span></span>
      <button data-open="${pl.id}">${htmlText("打开")}</button>
      <button data-drop="${pl.id}" class="ghost">${htmlText("删除")}</button>
    </div>`).join('');

  root.innerHTML = `
    <div class="page-heading"><h1>${htmlText(music ? "我的歌单" : "我的书单")}</h1>${modeSwitch()}</div>
    <div class="panel">
      <div class="section-heading playlist-heading"><h2>${htmlText(music ? "歌单" : "书单")}</h2><span class="playlist-actions">${music ? `<button id="add-playlist-songs" class="ghost">${htmlText("按歌名新建")}</button>` : ''}<button id="add-playlist" class="primary">${htmlText(music ? "新建歌单" : "新建书单")}</button></span></div>
      ${rows || `<p class="empty">${htmlText(music ? "还没有歌单，先建一个" : "还没有书单，先建一个")}</p>`}
    </div>
    <div id="playlist-content"></div>
  `;

  bindMode(root, loadPlaylists);
  $('#add-playlist', root).addEventListener('click', () =>
    openPlaylistEditor(type, { afterCreate: loadPlaylists }).catch(ex => toast(ex.message)));
  $('#add-playlist-songs', root)?.addEventListener('click', () =>
    openPlaylistSongsEditor().catch(ex => toast(ex.message)));

  $$('[data-drop]', root).forEach(btn => btn.addEventListener('click', async () => {
    if (!confirm(tr(music ? "删除这个歌单？" : "删除这个书单？"))) return;
    try {
      await api('/playlists/' + btn.dataset.drop, { method: 'DELETE' });
      await loadPlaylists();
    } catch (ex) { toast(ex.message); }
  }));

  $$('[data-open]', root).forEach(btn => btn.addEventListener('click', () => openPlaylist(Number(btn.dataset.open))));
  showView('playlists');
}

async function openPlaylist(id) {
  try {
    const data = await api('/playlists/' + id);
    const box = $('#playlist-content');
    if (data.playlist.content_type === 'music') {
      const songs = data.songs || [];
      box.innerHTML = `<div class="section-heading"><h2>${esc(data.playlist.title)}</h2></div>
        ${songs.length ? songsHTML(songs) : `<p class="empty">${htmlText("这个歌单还是空的。")} <button id="browse-playlist-songs">${htmlText("浏览歌曲")}</button></p>`}`;
      $('#browse-playlist-songs', box)?.addEventListener('click', browsePlaylistSongs);
      bindSongs(box, songs);
    } else {
      box.innerHTML = data.works.length ? `<div class="grid">${data.works.map((w) => cardHTML(w)).join('')}</div>` : "<p class=\"empty\">" + htmlText("这个书单还是空的。") + "</p>";
      bindCards(box);
    }
    showView('playlists', { playlist: id });
  } catch (ex) {
    if (restoringRoute) throw ex;
    toast(ex.message);
  }
}

/* ---------- 详情 ---------- */

let workDetailRequest = 0;

async function openWork(id, savedShelfRoute) {
  const request = ++workDetailRequest;
  const route = currentRoute;
  const shelfKey = route?.type === 'audiobook' ? shelfScrollKey(route) : null;
  if (shelfKey) shelfScroll.set(shelfKey, window.scrollY);
  const fromShelf = savedShelfRoute ?? (shelfKey ? route : route?.fromShelf);
  try {
    const detail = await api('/works/' + id);
    const path = `/works/${id}/tracks`;
    const [tracks, readData, collectionData] = await Promise.all([
      detail.work.content_type === 'audiobook'
        ? listAll(path, 'tracks', {}, undefined, detail.work.track_count)
        : api(path).then(data => data.tracks),
      api(`/works/${id}/read-marks`).catch(() => ({ track_ids: [] })),
      state.member.admin ? api('/collections').catch(() => null) : null,
    ]);
    if (request !== workDetailRequest || !sameRoute(route, currentRoute)) return false;
    const collections = collectionData?.collections ?? [];
    state.current = detail.work;
    state.currentDetail = detail;
    state.position = detail.position;
    state.tracks = tracks;
    state.readMarks = new Set(readData.track_ids || []);
    state.chapterEdit = false;
    state.detailPage = 0;
    state.detailQuery = '';
    state.detailSummaryExpanded = false;

    state.detailCollections = collections;

    renderDetail(detail, collections);
    showView('detail', { id, ...(fromShelf ? { fromShelf } : {}) });
    if (route?.id !== id && detail.work.content_type === 'audiobook') revealBookProgress(id);
    if (state.member.admin && detail.work.content_type === 'music') void refreshScrapeBatches();
    return true;
  } catch (ex) {
    if (restoringRoute) throw ex;
    toast(ex.message);
    return false;
  }
}

function bookProgressTrackID(id) {
  const playing = state.playback;
  return playing?.work.id === id && !audio.paused && !audio.ended
    ? playing.tracks[playing.index]?.id
    : state.position?.track_id;
}

function revealBookProgress(id) {
  const row = $('#detail-tracks .chapter-progress');
  if (!row) return;
  requestAnimationFrame(() => {
    if (state.view === 'detail' && state.current?.id === id && row.isConnected) {
      row.scrollIntoView({ block: 'center' });
    }
  });
}

// orderedTracks 在编辑态返回草稿顺序，否则就是服务端给的顺序。
function orderedTracks() {
  if (!state.chapterEdit || !state.chapterDraft) return state.tracks;

  const byID = new Map(state.tracks.map((t) => [t.id, t]));
  return state.chapterDraft.order.map((id) => byID.get(id)).filter(Boolean);
}

let detailSummaryObserver;

function renderDetail(detail, collections = state.detailCollections || []) {
  const w = detail.work;
  const music = w.content_type === 'music';
  const labels = (detail.labels || []).map((l) => `<span class="muted">#${esc(l)}</span>`).join(' ');

  const root = $('#view-detail');
  detailSummaryObserver?.disconnect();
  root.innerHTML = `
    <button id="detail-back" class="text-button">${htmlText("← 返回媒体库")}</button>
    <div class="detail-head${music ? '' : ' book-detail'}">
      ${coverHTML(w, 'cover', 'div', music ? '' : bookReadBadge(!detailBookIsRead(w)))}
      <div>
        <h1 class="detail-title">${esc(bookDisplayTitle(w))}</h1>
        ${music ? `<p class="muted">${esc(w.author || tr("未知作者"))}${w.narrator ? tr(" · 演播 ") + esc(w.narrator) : ''}</p>
        <p class="muted">${htmlText("{0} 首歌曲", w.track_count)} · ${fmtDur(w.total_ms)}</p>` : bookCredits(w)}
        ${labels ? `<p>${labels}</p>` : ''}
        ${w.summary?.trim() ? music ? `<p>${esc(w.summary)}</p>` : `
          <div class="detail-summary-card">
            <p id="detail-summary" class="detail-summary">${esc(w.summary.trim())}</p>
            <button type="button" id="toggle-detail-summary" class="text-button" aria-controls="detail-summary" hidden></button>
          </div>
        ` : ''}
        <div class="detail-actions">
          <button class="primary" id="play-from-start">${htmlText("从头播放")}</button>
          ${state.position && state.position.track_id ? `<button id="play-resume">${htmlText("继续收听")}</button>` : ''}
          <button id="toggle-fav">${detail.favorite ? tr("取消收藏") : tr("收藏")}</button>
          ${state.member.admin ? `<button id="edit-metadata">${htmlText("编辑资料")}</button>` : ''}
          ${state.member.admin ? `<button id="scrape-work">${htmlText("刮削元数据")}</button>` : ''}
          ${state.member.admin ? `<button id="delete-work" class="ghost danger">${htmlText("从库中移除")}</button>` : ''}
          ${state.member.admin ? `
            <span class="muted" style="align-self:center">${htmlText("系列")}</span>
            <select id="series-select" style="min-width:150px">
              <option value="">${htmlText("（无）")}</option>
              ${collections.map((c) => `<option value="${c.id}"${c.id === w.collection_id ? ' selected' : ''}>${esc(c.title)}</option>`).join('')}
              <option value="__new">${htmlText("＋ 新建系列…")}</option>
            </select>
            <button id="save-series">${htmlText("保存")}</button>
            ${!music && w.collection_id ? `<label>${htmlText("系列顺序")} <input id="series-order" type="number" min="0" max="1000000" step="any" value="${esc(detail.series_order)}"></label>
            <button id="save-series-order">${htmlText("保存顺序")}</button>` : ''}` : ''}
        </div>
        ${music ? '' : '<div id="ebook-links" class="detail-actions"></div>'}
        ${state.member.admin && music ? scrapeProgressHTML('music', w.id) : ''}
      </div>
    </div>
    <div class="section-heading detail-list-heading"><h2>${music ? tr("歌曲列表") : tr("章节目录")}</h2><span class="muted"></span><input id="detail-search" value="${esc(state.detailQuery || '')}" placeholder="${htmlText(music ? "搜索歌曲" : "搜索章节")}" ${state.chapterEdit ? 'disabled' : ''}></div>
    <div id="detail-tracks" class="panel" style="padding:0;overflow:hidden"></div>
  `;

  const summary = $('#detail-summary', root);
  if (summary) {
    const toggle = $('#toggle-detail-summary', root);
    const updateSummary = () => {
      const expanded = state.detailSummaryExpanded;
      summary.classList.toggle('expanded', expanded);
      toggle.setAttribute('aria-expanded', String(expanded));
      toggle.textContent = tr(expanded ? "收起简介" : "展开简介");
      toggle.hidden = !expanded && summary.scrollHeight <= summary.clientHeight + 1;
    };
    toggle.onclick = () => {
      state.detailSummaryExpanded = !state.detailSummaryExpanded;
      updateSummary();
    };
    updateSummary();
    detailSummaryObserver = new ResizeObserver(updateSummary);
    detailSummaryObserver.observe(summary);
  }

  if (!music) renderEbookLinks(w.id);
  $('#save-series-order', root)?.addEventListener('click', async () => {
    const input = $('#series-order', root);
    if (!input.reportValidity()) return;
    try {
      const order = input.value === '' ? null : input.valueAsNumber;
      await api(`/works/${w.id}/series-order`, {method: 'PUT', body: {series_order: order}});
      detail.series_order = order;
      toast(tr("资料已保存"));
    } catch (error) {
      toast(error.message);
    }
  });
  renderScrapeProgress();
  $('#detail-back').addEventListener('click', () => {
    if (currentRoute?.fromShelf) history.back();
    else loadShelf().catch((ex) => toast(ex.message));
  });
  bindSearch($('#detail-search', root), value => {
    state.detailQuery = value;
    state.detailPage = 0;
    renderDetailTracks(detail);
  }, 250);
  $('#play-from-start').addEventListener('click', () => startPlayback(0, 0));

  const resumeBtn = $('#play-resume');
  if (resumeBtn) {
    resumeBtn.addEventListener('click', () => resumeCurrentWork(w.id));
  }

  $('#toggle-fav').addEventListener('click', async () => {
    try {
      if (detail.favorite) {
        await api('/favorites/' + w.id, { method: 'DELETE' });
        detail.favorite = false;
        toast(tr("已取消收藏"));
      } else {
        await api('/favorites/' + w.id, { method: 'PUT' });
        detail.favorite = true;
        toast(tr("已收藏"));
      }
      renderDetail(detail);
    } catch (ex) {
      toast(ex.message);
    }
  });

  $('#edit-metadata')?.addEventListener('click', () => {
    const locked = (w.locked_fields || 0) !== 0;
    const coverPreview = w.cover_path
      ? `<img src="works/${w.id}/cover${coverQuery(w.cover_hash)}" alt="">`
      : "<span class=\"muted\">" + htmlText("无封面") + "</span>";
    showModal(`<h3>${htmlText("编辑作品资料")}</h3><div class="form-grid"><label>${htmlText("书名 / 专辑名")}<input id="meta-title" value="${esc(w.title)}"></label><label>${htmlText("作者 / 歌手")}<input id="meta-author" value="${esc(w.author || '')}"></label><label>${htmlText("演播")}<input id="meta-narrator" value="${esc(w.narrator || '')}"></label></div><label>${htmlText("简介")}<textarea id="meta-summary" rows="5" style="width:100%">${esc(w.summary || '')}</textarea></label>
      <div class="row" style="margin:12px 0;gap:12px;align-items:center">
        <div class="cover" style="width:72px;height:96px;flex:none">${coverPreview}</div>
        <div>
          <button type="button" id="meta-cover-pick">${htmlText("更换封面")}</button>
          <input id="meta-cover-file" type="file" accept="image/jpeg,image/png,image/webp,image/gif" hidden>
          <p class="muted" style="margin:4px 0 0">${htmlText("自定义封面会自动锁定，一键刮削不会替换。")}</p>
        </div>
      </div>
      <label class="check-item"><input type="checkbox" id="meta-locked"${locked ? ' checked' : ''}><span>${htmlText("锁定书籍信息（一键刮削时不覆盖）")}</span></label>
      <div class="scrape-footer"><button id="meta-cancel">${htmlText("取消")}</button><button id="meta-save" class="primary">${htmlText("保存")}</button></div>`, back => {
      const coverInput = $('#meta-cover-file', back);
      $('#meta-cover-pick', back).onclick = () => coverInput.click();
      coverInput.onchange = async () => {
        const file = coverInput.files[0];
        if (!file) return;
        const form = new FormData();
        form.append('file', file);
        try {
          await apiRaw('/works/' + w.id + '/cover', 'POST', form);
          back.remove();
          toast(tr("封面已更新"));
          await openWork(w.id);
        } catch (ex) { toast(ex.message); }
      };
      $('#meta-cancel', back).onclick = () => back.remove();
      $('#meta-save', back).onclick = async () => {
        const title = $('#meta-title', back).value.trim(); if (!title) { toast(tr("请输入名称")); return; }
        const btn = $('#meta-save', back); btn.disabled = true;
        try { await api('/works/' + w.id, {method: 'PATCH', body: {title, author: $('#meta-author', back).value.trim(), narrator: $('#meta-narrator', back).value.trim(), summary: $('#meta-summary', back).value.trim(), locked_fields: $('#meta-locked', back).checked ? 31 : 0}}); back.remove(); toast(tr("资料已保存")); await openWork(w.id); }
        catch (ex) { toast(ex.message); btn.disabled = false; }
      };
    });
  });

  const scrapeBtn = $('#scrape-work');
  if (scrapeBtn) {
    scrapeBtn.addEventListener('click', async () => {
      if (music) { openBatchScrape('music', w.id); return; }
      scrapeBtn.disabled = true;
      scrapeBtn.textContent = tr("刮削中…");
      try {
        const list = await api('/plugins');
        const available = list.plugins.filter(p => p.enabled && p.content_type === w.content_type);
        if (!available.length) { toast(tr("没有适用于此类型的已启用插件")); return; }
        if (available.length === 1) {
          const result = await api('/works/' + w.id + '/scrape', { method: 'POST', body: {plugin_id: available[0].id, fallback: true} });
          openScrapeResults(w, result);
          return;
        }
        showModal(`<h3>${htmlText("选择刮削插件")}</h3><select id="scrape-plugin"><option value="">${htmlText(w.content_type === 'audiobook' ? "全部插件并行择优" : "全部适用插件")}</option>${available.map(p => `<option value="${p.id}"${w.content_type !== 'audiobook' && p.scrape_default ? ' selected' : ''}>${esc(p.name)}${p.scrape_default ? tr("（默认）") : ''}</option>`).join('')}</select><label class="check-item"><input type="checkbox" id="scrape-fallback" checked><span>${htmlText("无匹配时尝试其他适用插件")}</span></label><div class="scrape-footer"><button id="scrape-plugin-cancel">${htmlText("取消")}</button><button id="scrape-plugin-start" class="primary">${htmlText("开始刮削")}</button></div>`, back => {
          const chooser = $('#scrape-plugin', back);
          chooser.onchange = () => { $('#scrape-fallback', back).disabled = !chooser.value; };
          chooser.onchange();
          $('#scrape-plugin-cancel', back).onclick = () => back.remove();
          $('#scrape-plugin-start', back).onclick = async () => {
            const id = $('#scrape-plugin', back).value; const btn = $('#scrape-plugin-start', back); btn.disabled = true;
            try { const result = await api('/works/' + w.id + '/scrape', { method: 'POST', body: id ? {plugin_id: Number(id), fallback: $('#scrape-fallback', back).checked} : {} }); back.remove(); openScrapeResults(w, result); }
            catch (ex) { toast(ex.message); btn.disabled = false; }
          };
        });
      } catch (ex) {
        toast(ex.message);
      } finally {
        scrapeBtn.disabled = false;
        scrapeBtn.textContent = tr("刮削元数据");
      }
    });
  }

  const deleteWork = $('#delete-work');
  if (deleteWork) {
    deleteWork.addEventListener('click', async () => {
      const ok = confirm(
        tr("从库中移除《{0}》？", w.title) + '\n\n'
        + tr("磁盘上的音频文件不会被删除，只是不再显示，重新扫描也不会再出现。"),
      );
      if (!ok) return;

      try {
        await api('/works/' + w.id, { method: 'DELETE' });
        toast(tr("已从库中移除"));
        await loadShelf();
      } catch (ex) { toast(ex.message); }
    });
  }

  const saveSeries = $('#save-series');
  if (saveSeries) {    saveSeries.addEventListener('click', async () => {
      const value = $('#series-select').value;
      try {
        let collectionID = null;

        if (value === '__new') {
          const title = prompt(tr("新系列名称"));
          if (!title || !title.trim()) return;
          const created = await api('/collections', {
            method: 'POST',
            body: { title: title.trim() },
          });
          collectionID = created.id;
        } else if (value !== '') {
          collectionID = Number(value);
        }

        await api('/works/' + w.id, {
          method: 'PATCH',
          body: collectionID ? { collection_id: collectionID } : { clear_collection: true },
        });

        toast(tr("系列已更新"));
        await openWork(w.id);
      } catch (ex) {
        toast(ex.message);
      }
    });
  }

  renderDetailTracks(detail);
}

function renderDetailTracks(detail) {
  const music = detail.work.content_type === 'music';
  const progressTrackID = music ? null : bookProgressTrackID(detail.work.id);
  const allTracks = orderedTracks().map((track, index) => ({
    track, index, number: state.chapterEdit ? index + 1 : chapterNo(track, index),
  }));
  const query = state.detailQuery || '';
  const compactQuery = query.normalize('NFKC').replace(/\s+/g, '').toLowerCase();
  const filteredTracks = state.chapterEdit || !query ? allTracks : allTracks.filter(({ track, number }) => {
    if (music) return track.title.toLowerCase().includes(query.toLowerCase());
    if (/^\d+$/.test(compactQuery)) return number === Number(compactQuery);
    return chapterText(number).normalize('NFKC').replace(/\s+/g, '').toLowerCase().includes(compactQuery);
  });
  const pageSize = 40;
  const pages = music ? Math.max(1, Math.ceil(filteredTracks.length / pageSize)) : 1;
  state.detailPage = Math.min(state.detailPage || 0, pages - 1);
  const visibleTracks = !music || state.chapterEdit ? filteredTracks
    : filteredTracks.slice(state.detailPage * pageSize, (state.detailPage + 1) * pageSize);
  const tracksHTML = visibleTracks.map(({ track: t, index: i, number }) => {
    const read = state.readMarks.has(t.id);
    const progress = t.id === progressTrackID;
    if (state.chapterEdit) {
      return `
      <div class="track editing${read ? ' read' : ''}" data-i="${i}" data-track="${t.id}">
        <input type="checkbox" class="pick-ch" data-ch="${t.id}"${read ? ' checked' : ''}>
        <span class="track-idx">${number}</span>
        ${music
          ? `<input class="ch-title" data-title="${t.id}" value="${esc(state.chapterDraft.titles.get(t.id) ?? t.title)}">`
          : `<span class="track-title">${esc(chapterText(number))}</span>`}
        <span class="track-dur">${fmtDur(t.duration_ms)}</span>
        <span class="ch-move">
          <button class="ghost" data-move="${t.id}" data-dir="-1" title="${htmlText("上移")}"${i === 0 ? ' disabled' : ''}>↑</button>
          <button class="ghost" data-move="${t.id}" data-dir="1" title="${htmlText("下移")}"${i === state.tracks.length - 1 ? ' disabled' : ''}>↓</button>
        </span>
      </div>`;
    }
    return `
      <div class="track${read ? ' read' : ''}${progress ? ' chapter-progress' : ''}" data-i="${i}" data-track="${t.id}"${progress ? ' aria-current="true"' : ''}>
        <span class="track-idx">${number}</span>
        <span class="track-title">${esc(music ? t.title : chapterText(number))}${progress ? ` <span class="chapter-progress-label">${htmlText("继续收听")}</span>` : ''}${read ? "<span class=\"read-tag\">" + htmlText("已读") + "</span>" : ''}</span>
        <span class="track-dur">${fmtDur(t.duration_ms)}</span>
        <button class="ghost" data-play="${i}">${htmlText("播放")}</button>
      </div>`;
  }).join('');

  const chapterBar = `
    <div class="chapter-bar">
      <button id="toggle-chapter-edit" class="ghost${music ? '' : ' chapter-tool'}">${music ? '' : settingsIcon(state.chapterEdit
        ? 'm5 12 4 4L19 6'
        : 'm15 5 4 4M4 20l4-.8L20 7a2.8 2.8 0 0 0-4-4L4 15z'
      )}<span>${state.chapterEdit ? htmlText("完成") : htmlText("编辑")}</span></button>
      ${state.chapterEdit ? `
        <span class="muted" id="ch-count">${htmlText("已选 0 章")}</span>
        <button id="mark-read">${htmlText("标记已读")}</button>
        <button id="mark-unread">${htmlText("取消已读")}</button>
        <button id="select-all-chapters" class="ghost">${htmlText("全选")}</button>
        ${music ? '' : `<button id="mark-read-through" class="ghost">${htmlText("按集数标记已读")}</button>
          <button id="all-read">${htmlText("全部已读")}</button>
          <button id="all-unread">${htmlText("全部未读")}</button>`}
      ` : `<span class="muted">${music ? htmlText("{0} 首歌曲", state.tracks.length) : htmlText("{0} 章已读", `${state.readMarks.size} / ${state.tracks.length}`)}</span>`}
    </div>`;

  const root = $('#detail-tracks');
  root.classList.toggle('browsing-chapters', !music && !state.chapterEdit);
  $('.detail-list-heading .muted', $('#view-detail')).textContent =
    tr(music ? "{0} 首歌曲" : "{0} 章", filteredTracks.length);
  root.innerHTML = `
      ${chapterBar}
      ${tracksHTML || "<p class=\"empty\">" + htmlText("没有匹配的音轨") + "</p>"}
      ${!state.chapterEdit && pages > 1 ? `<div class="detail-pagination"><button id="detail-prev" ${state.detailPage === 0 ? 'disabled' : ''}>${htmlText("上一页")}</button><span>${state.detailPage + 1} / ${pages}</span><button id="detail-next" ${state.detailPage + 1 >= pages ? 'disabled' : ''}>${htmlText("下一页")}</button></div>` : ''}
  `;
  $('#detail-prev', root)?.addEventListener('click', () => { state.detailPage--; renderDetailTracks(detail); });
  $('#detail-next', root)?.addEventListener('click', () => { state.detailPage++; renderDetailTracks(detail); });
  root.onclick = (e) => {
    const row = e.target.closest('.track');
    if (!row) return;
    e.stopPropagation();
    if (!state.chapterEdit) {
      startPlayback(Number(row.dataset.i), 0);
      return;
    }

    // 输入框和按钮保留自己的操作，点击行的其它位置则勾选章节。
    if (e.target.closest('button, input')) return;
    const box = row.querySelector('.pick-ch');
    box.checked = !box.checked;
    syncChapterCount();
  };

  bindChapterBar(root, detail);
  if (state.playback) highlightTrack(state.playback.index);
}

function syncChapterCount() {
  const picked = $$('.pick-ch').filter((b) => b.checked).length;
  const label = $('#ch-count');
  if (label) label.textContent = tr("已选 {0} 章", (picked));
}

function bindChapterBar(root, detail) {
  const toggle = $('#toggle-chapter-edit', root);
  if (toggle) {
    toggle.addEventListener('click', async () => {
      if (state.chapterEdit) {
        await saveChapterEdit(detail);
        return;
      }
      state.chapterEdit = true;
      state.chapterDraft = {
        order: state.tracks.map((t) => t.id),
        titles: new Map(),
      };
      renderDetail(detail, state.detailCollections || []);
    });
  }

  $('#mark-read-through', root)?.addEventListener('click', () => {
    showModal(`<form id="mark-through-form"><h3>${htmlText("按集数标记已读")}</h3>
      <label>${htmlText("集数（包含该集）")} <input id="mark-through-number" type="number" min="1" step="1" required autofocus></label>
      <div class="scrape-footer"><button type="button" data-cancel>${htmlText("取消")}</button><button class="primary">${htmlText("标记已读")}</button></div></form>`, modal => {
      $('[data-cancel]', modal).onclick = () => modal.remove();
      $('#mark-through-form', modal).onsubmit = async event => {
        event.preventDefault();
        const count = $('#mark-through-number', modal).valueAsNumber;
        const ids = state.tracks.filter((track, index) => chapterNo(track, index) <= count && !state.readMarks.has(track.id)).map(track => track.id);
        modal.remove();
        if (ids.length) await setChaptersRead(detail, true, ids);
        else toast(tr("已标记 {0} 章为已读", 0));
      };
    });
  });

  for (const read of [true, false]) {
    const button = $(read ? '#all-read' : '#all-unread', root);
    if (!button) continue;
    button.onclick = async () => {
      const marks = state.readMarks;
      const buttons = $$('.chapter-bar button', root);
      buttons.forEach(b => b.disabled = true);
      try {
        if (!read) await stopBookForReset(detail.work.id);
        const result = await api(`/works/${detail.work.id}/read-marks`, {method: read ? 'PUT' : 'DELETE'});
        if (!read && homeSelections.get('audiobook')?.work.id === detail.work.id) homeSelections.delete('audiobook');
        if (state.readMarks !== marks || state.view !== 'detail') return;
        state.readMarks = new Set(result.track_ids);
        if (!read) {
          state.position = detail.position = {revision: result.revision || 0};
          renderDetail(detail);
          return;
        }
        const badge = $('#view-detail .book-read-badge');
        if (badge) badge.hidden = !detailBookIsRead(detail.work);
        renderDetailTracks(detail);
      } catch (error) { toast(error.message); }
      finally { buttons.forEach(b => b.disabled = false); }
    };
  }
  const markRead = $('#mark-read', root);
  if (markRead) markRead.addEventListener('click', () => setChaptersRead(detail, true));

  const markUnread = $('#mark-unread', root);
  if (markUnread) markUnread.addEventListener('click', () => setChaptersRead(detail, false));

  const selectAll = $('#select-all-chapters', root);
  if (selectAll) {
    selectAll.addEventListener('click', () => {
      const boxes = $$('.pick-ch', root);
      const allChecked = boxes.length > 0 && boxes.every((b) => b.checked);
      boxes.forEach((b) => { b.checked = !allChecked; });
      syncChapterCount();
    });
  }

  $$('.pick-ch', root).forEach((b) => b.addEventListener('change', syncChapterCount));
  syncChapterCount();

  // 编辑态：标题改在草稿里，上下箭头只调草稿顺序，点「完成」时一起提交。
  $$('.ch-title', root).forEach((input) => {
    input.addEventListener('input', () => {
      if (state.chapterDraft) {
        state.chapterDraft.titles.set(Number(input.dataset.title), input.value);
      }
    });
    input.addEventListener('keydown', (e) => {
      if (e.key === 'Enter') input.blur();
    });
    // 行点击会触发播放，输入框里不该被带跑。
    input.addEventListener('click', (e) => e.stopPropagation());
  });

  $$('[data-move]', root).forEach((btn) => {
    btn.addEventListener('click', (e) => {
      e.stopPropagation();
      const draft = state.chapterDraft;
      if (!draft) return;

      const id = Number(btn.dataset.move);
      const dir = Number(btn.dataset.dir);
      const from = draft.order.indexOf(id);
      const to = from + dir;
      if (from < 0 || to < 0 || to >= draft.order.length) return;

      draft.order.splice(from, 1);
      draft.order.splice(to, 0, id);
      renderDetail(detail, state.detailCollections || []);
    });
  });
}

// saveChapterEdit 提交标题和顺序，两个都是幂等的，没改就不发请求。
async function saveChapterEdit(detail) {
  const draft = state.chapterDraft;
  state.chapterEdit = false;
  state.chapterDraft = null;
  if (!draft) return;

  const renamed = [];
  for (const t of state.tracks) {
    const want = (draft.titles.get(t.id) ?? '').trim();
    if (want && want !== t.title) renamed.push({ id: t.id, title: want });
  }
  const reordered = draft.order.some((id, i) => id !== state.tracks[i].id);

  try {
    await Promise.all(renamed.map((r) => api('/tracks/' + r.id, {
      method: 'PATCH',
      body: { title: r.title },
    })));
    if (reordered) {
      await api(`/works/${detail.work.id}/tracks/order`, {
        method: 'PUT',
        body: { track_ids: draft.order },
      });
    }
    if (renamed.length || reordered) toast(tr("章节已更新"));
  } catch (ex) {
    toast(ex.message);
  }

  await openWork(detail.work.id);
}

async function setChaptersRead(detail, read, ids = $$('.pick-ch').filter(b => b.checked).map(b => Number(b.dataset.ch))) {
  if (!ids.length) return toast(tr("先勾选章节"));

  const marks = state.readMarks;
  let failed = 0;
  for (let offset = 0; offset < ids.length; offset += 6) {
    const batch = ids.slice(offset, offset + 6);
    const results = await Promise.allSettled(batch.map(id => api(
      `/works/${detail.work.id}/read-marks/${id}`,
      { method: read ? 'PUT' : 'DELETE' },
    )));
    results.forEach((result, index) => {
      if (result.status === 'rejected') failed++;
      else if (read) marks.add(batch[index]);
      else marks.delete(batch[index]);
    });
  }
  const count = ids.length - failed;
  toast(read ? tr("已标记 {0} 章为已读", count) : tr("已取消 {0} 章的已读", count));
  if (failed) toast(tr("{0} 章更新失败", failed));
  if (state.view === 'detail' && state.readMarks === marks) {
    const badge = $('#view-detail .book-read-badge');
    if (badge) badge.hidden = !detailBookIsRead(detail.work);
    renderDetailTracks(detail);
  }
}

async function stopBookForReset(id) {
  if (pendingPresentation?.work.id === id) {
    ++playbackRequest;
    restorePlaybackPresentation();
  }
  if (state.playback?.work.id !== id) return;
  const playback = state.playback;
  state.playback = null;
  stopSaving();
  audio.pause();
  audio.removeAttribute('src');
  audio.load();
  if (sleepTimer?.bookID === id) clearSleepTimer();
  if (!pendingPresentation) {
    restorePlaybackPresentation();
    if (navigator.mediaSession) navigator.mediaSession.metadata = null;
  }
  await Promise.all([state.saveChain, playback.marking]);
}

function detailBookIsRead(work) {
  return work.track_count > 0 && state.readMarks.size >= work.track_count;
}

/* ---------- 播放 ---------- */

const audio = $('#audio');
let playbackRequest = 0, pendingPlayback = null, pendingPresentation = null;
function displayedPlayback() { return pendingPresentation || state.playback; }

function setPlayerLoading(loading) {
  for (const button of [$('#p-toggle'), $('.now-toggle')]) {
    button.classList.toggle('is-loading', loading);
    button.setAttribute('aria-busy', String(loading));
  }
}

function showPendingPlayback(request, presentation) {
  if (!pendingPresentation && state.playback) {
    const type = state.playback.work.content_type;
    homeSelections.set(type, { ...currentHomeItem(type), selectedAt: Date.now() });
  }
  pendingPlayback = request;
  pendingPresentation = presentation;
  $('#p-toggle').disabled = true;
  $('#p-seek').disabled = true;
  state.seeking = false;
  $('#p-cur').textContent = fmtDur(0);
  $('#p-dur').textContent = fmtDur(presentation.tracks[presentation.index].duration_ms);
  setSeekValue(0);
  $('#player').hidden = false;
  setPlayerLoading(true);
  renderPlayerDetails(presentation);
  if (presentation.work.content_type === 'music') {
    loadPlayingSongMetadata(presentation, presentation.tracks[presentation.index]);
  }
  highlightCurrentSong();
  updateHomePlayback();
  if (nowPlaying.open) updateNowPlaying();
}

function clearPendingPlayback() {
  pendingPlayback = null;
  pendingPresentation = null;
  $('#p-toggle').disabled = false;
  $('#p-seek').disabled = false;
}

function restorePlaybackPresentation() {
  clearPendingPlayback();
  setPlayerLoading(false);
  if (state.playback) renderPlayerDetails(state.playback);
  else {
    $('#player').hidden = true;
    if (nowPlaying.open) nowPlaying.close();
  }
  highlightCurrentSong();
  updateHomePlayback();
  updateNowPlaying();
}

function playingSong(playback) {
  const work = playback.work;
  const track = playback.tracks[playback.index];
  const song = playback.song?.id === track.id ? playback.song : {};
  const metadata = playback.musicMetadata?.id === track.id ? playback.musicMetadata.data : null;
  const filename = (track.title || '').trim();
  const cleanTitle = filename.replace(/_(?:h|hq|sq)$/i, '').trim() || filename;
  const parts = cleanTitle.match(/^(.+?)\s+-\s+(.+)$/);
  const artist = metadata?.artist || song.artist || work.author;
  const prefix = parts?.[1].trim();
  const creditKey = value => value.normalize().toLowerCase().replace(/\s+[_/&]\s+/g, ' & ');
  const hasArtistPrefix = prefix && (!artist || creditKey(prefix) === creditKey(artist));
  return {
    id: track.id,
    work_id: work.id,
    title: hasArtistPrefix ? parts[2].trim() : cleanTitle,
    artist: artist || (hasArtistPrefix ? prefix : ''),
    album_title: metadata?.album_title || song.album_title || work.title,
    cover_path: work.cover_path,
    cover_hash: metadata?.cover_path ? metadata.cover_hash
      : song.track_cover ? song.cover_hash : work.cover_hash,
    track_cover: Boolean(metadata?.cover_path || song.track_cover),
  };
}

function publishPlaybackArtwork(title, artist, album, path, hash) {
  if (!navigator.mediaSession || typeof MediaMetadata !== 'function') return;
  const artwork = path
    ? [{ src: new URL(path + '?token=' + encodeURIComponent(state.token) + (hash ? '&v=' + encodeURIComponent(hash) : ''), document.baseURI).href }]
    : [];
  navigator.mediaSession.metadata = new MediaMetadata({ title, artist, album, artwork });
}

function renderPlayerDetails(playback) {
  const music = playback.work.content_type === 'music';
  const cover = $('#p-cover');
  const title = $('#p-title');
  cover.hidden = false;
  $('#p-details').classList.add('player-meta-with-cover');
  if (music) {
    const song = playingSong(playback);
    title.textContent = song.title;
    $('#p-chapter').textContent = [song.artist || tr("未知歌手"), song.album_title].filter(Boolean).join(' · ');
    if (!podcastPlayback) publishPlaybackArtwork(song.title, song.artist, song.album_title,
      song.track_cover ? `tracks/${song.id}/cover` : song.cover_path ? `works/${song.work_id}/cover` : null,
      song.cover_hash);
    const artwork = songCoverHTML(song, 'cover player-song-cover', 'span');
    if (cover.innerHTML !== artwork) cover.innerHTML = artwork;
  } else {
    const {work, tracks, index} = playback;
    title.textContent = bookDisplayTitle(work);
    $('#p-chapter').textContent = chapterText(chapterNo(tracks[index], index), work.track_count || tracks.length);
    if (!podcastPlayback) publishPlaybackArtwork(bookDisplayTitle(work), work.author || '', $('#p-chapter').textContent,
      work.cover_path ? `works/${work.id}/cover` : null, work.cover_hash);
    const artwork = coverHTML(work, 'cover player-song-cover', 'span');
    if (cover.innerHTML !== artwork) cover.innerHTML = artwork;
  }
  title.title = title.textContent;
}

function loadPlayingSongMetadata(playback, track, refresh = false) {
  const previous = playback.musicMetadata?.id === track.id ? playback.musicMetadata : null;
  if (previous && !refresh) return;
  const request = {id: track.id, data: previous?.data ?? null};
  playback.musicMetadata = request;
  api('/tracks/' + track.id + '/music-metadata').then(metadata => {
    request.data = metadata;
    const visible = displayedPlayback();
    if (visible?.musicMetadata !== request) return;
    renderPlayerDetails(visible);
    if (metadata.cover_path) {
      const artwork = songCoverHTML(playingSong(visible), 'cover song-cover', 'span');
      for (const cover of $$('[data-song-id="' + track.id + '"] .song-cover')) {
        if (cover.outerHTML !== artwork) cover.outerHTML = artwork;
      }
    }
    updateHomePlayback();
    if (nowPlaying.open) renderNowPlaying();
  }).catch(() => {
    if (displayedPlayback()?.musicMetadata === request) displayedPlayback().musicMetadata = previous;
  });
}

async function startPlayback(index, offsetMs, fromPlayer = false, suppliedSource = null, saved = false, request = null) {
  const source = fromPlayer ? state.playback : suppliedSource || { work: state.current, tracks: state.tracks, position: state.position };
  if (!source || !source.tracks[index]) return false;
  request ??= ++playbackRequest;
  if (state.playback && !saved) {
    showPendingPlayback(request, { ...source, index });
    await savePosition();
  }
  if (request !== playbackRequest) return false;
  if (!fromPlayer && source.work.content_type === 'audiobook') {
    let settings;
    try {
      settings = await api('/works/' + source.work.id + '/playback-settings', {signal: AbortSignal.timeout?.(3000)});
    } catch (_) { /* 网络不可用时沿用当前书籍的设置。 */ }
    if (request !== playbackRequest) return false;
    if (settings || state.playback?.work.id !== source.work.id) {
      bookSpeed = settings?.speed ?? 1;
      bookSpeedMax = Math.max(bookSpeedMax, bookSpeed);
      bookIntro = settings?.intro ?? 0;
      bookOutro = settings?.outro ?? 0;
      bookRewind = settings?.rewind ?? 30;
      bookForward = settings?.forward ?? 30;
      syncSpeedButtons();
    }
  }
  if (sleepTimer?.bookID && (sleepTimer.bookID !== source.work.id || source.work.content_type !== 'audiobook')) clearSleepTimer();
  const previewMetadata = pendingPresentation?.musicMetadata;
  clearPendingPlayback();
  if (!fromPlayer && !suppliedSource && state.current?.id === source.work.id) source.position = state.position;
  if (!fromPlayer) {
    state.playQueue = null;
    state.queueIndex = -1;
  }
  if (fromPlayer) source.index = index;
  else state.playback = { ...source, index };
  state.playback.index = index;
  state.playback.startRecorded = false;
  state.playback.resumeAfterSleep = false;
  const track = source.tracks[index];
  if (previewMetadata?.id === track.id) state.playback.musicMetadata = previewMetadata;
  const music = source.work.content_type === 'music';
  const resumeAt = Math.max(0, (offsetMs || 0) / 1000);
  setSeekValue(0);
  $('#p-cur').textContent = fmtDur(offsetMs);
  audio.defaultPlaybackRate = music ? 1 : bookSpeed;
  loadTrackSource(track, resumeAt, false);
  audio.playbackRate = audio.defaultPlaybackRate;
  $('#player').hidden = false;
  renderPlayerDetails(state.playback);
  if (music) loadPlayingSongMetadata(state.playback, track);
  homeSelections.set(source.work.content_type, { ...currentHomeItem(source.work.content_type), selectedAt: Date.now() });
  updateHomePlayback();
  $('#p-dur').textContent = fmtDur(track.duration_ms);
  $('#p-mode').hidden = !music;
  $('#p-back15').hidden = music;
  $('#p-forward15').hidden = music;
  $('#p-prev').title = music ? tr("上一首") : tr("上一章");
  $('#p-next').title = music ? tr("下一首") : tr("下一章");
  $('#p-rate').hidden = music;
  highlightTrack(index);
  updateNowPlaying();
  startSaving();
  return true;
}

// loadTrackSource 先走原文件直出；浏览器解不了就自动切到服务端转码。
function loadTrackSource(track, resumeAt, transcoded) {
  const token = encodeURIComponent(state.token);
  const url = transcoded
    ? `tracks/${track.id}/transcode?token=${token}`
    : `tracks/${track.id}/audio?token=${token}`;

  setPlayerLoading(true);
  audio.onerror = () => {
    if (pendingPlayback) return;
    if (transcoded) {
      setPlayerLoading(false);
      toast(tr("播放失败"));
    } else {
      toast(tr("当前格式浏览器放不了，正在服务端转码，稍等一下…"));
      loadTrackSource(track, resumeAt, true);
    }
  };

  audio.src = url;

  audio.onloadedmetadata = () => {
    if (state.playback?.work.content_type === 'audiobook' && audio.duration > bookIntro + bookOutro) {
      resumeAt = Math.max(resumeAt, bookIntro);
    }
    if (!resumeAt) return;
    try { audio.currentTime = resumeAt; } catch (_) { /* 元数据没好就先算了 */ }
  };

  audio.play().catch(error => {
    if (error.name === 'NotAllowedError' && !pendingPlayback) setPlayerLoading(false);
  });
}

function highlightTrack(index) {
  $$('.track').forEach((row) => row.classList.toggle('playing', Number(row.dataset.i) === index && state.current?.id === state.playback?.work.id));
  highlightCurrentSong();
}

function highlightCurrentSong(root = document) {
  const playback = displayedPlayback();
  const id = !podcastPlayback && (pendingPresentation || !audio.ended) && playback?.work.content_type === 'music'
    ? playback.tracks[playback.index]?.id : null;
  $$('[data-song-id]', root).forEach(row => {
    const current = id === Number(row.dataset.songId);
    row.classList.toggle('currently-playing', current);
    const button = $('.song-name', row);
    if (current) button.setAttribute('aria-current', 'true');
    else button.removeAttribute('aria-current');
  });
}

function startSaving() {
  stopSaving();
  state.saveTimer = setInterval(() => {
    if (!audio.paused) void savePosition();
  }, 5000);
}

function stopSaving() {
  if (state.saveTimer) {
    clearInterval(state.saveTimer);
    state.saveTimer = null;
  }
}

async function savePosition(finished = false, keepalive = false) {
  const playback = state.playback;
  if (!playback || audio.readyState === HTMLMediaElement.HAVE_NOTHING) return state.saveChain;
  const track = playback.tracks[playback.index];
  if (!track) return;
  const ended = finished || audio.ended;
  const next = ended && playback.work.content_type === 'audiobook' ? playback.tracks[playback.index + 1] : null;
  const offset = next ? 0 : Math.max(0, Math.floor(audio.currentTime * 1000));
  finished = ended && !next;
  const isIPad = /Mac/i.test(navigator.platform || '') && navigator.maxTouchPoints > 1;
  const operation = async () => {
  if (playback.conflict) return;
  try {
    const res = await fetch(`works/${playback.work.id}/position`, {
      method: 'PUT',
      keepalive,
      headers: { Authorization: 'Bearer ' + state.token, 'Content-Type': 'application/json', 'Accept-Language': croonLanguage },
      body: JSON.stringify({ track_id: (next || track).id, offset_ms: offset, revision: playback.position ? playback.position.revision : 0, finished, client_type: 'croon', ...(isIPad ? { platform: 'iPad' } : {}) }),
    });
    if (res.status === 409) {
      const data = await res.json();
      playback.position = data.current;
      playback.conflict = true;
      toast(tr("另一台设备更新了进度，请重新打开作品"));
      stopSaving();
      return;
    }
    if (!res.ok) throw new Error(tr("保存失败"));
    if (res.ok) {
      playback.position = await res.json();
      if (state.current?.id === playback.work.id) state.position = playback.position;
    }
  } catch (_) { toast(tr("进度保存失败，请检查网络")); }
  };
  state.saveChain = (state.saveChain || Promise.resolve()).then(operation, operation);
  return state.saveChain;
}

$('#p-toggle').addEventListener('click', () => {
  if (audio.paused) {
    if (audio.ended && state.playback?.resumeAfterSleep) void movePlayback(1, true);
    else audio.play();
  } else {
    audio.pause();
    setPlayerLoading(false);
  }
});

let shuffledQueue, shuffleRemaining = [], shuffleHistory = [];

function shuffleIndex(queue, current, direction) {
  if (shuffledQueue !== queue) {
    shuffledQueue = queue;
    shuffleRemaining = [];
    shuffleHistory = [];
  }
  if (direction < 0) {
    const previous = shuffleHistory.pop();
    if (previous === undefined) return -1;
    shuffleRemaining = shuffleRemaining.filter(i => i !== previous && i !== current);
    shuffleRemaining.push(current);
    return previous;
  }
  shuffleRemaining = shuffleRemaining.filter(i => i !== current);
  if (!shuffleRemaining.length) {
    shuffleRemaining = queue.map((_, i) => i).filter(i => i !== current);
    for (let i = shuffleRemaining.length - 1; i > 0; i--) {
      const j = Math.floor(Math.random() * (i + 1));
      [shuffleRemaining[i], shuffleRemaining[j]] = [shuffleRemaining[j], shuffleRemaining[i]];
    }
  }
  if (!shuffleRemaining.length) return -1;
  shuffleHistory.push(current);
  return shuffleRemaining.pop();
}

async function movePlayback(direction, automatic = false) {
  const playing = state.playback;
  if (!playing || pendingPlayback) return;
  const music = playing.work.content_type === 'music';
  if (automatic && music && state.playMode === 'single') return startPlayback(playing.index, 0, true, null, true);
  const queue = music && state.playQueue?.length ? state.playQueue : playing.tracks;
  const current = queue === state.playQueue ? state.queueIndex : playing.index;
  let index = current + direction;
  if (music && state.playMode === 'shuffle') index = shuffleIndex(queue, current, direction);
  else if (music && automatic && index >= queue.length) index = 0;
  if (index < 0 || index >= queue.length) return;
  if (queue === state.playQueue) {
    await playSong(queue[index], queue, { alreadySaved: automatic });
  } else {
    await startPlayback(index, 0, true, null, automatic);
  }
}
$('#p-prev').addEventListener('click', () => movePlayback(-1));
$('#p-next').addEventListener('click', () => movePlayback(1));
$('#p-back15').addEventListener('click', () => { if (!pendingPlayback) audio.currentTime = Math.max(0, audio.currentTime - bookRewind); });
$('#p-forward15').addEventListener('click', () => { if (!pendingPlayback) audio.currentTime = Math.min(audio.duration || Infinity, audio.currentTime + bookForward); });
const playbackModes = ['sequence', 'single', 'shuffle'];
try {
  const savedMode = localStorage.getItem('croon.playMode');
  if (playbackModes.includes(savedMode)) state.playMode = savedMode;
} catch (_) { /* Browser storage is optional. */ }

function syncPlaybackModeButton() {
  const labels = { sequence: ['↻', tr("列表循环")], single: ['↻¹', tr("单曲循环")], shuffle: ['⤨', tr("随机播放")] };
  const [icon, label] = labels[state.playMode];
  $('#p-mode').textContent = icon;
  $('#p-mode').title = label;
  return label;
}
syncPlaybackModeButton();

$('#p-mode').addEventListener('click', () => {
  state.playMode = playbackModes[(playbackModes.indexOf(state.playMode) + 1) % playbackModes.length];
  shuffledQueue = null;
  try { localStorage.setItem('croon.playMode', state.playMode); } catch (_) { /* Browser storage is optional. */ }
  const label = syncPlaybackModeButton();
  syncNowControls();
  toast(label);
});
$('#p-queue').addEventListener('click', () => {
  const playback = state.playback;
  if (!playback) return;
  if (playback.work.content_type === 'music') {
    openNowMusicQueue();
    return;
  }
  const queue = playback.tracks;
  showModal(`<div class="queue-panel"><h2>${htmlText("播放队列")}</h2><p class="muted">${htmlText("{0} 首 / 章", (queue.length))}</p><div class="queue-list">${queue.map((track, i) => `<button data-queue="${i}"><span>${esc(chapterText(chapterNo(track, i)))}</span><small>${fmtDur(track.duration_ms)}</small></button>`).join('')}</div></div>`, (modal) => {
    $$('[data-queue]', modal).forEach((el) => el.addEventListener('click', () => {
      const index = Number(el.dataset.queue);
      modal.remove();
      startPlayback(index, 0, true);
    }));
  });
});

audio.addEventListener('playing', () => {
  if (pendingPlayback) return;
  highlightCurrentSong();
  setPlayerLoading(false);
  const playback = state.playback;
  if (playback?.work.content_type === 'music') {
    updateHomePlayback();
    if (!playback.startRecorded) {
      playback.startRecorded = true;
      void savePosition();
    }
  }
});
audio.addEventListener('waiting', () => {
  if (state.playback && !audio.paused) setPlayerLoading(true);
});
audio.addEventListener('play', () => {
  $('#p-toggle').textContent = '⏸';
  if (state.playback && !state.saveTimer && !state.playback.conflict) startSaving();
  syncNowControls();
});
audio.addEventListener('pause', () => {
  $('#p-toggle').textContent = '▶';
  syncHomeMusicButton();
  syncNowControls();
  if (!audio.ended) savePosition();
});

audio.addEventListener('timeupdate', () => {
  if (pendingPlayback || state.seeking) return;
  const dur = audio.duration || 0;
  if (!dur) return;
  if (Number.isFinite(dur) && !audio.paused && !audio.ended && state.playback?.work.content_type === 'audiobook' &&
      bookOutro && dur > bookIntro + bookOutro && audio.currentTime >= dur - bookOutro && audio.currentTime < dur) {
    audio.currentTime = dur;
    return;
  }
  $('#p-cur').textContent = fmtDur(audio.currentTime * 1000);
  $('#p-dur').textContent = fmtDur(dur * 1000);
  setSeekValue(Math.round((audio.currentTime / dur) * 1000));
  syncNowProgress();
});

// 滑块已播部分靠 CSS 变量上色，值改了要同步过去，否则整条都是灰的。
function setSeekValue(value) {
  const seek = $('#p-seek');
  seek.value = String(value);
  seek.style.setProperty('--fill', (Number(value) / 10) + '%');
}

$('#p-seek').addEventListener('input', (e) => {
  state.seeking = true;
  e.target.style.setProperty('--fill', (Number(e.target.value) / 10) + '%');
});
$('#p-seek').addEventListener('change', () => {
  const dur = audio.duration || 0;
  if (dur) audio.currentTime = (Number($('#p-seek').value) / 1000) * dur;
  state.seeking = false;
  savePosition();
});

// 切章会改写播放索引，先记录刚听完的章节，再独立保存续播位置。
async function markCompletedChapter(work, track) {
  if (work.content_type !== 'audiobook' || !track) return;
  try {
    await api(`/works/${work.id}/read-marks/${track.id}`, { method: 'PUT' });
  } catch (_) {
    toast(tr("{0} 章更新失败", 1));
    return;
  }
  if (state.current?.id !== work.id) return;
  state.readMarks.add(track.id);
  if (state.view !== 'detail') return;
  const badge = $('#view-detail .book-read-badge');
  if (badge) badge.hidden = !detailBookIsRead(work);
  if (!state.chapterEdit && state.currentDetail) renderDetailTracks(state.currentDetail);
}

audio.addEventListener('ended', () => {
  highlightCurrentSong();
  const playback = state.playback;
  if (!playback) return;
  const saved = savePosition(true);
  if (pendingPlayback) return;
  const marked = playback.marking = markCompletedChapter(playback.work, playback.tracks[playback.index]);
  setPlayerLoading(false);
  if (playback.work.content_type === 'audiobook' && playback.index === playback.tracks.length - 1) {
    if (sleepTimer?.bookID === playback.work.id) clearSleepTimer();
    stopSaving();
    Promise.all([saved, marked]).then(() => {
      if (state.playback === playback && currentRoute?.view === 'home') loadHome().catch(() => {});
    });
    return;
  }
  if (tickSleepTimer()) {
    stopSaving();
    return;
  }
  if (sleepTimer?.bookID === playback.work.id) {
    if (--sleepTimer.chapters <= 0) {
      playback.resumeAfterSleep = true;
      clearSleepTimer();
      stopSaving();
      return;
    }
    syncSleepButton();
  }
  void movePlayback(1, true);
});

let sleepTimer = null, sleepTick = null;
const sleepDialog = $('#sleep-dialog');
const sleepButton = $('#now-sleep');
const sleepRemaining = $('#now-sleep-remaining');

function syncSleepButton() {
  sleepButton.setAttribute('aria-pressed', String(Boolean(sleepTimer)));
  sleepRemaining.hidden = !sleepTimer;
  sleepRemaining.textContent = sleepTimer?.bookID
    ? tr("还剩 {0} 章", sleepTimer.chapters)
    : sleepTimer ? fmtDur(Math.max(1, Math.ceil((sleepTimer.deadline - Date.now()) / 1000)) * 1000) : '';
}

function clearSleepTimer() {
  clearInterval(sleepTick);
  sleepTick = null;
  sleepTimer = null;
  syncSleepButton();
}

function tickSleepTimer() {
  if (sleepTimer?.deadline && Date.now() >= sleepTimer.deadline) {
    clearSleepTimer();
    if (pendingPlayback) {
      ++playbackRequest;
      clearPendingPlayback();
      setPlayerLoading(false);
    }
    audio.pause();
    return true;
  } else if (sleepTimer) {
    syncSleepButton();
  }
}

sleepButton.onclick = () => {
  const book = state.playback?.work.content_type === 'audiobook' ? state.playback.work : null;
  sleepDialog.innerHTML = `<h3 id="sleep-heading">${htmlText("定时关闭")}</h3>
    <form>
      ${book ? `<div class="row">
        <label for="sleep-unit">${htmlText("定时方式")}</label>
        <select id="sleep-unit">
          <option value="minutes">${htmlText("按分钟")}</option>
          <option value="chapters"${sleepTimer?.bookID ? ' selected' : ''}>${htmlText("按章节")}</option>
        </select>
      </div>` : ''}
      <div class="row sleep-presets"></div>
      <label class="sleep-custom"><span data-sleep-label></span>
        <input id="sleep-count" type="number" inputmode="numeric" min="1" max="999" step="1" required>
      </label>
      <div class="scrape-footer">
        ${sleepTimer ? `<button type="button" data-sleep-clear>${htmlText("取消定时")}</button>` : ''}
        <button type="button" data-sleep-close>${htmlText("关闭")}</button>
        <button type="submit" class="primary">${htmlText("设置")}</button>
      </div>
    </form>`;
  const unit = $('#sleep-unit', sleepDialog);
  const countInput = $('#sleep-count', sleepDialog);
  const chaptersMode = () => unit?.value === 'chapters';
  function apply(count) {
    if (!Number.isInteger(count) || count < 1 || count > 999) return;
    if (chaptersMode() && state.playback?.work.id !== book.id) {
      sleepDialog.close();
      return;
    }
    clearSleepTimer();
    if (chaptersMode()) sleepTimer = {bookID: book.id, chapters: count};
    else {
      sleepTimer = {deadline: Date.now() + count * 60000};
      sleepTick = setInterval(tickSleepTimer, 1000);
    }
    syncSleepButton();
    sleepDialog.close();
  }
  function renderPresets() {
    const chapters = chaptersMode();
    const presets = $('.sleep-presets', sleepDialog);
    const counts = chapters ? [1, 2, 3, 4] : [15, 30, 45, 60];
    $('[data-sleep-label]', sleepDialog).textContent = tr(chapters ? "自定义章节数" : "自定义分钟数");
    presets.innerHTML = counts.map(count => `<button type="button" data-count="${count}">${htmlText(chapters ? "播完 {0} 章" : "{0} 分钟后", count)}</button>`).join('');
    $$('[data-count]', presets).forEach(button => { button.onclick = () => apply(Number(button.dataset.count)); });
    countInput.value = '';
  }
  if (unit) unit.onchange = renderPresets;
  $('form', sleepDialog).onsubmit = event => { event.preventDefault(); apply(countInput.valueAsNumber); };
  $('[data-sleep-close]', sleepDialog).onclick = () => sleepDialog.close();
  const clear = $('[data-sleep-clear]', sleepDialog);
  if (clear) clear.onclick = () => { clearSleepTimer(); sleepDialog.close(); };
  renderPresets();
  sleepDialog.showModal();
};

const speedDialog = $('#book-speed-dialog');
const speedInput = $('#book-speed');
const customSpeed = $('#book-speed-custom');
let bookSpeedMax = 3;
let bookSpeed = 1, bookIntro = 0, bookOutro = 0, bookRewind = 30, bookForward = 30;
try {
  const maximum = Number(localStorage.getItem('croon.bookSpeedMax'));
  if (Number.isFinite(maximum) && maximum >= 1) bookSpeedMax = Math.min(maximum, 16);
} catch (_) { /* Browser storage is optional. */ }

function syncSpeedButtons() {
  for (const [id, seconds, label] of [['p-back15', bookRewind, "后退 {0} 秒"], ['p-forward15', bookForward, "前进 {0} 秒"]]) {
    for (const button of $$('#' + id + ', [data-player-control="' + id + '"]')) {
      button.textContent = id === 'p-back15' ? '↶ ' + seconds : seconds + ' ↷';
      button.title = tr(label, seconds);
      button.setAttribute('aria-label', button.title);
    }
  }
  for (const button of [$('#p-rate'), $('#now-rate')]) {
    button.textContent = `${bookSpeed}×`;
    button.setAttribute('aria-label', tr("倍速"));
  }
}

function syncSpeedInputs() {
  speedInput.max = bookSpeedMax;
  const value = customSpeed.valueAsNumber;
  if (Number.isFinite(value) && value >= .5) speedInput.value = Math.min(value, bookSpeedMax);
  $('#book-speed-label').textContent = `${tr("倍速")} · ${customSpeed.value}×`;
}

function openBookSpeed() {
  speedDialog.dataset.book = state.playback?.work.id;
  $('#book-rewind').value = bookRewind;
  $('#book-forward').value = bookForward;
  $('#book-rewind-label').textContent = tr("后退（秒）");
  $('#book-forward-label').textContent = tr("前进（秒）");
  $('#book-intro').value = bookIntro;
  $('#book-outro').value = bookOutro;
  $('#book-intro-label').textContent = tr("跳过片头（秒）");
  $('#book-outro-label').textContent = tr("跳过片尾（秒）");
  customSpeed.value = bookSpeed;
  $('#book-speed-custom-label').textContent = tr("倍速");
  $('#book-speed-heading').textContent = tr("播放设置");
  $('#book-speed-cancel').textContent = tr("取消");
  $('#book-speed-save').textContent = tr("保存");
  syncSpeedInputs();
  speedDialog.returnValue = '';
  speedDialog.showModal();
}

$('#p-rate').onclick = openBookSpeed;
$('#now-rate').onclick = openBookSpeed;
speedInput.oninput = () => {
  customSpeed.value = speedInput.value;
  syncSpeedInputs();
};
customSpeed.oninput = syncSpeedInputs;
speedDialog.addEventListener('close', () => {
  if (speedDialog.returnValue !== 'save' || state.playback?.work.content_type !== 'audiobook' ||
      speedDialog.dataset.book !== String(state.playback.work.id)) return;
  const value = customSpeed.valueAsNumber;
  if (!Number.isFinite(value) || value < .5) return;
  try {
    if (state.playback?.work.content_type === 'audiobook') {
      audio.playbackRate = value;
      audio.defaultPlaybackRate = value;
    }
  } catch (error) {
    toast(error.message);
    return;
  }
  const intro = $('#book-intro').valueAsNumber, outro = $('#book-outro').valueAsNumber;
  const body = {};
  const rewind = $('#book-rewind').valueAsNumber, forward = $('#book-forward').valueAsNumber;
  if (rewind !== bookRewind) body.rewind = rewind;
  if (forward !== bookForward) body.forward = forward;
  if (value !== bookSpeed) body.speed = value;
  if (intro !== bookIntro) body.intro = intro;
  if (outro !== bookOutro) body.outro = outro;
  if (!Object.keys(body).length) return;
  api('/works/' + state.playback.work.id + '/playback-settings', {method: 'PUT', body}).catch(error => toast(error.message));
  bookRewind = rewind;
  bookForward = forward;
  bookIntro = intro;
  bookOutro = outro;
  bookSpeed = value;
  bookSpeedMax = Math.max(bookSpeedMax, value);
  syncSpeedButtons();
  try {
    localStorage.setItem('croon.bookSpeedMax', bookSpeedMax);
  } catch (_) { /* Browser storage is optional. */ }
});
syncSpeedButtons();

const nowPlaying = $('#now-playing');
const compactNowPlaying = window.matchMedia('(width < 720px)');
const nowQueueButton = $('#now-queue-button');
const nowMusicQueue = $('#now-music-queue');
const nowMusicQueueList = $('#now-music-queue-list');
const nowMusicQueueSearch = $('#now-music-queue-search');
const nowContent = $('#now-content');
const nowVolumeButton = $('#now-volume-button');
const nowVolumePop = $('#now-volume-pop');
const nowVolume = $('#now-volume');
let nowTab, nowTrackID, nowLyrics = [], nowQueue, nowQueueIndex;
let nowQueueOpener;

function openNowMusicQueue() {
  if (pendingPlayback || state.playback?.work.content_type !== 'music' || nowMusicQueue.open) return;
  nowQueueOpener = document.activeElement;
  history.pushState({ croon: currentRoute, playing: true, musicQueue: true }, '');
  openNowPlaying();
  showNowMusicQueue();
}

function showNowMusicQueue() {
  if (state.playback?.work.content_type !== 'music' || !nowPlaying.open || nowMusicQueue.open) return;
  nowMusicQueueSearch.value = '';
  nowMusicQueueSearch.placeholder = tr("搜索歌曲");
  nowMusicQueueSearch.setAttribute('aria-label', tr("搜索歌曲"));
  nowMusicQueue.showModal();
  nowPlaying.classList.add('now-queue-open');
  syncNowQueueButton();
  renderNowMusicQueue();
}

function closeNowMusicQueue() {
  if (!nowMusicQueue.open) return;
  nowMusicQueue.close();
  if (history.state?.musicQueue) history.back();
}

$('#now-music-queue-close').onclick = closeNowMusicQueue;
nowMusicQueue.addEventListener('cancel', event => {
  event.preventDefault();
  closeNowMusicQueue();
});
nowMusicQueue.addEventListener('close', () => {
  nowPlaying.classList.remove('now-queue-open');
  syncNowQueueButton();
  if (nowPlaying.open) {
    const fallback = compactNowPlaying.matches ? nowQueueButton : $('#now-tabs [data-now-tab="queue"]');
    const opener = nowQueueOpener && nowPlaying.contains(nowQueueOpener) && nowQueueOpener.getClientRects().length
      ? nowQueueOpener : fallback;
    opener?.focus({preventScroll: true});
  }
  nowQueueOpener = null;
});

function syncNowQueueButton() {
  if (state.playback?.work.content_type !== 'music') return;
  nowQueueButton.setAttribute('aria-expanded', String(nowMusicQueue.open));
  $('#now-tabs [data-now-tab="queue"]')?.setAttribute('aria-expanded', String(nowMusicQueue.open));
}

function renderNowMusicQueue() {
  const playback = state.playback;
  const queue = state.playQueue || playback.tracks;
  const current = state.playQueue ? state.queueIndex : playback.index;
  const query = nowMusicQueueSearch.value.trim().toLowerCase();
  nowMusicQueueList.innerHTML = queue.map((item, i) => {
    if (query && ![item.title, item.artist, item.album_title].join(' ').toLowerCase().includes(query)) return '';
    return `<button type="button" class="now-row" data-music-queue-index="${i}" ${i === current ? 'aria-current="true"' : ''}><span>${i + 1}</span><strong>${esc(item.title)}</strong><small>${fmtDur(item.duration_ms)}</small></button>`;
  }).join('');
  const active = nowMusicQueueList.querySelector('[aria-current]');
  if (!query && active) active.scrollIntoView({ block: 'center' });
}

bindSearch(nowMusicQueueSearch, () => {
  if (!nowMusicQueue.open) return;
  nowMusicQueueList.scrollTop = 0;
  renderNowMusicQueue();
}, 120);

nowMusicQueueList.onclick = event => {
  const button = event.target.closest('[data-music-queue-index]');
  if (!button || !state.playback) return;
  const index = Number(button.dataset.musicQueueIndex);
  if (state.playQueue) playSong(state.playQueue[index], state.playQueue, { resume: true });
  else startPlayback(index, 0, true);
};

function openNowPlaying() {
  if (!displayedPlayback() || nowPlaying.open) return;
  nowTab = null;
  nowTrackID = null;
  nowPlaying.classList.remove('now-expanded');
  nowPlaying.showModal();
  updateNowPlaying();
}

$('#p-details').onclick = () => {
  if (!displayedPlayback() || nowPlaying.open) return;
  history.pushState({ croon: currentRoute, playing: true }, '');
  openNowPlaying();
};
function closeNowPlaying() {
  if (history.state?.playing) history.back();
  else nowPlaying.close();
}
$('#now-close').onclick = closeNowPlaying;
function dismissNowOverlay() {
  if (!nowVolumePop.hidden) {
    setNowVolumeOpen(false);
    nowVolumeButton.focus();
    return true;
  }
  if (nowQueueIsOpen()) {
    closeNowQueue();
    nowQueueButton.focus();
    return true;
  }
  return false;
}
nowPlaying.addEventListener('keydown', event => {
  if (event.key === 'Escape' && dismissNowOverlay()) event.preventDefault();
});
nowPlaying.addEventListener('cancel', event => {
  event.preventDefault();
  if (event.target === nowPlaying && !dismissNowOverlay()) closeNowPlaying();
});
$$('[data-player-control]', nowPlaying).forEach(button => {
  button.onclick = () => $('#' + button.dataset.playerControl).click();
});

nowQueueButton.onclick = () => {
  if (state.playback?.work.content_type === 'music') openNowMusicQueue();
  else selectNowPanel(nowQueueButton.dataset.nowTab);
};

/* ---------- 音量 ---------- */
// 有的桌面端接显示器输出，系统音量键管不到网页，播放条上得有滑杆。
// 竖向滑杆收在弹出层里，窄屏也不额外占宽度。
const barVolume = $('#p-volume');
const volumeButton = $('#p-volume-button');
const volumePop = $('#p-volume-pop');

function syncVolume() {
  const value = audio.volume;
  if (barVolume) barVolume.value = String(value);
  if (volumeButton) {
    volumeButton.textContent = value === 0 ? '🔇' : '🔊';
    volumeButton.title = tr("音量");
    volumeButton.setAttribute('aria-label', volumeButton.title);
  }
  nowVolume.value = String(value);
  nowVolume.style.setProperty('--fill', value * 100 + '%');
  nowVolumeButton.classList.toggle('muted', value === 0);
}

function setVolume(value) {
  audio.volume = Math.min(1, Math.max(0, Number(value) || 0));
  try { localStorage.setItem('croon.volume', String(audio.volume)); } catch (_) { /* 无痕模式 */ }
  syncVolume();
}

try {
  const saved = Number(localStorage.getItem('croon.volume'));
  if (Number.isFinite(saved) && saved >= 0 && saved <= 1) audio.volume = saved;
} catch (_) { /* 读不到就用默认音量 */ }
audio.addEventListener('volumechange', syncVolume);
barVolume?.addEventListener('input', e => setVolume(e.target.value));
volumeButton?.addEventListener('click', () => {
  if (volumePop) volumePop.hidden = !volumePop.hidden;
});
document.addEventListener('click', event => {
  if (!volumePop || volumePop.hidden) return;
  if (event.target.closest?.('.player-volume')) return;
  volumePop.hidden = true;
});
syncVolume();

function setNowVolumeOpen(open) {
  nowVolumePop.hidden = !open;
  nowVolumeButton.setAttribute('aria-expanded', String(open));
}
nowVolumeButton.onclick = () => {
  setNowVolumeOpen(nowVolumePop.hidden);
  if (!nowVolumePop.hidden) nowVolume.focus();
};
nowPlaying.addEventListener('click', event => {
  if (!event.target.closest('.now-volume-control')) setNowVolumeOpen(false);
  if (nowQueueIsOpen()) {
    const path = event.composedPath();
    if (!path.includes(nowQueueButton) && !path.includes(nowContent)) closeNowQueue();
  }
});
nowVolume.oninput = e => setVolume(e.target.value);
$('#now-seek').oninput = e => {
  state.seeking = true;
  e.target.style.setProperty('--fill', Number(e.target.value) / 10 + '%');
};
$('#now-seek').onchange = e => {
  if (Number.isFinite(audio.duration)) audio.currentTime = Number(e.target.value) / 1000 * audio.duration;
  state.seeking = false;
  syncNowProgress();
  savePosition();
};
nowPlaying.addEventListener('close', () => {
  if (nowMusicQueue.open) nowMusicQueue.close();
  state.seeking = false;
  setNowVolumeOpen(false);
});

function syncNowControls() {
  if (!nowPlaying.open || !displayedPlayback()) return;
  const music = displayedPlayback().work.content_type === 'music';
  nowPlaying.classList.toggle('now-music', music);
  nowPlaying.classList.toggle('now-paused', audio.paused);
  const toggle = $('[data-player-control="p-toggle"]', nowPlaying);
  toggle.disabled = pendingPlayback !== null;
  toggle.setAttribute('aria-label', pendingPlayback ? tr("加载中…") : audio.paused ? tr("播放") : tr("暂停"));
  const mode = $('[data-player-control="p-mode"]', nowPlaying);
  mode.textContent = $('#p-mode').textContent;
  mode.title = state.playMode === 'sequence' ? tr("列表循环") : $('#p-mode').title;
  mode.setAttribute('aria-label', mode.title);
  mode.hidden = !music;
  $('[data-player-control="p-back15"]', nowPlaying).hidden = music;
  $('[data-player-control="p-forward15"]', nowPlaying).hidden = music;
  $('#now-rate').hidden = music;
  nowVolumeButton.title = tr("音量");
  nowVolumeButton.setAttribute('aria-label', nowVolumeButton.title);
}

function syncNowProgress() {
  if (!nowPlaying.open) return;
  const seek = $('#now-seek');
  const time = pendingPlayback ? 0 : audio.currentTime;
  const duration = !pendingPlayback && Number.isFinite(audio.duration) ? audio.duration : 0;
  seek.disabled = pendingPlayback !== null;
  const value = duration ? Math.round(time / duration * 1000) : 0;
  seek.value = value;
  seek.style.setProperty('--fill', value / 10 + '%');
  $('#now-elapsed').textContent = fmtDur(time * 1000);
  $('#now-duration').textContent = fmtDur(duration * 1000);
  if (nowTab === 'chapters') {
    const rows = $$('[data-chapter-offset]', nowPlaying);
    const active = rows.findLast(row => Number(row.dataset.chapterOffset) <= audio.currentTime * 1000);
    const previous = $('[data-chapter-offset][aria-current]', nowPlaying);
    if (active !== previous) {
      previous?.removeAttribute('aria-current');
      active?.setAttribute('aria-current', 'true');
    }
  }
  if (nowTab !== 'lyrics') return;
  let active = nowLyrics.length - 1;
  while (active >= 0 && (nowLyrics[active].time === null || nowLyrics[active].time > audio.currentTime)) active--;
  const display = nowContent;
  const current = display.querySelector('.current');
  const line = active < 0 ? null : display.children[active];
  if (current !== line) {
    current?.classList.remove('current');
    line?.classList.add('current');
    if (line) display.scrollTop = line.offsetTop - (display.clientHeight - line.clientHeight) / 2;
  }
}

function parseLyrics(text) {
  const timed = [], plain = [];
  for (const line of (text || '').split(/\r?\n/)) {
    const stamps = [...line.matchAll(/\[(\d+):(\d+(?:[.:]\d+)?)\]/g)];
    const words = line.replace(/\[[^\]]*\]/g, '').trim();
    if (!words) continue;
    for (const stamp of stamps) timed.push({text: words, time: Number(stamp[1]) * 60 + Number(stamp[2].replace(':', '.'))});
    if (!stamps.length) plain.push({text: words, time: null});
  }
  return timed.length ? timed.sort((a, b) => a.time - b.time) : plain;
}

function updateNowPlaying() {
  if (!nowPlaying.open || !displayedPlayback()) return;
  if (pendingPresentation) {
    nowTrackID = null;
    nowTab = pendingPresentation.work.content_type === 'music' ? 'lyrics' : 'chapters';
    renderNowPlaying();
    syncNowControls();
    syncNowProgress();
    return;
  }
  const playback = state.playback;
  const track = playback.tracks[playback.index];
  const music = playback.work.content_type === 'music';
  if (music) loadPlayingSongMetadata(playback, track);
  else loadEmbeddedChapters(playback, track);
  const queueIndex = state.playQueue ? state.queueIndex : playback.index;
  const queueChanged = nowQueue !== state.playQueue || nowQueueIndex !== queueIndex;
  nowQueue = state.playQueue;
  nowQueueIndex = queueIndex;
  const trackChanged = nowTrackID !== track.id;
  if (trackChanged || !nowTab) {
    nowTrackID = track.id;
    if (music ? nowTab !== 'lyrics' : !['chapters', 'about'].includes(nowTab)) {
      nowTab = music ? 'lyrics' : 'chapters';
    }
    renderNowPlaying();
  }
  if (nowMusicQueue.open) {
    if (!music) nowMusicQueue.close();
    else if (trackChanged || queueChanged) renderNowMusicQueue();
  }
  syncNowControls();
  syncNowProgress();
}

function nowQueueIsOpen() {
  return state.playback?.work.content_type !== 'music' &&
    compactNowPlaying.matches && nowQueueButton.getAttribute('aria-expanded') === 'true';
}

function closeNowQueue() {
  nowPlaying.classList.remove('now-expanded');
  nowQueueButton.setAttribute('aria-expanded', 'false');
}

function selectNowPanel(tab) {
  if (compactNowPlaying.matches) {
    const open = !nowPlaying.classList.contains('now-expanded') || nowTab !== tab;
    nowPlaying.classList.toggle('now-expanded', open);
  }
  nowTab = tab;
  renderNowPlaying();
}

function renderNowPlaying() {
  const playback = displayedPlayback();
  if (!playback) return;
  const work = playback.work;
  const track = playback.tracks[playback.index];
  const music = work.content_type === 'music';
  const song = music ? playingSong(playback) : null;
  const fullTitle = music ? song.title : bookDisplayTitle(work);
  const title = $('#now-title');
  title.textContent = music ? fullTitle : fullTitle.split(/[|｜]/, 1)[0].trim() || fullTitle;
  title.title = fullTitle;
  $('#now-subtitle').textContent = music
    ? [song.artist, song.album_title].filter(Boolean).join(' · ')
    : chapterText(chapterNo(track, playback.index), work.track_count);
  const artwork = $('.now-artwork', nowPlaying);
  artwork.innerHTML = music ? `<div class="now-record">${songCoverHTML(song, 'cover now-label')}</div><span class="now-arm" aria-hidden="true"></span>` : coverHTML(work, 'cover now-book');

  const tabs = music ? [['lyrics', tr("歌词")], ['queue', tr("播放队列")]] : [['chapters', tr("章节")], ['about', tr("作品资料")]];
  const panelVisible = !compactNowPlaying.matches || nowPlaying.classList.contains('now-expanded');
  const [queueTab, queueLabel] = tabs[music ? 1 : 0];
  nowQueueButton.dataset.nowTab = queueTab;
  nowQueueButton.title = queueLabel;
  nowQueueButton.setAttribute('aria-label', queueLabel);
  nowQueueButton.setAttribute('aria-controls', music ? 'now-music-queue' : 'now-content');
  nowQueueButton.setAttribute('aria-haspopup', music ? 'dialog' : 'false');
  nowQueueButton.setAttribute('aria-expanded', String(music ? nowMusicQueue.open : panelVisible && nowTab === queueTab));
  $('#now-tabs').innerHTML = tabs.map(([id, label]) => id === 'queue'
    ? `<button data-now-tab="queue" aria-haspopup="dialog" aria-controls="now-music-queue" aria-expanded="${nowMusicQueue.open}">${label}</button>`
    : `<button data-now-tab="${id}" aria-controls="now-content" aria-pressed="${panelVisible && nowTab === id}">${label}</button>`).join('');
  $$('#now-tabs [data-now-tab]').forEach(button => {
    button.onclick = () => {
      if (button.dataset.nowTab === 'queue') {
        openNowMusicQueue();
        return;
      }
      selectNowPanel(button.dataset.nowTab);
      $('#now-tabs [data-now-tab="' + nowTab + '"]')?.focus({preventScroll: true});
    };
  });
  const content = nowContent;
  content.className = 'now-content-' + nowTab;
  if (nowTab === 'lyrics') {
    const metadata = playback.musicMetadata;
    nowLyrics = parseLyrics(metadata?.id === track.id ? metadata.data?.lyrics : '');
    content.innerHTML = nowLyrics.length ? nowLyrics.map(line => `<p>${esc(line.text)}</p>`).join('') : "<p class=\"now-empty\">" + htmlText("暂无歌词") + "</p>";
  } else if (nowTab === 'about') {
    content.innerHTML = `${bookCredits(work)}<p>${esc(work.summary || tr("暂无简介"))}</p>`;
  } else if (!music && playback.embedded?.id === track.id && playback.embedded.chapters.length) {
    bindEmbeddedChapterRows(content, playback.embedded.chapters);
  } else {
    content.innerHTML = playback.tracks.map((item, i) => `<button class="now-row" data-now-index="${i}" ${i === playback.index ? 'aria-current="true"' : ''}><span>${i + 1}</span><strong>${esc(chapterText(chapterNo(item, i)))}</strong><small>${fmtDur(item.duration_ms)}</small></button>`).join('');
    $$('[data-now-index]', content).forEach(button => button.onclick = () => {
      if (!pendingPlayback) startPlayback(Number(button.dataset.nowIndex), 0, true);
    });
    const row = content.querySelector('[aria-current]');
    if (row) content.scrollTop = row.offsetTop - 48;
  }
  syncNowProgress();
}

compactNowPlaying.addEventListener('change', () => {
  if (nowPlaying.open && state.playback) renderNowPlaying();
});

document.addEventListener('visibilitychange', () => {
  if (document.visibilityState === 'hidden') void savePosition(false, true);
  else tickSleepTimer();
});

/* ---------- 搜索 ---------- */

const cancelGlobalSearch = bindSearch($('#search'), async q => {
  if (state.view === 'podcasts') {
    return loadPodcasts(podcastFeedID, 0, q);
  }
  if (state.contentType === 'music') {
    state.musicQuery = q;
    return loadMusicLibrary('songs');
  }
  if (!q) return loadShelf();
  await searchBooks(q, currentRoute);
}, 260);

async function searchBooks(q, route) {
  return loadShelf({ q, originRoute: route });
}

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

/* ---------- 管理 ---------- */

function kindLabel(kind) {
  if (kind === 'webdav') return 'WebDAV';
  if (kind === 'strm') return 'STRM';
  return tr("本地");
}

function updateScanProgress(sourceId, processed, total, label) {
  const line = document.querySelector(`[data-progress="${sourceId}"]`);
  if (!line) return;

  line.hidden = false;
  const pct = total > 0 ? Math.min(100, Math.round((processed / total) * 100)) : 0;
  line.querySelector('.progress-fill').style.width = pct + '%';
  line.querySelector('.scan-label').textContent = total > 0
    ? `${label} ${processed}/${total}`
    : label;
}

// pollScan 轮询到索引和后台补时长都结束。
// 索引结束后探测可能晚一拍才启动，所以要连续几次看到 done 才收工。
async function pollScan(sourceId) {
  let stable = 0;

  for (let i = 0; i < 900; i++) {
    let st;
    try {
      st = await api(`/library/sources/${sourceId}/scan`);
    } catch (_) {
      return null;
    }

    if (st.phase === 'index') {
      stable = 0;
      updateScanProgress(sourceId, st.processed, st.total, tr("索引"));
    } else if (st.phase === 'probe') {
      stable = 0;
      updateScanProgress(sourceId, st.processed, st.total, tr("读取时长"));
    } else {
      if (++stable >= 3) {
        updateScanProgress(sourceId, 1, 1, tr("完成"));
        return st;
      }
    }

    await sleep(400);
  }
  return null;
}

// 目录下拉：飞牛上只会返回应用被授权的共享目录，其它环境是常见挂载点。
// 用 datalist 而不是 select，仍然允许手动输入。
async function loadRootOptions() {
  let list = document.getElementById('root-options');
  if (!list) {
    list = document.createElement('datalist');
    list.id = 'root-options';
    document.body.appendChild(list);
  }
  try {
    const data = await api('/library/roots');
    list.innerHTML = (data.roots || [])
      .map((r) => `<option value="${esc(r.path)}">${esc(r.source)}</option>`)
      .join('');
  } catch (ex) {
    // 接口不可用时保持手动输入，不影响其它功能。
  }
}

/* ---------- 媒体库管理 ---------- */

// 点击菜单外、选择操作或按退出键时关闭已展开的操作菜单。
document.addEventListener('click', event => {
  for (const menu of $$('details.row-actions[open]')) {
    if (!menu.contains(event.target) || event.target.closest('.row-action-menu button')) menu.open = false;
  }
}, true);
document.addEventListener('keydown', event => {
  if (event.key !== 'Escape') return;
  for (const menu of $$('details.row-actions[open]')) {
    menu.open = false;
    $('summary', menu)?.focus();
  }
});

async function loadLibrary({ silent = false } = {}) {
  const root = $('#view-library');
  if (!silent) root.innerHTML = "<p class=\"empty\">" + htmlText("加载中…") + "</p>";
  loadRootOptions();

  const sources = await api('/library/sources');
  const sourceCard = (s) => `
    <article class="management-card">
      <div class="management-card-main">
        <div class="management-card-info">
          <strong>${esc(s.title)}</strong>
          <div class="muted management-path" title="${esc(s.root_path)}">${esc(s.root_path)}</div>
          <div class="muted management-meta">${kindLabel(s.kind)}
            · ${s.layout === 'book' ? tr("按书") : tr("按目录")}
            · ${s.scanned_at ? htmlText("已扫描：{0}", esc(s.scanned_at.slice(0, 10))) : tr("未扫描")}
            ${s.enabled === false ? ' · ' + htmlText("已停用") : ''}</div>
        </div>
        <div class="management-actions">
          <button data-scan="${s.id}" ${s.enabled === false ? 'disabled' : ''}>${htmlText("增量扫描")}</button>
          <button data-full-scan="${s.id}" ${s.enabled === false ? 'disabled' : ''}>${htmlText("全量扫描")}</button>
          <details class="row-actions"><summary>${htmlText("更多")}</summary>
            <div class="row-action-menu">
              <button data-edit-source="${s.id}">${htmlText("编辑")}</button>
              <button data-scan-schedule="${s.id}">${htmlText("定时扫描")}</button>
              <button data-del-source="${s.id}" class="danger">${htmlText("删除")}</button>
            </div>
          </details>
        </div>
      </div>
      <div class="row scan-line" data-progress="${s.id}" hidden>
        <span class="muted scan-label">${htmlText("准备中…")}</span>
        <div class="progress-track"><div class="progress-fill"></div></div>
      </div>
    </article>`;
  const groups = [['audiobook', "有声书"], ['music', "音乐"]]
    .map(([type, name]) => ({name, sources: sources.sources.filter(s => (s.content_type || 'audiobook') === type)}))
    .filter(group => group.sources.length);

  root.innerHTML = `
    <div class="page-heading"><h1>${htmlText("媒体库管理")}</h1></div>
    <details class="panel source-add">
      <summary>${htmlText("添加媒体源")}</summary>
      <div class="source-form">
        <label>${htmlText("名称")}<input id="new-source-title"></label>
        <label>${htmlText("内容类型")}<select id="new-source-content">
          <option value="audiobook">${htmlText("有声书")}</option>
          <option value="music">${htmlText("音乐")}</option>
        </select></label>
        <label>${htmlText("媒体源类型")}<select id="new-source-kind">
          <option value="local">${htmlText("本地目录")}</option>
          <option value="strm">${htmlText("STRM 目录")}</option>
          <option value="webdav">WebDAV</option>
        </select></label>
        <label>${htmlText("分组方式")}<select id="new-source-layout">
          <option value="book">${htmlText("按书目录")}</option>
          <option value="dir">${htmlText("按音频目录")}</option>
        </select></label>
        <label class="source-target">${htmlText("地址")}
          <span class="input-row">
            <input id="new-source-target" list="root-options"
              name="croon-source-path" autocomplete="off" autocapitalize="off" autocorrect="off" spellcheck="false">
            <button type="button" id="new-source-browse" class="ghost">${htmlText("浏览…")}</button>
          </span>
        </label>
      </div>
      <div class="row" id="webdav-extra" hidden>
        <input id="new-source-user" placeholder="${htmlText("用户名（可选）")}" style="width:150px"
          name="croon-dav-user" autocomplete="off" spellcheck="false">
        <input id="new-source-pass" type="password" placeholder="${htmlText("密码（可选）")}" style="width:150px"
          name="croon-dav-pass" autocomplete="new-password">
      </div>
      <div class="row">
        <button id="add-source" class="primary">${htmlText("添加")}</button>
        <span class="muted" id="layout-hint"></span>
      </div>
    </details>
    ${groups.length ? groups.map(group => `<section class="management-group">
      <h2>${htmlText(group.name)}</h2>
      <div class="management-list">${group.sources.map(sourceCard).join('')}</div>
    </section>`).join('') : `<p class="empty">${htmlText("还没有媒体源")}</p>`}
  `;

  $$('[data-scan-schedule]', root).forEach(btn => btn.onclick = () =>
    showSchedule("定时扫描", `/library/sources/${btn.dataset.scanSchedule}/schedule`, false).catch(error => toast(error.message)));
  $$('[data-scan]', root).forEach((btn) => {
    const sourceId = Number(btn.dataset.scan);
    const fullButton = $(`[data-full-scan="${sourceId}"]`, root);
    const scan = async full => {
      if (btn.disabled) return;
      fullButton.disabled = btn.disabled = true;
      const active = full ? fullButton : btn;
      const inactive = full ? btn : fullButton;
      const label = active.textContent;
      active.textContent = tr("扫描中…");
      inactive.hidden = true;
      updateScanProgress(sourceId, 0, 0, tr("索引中…"));

      // 扫描期间用取消按钮替代另一种扫描入口，避免窄屏多出一行。
      const cancel = document.createElement('button');
      cancel.textContent = tr("取消");
      cancel.className = 'ghost';
      cancel.addEventListener('click', async () => {
        cancel.disabled = true;
        try {
          await api(`/library/sources/${sourceId}/scan`, { method: 'DELETE' });
          toast(tr("已请求取消"));
        } catch (ex) { toast(ex.message); }
      });
      active.after(cancel);

      try {
        const r = await api(`/library/sources/${sourceId}/scan${full ? '?mode=full' : ''}`, { method: 'POST' });
        await pollScan(sourceId);
        toast(tr("扫描完成：{0} 部作品 / {1} 条音频 · 跳过 {2} 部未变作品", r.works, r.tracks, r.skipped));
        // 扫描后留在当前页面刷新数据，不切回书架，也不闪一下“加载中”。
        await loadShelf({ navigate: false });
        await loadLibrary({ silent: true });
      } catch (ex) {
        toast(ex.message);
        await pollScan(sourceId);
        fullButton.disabled = btn.disabled = false;
        active.textContent = label;
        inactive.hidden = false;
        cancel.remove();
      }
    };
    btn.onclick = () => scan(false);
    fullButton.onclick = () => scan(true);
  });

  $$('[data-edit-source]', root).forEach((btn) => {
    btn.addEventListener('click', () => {
      const src = sources.sources.find((s) => s.id === Number(btn.dataset.editSource));
      if (src) openSourceEditor(src);
    });
  });

  $$('[data-del-source]', root).forEach((btn) => {
    btn.addEventListener('click', async () => {
      if (!confirm(tr("删除媒体源会连同它下面的作品一起删除，确认？"))) return;
      try {
        await api('/library/sources/' + btn.dataset.delSource, { method: 'DELETE' });
        await loadLibrary();
      } catch (ex) { toast(ex.message); }
    });
  });

  const kindSelect = $('#new-source-kind');
  const contentSelect = $('#new-source-content');
  const layoutSelect = $('#new-source-layout');

  function syncSourceForm() {
    const music = contentSelect.value === 'music';
    const isRemote = kindSelect.value === 'webdav';

    // 音乐源后端只接受 dir 布局，这里直接锁死，免得提交后报错。
    if (music) layoutSelect.value = 'dir';
    layoutSelect.disabled = music;

    $('#webdav-extra').hidden = !isRemote;
    // WebDAV 是远程地址，没有可浏览的服务端目录。
    $('#new-source-browse').hidden = isRemote;
    $('#new-source-target').placeholder = isRemote
      ? 'https://dav.example.com/books'
      : (music ? tr("/path/to/music/专辑目录") : '/path/to/audiobooks');

    $('#layout-hint').textContent = music
      ? tr("音乐源固定按目录：一个目录是一张专辑，目录里的音频是歌曲")
      : layoutSelect.value === 'book'
        ? tr("按书目录：源下一级目录算一部书，内部分卷会合并")
        : tr("按音频目录：每个含音频文件的目录各算一部");
  }

  contentSelect.addEventListener('change', syncSourceForm);
  kindSelect.addEventListener('change', syncSourceForm);
  layoutSelect.addEventListener('change', syncSourceForm);
  syncSourceForm();

  $('#new-source-browse').addEventListener('click', () => {
    openFolderPicker($('#new-source-target').value.trim(), (picked) => {
      $('#new-source-target').value = picked;
      // 名称还空着就用目录名顶上，省一次输入。
      const title = $('#new-source-title');
      if (!title.value.trim()) {
        const name = picked.replace(/[\\/]+$/, '').split(/[\\/]/).pop();
        if (name) title.value = name;
      }
    });
  });

  $('#add-source').addEventListener('click', async () => {
    const kind = kindSelect.value;
    const contentType = contentSelect.value;
    const target = $('#new-source-target').value.trim();
    const payload = {
      title: $('#new-source-title').value.trim() || tr("媒体库"),
      kind,
      content_type: contentType,
      layout: contentType === 'music' ? 'dir' : layoutSelect.value,
    };

    if (kind === 'webdav') {
      payload.url = target;
      payload.username = $('#new-source-user').value.trim();
      payload.password = $('#new-source-pass').value;
    } else {
      payload.root_path = target;
    }

    try {
      await api('/library/sources', { method: 'POST', body: payload });
      toast(tr("已添加，点「扫描」开始索引"));
      await loadLibrary();
    } catch (ex) { toast(ex.message); }
  });

  showView('library');
}

/* ---------- 刮削插件 ---------- */

const scrapeBatches = new Map();
let scrapePollTimer;
let scrapeRefreshID = 0;

function scrapeProgressHTML(type, workID = '') {
  return '<div class="scrape-progress" data-scrape-progress="' + type + '" data-scrape-work="' + workID + '" hidden>'
    + '<progress aria-label="' + htmlText("刮削进度") + '"></progress><span role="status"></span><button type="button" class="ghost"></button></div>';
}

function renderScrapeProgress() {
  $$('[data-scrape-progress]').forEach(row => {
    const {scrapeProgress: type, scrapeWork: workID} = row.dataset;
    const job = scrapeBatches.get(type);
    row.hidden = !job || (workID && workID !== String(job.work_id));
    if (row.hidden) return;
    const bar = $('progress', row);
    const label = $('span', row);
    bar.max = Math.max(1, job.total);
    bar.value = job.done;
    const summary = tr("成功 {0} · 未匹配 {1} · 失败 {2}", job.matched, job.missed, job.failed);
    let message;
    const cancel = $('button', row);
    cancel.hidden = !job.running || job.cancelled || job.automatic;
    cancel.textContent = tr("取消刮削");
    cancel.disabled = false;
    cancel.onclick = async () => {
      cancel.disabled = true;
      try {
        await api('/scrape/batch/' + encodeURIComponent(job.id), {method: 'DELETE'});
        await refreshScrapeBatches();
      } catch (error) { toast(error.message); cancel.disabled = false; }
    };
    if (job.cancelled) {
      message = tr(job.running ? "正在取消刮削…" : "刮削已取消") + ' · ' + summary;
    } else if (job.running) {
      if (job.scanning) {
        message = tr("正在同步媒体库…");
      } else if (!job.current) {
        message = tr("{0}/{1} · 正在汇总…", job.done, job.total);
      } else if (type === 'music') {
        message = tr("{0}/{1} · 同时处理 {2} 首 · 《{3}》", job.done, job.total, job.active, job.current);
      } else {
        message = tr("{0}/{1} · 正在刮削《{2}》", job.done, job.total, job.current);
      }
    } else if (job.error) {
      message = summary + ' · ' + tr(job.error);
    } else if (!job.total) {
      message = tr(job.incremental ? "暂无需要增量刮削的项目" : type === 'music' ? "暂无待刮削歌曲" : "暂无待刮削书籍");
    } else {
      message = tr("完成 · {0}", summary);
    }
    if (row.closest('.batch-status')) message = tr(type === 'music' ? "音乐" : "有声书") + ' · ' + message;
    if (job.automatic) message = tr("自动增量刮削") + ' · ' + message;
    if (job.skipped) message += ' · ' + tr("已跳过 {0} 项", job.skipped);
    if (label.textContent !== message) {
      label.textContent = message;
      label.title = message;
    }
  });
}

function clearScrapeProgress() {
  clearTimeout(scrapePollTimer);
  ++scrapeRefreshID;
  scrapeBatches.clear();
}

async function refreshScrapeBatches() {
  clearTimeout(scrapePollTimer);
  if (!state.member?.admin) return;
  const refreshID = ++scrapeRefreshID;
  try {
    const {batches} = await api('/scrape/batch');
    if (refreshID !== scrapeRefreshID) return;
    const musicWasRunning = scrapeBatches.get('music')?.running;
    scrapeBatches.clear();
    for (const batch of batches) scrapeBatches.set(batch.content_type, batch);
    renderScrapeProgress();
    if (batches.some(batch => batch.running)) {
      scrapePollTimer = setTimeout(refreshScrapeBatches, 1000);
    }
    if (musicWasRunning && !scrapeBatches.get('music')?.running &&
        currentRoute?.view === 'shelf' && currentRoute.type === 'music' &&
        currentRoute.tab && !currentRoute.musicPlaylist) {
      await refreshMusicLibraryIfChanged(true);
    }
  } catch (ex) {
    if (refreshID !== scrapeRefreshID) return;
    if ([...scrapeBatches.values()].some(batch => batch.running)) {
      scrapePollTimer = setTimeout(refreshScrapeBatches, 3000);
    } else {
      toast(ex.message);
    }
  }
}

async function downloadScrapeFailures(type, workID) {
  const query = new URLSearchParams({content_type: type});
  if (workID) query.set('work_id', workID);
  const data = await api('/scrape/failures?' + query);
  if (type === 'audiobook') {
    for (const item of data.failures || []) {
      if (item.narrator) item.title = [item.title, item.narrator].join(' - ');
    }
  }
  const file = new Blob([JSON.stringify(data, null, 2) + '\n'], {type: 'application/json'});
  const url = URL.createObjectURL(file);
  const link = document.createElement('a');
  link.href = url;
  link.download = `scrape-failures-${type}${workID ? '-' + workID : ''}.json`;
  link.click();
  setTimeout(() => URL.revokeObjectURL(url), 1000);
}

async function openBatchScrape(type, workID) {
  const music = type === 'music';
  const title = music ? (workID ? "刮削目录中的歌曲" : "一键刮削音乐") : "刮削所有书籍";
  const summary = music
    ? (workID ? "为这个目录补全歌曲信息。" : "批量补全歌手、专辑、封面和歌词。")
    : "批量补全作者、简介和封面。";
  let available;
  try {
    const {plugins} = await api('/plugins');
    available = plugins.filter(p => p.enabled && p.content_type === type);
  } catch (ex) {
    toast(ex.message);
    return;
  }
  if (!available.length) {
    toast(tr("没有适用于此类型的已启用插件"));
    return;
  }
  showModal(`<div class="scrape-dialog">
    <div class="scrape-dialog-head">
      <h3>${htmlText(title)}</h3>
      <p class="muted">${htmlText(summary)}</p>
    </div>
    <div class="scrape-form">
      <label class="scrape-field">${htmlText("刮削插件")}
        <select id="batch-scrape-plugin"></select>
      </label>
      ${music ? `<label class="scrape-field">${htmlText("同时刮削")}
        <span class="scrape-inline">
          <input id="batch-scrape-concurrency" type="number" min="1" max="32" step="1" value="4">
          <span>${htmlText("首 · 1–32，插件限流时调小")}</span>
        </span>
      </label>` : ''}
    </div>
    <div class="scrape-options">
      ${workID ? '' : `<label class="scrape-option">
        <input id="batch-scrape-sync" type="checkbox">
        <span><strong>${htmlText("刮削前先同步媒体库")}</strong></span>
      </label>`}
      <label class="scrape-option">
        <input id="batch-scrape-fallback" type="checkbox" checked>
        <span><strong>${htmlText(music ? "用其他音乐插件补齐封面和歌词" : "无匹配时尝试其他适用插件")}</strong></span>
      </label>
      <label class="scrape-option">
        <input id="batch-scrape-failed" type="checkbox">
        <span><strong>${htmlText("增量刮削")}</strong></span>
      </label>
    </div>
    <p id="batch-scrape-status" class="scrape-status muted" role="status"></p>
    <div class="scrape-footer">
      <button id="batch-scrape-export" class="ghost">${htmlText("导出失败列表")}</button>
      <span class="grow"></span>
      <button id="batch-scrape-close" class="ghost">${htmlText("关闭")}</button>
      <button id="batch-scrape-start" class="primary">${htmlText("开始刮削")}</button>
    </div>
  </div>`, modal => {
    const start = $('#batch-scrape-start', modal);
    const status = $('#batch-scrape-status', modal);
    const select = $('#batch-scrape-plugin', modal);
    $('#batch-scrape-close', modal).onclick = () => modal.remove();
    const exportButton = $('#batch-scrape-export', modal);
    exportButton.onclick = async () => {
      exportButton.disabled = true;
      try { await downloadScrapeFailures(type, workID); }
      catch (ex) { status.textContent = ex.message; }
      finally { exportButton.disabled = false; }
    };
    const onlyOne = available.length === 1;
    if (onlyOne) {
      select.closest('.scrape-field').hidden = true;
      $('#batch-scrape-fallback', modal).closest('.scrape-option').hidden = true;
    }
    select.innerHTML = (music || onlyOne ? '' : `<option value="0">${htmlText("全部插件并行择优")}</option>`) +
      available.map(p => `<option value="${p.id}" ${(music && p.scrape_default) || (onlyOne && available.length === 1) ? 'selected' : ''}>${esc(p.name)}</option>`).join('');
    const fallback = $('#batch-scrape-fallback', modal);
    if (onlyOne) {
      select.onchange = () => {};
    } else {
      select.onchange = () => { fallback.disabled = !music && !Number(select.value); };
      select.onchange();
    }
    start.onclick = async () => {
      const parallelInput = $('#batch-scrape-concurrency', modal);
      const parallel = parallelInput?.valueAsNumber ?? 1;
      if (!Number.isInteger(parallel) || parallel < 1 || parallel > 32) {
        status.textContent = tr("请输入 1 到 32 之间的同时刮削数量。");
        parallelInput.focus();
        return;
      }
      start.disabled = true;
      try {
        const batch = await api('/scrape/batch', {method: 'POST', body: {
          content_type: type,
          ...(workID ? {work_id: workID} : {}),
          plugin_id: Number(select.value),
          fallback: $('#batch-scrape-fallback', modal).checked,
          scan_first: !!$('#batch-scrape-sync', modal)?.checked,
          incremental: $('#batch-scrape-failed', modal).checked,
          parallel,
        }});
        scrapeBatches.set(type, batch);
        renderScrapeProgress();
        modal.remove();
        void refreshScrapeBatches();
      } catch (ex) {
        status.textContent = ex.message;
        start.disabled = false;
        void refreshScrapeBatches();
      }
    };
  });
}

// 切换面板时保留未提交的表单和测试结果。更新用户/插件列表时沿用当前分组。
function managementNav(items) {
  return `<div class="manage-nav">${items.map(([key, label, icon]) =>
    `<button type="button" data-pane="${key}" aria-controls="pane-${key}">${settingsIcon(icon)}${htmlText(label)}</button>`
  ).join('')}</div>`;
}

function bindManagementNav(root, onActivate) {
  const buttons = $$('[data-pane]', root);
  const activate = key => {
    root.dataset.activePane = key;
    for (const button of buttons) {
      const active = button.dataset.pane === key;
      button.setAttribute('aria-pressed', String(active));
      $('#' + button.getAttribute('aria-controls'), root).hidden = !active;
    }
    onActivate?.(key);
  };
  for (const button of buttons) button.onclick = () => activate(button.dataset.pane);
  const previous = buttons.find(b => b.dataset.pane === root.dataset.activePane);
  activate((previous || buttons[0]).dataset.pane);
}

function pluginRow(p) {
  const wasm = p.kind === 'wasm';
  const detail = wasm ? `WASM · ${Math.max(1, Math.round(p.wasm_size / 1024))} KB` : `HTTP · ${esc(p.base_url)}`;
  const official = p.official_id
    ? `<span class="plugin-badge" title="${htmlText("官方加密包")}">${htmlText("官方")}${p.official_version ? ' · ' + esc(p.official_version) : ''}</span>` : '';
  const toggle = htmlText(p.enabled ? "停用" : "启用");
  return `
    <article class="plugin-row">
      <div class="plugin-info">
        <div><strong title="${esc(p.name)}">${esc(p.name)}</strong>${official}</div>
        <div class="management-path muted" title="${detail}">${detail}</div>
      </div>
      <div class="plugin-controls">
        <label class="plugin-default" title="${htmlText("默认")}">
          <input type="radio" name="default-${p.content_type}" data-default-plugin="${p.id}"${p.scrape_default ? ' checked' : ''} aria-label="${esc(p.name)} · ${htmlText("默认")}">
          ${settingsIcon('m12 3 2.8 5.8 6.4.9-4.6 4.5 1.1 6.4-5.7-3-5.7 3 1.1-6.4-4.6-4.5 6.4-.9z')}
          <span>${htmlText("默认")}</span>
        </label>
        <button role="switch" class="plugin-switch" data-toggle-plugin="${p.id}" data-enabled="${p.enabled ? 1 : 0}"
          aria-checked="${!!p.enabled}" aria-label="${esc(p.name)} · ${htmlText("启用")}" title="${toggle}"></button>
        <button class="ghost icon-action" data-config-plugin="${p.id}" aria-label="${htmlText("配置")} · ${esc(p.name)}" title="${htmlText("配置")}">
          ${settingsIcon('M4 7h6m4 0h6M4 17h9m4 0h3M10 4h4v6h-4zM13 14h4v6h-4z')}</button>
        <details class="row-actions">
          <summary aria-label="${htmlText("更多")} · ${esc(p.name)}" title="${htmlText("更多")}">${settingsIcon('M5 12h.1m6.9 0h.1m6.9 0h.1')}</summary>
          <div class="row-action-menu">
            ${p.official_id ? '' : `<label>${htmlText("适用类型")}
              <select data-type-plugin="${p.id}" aria-label="${htmlText("插件适用类型")}">
                <option value="audiobook"${p.content_type === 'audiobook' ? ' selected' : ''}>${htmlText("有声书")}</option>
                <option value="music"${p.content_type === 'music' ? ' selected' : ''}>${htmlText("音乐")}</option>
              </select></label>`}
            ${wasm ? `<button data-replace-plugin="${p.id}">${htmlText("替换文件")}</button>` : ''}
            <button data-del-plugin="${p.id}" class="danger">${htmlText("删除")}</button>
          </div>
        </details>
      </div>
    </article>`;
}

function pluginGroup(type, plugins) {
  const music = type === 'music';
  const rows = plugins.filter(p => (p.content_type || 'audiobook') === type);
  return `<section class="manage-group">
    <div class="manage-heading">
      <h2>${settingsIcon(music ? 'M9 18V6l11-2v12M9 18a3 3 0 1 1-3-3h3m11 1a3 3 0 1 1-3-3h3' : 'M12 6q-4-3-10-1v14q6-2 10 1 4-3 10-1V5q-6-2-10 1v14')}
        ${htmlText(music ? "音乐" : "有声书")} <small>${rows.length}</small></h2>
      <button data-scrape-all="${type}" class="batch-action">${settingsIcon('m4 17 10-10 3 3L7 20zM11 10l3 3M6 3v6M3 6h6m10-4v4m-2-2h4m-2 10v6m-3-3h6')}
        ${htmlText(music ? "一键刮削音乐" : "刮削所有书籍")}</button>
    </div>
    <div class="panel plugin-list">${rows.map(pluginRow).join('') || `<div class="empty">${htmlText("还没有安装插件")}</div>`}</div>
  </section>`;
}

async function loadOfficialPlugins(root, plugins) {
  const summary = $('[data-official-summary]', root);
  const button = $('[data-open-official]', root);
  const link = $('[data-official-repo]', root);
  button.disabled = true;
  summary.textContent = tr("加载中…");
  const official = await api('/plugins/official').catch(() => null);
  if (!summary.isConnected) return;
  if (!official) {
    summary.textContent = tr("无法读取官方插件列表");
    button.disabled = false;
    button.textContent = tr("重试");
    button.onclick = () => loadOfficialPlugins(root, plugins);
    return;
  }
  const installed = new Map(plugins.filter(p => p.official_id).map(p => [p.official_id, p]));
  const entries = official.releases.flatMap(release => release.assets.map(asset => ({release, asset})));
  const count = entries.filter(({asset}) => installed.has(asset.id)).length;
  const repo = official.repo || 'sliencio/croon_scraper_releases';
  summary.textContent = tr("{0} 个可用，{1} 个已安装", entries.length, count);
  link.href = 'https://github.com/' + repo + '/releases';
  button.disabled = false;
  button.textContent = tr("浏览官方插件");
  button.onclick = () => openOfficialDialog(entries, installed, repo);
}

async function loadPlugins() {
  const root = $('#view-plugins');
  root.innerHTML = `<p class="empty">${htmlText("加载中…")}</p>`;
  const {plugins} = await api('/plugins');
  root.innerHTML = `
    <header class="page-heading"><h1>${htmlText("刮削插件")}</h1>${pluginHelpHTML()}</header>
    ${managementNav([
      ['installed', "已安装", 'M4 4h6v6H4zM14 4h6v6h-6zM4 14h6v6H4zM14 14h6v6h-6z'],
      ['install', "添加插件", 'M5 12h14M12 5v14'],
      ['rules', "规则与测试", 'M4 5h16M4 12h9M4 19h7m4-1 2 2 5-6'],
    ])}
    <div class="batch-status">${scrapeProgressHTML('audiobook')}${scrapeProgressHTML('music')}</div>
    <div id="pane-installed">
      ${pluginGroup('audiobook', plugins)}
      ${pluginGroup('music', plugins)}
    </div>
    <div id="pane-install" hidden>
      <section class="panel catalog-banner">
        <div><h2>${htmlText("官方插件库")}</h2>
          <span data-official-summary class="muted">${htmlText("加载中…")}</span>
          <a data-official-repo href="https://github.com/sliencio/croon_scraper_releases/releases" target="_blank" rel="noopener">${htmlText("在 GitHub 上查看")} ↗</a>
        </div>
        <button data-open-official class="primary" disabled>${htmlText("浏览官方插件")}</button>
      </section>
      <details class="panel manage-form">
        <summary>${htmlText("上传 WASM 插件")}</summary>
        <div class="row plugin-upload-file">
          <input id="new-wasm-file" type="file" accept=".wasm,.croonplugin,application/wasm" hidden>
          <button type="button" id="wasm-drop-zone" class="plugin-drop-zone grow">
            <span id="new-wasm-selection" class="plugin-file-selection" aria-live="polite" hidden>
              <span id="new-wasm-file-state" class="plugin-file-state">${htmlText("已选文件")}</span>
              <strong id="new-wasm-file-label"></strong>
            </span>
            <span class="plugin-drop-hint">${htmlText("拖入 .wasm 或 .croonplugin 文件即上传，或点击选择")}</span>
          </button>
        </div>
        <div class="row">
          <input id="new-wasm-name" class="grow" placeholder="${htmlText("插件名称")}" aria-label="${htmlText("插件名称")}">
          <button id="install-wasm" class="primary">${htmlText("上传 WASM 插件")}</button>
        </div>
        <div class="row">
          <input id="new-wasm-config" class="grow"
            placeholder='${htmlText("配置（可选，JSON，如 {\"base_url\":\"https://example.com\"}）")}'>
        </div>
      </details>
      <details class="panel manage-form">
        <summary>${htmlText("添加 HTTP 插件")}</summary>
        <div class="row">
          <input id="new-http-name" placeholder="${htmlText("HTTP 插件名称")}" style="width:150px">
          <input id="new-http-url" class="grow" placeholder="http://127.0.0.1:9000">
          <input id="new-http-token" type="password" autocomplete="off" placeholder="${htmlText("Token（可选）")}" style="width:130px">
          <button id="install-http" class="primary">${htmlText("添加 HTTP 插件")}</button>
        </div>
      </details>
    </div>
    <div id="pane-rules" hidden>
      <section class="panel scrape-name-toolbar">
        <div class="manage-heading"><h2>${htmlText("自定义匹配规则")}</h2>
          <button type="button" data-scrape-name-rules>${htmlText("编辑匹配规则")}</button>
        </div>
        <div class="scrape-name-saved" data-saved-name-rules hidden></div>
      </section>
      <section class="panel scrape-probe">
        <h2>${htmlText("刮削测试")}</h2>
        <p class="muted">${htmlText("测试单本有声书的匹配结果，不会修改书籍资料。")}</p>
        <div class="row">
          <input data-scrape-probe-title class="grow" placeholder="${htmlText("书名 - 作者 - 演播（目录名）")}" aria-label="${htmlText("书名 - 作者 - 演播（目录名）")}">
          <button type="button" data-scrape-probe-run class="primary">${htmlText("测试单本")}</button>
        </div>
        <p class="muted" data-scrape-probe-rules></p>
        <div data-scrape-probe-result></div>
      </section>
    </div>
  `;

  let requested = false;
  bindManagementNav(root, key => {
    if (key !== 'install' || requested) return;
    requested = true;
    void loadOfficialPlugins(root, plugins);
  });

  $$('[data-type-plugin]', root).forEach(el => el.addEventListener('change', async () => {
    try { await api('/plugins/' + el.dataset.typePlugin, {method: 'PATCH', body: {content_type: el.value, scrape_default: false}}); await loadPlugins(); } catch (ex) { toast(ex.message); await loadPlugins(); }
  }));
  $$('[data-default-plugin]', root).forEach(el => el.addEventListener('change', async () => {
    try { await api('/plugins/' + el.dataset.defaultPlugin, {method: 'PATCH', body: {scrape_default: true}}); } catch (ex) { toast(ex.message); }
    await loadPlugins();
  }));
  $$('[data-scrape-all]', root).forEach(button => {
    button.onclick = () => openBatchScrape(button.dataset.scrapeAll);
  });
  const nameRulesSummary = $('[data-saved-name-rules]', root);
  const savedNameRules = {};
  const probeRules = $('[data-scrape-probe-rules]', root);
  const showProbeRules = () => {
    const count = (savedNameRules.audiobook || []).length;
    probeRules.textContent = count
      ? tr("当前有声书规则：{0} 条，与正式刮削一致", String(count))
      : tr("当前有声书规则：默认（未配置，按「书名 - 作者 - 演播」识别）");
  };
  const showSavedRules = (type, rules) => {
    savedNameRules[type] = rules;
    if (nameRulesSummary.isConnected) renderSavedScrapeNameRules(nameRulesSummary, savedNameRules);
    showProbeRules();
  };
  showProbeRules();
  $('[data-scrape-name-rules]', root).onclick = () => openScrapeNameRules(showSavedRules);
  const probeRun = $('[data-scrape-probe-run]', root);
  const probeTitle = $('[data-scrape-probe-title]', root);
  const probeResult = $('[data-scrape-probe-result]', root);
  const runProbe = async () => {
    const title = probeTitle.value.trim();
    if (!title) {
      toast(tr("请输入书名"));
      probeTitle.focus();
      return;
    }
    probeRun.disabled = true;
    probeResult.innerHTML = `<p class="muted">${htmlText("正在刮削…")}</p>`;
    try {
      const result = await api('/scrape/test', {method: 'POST', body: {title}});
      probeResult.innerHTML = scrapeProbeHTML(result);
    } catch (ex) {
      probeResult.innerHTML = `<p class="bad">${esc(ex.message)}</p>`;
    } finally {
      probeRun.disabled = false;
    }
  };
  probeRun.onclick = runProbe;
  probeTitle.onkeydown = (e) => {
    if (e.key === 'Enter' && !e.isComposing && !probeRun.disabled) runProbe();
  };
  for (const type of ['audiobook', 'music']) {
    void api('/scrape/name-rules/' + type).then(({rules}) => {
      if (!Object.hasOwn(savedNameRules, type)) showSavedRules(type, rules);
    }).catch(() => {});
  }
  renderScrapeProgress();
  void refreshScrapeBatches();

  $$('[data-toggle-plugin]', root).forEach((btn) => {
    btn.addEventListener('click', async () => {
      const next = btn.dataset.enabled !== '1';
      try {
        await api('/plugins/' + btn.dataset.togglePlugin, {
          method: 'PATCH',
          body: { enabled: next },
        });
        await loadPlugins();
      } catch (ex) { toast(ex.message); }
    });
  });

  $$('[data-config-plugin]', root).forEach((btn) => {
    btn.addEventListener('click', () => {
      const p = plugins.find((it) => it.id === Number(btn.dataset.configPlugin));
      if (p) openPluginConfig(p);
    });
  });

  $$('[data-replace-plugin]', root).forEach((btn) => {
    btn.addEventListener('click', () => {
      const input = document.createElement('input');
      input.type = 'file';
      input.accept = '.wasm,.croonplugin,application/wasm';
      input.addEventListener('change', async () => {
        const file = input.files[0];
        if (!file) return;
        try {
          await apiRaw('/plugins/' + btn.dataset.replacePlugin + '/wasm',
            'PUT', file, 'application/octet-stream');
          toast(tr("插件文件已更新"));
          await loadPlugins();
        } catch (ex) { toast(ex.message); }
      });
      input.click();
    });
  });

  $$('[data-del-plugin]', root).forEach((btn) => {
    btn.addEventListener('click', async () => {
      if (!confirm(tr("删除插件？已装的 wasm 文件会一起删掉。"))) return;
      try {
        await api('/plugins/' + btn.dataset.delPlugin, { method: 'DELETE' });
        await loadPlugins();
      } catch (ex) { toast(ex.message); }
    });
  });

  const installWasm = $('#install-wasm', root);
  const wasmName = $('#new-wasm-name', root);
  const wasmInput = $('#new-wasm-file', root);
  const wasmDropZone = $('#wasm-drop-zone', root);
  const wasmSelection = $('#new-wasm-selection', root);
  const wasmFileState = $('#new-wasm-file-state', root);
  const wasmFileLabel = $('#new-wasm-file-label', root);
  const wasmExtension = /\.(?:wasm|croonplugin)$/i;
  let selectedWasm = null;
  let useFileName = true;
  wasmName.addEventListener('input', () => {
    useFileName = !wasmName.value.trim();
  });
  const selectWasm = (files) => {
    if (installWasm.disabled || !files.length) return false;
    const file = files[0];
    if (files.length !== 1 || !wasmExtension.test(file.name)) {
      toast(tr("每次请选择一个 .wasm 或 .croonplugin 文件"));
      return false;
    }
    selectedWasm = file;
    wasmFileLabel.textContent = file.name;
    wasmSelection.hidden = false;
    wasmDropZone.classList.add('has-file');
    if (useFileName) wasmName.value = file.name.replace(wasmExtension, '').trim();
    return true;
  };

  wasmDropZone.addEventListener('click', () => wasmInput.click());
  wasmInput.addEventListener('change', () => {
    selectWasm(wasmInput.files);
    wasmInput.value = '';
  });
  wasmDropZone.addEventListener('dragover', (event) => {
    if (!event.dataTransfer || !Array.from(event.dataTransfer.types).includes('Files')) return;
    event.preventDefault();
    event.dataTransfer.dropEffect = installWasm.disabled ? 'none' : 'copy';
    wasmDropZone.classList.toggle('is-dragging', !installWasm.disabled);
  });
  wasmDropZone.addEventListener('dragleave', () => wasmDropZone.classList.remove('is-dragging'));
  wasmDropZone.addEventListener('drop', (event) => {
    event.preventDefault();
    wasmDropZone.classList.remove('is-dragging');
    if (event.dataTransfer && selectWasm(event.dataTransfer.files)) void uploadWasm();
  });

  installWasm.addEventListener('click', uploadWasm);
  async function uploadWasm() {
    if (installWasm.disabled) return;
    const name = wasmName.value.trim();
    if (!name || !selectedWasm) {
      toast(tr("填个名称并选择 .wasm 或 .croonplugin 文件"));
      return;
    }

    const form = new FormData();
    form.append('name', name);
    const config = $('#new-wasm-config', root).value.trim();
    if (config) form.append('config', config);
    form.append('file', selectedWasm);

    installWasm.disabled = true;
    wasmDropZone.disabled = true;
    wasmFileState.textContent = tr("上传中…");
    try {
      await api('/plugins/wasm', { method: 'POST', body: form });
      toast(tr("插件已安装"));
      root.dataset.activePane = "installed";
      await loadPlugins();
    } catch (ex) {
      toast(ex.message);
    } finally {
      installWasm.disabled = false;
      wasmDropZone.disabled = false;
      wasmFileState.textContent = tr("已选文件");
    }
  }

  const installHTTP = $('#install-http', root);
  if (installHTTP) installHTTP.addEventListener('click', async () => {
    const name = $('#new-http-name').value.trim();
    const baseURL = $('#new-http-url').value.trim();
    if (!name || !baseURL) {
      toast(tr("填个名称和地址"));
      return;
    }
    try {
      await api('/plugins', {
        method: 'POST',
        body: {
          name,
          base_url: baseURL,
          token: $('#new-http-token').value.trim(),
        },
      });
      toast(tr("插件已添加"));
      root.dataset.activePane = "installed";
      await loadPlugins();
    } catch (ex) { toast(ex.message); }
  });

  showView('plugins');
}

/* ---------- 设置与管理 ---------- */

async function loadAdmin() {
  const root = $('#settings-content');
  root.innerHTML = "<p class=\"empty\">" + htmlText("加载中…") + "</p>";

  const admin = state.member.admin;
  const [sources, members, stats, about] = await Promise.all([
    admin ? api('/library/sources') : { sources: [] },
    admin ? api('/members') : { members: [] },
    admin ? api('/stats') : null,
    api('/about').catch(() => ({ version: 'dev' })),
  ]);

  renderAdmin({ admin, sources, members, stats, about });
  showView('admin');
}

function settingsIcon(path) {
  return `<svg class="settings-icon" viewBox="0 0 24 24" aria-hidden="true"><path d="${path}"/></svg>`;
}

function settingsInfo(label, value, path) {
  return `<div><span class="settings-icon-label">${settingsIcon(path)}${htmlText(label)}</span><strong>${esc(value)}</strong></div>`;
}

function renderAdmin({ admin, sources, members, stats, about }) {
  const root = $('#settings-content');
  const sourceName = (id) => {
    const hit = sources.sources.find((s) => s.id === id);
    return hit ? hit.title : `#${id}`;
  };

  const memberRows = members.members.map((m) => {
    const access = !m.admin && (m.allowed_sources || []).length
      ? tr("可访问：") + m.allowed_sources.map(sourceName).join('、')
      : tr("全部媒体源");

    return `
      <div class="member-row">
        <span class="member-avatar" aria-hidden="true">${esc(Array.from(m.display_name || m.handle)[0])}</span>
        <div><strong>${esc(m.display_name || m.handle)}</strong>
          ${m.display_name && m.display_name !== m.handle ? `<span class="muted"> · ${esc(m.handle)}</span>` : ''}
          <div class="muted">${esc(access)}</div>
        </div>
        <span class="muted settings-icon-label">${settingsIcon(m.admin
          ? 'M12 22C7 20 4 16 4 11V5l8-3 8 3v6c0 5-3 9-8 11zm-4-10 3 3 5-6'
          : 'M12 12a4 4 0 1 0 0-8 4 4 0 0 0 0 8Zm-8 8v-1a4 4 0 0 1 4-4h8a4 4 0 0 1 4 4v1')}${htmlText(m.admin ? "管理员" : "普通用户")}</span>
        <button data-edit-member="${m.id}">${htmlText("编辑")}</button>
      </div>`;
  }).join('');

  const version = about.version || 'dev';

  root.innerHTML = `
    ${admin ? managementNav([
      ['general', "通用", 'M4 4h16v12H4zM12 16v4m-4 0h8'],
      ['members', "用户", 'M9 11a4 4 0 1 0 0-8 4 4 0 0 0 0 8ZM2 21v-2a5 5 0 0 1 5-5h4a5 5 0 0 1 5 5v2M16 4a4 4 0 0 1 0 7m2 4q4 1 4 6'],
      ['maintenance', "运维", 'M3 4h18v6H3zM3 14h18v6H3zM7 7h.1M7 17h.1'],
    ]) : ''}
    <div id="pane-general">
      <section class="settings-section" aria-labelledby="settings-general">
        <h2 id="settings-general">${htmlText("通用")}</h2>
        <div class="panel">
          <div class="row">
            <label for="interface-language" class="grow">${htmlText("界面语言")}</label>
            <select id="interface-language">
              <option value="system"${languagePreference === 'system' ? ' selected' : ''}>${htmlText("跟随系统")}</option>
              ${Object.entries(croonLanguageNames).map(([code, name]) =>
                `<option value="${code}"${languagePreference === code ? ' selected' : ''}>${esc(name)}</option>`).join('')}
            </select>
          </div>
          <div class="row">
            <span class="grow" id="appearance-label">${htmlText("外观")}</span>
            <div id="interface-appearance" role="radiogroup" aria-labelledby="appearance-label">
              ${[
                ['system', "跟随系统", 'M3 4h18v12H3zM12 16v4m-4 0h8'],
                ['light', "浅色", 'M12 7a5 5 0 1 0 0 10 5 5 0 0 0 0-10zM12 1v2m0 18v2M1 12h2m18 0h2M4 4l1.5 1.5M18.5 18.5 20 20M4 20l1.5-1.5M18.5 5.5 20 4'],
                ['dark', "深色", 'M20 15A9 9 0 0 1 9 3a9 9 0 1 0 11 12z'],
              ].map(([value, label, icon]) => `<label>
                <input type="radio" name="appearance" value="${value}"${appearancePreference === value ? ' checked' : ''}>
                ${settingsIcon(icon)}${htmlText(label)}</label>`).join('')}
            </div>
          </div>
        </div>
      </section>
      ${admin ? `<section class="settings-section" aria-labelledby="settings-overview">
        <h2 id="settings-overview">${htmlText("概况")}</h2>
        <div class="panel">
          <div class="kv">
            ${settingsInfo("作品", stats.works, 'M4 5h6a2 2 0 0 1 2 2v13a3 3 0 0 0-3-3H4zm16 0h-6a2 2 0 0 0-2 2v13a3 3 0 0 1 3-3h5z')}
            ${settingsInfo("音轨", stats.tracks, 'M4 10v4m4-7v10m4-13v16m4-14v12m4-8v4')}
            ${settingsInfo("用户", stats.members, 'M12 12a4 4 0 1 0 0-8 4 4 0 0 0 0 8Zm-8 8v-1a4 4 0 0 1 4-4h8a4 4 0 0 1 4 4v1')}
            ${settingsInfo("本地总时长", stats.local_total_ms ? fmtDur(stats.local_total_ms) : '0:00', 'M12 22a10 10 0 1 0 0-20 10 10 0 0 0 0 20Zm0-15v5l3 2')}
            ${settingsInfo("占用", `${(stats.total_bytes / 1048576).toFixed(0)} MB`, 'M5 5h14l3 8v6H2v-6zm-3 8h20m-15 3h.01m4 0h.01')}
          </div>
        </div>
      </section>` : ''}

      <section class="settings-section" aria-labelledby="settings-about">
        <h2 id="settings-about">${htmlText("关于")}</h2>
        <div class="panel about-version">
          <div class="kv">
            ${settingsInfo("版本", version, 'M3 4h7l10 10-6 6L3 9zm4 3h.01')}
            ${settingsInfo("Go", about.go || '', 'm8 7-5 5 5 5m8-10 5 5-5 5m-3-12-2 14')}
            ${settingsInfo("平台", [about.os, about.arch].filter(Boolean).join('/'), 'M3 4h18v12H3zm9 12v4m-5 0h10')}
          </div>
          <p class="muted">${htmlText("沐声 · 自托管有声书与音乐服务")}</p>
        </div>
      </section>
    </div>
    ${admin ? `
    <section id="pane-members" class="settings-section" aria-labelledby="settings-users" hidden>
      <h2 id="settings-users">${htmlText("用户")} <small>${members.members.length}</small></h2>
      <div class="panel">
        ${memberRows || "<p class=\"empty\">" + htmlText("没有用户") + "</p>"}
      </div>
      <details class="panel manage-form">
        <summary>${htmlText("添加用户")}</summary>
        <div class="row">
          <input id="new-member-handle" placeholder="${htmlText("账号")}" style="width:110px">
          <input id="new-member-secret" type="password" placeholder="${htmlText("密码")}" style="width:130px">
          <input id="new-member-name" placeholder="${htmlText("显示名（可选）")}" style="width:130px">
          <select id="new-member-role">
            <option value="user">${htmlText("普通用户")}</option>
            <option value="admin">${htmlText("管理员")}</option>
          </select>
          <button id="add-member" class="primary">${htmlText("添加")}</button>
        </div>
        <div style="margin-top:10px">
          <span class="muted" style="font-size:12px">${htmlText("可访问的媒体源（不选 = 全部，管理员不受限制）")}</span>
          <div class="check-list" id="new-member-sources" style="margin-top:8px">
            ${sources.sources.map((s) => `
              <label class="check-item">
                <input type="checkbox" value="${s.id}"><span>${esc(s.title)}</span>
              </label>`).join('') || "<span class=\"muted\">" + htmlText("还没有媒体源") + "</span>"}
          </div>
        </div>
      </details>
    </section>

    <section id="pane-maintenance" class="settings-section" hidden aria-labelledby="settings-maintenance">
      <h2 id="settings-maintenance">${htmlText("运维")}</h2>
      <div class="panel">
        <div class="row">
          <span class="grow muted">${htmlText("查看最近的运行日志，排查扫描、播放、WebDAV 之类的问题")}</span>
          <button id="open-logs">${htmlText("日志")}</button>
        </div>
        <div class="row">
          <span class="grow muted">${htmlText("检查服务端运行环境并测试音频转码")}</span>
          <button id="open-diagnostics">${htmlText("开发者测试")}</button>
        </div>
      </div>
      <h2>${htmlText("备份与恢复")}</h2>
      <div class="panel backup-panel">
        <div class="row">
          <span class="grow muted">${htmlText("备份包含数据库和配置；恢复后服务会自动重启")}</span>
          <a class="btn-like" href="admin/backup?token=${encodeURIComponent(state.token)}" download>${htmlText("下载备份")}</a>
          <button id="scheduled-backup">${htmlText("定时备份")}</button>
          <button id="restore-backup" class="danger">${htmlText("从备份恢复")}</button>
          <input id="restore-file" type="file" accept=".gz,.tgz,.tar.gz" hidden>
        </div>
      </div>
    </section>

    ` : ''}
  `;

  if (admin) bindManagementNav(root);
  $('#interface-appearance', root).addEventListener('change', event => {
    setAppearancePreference(event.target.value);
  });
  $('#interface-language', root).addEventListener('change', (event) => {
    setLanguagePreference(event.currentTarget.value);
    if (state.playback) {
      renderPlayerDetails(state.playback);
      if (nowPlaying.open) renderNowPlaying();
    }
    renderAdmin({ admin, sources, members, stats, about });
    $('#interface-language', root).focus();
  });

  const addMember = $('#add-member');
  if (addMember) {
    addMember.addEventListener('click', async () => {
      const picked = $$('#new-member-sources input:checked').map((i) => Number(i.value));

      try {
        await api('/members', {
          method: 'POST',
          body: {
            handle: $('#new-member-handle').value.trim(),
            secret: $('#new-member-secret').value,
            display_name: $('#new-member-name').value.trim(),
            admin: $('#new-member-role').value === 'admin',
            allowed_sources: picked,
          },
        });
        toast(tr("用户已创建"));
        await loadAdmin();
      } catch (ex) { toast(ex.message); }
    });
  }

  $$('[data-edit-member]', root).forEach((btn) => {
    btn.addEventListener('click', () => {
      const member = members.members.find((m) => m.id === Number(btn.dataset.editMember));
      if (member) openMemberEditor(member, sources);
    });
  });

  $('#scheduled-backup', root)?.addEventListener('click', () =>
    showSchedule("定时备份", "/admin/backup/schedule", true).catch(error => toast(error.message)));
  const openLogs = $('#open-logs', root);
  if (openLogs) openLogs.addEventListener('click', () => loadLogs());
  $('#open-diagnostics', root)?.addEventListener('click', loadDiagnostics);

  bindRestore(root);
}

// bindRestore 把上传的备份交给服务端，等服务端重启后再提示用户。
function bindRestore(root) {
  const btn = $('#restore-backup', root);
  const input = $('#restore-file', root);
  if (!btn || !input) return;

  btn.addEventListener('click', () => input.click());

  input.addEventListener('change', async () => {
    const file = input.files && input.files[0];
    if (!file) return;

    const ok = confirm(
      tr("恢复会用备份覆盖当前数据（旧数据会留在数据目录的 .pre-restore-* 里）。\n")
      + tr("服务将自动重启，需要重新登录。确认继续？"),
    );
    if (!ok) { input.value = ''; return; }

    const form = new FormData();
    form.append('file', file);

    btn.disabled = true;
    btn.textContent = tr("上传中…");

    try {
      const res = await fetch('admin/backup/restore', {
        method: 'POST',
        headers: { Authorization: 'Bearer ' + state.token, 'Accept-Language': croonLanguage },
        body: form,
      });
      if (!res.ok) {
        const detail = await res.json().catch(() => null);
        throw new Error((detail && detail.error && detail.error.message) || tr("恢复失败"));
      }
      toast(tr("备份已接收，服务即将重启并恢复，稍后重新登录"));
      btn.textContent = tr("等待重启…");
    } catch (ex) {
      toast(ex.message);
      btn.disabled = false;
      btn.textContent = tr("从备份恢复");
      input.value = '';
    }
  });
}

/* ---------- 开发者测试 ---------- */

function loadDiagnostics() {
  const root = $('#view-diagnostics');
  const checks = [
    ['database', '数据库'],
    ['data_dir', '数据目录写入'],
    ['ffmpeg', 'FFmpeg'],
    ['ffprobe', 'FFprobe'],
  ];
  root.innerHTML = `
    <div class="row" style="border:0;padding:0 0 12px">
      <button id="diagnostics-back" class="ghost">${htmlText("← 管理")}</button>
      <strong>${htmlText("开发者测试")}</strong>
    </div>
    <div class="panel">
      <h2>${htmlText("运行环境")}</h2>
      ${checks.map(([key, label]) => `
        <div class="row">
          <span>${htmlText(label)}</span>
          <span class="grow muted" data-diagnostics-check="${key}" role="status">—</span>
        </div>`).join('')}
      <button id="diagnostics-refresh">${htmlText("重新检查")}</button>
    </div>
    <div class="panel">
      <h2>${htmlText("音频转码测试")}</h2>
      <p class="muted">${htmlText("将内置 WAV 样音转为 AAC，可试听转码结果。")}</p>
      <button id="diagnostics-transcode" class="primary">${htmlText("测试转码")}</button>
      <p id="diagnostics-result" class="muted" role="status"></p>
      <audio id="diagnostics-audio" controls preload="none" hidden></audio>
    </div>`;

  $('#diagnostics-back', root).addEventListener('click', () =>
    loadAdmin().catch(error => toast(error.message)));
  const refresh = $('#diagnostics-refresh', root);
  const result = $('#diagnostics-result', root);
  const sample = $('#diagnostics-audio', root);
  const test = $('#diagnostics-transcode', root);
  const checkEnvironment = async () => {
    refresh.disabled = true;
    const rows = $$('[data-diagnostics-check]', root);
    rows.forEach(row => { row.textContent = tr("加载中…"); });
    try {
      const data = await api('/admin/diagnostics');
      rows.forEach(row => {
        const check = data[row.dataset.diagnosticsCheck];
        row.textContent = [tr(check.ok ? "通过" : "失败"), check.detail].filter(Boolean).join(' · ');
      });
    } catch (error) {
      rows.forEach(row => { row.textContent = error.message; });
    } finally {
      refresh.disabled = false;
    }
  };
  refresh.addEventListener('click', checkEnvironment);
  test.addEventListener('click', async () => {
    test.disabled = true;
    sample.hidden = true;
    sample.removeAttribute('src');
    sample.load();
    result.textContent = tr("正在转码…");
    try {
      const data = await api('/admin/diagnostics/transcode', { method: 'POST' });
      result.textContent = tr("AAC 转码通过 · {0} 毫秒 · {1} 字节", data.elapsed_ms, data.bytes);
      sample.src = 'data:audio/mp4;base64,' + data.sample;
      sample.hidden = false;
    } catch (error) {
      result.textContent = tr("转码测试失败 · {0}", error.message);
    } finally {
      test.disabled = false;
    }
  });
  showView('diagnostics');
  checkEnvironment();
}

/* ---------- 系统日志 ---------- */

function loadLogs(category = 'system') {
  const root = $('#view-logs');

  root.innerHTML = `
    <div class="row" style="border:0;padding:0 0 12px">
      <button id="back-admin" class="ghost">${htmlText("← 管理")}</button>
      <strong style="font-size:16px">${htmlText("日志")}</strong>
      <select id="log-level">
        <option value="info" selected>${htmlText("info 及以上")}</option>
        <option value="warn">${htmlText("warn 及以上")}</option>
        <option value="error">error</option>
        <option value="debug">debug</option>
      </select>
      <button id="load-logs">${htmlText("刷新")}</button>
      <a class="btn-like" id="download-logs" download>${htmlText("导出")}</a>
      <button id="clear-logs">${htmlText("清空日志")}</button>
      <label class="check-item" style="margin-left:auto">
        <input type="checkbox" id="log-follow" checked><span>${htmlText("自动刷新")}</span>
      </label>
    </div>
    <div class="music-tabs" aria-label="${htmlText("日志分类")}"><button data-log-tab="system">${htmlText("系统日志")}</button><button data-log-tab="plugin">${htmlText("插件日志")}</button></div>
    <pre class="log-view log-view-full" id="log-view">${htmlText("加载中…")}</pre>
  `;

  $('#back-admin', root).addEventListener('click', () => {
    stopLogFollow();
    loadAdmin();
  });

  bindLogs(root, category);
  showView('logs', { category });
}

function stopLogFollow() {
  if (state.logTimer) {
    clearInterval(state.logTimer);
    state.logTimer = null;
  }
}

function fmtLogEntry(e) {
  const when = (e.time || '').replace('T', ' ').slice(0, 19);
  const {failed_items: failures, ...attrs} = e.attrs || {};
  const extra = Object.entries(attrs)
    .filter(([k]) => k !== 'time' && k !== 'level' && k !== 'msg')
    .map(([k, v]) => `${k}=${v}`)
    .join(' ');
  const level = (e.level || '').padEnd(5, ' ');
  const list = failures?.length ? '\n' + failures.map(item => '  ' + JSON.stringify(item)).join('\n') : '';
  return `${when}  ${level}  ${e.message}${extra ? '  ' + extra : ''}${list}`;
}

function bindLogs(root, category) {
  const view = $('#log-view', root);
  const levelSelect = $('#log-level', root);
  const follow = $('#log-follow', root);
  const clearButton = $('#clear-logs', root);
  if (!view) return;
  let refreshID = 0;
  const updateDownload = () => {
    const query = new URLSearchParams({ limit: 2000, category, level: levelSelect.value, token: state.token });
    $('#download-logs', root).href = 'logs/download?' + query;
  };
  const updateCategory = () => {
    $$('[data-log-tab]', root).forEach(btn => {
      const active = btn.dataset.logTab === category;
      btn.classList.toggle('active', active);
      btn.setAttribute('aria-pressed', active);
    });
    updateDownload();
  };
  updateCategory();

  const refresh = async () => {
    const id = ++refreshID;
    try {
      const data = await api(`/logs?limit=2000&level=${levelSelect.value}&category=${category}`);
      if (id !== refreshID) return;
      const lines = (data.entries || []).map(fmtLogEntry);
      const atBottom = view.scrollTop + view.clientHeight >= view.scrollHeight - 24;

      view.textContent = lines.length ? lines.join('\n') : tr("（暂无日志）");
      if (atBottom) view.scrollTop = view.scrollHeight;
    } catch (ex) {
      if (id === refreshID) view.textContent = ex.message;
    }
  };

  $$('[data-log-tab]', root).forEach(btn => btn.addEventListener('click', () => {
    category = btn.dataset.logTab;
    currentRoute = { ...currentRoute, category };
    history.replaceState({ croon: currentRoute }, '');
    updateCategory();
    view.textContent = tr("加载中…");
    refresh();
  }));
  $('#load-logs', root).addEventListener('click', refresh);
  levelSelect.addEventListener('change', () => {
    updateDownload();
    refresh();
  });
  clearButton.addEventListener('click', async () => {
    const selected = category;
    const label = tr(selected === 'plugin' ? "插件日志" : "系统日志");
    if (!confirm(tr("清空{0}的全部级别记录？", label))) return;
    clearButton.disabled = true;
    try {
      await api('/logs?category=' + selected, { method: 'DELETE' });
      await refresh();
    } catch (error) {
      toast(error.message);
    } finally {
      clearButton.disabled = false;
    }
  });

  stopLogFollow();
  refresh();

  if (follow.checked) {
    state.logTimer = setInterval(refresh, 3000);
  }

  follow.addEventListener('change', () => {
    stopLogFollow();
    if (follow.checked) state.logTimer = setInterval(refresh, 3000);
  });
}

/* ---------- 弹窗 ---------- */

function showModal(html, onMount) {
  const back = document.createElement('div');
  back.className = 'modal-backdrop';
  back.innerHTML = `<div class="modal">${html}</div>`;
  document.body.appendChild(back);

  let backdropPointer = null;
  let backdropReleased = false;
  back.addEventListener('pointerdown', (event) => {
    backdropPointer = event.target === back && event.button === 0 ? event.pointerId : null;
    backdropReleased = false;
  });
  back.addEventListener('pointerup', (event) => {
    backdropReleased = event.target === back && event.pointerId === backdropPointer;
  });
  back.addEventListener('pointercancel', () => { backdropReleased = false; });
  back.addEventListener('click', (event) => {
    if (event.target === back && backdropReleased) back.remove();
    backdropReleased = false;
  });

  onMount(back);
  return back;
}

function scrapeApplyBody(work, c) {
  const body = {title: c.title};
  if (c.reference_only) body.reference_only = true;
  if (!work.author && c.author) body.author = c.author;
  if (!work.narrator && c.narrator) body.narrator = c.narrator;
  if (!work.summary && c.summary) body.summary = c.summary;
  if (c.cover_url) body.cover_url = c.cover_url;
  return body;
}

// openScrapeResults 展示所有插件返回的候选，选一个写回作品。
function openScrapeResults(work, result) {
  const candidates = result.candidates || [];
  const failures = result.failures || [];

  if (!candidates.length) {
    showModal(`
      <h3 style="margin:0 0 10px">${htmlText("没有找到候选")}</h3>
      <p class="muted" style="margin:0 0 14px">${htmlText("插件没有返回可用的元数据{0}", (failures.length ? '：' : '。'))}</p>
      ${failures.map((f) => `<p class="muted" style="margin:4px 0">· ${esc(f)}</p>`).join('')}
      <div class="scrape-footer">
        <button id="scrape-close" class="ghost">${htmlText("关闭")}</button>
      </div>
    `, (back) => {
      $('#scrape-close', back).addEventListener('click', () => back.remove());
    });
    return;
  }

  const items = candidates.map((c, i) => `
    <label class="scrape-item${i === 0 ? ' selected' : ''}" data-i="${i}">
      <input type="radio" name="scrape-candidate" value="${i}"${i === 0 ? ' checked' : ''}>
      ${c.cover_url
        ? `<img class="scrape-cover" src="${esc(c.cover_url)}" alt="" referrerpolicy="no-referrer" loading="lazy">`
        : "<span class=\"scrape-cover scrape-cover-empty\">" + htmlText("无封面") + "</span>"}
      <span class="scrape-body">
        <span class="scrape-title">${esc(bookDisplayTitle(c) || tr("(无标题)"))}</span>
        ${bookCredits(c, true)}
        <span class="scrape-summary">${c.summary ? esc(c.summary) : tr("没有简介")}</span>
        ${c.plugin ? `<span class="scrape-chip">${esc(c.plugin)}${c.reference_only ? ' · 参考资料' : ''}${Number.isInteger(c.match_score) ? ' · ' + c.match_score + '/100' : ''}</span>` : ''}
      </span>
    </label>`).join('');

  const back = showModal(`
    <h3 style="margin:0 0 4px">${htmlText("刮削结果")}</h3>
    <p class="muted" style="margin:0 0 14px">
      ${htmlText("《{0}》 · 共 {1} 个候选，选一个应用", (esc(work.title)), (candidates.length))}
    </p>
    <div class="scrape-list">${items}</div>
    ${failures.length ? `<p class="scrape-failures">${htmlText("部分插件失败：{0}", (failures.map(esc).join('；')))}</p>` : ''}
    <div class="scrape-footer">
      <button id="scrape-cancel" class="ghost">${htmlText("取消")}</button>
      <button id="scrape-apply" class="primary">${htmlText("应用所选")}</button>
    </div>
  `, (back) => {
    $$('.scrape-item', back).forEach((item) => {
      item.addEventListener('click', () => {
        $$('.scrape-item', back).forEach((el) => el.classList.toggle('selected', el === item));
      });
    });

    $('#scrape-cancel', back).addEventListener('click', () => back.remove());
    $('#scrape-apply', back).addEventListener('click', async () => {
      const picked = back.querySelector('input[name="scrape-candidate"]:checked');
      const c = candidates[Number(picked ? picked.value : 0)];
      if (!c) {
        toast(tr("先选一个候选"));
        return;
      }

      const body = scrapeApplyBody(work, c);
      if (!Object.keys(body).length) {
        toast(tr("这个候选没有可应用的字段"));
        return;
      }

      const btn = $('#scrape-apply', back);
      btn.disabled = true;
      try {
        await api('/works/' + work.id + '/scrape/apply', { method: 'POST', body });
        back.remove();
        toast(tr("元数据已应用"));
        await openWork(work.id);
      } catch (ex) {
        toast(ex.message);
        btn.disabled = false;
      }
    });
  });
  back.querySelector('.modal').classList.add('scrape-modal');
}

// 官方插件改成弹窗列表：页面只留一个入口按钮，下载时在行内显示进度。
function scrapeNameFieldLabels(type) {
  return {
    title: type === 'music' ? "歌名" : "书名",
    author: "作者", narrator: "演播者", artist: "歌手", literal: "分隔文本", wildcard: "通配符",
  };
}

function renderSavedScrapeNameRules(root, saved) {
  root.innerHTML = ['audiobook', 'music'].filter(type => saved[type]?.length).map(type => {
    const labels = scrapeNameFieldLabels(type);
    return `<section>
      <h4>${htmlText(type === 'music' ? "音乐" : "有声书")}</h4>
      <ol>${saved[type].map(rule => `<li><div class="scrape-name-example-parts">${rule.map(block => {
        if (block.kind !== 'literal') return `<span>${htmlText(labels[block.kind])}</span>`;
        const value = /^ +$/.test(block.text)
          ? block.text.length === 1 ? htmlText("空格") : htmlText("{0} 个空格", block.text.length)
          : esc(block.text);
        return `<span class="scrape-name-saved-literal" title="${htmlText("分隔文本")}">${value}</span>`;
      }).join('')}</div></li>`).join('')}</ol>
    </section>`;
  }).join('');
  root.hidden = !root.firstElementChild;
}

function openScrapeNameRules(onSave) {
  const back = showModal(`
    <h3 class="scrape-name-title">
      ${htmlText("自定义匹配规则")}
      <button type="button" data-name-rule-help aria-label="${htmlText("查看匹配规则示例")}" aria-expanded="false" aria-controls="scrape-name-examples">?</button>
    </h3>
    <div class="row">
      <label for="name-rule-type">${htmlText("适用类型")}</label>
      <select id="name-rule-type" disabled>
        <option value="audiobook">${htmlText("有声书")}</option>
        <option value="music">${htmlText("音乐")}</option>
      </select>
    </div>
    <p class="muted">${htmlText("规则从上到下尝试。拖动左侧手柄调整优先级，拖动字段调整顺序。通配符可忽略任意文本。")}</p>
    <section id="scrape-name-examples" class="scrape-name-examples" hidden>
      <p class="muted">${htmlText("分隔文本按原样匹配。文件名用空格分隔时，分隔文本里也填空格。有两种格式都可能匹配时，把更具体的规则拖到上面。")}</p>
      <div data-name-rule-examples></div>
    </section>
    <ol class="scrape-name-rules"></ol>
    <p class="muted" data-name-rule-status role="status">${htmlText("加载中…")}</p>
    <div class="row scrape-name-footer">
      <button type="button" data-name-rule-add disabled>${htmlText("添加规则")}</button>
      <span class="grow"></span>
      <button type="button" data-name-rule-close>${htmlText("关闭")}</button>
      <button type="button" class="primary" data-name-rule-save disabled>${htmlText("保存")}</button>
    </div>
  `, () => {});
  const modal = $('.modal', back);
  modal.classList.add('scrape-name-modal');
  const kind = $('#name-rule-type', back);
  const list = $('.scrape-name-rules', back);
  const status = $('[data-name-rule-status]', back);
  const add = $('[data-name-rule-add]', back);
  const save = $('[data-name-rule-save]', back);
  const close = $('[data-name-rule-close]', back);
  const helpButton = $('[data-name-rule-help]', back);
  const help = $('#scrape-name-examples', back);
  const exampleList = $('[data-name-rule-examples]', help);
  const rules = {};
  const dirty = new Set();
  let drag = null;
  let scrollFrame = 0;
  let saving = false;
  let ready = false;
  const examples = {
    audiobook: [
      ['三途志 - 崔走召 - 张二狗讲故事', ['title', ' - ', 'author', ' - ', 'narrator']],
      ['轮回乐园-悦音涟漪丶不倾', ['title', '-', 'narrator']],
      ['《轮回乐园》主播：悦音涟漪丶不倾', ['《', 'title', '》主播：', 'narrator']],
    ],
    music: [
      ['歌手甲-夜行', ['artist', '-', 'title']],
      ['歌手甲&歌手乙&歌手丙 夜行', ['artist', '&', 'artist', '&', 'artist', ' ', 'title']],
    ],
  };

  function renderExamples() {
    const fields = scrapeNameFieldLabels(kind.value);
    const rows = examples[kind.value];
    exampleList.innerHTML = rows.map(([sample, parts], i) => `
      <div class="scrape-name-example">
        <strong>${esc(sample)}</strong>
        <div class="scrape-name-example-parts">${parts.map(part => `<span>${
          fields[part] ? htmlText(fields[part]) : part === ' ' ? htmlText("空格") : esc(part)
        }</span>`).join('')}</div>
        <button type="button" data-use-name-example="${i}">${htmlText("使用示例")}</button>
      </div>`).join('');
    $$('[data-use-name-example]', exampleList).forEach(button => {
      button.onclick = () => {
        const parts = rows[Number(button.dataset.useNameExample)][1];
        rules[kind.value].push(parts.map(part => fields[part] ? {kind: part} : {kind: 'literal', text: part}));
        changed();
        render();
      };
    });
  }

  function updateButtons() {
    kind.disabled = !ready || saving;
    add.disabled = !ready || saving || rules[kind.value].length >= 20;
    $$('[data-use-name-example]', exampleList).forEach(button => { button.disabled = add.disabled; });
    save.disabled = !ready || saving || dirty.size === 0;
    close.disabled = saving;
  }

  function changed() {
    dirty.add(kind.value);
    status.textContent = '';
    updateButtons();
  }

  function move(row, field, to) {
    const from = field ?? row;
    const items = field == null ? rules[kind.value] : rules[kind.value][row];
    if (from === to || to < 0 || to >= items.length) return;
    items.splice(to, 0, items.splice(from, 1)[0]);
    changed();
    render();
  }

  function measureDragItems() {
    const origin = drag.container.getBoundingClientRect();
    drag.items = Array.from(drag.container.children, element => {
      const rect = element.getBoundingClientRect();
      return {
        element,
        top: rect.top - origin.top,
        bottom: rect.bottom - origin.top,
        centerX: rect.left - origin.left + rect.width / 2,
      };
    });
  }

  function previewReorder() {
    drag.preview.style.transform = `translate3d(${drag.x - drag.grabX}px, ${drag.y - drag.grabY}px, 0)`;
    const {container, source, items, field, rtl} = drag;
    const origin = container.getBoundingClientRect();
    const x = drag.x - origin.left;
    const y = drag.y - origin.top;
    if (field != null && (y < 0 || y > origin.height)) return;

    const next = items.find(item => {
      if (item.element === source) return false;
      if (field == null) return y < (item.top + item.bottom) / 2;
      return y < item.top || (y <= item.bottom && (rtl ? x > item.centerX : x < item.centerX));
    })?.element ?? null;
    if (source.nextElementSibling === next) return;

    const previous = new Map(items.map(({element}) => [element, element.getBoundingClientRect()]));
    for (const animation of drag.animations.values()) animation.cancel();
    drag.animations.clear();
    container.insertBefore(source, next);
    measureDragItems();
    if (drag.reducedMotion) return;
    for (const {element} of drag.items) {
      if (element === source) continue;
      const before = previous.get(element);
      const after = element.getBoundingClientRect();
      const x = before.left - after.left;
      const y = before.top - after.top;
      if (x || y) {
        drag.animations.set(element, element.animate(
          [{transform: `translate(${x}px, ${y}px)`}, {transform: 'translate(0, 0)'}],
          {duration: 160, easing: 'ease-out'},
        ));
      }
    }
  }

  function beginDragPreview() {
    const rect = drag.source.getBoundingClientRect();
    const preview = drag.source.cloneNode(true);
    preview.classList.add('scrape-name-drag-preview');
    preview.inert = true;
    preview.setAttribute('aria-hidden', 'true');
    preview.style.width = `${rect.width}px`;
    preview.style.height = `${rect.height}px`;
    drag.preview = preview;
    drag.source.dataset.reordering = '';
    back.append(preview);
    measureDragItems();
  }

  function scrollWhileDragging() {
    scrollFrame = 0;
    if (!drag?.preview || !back.isConnected) return;
    const rect = modal.getBoundingClientRect();
    const direction = drag.y < rect.top + 36 ? -1 : drag.y > rect.bottom - 36 ? 1 : 0;
    if (direction === 0) return;
    const before = modal.scrollTop;
    modal.scrollTop += direction * 12;
    if (before !== modal.scrollTop) {
      previewReorder();
      scrollFrame = requestAnimationFrame(scrollWhileDragging);
    }
  }

  function finishDrag(event, apply) {
    if (!drag || drag.pointer !== event.pointerId) return;
    const {row, field, container, source, preview, animations} = drag;
    const to = Array.from(container.children).indexOf(source);
    const from = field ?? row;
    preview?.remove();
    for (const animation of animations.values()) animation.cancel();
    delete source.dataset.reordering;
    drag = null;
    cancelAnimationFrame(scrollFrame);
    scrollFrame = 0;
    if (list.hasPointerCapture(event.pointerId)) list.releasePointerCapture(event.pointerId);
    if (to !== from) {
      if (apply && to >= 0) move(row, field, to);
      else render();
    }
  }

  list.onpointerdown = (event) => {
    if (saving || drag || event.button !== 0 || event.target.closest('input, button, select')) return;
    const row = event.target.closest('[data-rule]');
    const field = event.target.closest('[data-field]');
    if (!row || (!field && !event.target.closest('[data-reorder-rule]'))) return;
    const source = field || row;
    const rect = source.getBoundingClientRect();
    const container = source.parentElement;
    drag = {
      pointer: event.pointerId, row: Number(row.dataset.rule),
      field: field ? Number(field.dataset.field) : null, source, container,
      startX: event.clientX, startY: event.clientY,
      grabX: event.clientX - rect.left, grabY: event.clientY - rect.top,
      rtl: getComputedStyle(container).direction === 'rtl',
      reducedMotion: matchMedia('(prefers-reduced-motion: reduce)').matches,
      animations: new Map(),
    };
    list.setPointerCapture(event.pointerId);
    event.preventDefault();
  };
  list.onpointermove = (event) => {
    if (!drag || drag.pointer !== event.pointerId) return;
    drag.x = event.clientX;
    drag.y = event.clientY;
    if (!drag.preview && Math.hypot(drag.x - drag.startX, drag.y - drag.startY) < 4) return;
    if (!drag.preview) beginDragPreview();
    previewReorder();
    if (!scrollFrame) scrollFrame = requestAnimationFrame(scrollWhileDragging);
  };
  list.onpointerup = (event) => finishDrag(event, true);
  list.onpointercancel = list.onlostpointercapture = (event) => finishDrag(event, false);

  function render() {
    const rows = rules[kind.value];
    const labels = scrapeNameFieldLabels(kind.value);
    const choices = kind.value === 'music' ? ['title', 'artist'] : ['title', 'author', 'narrator'];
    choices.push('literal', 'wildcard');
    const label = block => labels[block];
    list.innerHTML = rows.map((row, index) => `
      <li class="scrape-name-rule" data-rule="${index}">
        <div class="scrape-name-heading">
          <span class="scrape-name-grip" data-reorder-rule tabindex="${saving ? -1 : 0}" title="${htmlText("拖拽调整优先级")}" aria-label="${htmlText("调整规则顺序")}">⠿</span>
          <div class="scrape-name-blocks">
            ${row.map((block, i) => `<span class="scrape-name-block" data-field="${i}" tabindex="${saving ? -1 : 0}" title="${htmlText("拖拽调整字段顺序")}">
              ${block.kind === 'literal'
                ? `<span class="scrape-name-field-grip" aria-hidden="true">⠿</span><input data-literal="${i}" aria-label="${htmlText("分隔文本")}" maxlength="80" value="${esc(block.text ?? '')}"${saving ? ' disabled' : ''}>`
                : htmlText(label(block.kind))}
              <button type="button" data-remove-block="${i}" aria-label="${htmlText("删除字段")}"${saving ? ' disabled' : ''}>×</button>
            </span>`).join('')}
          </div>
          <button type="button" data-remove-rule title="${htmlText("删除规则")}" aria-label="${htmlText("删除规则")}"${saving ? ' disabled' : ''}>×</button>
        </div>
        <div class="row scrape-name-actions">
          <select data-add-block aria-label="${htmlText("添加匹配字段")}"${saving || row.length >= 24 ? ' disabled' : ''}>
            <option value="">${htmlText("添加匹配字段")}</option>
            ${choices.filter(choice => !['title', 'author', 'narrator'].includes(choice) || !row.some(block => block.kind === choice))
              .map(choice => `<option value="${choice}">${htmlText(label(choice))}</option>`).join('')}
          </select>
        </div>
      </li>`).join('');

    $$('[data-rule]', list).forEach((item, index) => {
      const row = rows[index];
      item.onkeydown = (event) => {
        if (saving || drag) return;
        const field = event.target.dataset.field;
        const offset = field != null
          ? ({ArrowLeft: -1, ArrowRight: 1})[event.key]
          : event.target.hasAttribute('data-reorder-rule')
            ? ({ArrowUp: -1, ArrowDown: 1})[event.key]
            : 0;
        if (!offset) return;
        event.preventDefault();
        const from = field == null ? index : Number(field);
        const to = from + offset;
        if (to < 0 || to >= (field == null ? rows.length : row.length)) return;
        move(index, field == null ? null : from, to);
        const moved = $(`[data-rule="${field == null ? to : index}"]`, list);
        $(field == null ? '[data-reorder-rule]' : `[data-field="${to}"]`, moved)?.focus();
      };
      $('[data-remove-rule]', item).onclick = () => {
        rows.splice(index, 1);
        changed();
        render();
      };
      $('[data-add-block]', item).onchange = (event) => {
        const block = event.target.value;
        if (!block) return;
        row.push(block === 'literal' ? {kind: block, text: ' - '} : {kind: block});
        changed();
        render();
        if (block === 'literal') $(`[data-rule="${index}"] [data-literal="${row.length - 1}"]`, list)?.select();
      };
      $$('[data-remove-block]', item).forEach(button => {
        button.onclick = () => {
          row.splice(Number(button.dataset.removeBlock), 1);
          changed();
          render();
        };
      });
      $$('[data-literal]', item).forEach(input => {
        input.oninput = () => {
          row[Number(input.dataset.literal)].text = input.value;
          changed();
        };
      });
    });
    updateButtons();
  }

  kind.onchange = () => {
    if (drag) finishDrag({pointerId: drag.pointer}, false);
    status.textContent = '';
    renderExamples();
    render();
  };
  helpButton.onclick = () => {
    help.hidden = !help.hidden;
    helpButton.setAttribute('aria-expanded', String(!help.hidden));
  };
  add.onclick = () => {
    rules[kind.value].push([{kind: 'title'}]);
    changed();
    render();
  };
  close.onclick = () => back.remove();
  save.onclick = async () => {
    saving = true;
    render();
    try {
      for (const type of dirty) {
        kind.value = type;
        renderExamples();
        render();
        const saved = await api('/scrape/name-rules/' + type, {method: 'PUT', body: {rules: rules[type]}});
        onSave(type, saved.rules);
        dirty.delete(type);
      }
      back.remove();
      toast(tr("匹配规则已保存"));
    } catch (ex) {
      status.textContent = ex.message;
    } finally {
      saving = false;
      if (back.isConnected) render();
    }
  };
  renderExamples();
  updateButtons();
  Promise.all(['audiobook', 'music'].map(async (type) => {
    rules[type] = (await api('/scrape/name-rules/' + type)).rules;
  })).then(() => {
    if (!back.isConnected) return;
    ready = true;
    status.textContent = '';
    render();
  }).catch(ex => { status.textContent = ex.message; });
}

function openOfficialDialog(entries, installed, repo) {
  const rows = entries.length === 0
    ? `<p class="empty">${htmlText("没有可用的官方插件")}</p>`
    : entries.map(({release, asset}) => {
        const existing = installed.get(asset.id);
        const sameVersion = existing && existing.official_version === release.tag;
        const label = !existing ? "安装" : asset.update_available ? "更新" : sameVersion ? "重新安装" : "";
        const size = Math.max(1, Math.round(asset.size / 1024));
        return `<article class="official-item" data-official-row="${esc(asset.id)}">
          <div class="official-item-main">
            <div class="official-item-title">
              <strong>${esc(asset.id)}</strong>
              ${existing ? `<span class="plugin-badge">${htmlText("已安装")}${existing.official_version ? ` · ${htmlText(existing.official_version)}` : ''}</span>` : ''}
            </div>
            <div class="muted">${esc(release.tag)} · ${size} KB</div>
          </div>
          <div class="official-item-side">
            ${label ? `<button data-install-official="${esc(release.tag)}" data-official-asset="${esc(asset.name)}"${existing ? ` data-official-replace="${existing.id}"` : ''} class="${existing ? '' : 'primary'}">${htmlText(label)}</button>` : ''}
            <div class="official-progress" hidden>
              <div class="progress-track"><div class="progress-fill" style="width:0%"></div></div>
              <span class="official-progress-text muted">${htmlText("准备中…")}</span>
            </div>
          </div>
        </article>`;
      }).join('');

  const back = showModal(`
    <div class="official-dialog">
      <div class="scrape-dialog-head">
        <h3>${htmlText("官方插件")}</h3>
        <p class="muted">${htmlText("从官方 Release 直接下载安装；服务端需要能访问 GitHub。")}</p>
      </div>
      <div class="official-list">${rows}</div>
      <div class="row">
        <span class="grow muted"><a href="https://github.com/${esc(repo)}/releases" target="_blank" rel="noopener">${htmlText("在 GitHub 上查看")}</a></span>
        <button type="button" data-close-official>${htmlText("关闭")}</button>
      </div>
    </div>
  `, () => {});

  back.querySelector('.modal').classList.add('official-modal');
  back.querySelector('[data-close-official]').addEventListener('click', () => back.remove());
  $$('[data-install-official]', back).forEach((button) => {
    button.addEventListener('click', () => installOfficialRow(back, button));
  });
}

async function installOfficialRow(back, button) {
  const row = button.closest('[data-official-row]');
  const wrap = row.querySelector('.official-progress');
  const fill = wrap.querySelector('.progress-fill');
  const text = wrap.querySelector('.official-progress-text');
  button.disabled = true;
  wrap.hidden = false;
  fill.style.width = '0%';
  text.textContent = tr("准备下载…");

  const headers = {'Accept-Language': croonLanguage, 'Content-Type': 'application/json'};
  if (state.token) headers.Authorization = 'Bearer ' + state.token;
  const payload = {
    tag: button.dataset.installOfficial,
    asset: button.dataset.officialAsset,
    replace_id: Number(button.dataset.officialReplace || 0) || undefined,
  };

  try {
    const res = await fetch('plugins/official/install/stream', {
      method: 'POST',
      headers,
      body: JSON.stringify(payload),
    });
    if (!res.ok) {
      let message = tr("请求失败 ({0})", res.status);
      try {
        const data = await res.json();
        if (data && data.error && data.error.message) message = data.error.message;
      } catch (_) { /* 非 JSON 响应 */ }
      throw new Error(message);
    }

    const reader = res.body.getReader();
    const decoder = new TextDecoder();
    let buffer = '';
    let finished = false;
    for (;;) {
      const {value, done} = await reader.read();
      if (done) break;
      buffer += decoder.decode(value, {stream: true});
      let index;
      while ((index = buffer.indexOf('\n')) >= 0) {
        const line = buffer.slice(0, index).trim();
        buffer = buffer.slice(index + 1);
        if (!line) continue;
        let evt;
        try { evt = JSON.parse(line); } catch (_) { continue; }
        if (evt.error) {
          throw new Error(typeof evt.error === 'string' ? evt.error : (evt.error.message || tr("安装失败")));
        }
        if (evt.stage === 'download') {
          const total = Number(evt.total) || 0;
          const received = Number(evt.received) || 0;
          const percent = total > 0 ? Math.min(100, Math.round(received * 100 / total)) : 0;
          fill.style.width = percent + '%';
          text.textContent = total > 0
            ? tr("下载中 {0}%", String(percent))
            : tr("已下载 {0} KB", String(Math.max(1, Math.round(received / 1024))));
        } else if (evt.stage === 'install') {
          fill.style.width = '100%';
          text.textContent = tr("安装中…");
        }
        if (evt.done) finished = true;
      }
    }
    if (!finished) throw new Error(tr("安装未完成，请重试"));
    fill.style.width = '100%';
    text.textContent = tr("已安装");
    toast(tr("官方插件已安装"));
    back.remove();
    await loadPlugins();
  } catch (ex) {
    toast(ex.message);
    wrap.hidden = true;
    fill.style.width = '0%';
    button.disabled = false;
  }
}

// 单本试刮的结果：和正式刮削一样给出 matched / missed / failed 和最终选中的候选，并显示封面。
function scrapeProbeHTML(result) {
  const manual = result.reason === '有多个同名候选，无法核对演播署名，请手动选择';
  const label =
    result.outcome === 'matched'
      ? '已匹配'
      : result.outcome === 'failed'
        ? '失败'
        : manual
          ? '待人工选择'
          : '未匹配';
  const cover = (c) =>
    c.cover_url
      ? `<img class="scrape-cover" src="${esc(c.cover_url)}" alt="" referrerpolicy="no-referrer" loading="lazy">`
      : `<span class="scrape-cover scrape-cover-empty">${htmlText("无封面")}</span>`;
  const item = (c, chip) => `
    <div class="scrape-item">
      ${cover(c)}
      <span class="scrape-body">
        <span class="scrape-title">${esc(c.title || '')}</span>
        <span class="scrape-summary">${esc([c.author, c.narrator].filter(Boolean).join(' · ') || '—')}</span>
        <span class="scrape-chip">${esc(c.plugin || '')}${c.reference_only ? ' · ' + htmlText("参考资料") : ''}${Number.isInteger(c.match_score) ? ' · ' + c.match_score + '/100' : ''}${chip ? ' · ' + chip : ''}</span>
      </span>
    </div>`;
  const key = (c) => [c.title, c.narrator, c.plugin].join('\u0001');
  const bestKey = result.best && result.best.title ? key(result.best) : '';
  const rows = (result.candidates || [])
    .map((c) => item(c, bestKey && key(c) === bestKey ? htmlText("最终选择") : ''))
    .join('');
  // 核对出来的候选可能不在候选列表里，单独补一条。
  const extra =
    bestKey && !(result.candidates || []).some((c) => key(c) === bestKey)
      ? `<p><strong>${htmlText("最终选择")}</strong></p><div class="scrape-list">${item(result.best, htmlText("最终选择"))}</div>`
      : '';
  return `
    <p><strong>${htmlText(label)}</strong>${result.reason ? ' · ' + esc(result.reason) : ''} · ${result.ms} ms</p>
    <p class="muted">${htmlText("解析结果")}：${esc(result.title || '')}${result.narrator ? ' · ' + esc(result.narrator) : ''}</p>
    ${extra}
    ${rows ? `<p><strong>${htmlText("全部候选")}</strong></p><div class="scrape-list">${rows}</div>` : `<p class="muted">${htmlText("没有候选")}</p>`}
    ${result.failures?.length ? `<p class="scrape-failures">${htmlText("部分插件失败：{0}", result.failures.map(esc).join('；'))}</p>` : ''}`;
}

function pluginHelpHTML() {
  return `<details class="plugin-help"><summary aria-label="${htmlText("查看插件配置说明")}">?</summary><div class="plugin-help-content"><strong>${htmlText("插件配置说明")}</strong><p>${htmlText("WASM 配置使用 JSON 对象，例如")} <code>{"base_url":"https://example.com"}</code>${htmlText("。可用字段以插件说明为准；无需配置时留空或填写")} <code>{}</code>。</p><p>${htmlText("HTTP 地址是插件服务的地址。Token 是插件服务要求的访问凭证，只有插件需要认证时才填写。")}</p><p>${htmlText("适用类型决定插件用于有声书还是音乐；默认插件用于一键和全量刮削，详情页可以单独选择。")}</p></div></details>`;
}

function openPluginConfig(p) {
  showModal(`
    <h3 style="margin:0 0 18px">${htmlText("插件配置 · {0} {1}", (esc(p.name)), (pluginHelpHTML()))}</h3>
    <p class="muted" style="margin:0 0 8px">${htmlText("按插件说明填写 JSON；不需要配置时填写 {}。")}</p>
    <textarea id="plugin-config" rows="8"
      style="width:100%;font-family:monospace;font-size:13px">${esc(JSON.stringify(p.config ?? {}, null, 2))}</textarea>
    <div class="row" style="margin-top:16px">
      <button id="plugin-config-save" class="primary">${htmlText("保存")}</button>
      <button id="plugin-config-cancel" class="ghost">${htmlText("取消")}</button>
    </div>
  `, (back) => {
    $('#plugin-config-cancel', back).addEventListener('click', () => back.remove());
    $('#plugin-config-save', back).addEventListener('click', async () => {
      let config;
      try {
        config = JSON.parse($('#plugin-config', back).value || '{}');
      } catch (_) {
        toast(tr("配置不是合法 JSON"));
        return;
      }
      try {
        await api('/plugins/' + p.id, { method: 'PATCH', body: { config } });
        back.remove();
        toast(tr("配置已保存"));
        await loadPlugins();
      } catch (ex) { toast(ex.message); }
    });
  });
}

function openMemberEditor(member, sources) {
  const list = sources.sources || [];
  const selected = member.allowed_sources || [];

  const sourceItems = list.map((s) => `
    <label class="check-item">
      <input type="checkbox" value="${s.id}"${selected.includes(s.id) ? ' checked' : ''}>
      <span>${esc(s.title)}</span>
    </label>`).join('') || "<span class=\"muted\">" + htmlText("还没有媒体源") + "</span>";

  showModal(`
    <h3 style="margin:0 0 18px">${htmlText("编辑用户 {0}", (esc(member.handle)))}</h3>

    <form id="edit-member-form">
      <div class="form-grid">
        <label>${htmlText("用户名")}
          <input id="ed-handle" value="${esc(member.handle)}" autocomplete="username" autocapitalize="off" spellcheck="false" required>
        </label>
        <label>${htmlText("显示名")}
          <input id="ed-name" value="${esc(member.display_name || '')}">
        </label>
        <label>${htmlText("新密码（留空表示不修改）")}
          <input id="ed-secret" type="password" autocomplete="new-password">
        </label>
        <label>${htmlText("确认新密码")}
          <input id="ed-secret-confirm" type="password" autocomplete="new-password">
        </label>
        <label>${htmlText("角色")}
          <select id="ed-role">
            <option value="user"${member.admin ? '' : ' selected'}>${htmlText("普通用户")}</option>
            <option value="admin"${member.admin ? ' selected' : ''}>${htmlText("管理员")}</option>
          </select>
        </label>
      </div>

      <p class="muted" style="margin:16px 0 8px;font-size:12px">${htmlText("可访问的媒体源（不勾选 = 全部）")}</p>
      <div class="check-list">${sourceItems}</div>

      <div class="row" style="border:0;justify-content:flex-end;margin-top:20px">
        ${member.id === state.member?.id ? '' : `<button type="button" data-delete class="danger" style="margin-right:auto">${htmlText("删除用户")}</button>`}
        <button type="button" data-cancel class="ghost">${htmlText("取消")}</button>
        <button type="submit" data-save class="primary">${htmlText("保存")}</button>
      </div>
    </form>
  `, (el) => {
    el.querySelector('[data-cancel]').addEventListener('click', () => el.remove());

    const form = $('#edit-member-form', el);
    const save = $('[data-save]', form);
    const password = $('#ed-secret', form);
    const confirmation = $('#ed-secret-confirm', form);
    const clearPasswordError = () => confirmation.setCustomValidity('');
    password.addEventListener('input', clearPasswordError);
    confirmation.addEventListener('input', clearPasswordError);

    form.addEventListener('submit', async (event) => {
      event.preventDefault();
      if (save.disabled) return;
      const picked = Array.from(el.querySelectorAll('.check-item input:checked'))
        .map((i) => Number(i.value));

      const handle = el.querySelector('#ed-handle').value.trim();
      if (!handle) {
        toast(tr("用户名不能为空"));
        return;
      }

      const body = {
        display_name: el.querySelector('#ed-name').value.trim(),
        admin: el.querySelector('#ed-role').value === 'admin',
        allowed_sources: picked,
      };
      if (handle !== member.handle) body.handle = handle;

      if (password.value !== confirmation.value) {
        confirmation.setCustomValidity(tr("两次输入的密码不一致"));
        confirmation.reportValidity();
        return;
      }
      if (password.value) body.secret = password.value;

      save.disabled = true;
      try {
        await api('/members/' + member.id, { method: 'PATCH', body });
        toast(tr("已保存"));
        el.remove();
        await loadAdmin();
      } catch (ex) {
        toast(ex.message);
      } finally {
        save.disabled = false;
      }
    });

    const remove = el.querySelector('[data-delete]');
    if (remove) remove.addEventListener('click', async () => {
      if (!confirm(tr("删除用户 {0}？此操作不可恢复。", member.handle))) return;
      try {
        await api('/members/' + member.id, { method: 'DELETE' });
        toast(tr("用户已删除"));
        el.remove();
        await loadAdmin();
      } catch (ex) {
        toast(ex.message);
      }
    });
  });
}

/* ---------- 启动 ---------- */

bootstrap().catch((ex) => {
  console.error(ex);
  showLogin();
});

/* ---------- 媒体源编辑 ---------- */

// openSourceEditor 编辑已有媒体源：改名、换目录、换分组方式、改 WebDAV 口令。
// 保存后不自动扫描，避免管理员只是想改个名字却触发一次全库遍历。
function openSourceEditor(src) {
  const isRemote = src.kind === 'webdav';

  const back = showModal(`
    <h3 style="margin:0 0 18px">${htmlText("编辑媒体源")}</h3>

    <div class="form-grid">
      <label>${htmlText("名称")}
        <input id="src-title" value="${esc(src.title)}">
      </label>

      <label>${htmlText("内容类型")}
        <select id="src-content">
          <option value="audiobook"${src.content_type === 'music' ? '' : ' selected'}>${htmlText("有声书")}</option>
          <option value="music"${src.content_type === 'music' ? ' selected' : ''}>${htmlText("音乐（按专辑目录）")}</option>
        </select>
      </label>

      <label>${isRemote ? tr("WebDAV 地址") : tr("目录")}
        <span class="input-row">
          <input id="src-path" value="${esc(src.root_path)}" list="root-options"
            name="croon-source-path" autocomplete="off" autocapitalize="off" autocorrect="off" spellcheck="false">
          ${isRemote ? '' : "<button type=\"button\" id=\"src-browse\" class=\"ghost\">" + htmlText("浏览…") + "</button>"}
        </span>
      </label>

      ${isRemote ? `
      <label>${htmlText("用户名")}
        <input id="src-user" value="${esc(src.username || '')}" placeholder="${htmlText("可选")}"
          name="croon-dav-user" autocomplete="off" spellcheck="false">
      </label>
      <label>${htmlText("密码（留空表示不修改）")}
        <input id="src-pass" type="password" placeholder="••••••"
          name="croon-dav-pass" autocomplete="new-password">
      </label>` : ''}

      <label>${htmlText("分组方式")}
        <select id="src-layout">
          <option value="book"${src.layout === 'book' ? ' selected' : ''}>${htmlText("按书目录（一级目录算一部书）")}</option>
          <option value="dir"${src.layout === 'dir' ? ' selected' : ''}>${htmlText("按音频目录（每个目录各算一部）")}</option>
        </select>
      </label>

      <label>${htmlText("状态")}
        <select id="src-enabled">
          <option value="1"${src.enabled ? ' selected' : ''}>${htmlText("启用")}</option>
          <option value="0"${src.enabled ? '' : ' selected'}>${htmlText("停用（暂停扫描与播放）")}</option>
        </select>
      </label>
    </div>

    <div class="row" style="border:0;padding:14px 0 0">
      <button type="button" id="src-test" class="ghost">${htmlText("测试连接")}</button>
      <span class="muted" id="src-test-result"></span>
    </div>

    <div class="row" style="border:0;justify-content:flex-end;margin-top:16px">
      <button type="button" data-cancel class="ghost">${htmlText("取消")}</button>
      <button type="button" data-save class="primary">${htmlText("保存")}</button>
    </div>
  `, () => {});

  loadRootOptions();
  const el = back.querySelector('.modal');

  // 音乐源只能是按目录布局，选了音乐就把布局锁死。
  const contentSelect = el.querySelector('#src-content');
  const layoutEl = el.querySelector('#src-layout');
  const syncContentType = () => {
    const music = contentSelect.value === 'music';
    if (music) layoutEl.value = 'dir';
    layoutEl.disabled = music;
  };
  contentSelect.addEventListener('change', syncContentType);
  syncContentType();

  el.querySelector('[data-cancel]').addEventListener('click', () => back.remove());

  const browse = el.querySelector('#src-browse');
  if (browse) {
    browse.addEventListener('click', () => {
      openFolderPicker(el.querySelector('#src-path').value.trim(), (picked) => {
        el.querySelector('#src-path').value = picked;
      });
    });
  }

  el.querySelector('#src-test').addEventListener('click', async () => {
    const out = el.querySelector('#src-test-result');
    out.textContent = tr("测试中…");

    const body = { id: src.id, kind: src.kind };
    const path = el.querySelector('#src-path').value.trim();
    if (isRemote) {
      body.url = path;
      body.username = el.querySelector('#src-user').value.trim();
      body.password = el.querySelector('#src-pass').value;
    } else {
      body.root_path = path;
    }

    try {
      const r = await api('/library/sources/test', { method: 'POST', body });
      out.textContent = r.ok ? `✓ ${r.message}${r.detail ? ' · ' + r.detail : ''}` : `✗ ${r.message}`;
    } catch (ex) {
      out.textContent = '✗ ' + ex.message;
    }
  });

  el.querySelector('[data-save]').addEventListener('click', async () => {
    const body = {
      title: el.querySelector('#src-title').value.trim(),
      content_type: el.querySelector('#src-content').value,
      layout: el.querySelector('#src-layout').value,
      enabled: el.querySelector('#src-enabled').value === '1',
    };

    const path = el.querySelector('#src-path').value.trim();
    if (isRemote) {
      body.url = path;
      body.username = el.querySelector('#src-user').value.trim();
      const pass = el.querySelector('#src-pass').value;
      if (pass) body.password = pass;
    } else {
      body.root_path = path;
    }

    try {
      await api('/library/sources/' + src.id, { method: 'PATCH', body });
      toast(tr("已保存，重新扫描后生效"));
      back.remove();
      await loadLibrary();
    } catch (ex) {
      toast(ex.message);
    }
  });
}

/* ---------- 目录选择 ---------- */

// openFolderPicker 服务端目录浏览。浏览器拿不到服务器的文件系统，
// 所以只能让服务端列目录。
function openFolderPicker(startPath, onPick) {
  const back = showModal('<div class="folder-head"></div><div class="folder-list"></div>', () => {});
  const head = back.querySelector('.folder-head');
  const list = back.querySelector('.folder-list');

  const open = async (path) => {
    head.innerHTML = "<p class=\"empty\">" + htmlText("读取中…") + "</p>";
    list.innerHTML = '';

    let data;
    try {
      data = await api('/library/folders?path=' + encodeURIComponent(path || ''));
    } catch (ex) {
      head.innerHTML = `<p class="error">${esc(ex.message)}</p>`;
      return;
    }

    if (!path) {
      // 起点：根目录、家目录、常见挂载点。
      head.innerHTML = `
        <h3 style="margin:0 0 4px">${htmlText("选择目录")}</h3>
        <p class="muted" style="font-size:12px">${htmlText("这里是服务端能看到的路径。Docker 部署时请确认目录已挂载进容器。")}</p>`;
      list.innerHTML = (data.roots || []).map((r) => `
        <div class="folder-row" data-go="${esc(r)}">
          <span class="folder-icon">▸</span><span>${esc(r)}</span>
        </div>`).join('') || "<p class=\"empty\">" + htmlText("没有可用的起点") + "</p>";
      bindRows(list, open, onPick, back);
      return;
    }

    head.innerHTML = `
      <div class="row" style="border:0;padding:0 0 8px">
        <button type="button" class="ghost" id="fp-back">${data.parent ? tr("← 上一级") : tr("← 起点")}</button>
        <span class="grow muted" style="font-size:12px;word-break:break-all">${esc(data.path)}</span>
      </div>
      ${data.error ? `<p class="error">${esc(data.error)}</p>` : ''}
      <div class="row" style="border:0;padding:0 0 8px">
        <button type="button" class="primary" id="fp-pick">${htmlText("选择这个目录")}</button>
      </div>`;

    head.querySelector('#fp-back').addEventListener('click', () => open(data.parent));

    const pick = head.querySelector('#fp-pick');
    if (pick) {
      pick.addEventListener('click', () => {
        onPick(data.path);
        back.remove();
      });
    }

    list.innerHTML = (data.entries || []).map((e) => `
      <div class="folder-row" data-go="${esc(e.path)}">
        <span class="folder-icon">${e.has_tracks ? '♪' : '▸'}</span>
        <span class="grow">${esc(e.name)}</span>
        ${e.has_tracks ? "<span class=\"muted\" style=\"font-size:11px\">" + htmlText("含音频") + "</span>" : ''}
      </div>`).join('') || "<p class=\"empty\">" + htmlText("这里没有子目录") + "</p>";

    bindRows(list, open, onPick, back);
  };

  open(startPath || '');
}

function bindRows(list, open, onPick, back) {
  list.querySelectorAll('[data-go]').forEach((row) => {
    row.addEventListener('click', () => open(row.dataset.go));
  });
}
