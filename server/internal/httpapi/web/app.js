'use strict';

const $ = (sel, root = document) => root.querySelector(sel);
const $$ = (sel, root = document) => Array.from(root.querySelectorAll(sel));

const state = {
  token: localStorage.getItem('croon.token') || '',
  member: null,
  works: [],
  collections: [],
  editMode: false,
  selected: new Set(),
  current: null,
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
  if (state.token) headers.Authorization = 'Bearer ' + state.token;

  let body = opts.body;
  if (body && !(body instanceof FormData)) {
    headers['Content-Type'] = 'application/json';
    body = JSON.stringify(body);
  }

  // 相对路径：直连端口时从 / 解析，经 fnOS 网关时靠页面里的 <base> 解析到前缀下。
  const url = path.startsWith('/') ? path.slice(1) : path;
  const res = await fetch(url, { method: opts.method || 'GET', headers, body });

  if (res.status === 401) {
    logout();
    throw new Error('登录已过期');
  }
  if (!res.ok) {
    let msg = `请求失败 (${res.status})`;
    try {
      const data = await res.json();
      if (data && data.error && data.error.message) msg = data.error.message;
    } catch (_) { /* 非 JSON 响应 */ }
    throw new Error(msg);
  }
  if (res.status === 204) return null;

  const type = res.headers.get('content-type') || '';
  return type.includes('json') ? res.json() : res.text();
}

/* ---------- 登录 ---------- */

function showLogin() {
  $('#shell').hidden = true;
  $('#player').hidden = true;
  $('#login-view').hidden = false;
  $('#handle').focus();
}

function logout() {
  state.token = '';
  state.member = null;
  state.current = null;
  state.tracks = [];
  localStorage.removeItem('croon.token');
  stopSaving();
  $('#audio').pause();
  $('#audio').removeAttribute('src');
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
  $('#nav-admin').hidden = !state.member.admin;

  await loadHome();
  loadStats();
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

function showView(name) {
  for (const view of ['home', 'shelf', 'favorites', 'playlists', 'recent', 'detail', 'logs', 'admin']) {
    $('#view-' + view).hidden = view !== name;
  }
  if (name !== 'logs') stopLogFollow();

  $$('#nav button').forEach((b) => b.classList.toggle('active', b.dataset.view === name));
  state.view = name;
}

$$('#nav button').forEach((btn) => {
  btn.addEventListener('click', () => {
    const view = btn.dataset.view;
    if (view === 'home') loadHome();
    if (view === 'shelf') loadShelf();
    if (view === 'favorites') loadFavorites();
    if (view === 'playlists') loadPlaylists();
    if (view === 'recent') loadRecent();
    if (view === 'admin') loadAdmin();
  });
});

/* ---------- 主页 ---------- */

async function loadHome() {
  const [recent, favorites, summary, stats] = await Promise.all([
    api('/recent?limit=8').catch(() => ({ items: [] })),
    api('/favorites?limit=12').catch(() => ({ works: [] })),
    api('/history/summary').catch(() => ({ books: 0, chapters: 0, position_ms: 0 })),
    api('/stats').catch(() => ({ works: 0 })),
  ]);

  const root = $('#view-home');
  const cont = recent.items[0];

  root.innerHTML = `
    ${cont ? continueHTML(cont) : '<p class="empty">还没有收听记录，去「书架」挑一本开始吧。</p>'}

    <div class="stat-row">
      <div class="stat"><strong>${fmtDur(summary.position_ms)}</strong><span>累计收听</span></div>
      <div class="stat"><strong>${summary.books}</strong><span>听过的作品</span></div>
      <div class="stat"><strong>${summary.chapters}</strong><span>已读章节</span></div>
      <div class="stat"><strong>${stats.works || 0}</strong><span>书库作品</span></div>
    </div>

    ${favorites.works.length ? `
      <h2 class="section-title">收藏</h2>
      <div class="grid">${favorites.works.map((w) => cardHTML(w)).join('')}</div>` : ''}

    ${recent.items.length ? `
      <h2 class="section-title">收听记录</h2>
      <div class="list">${recent.items.map(recentRowHTML).join('')}</div>` : ''}
  `;

  bindCards(root);
  bindListRows(root);

  const resume = $('#resume-btn', root);
  if (resume && cont) {
    resume.addEventListener('click', () => resumeItem(cont));
  }

  showView('home');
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
        <span class="muted" style="font-size:12px">继续播放</span>
        <div class="continue-title">${esc(w.title)}</div>
        <div class="muted">${esc(w.author || '未知作者')} · ${w.track_count} 章</div>
        <div class="progress-track" style="max-width:320px;margin-top:10px">
          <div class="progress-fill" style="width:${pct}%"></div>
        </div>
        <button class="primary" id="resume-btn" style="margin-top:14px">继续收听</button>
      </div>
    </div>`;
}

function recentRowHTML(item) {
  const w = item.work;
  const pos = item.position || {};
  const pct = w.total_ms > 0
    ? Math.min(100, Math.round((pos.offset_ms / w.total_ms) * 100))
    : 0;

  return `
    <div class="list-row" data-id="${w.id}">
      <span class="grow">
        <strong>${esc(w.title)}</strong>
        <span class="muted"> ${esc(w.author || '')}</span>
        <div class="progress-track" style="max-width:280px;margin-top:6px">
          <div class="progress-fill" style="width:${pct}%"></div>
        </div>
      </span>
      <span class="muted">${fmtDur(pos.offset_ms)}</span>
    </div>`;
}

function bindListRows(root) {
  $$('.list-row', root).forEach((row) => {
    row.addEventListener('click', () => openWork(Number(row.dataset.id)));
  });
}

async function resumeItem(item) {
  await openWork(item.work.id);

  const pos = item.position || {};
  const next = pickResume(pos.track_id, pos.offset_ms || 0);
  startPlayback(next.index, next.offset);
}

// pickResume 决定「继续收听」从哪一章开始。
// 上次听的那章没读完就原地续上；已经标记已读的话，跳到后面的第一个未读章节，
// 后面都读完了就往前找，整本都读完则从头开始。
function pickResume(savedTrackID, savedOffset) {
  if (!state.tracks.length) return { index: 0, offset: 0 };

  const idx = state.tracks.findIndex((t) => t.id === savedTrackID);
  if (idx < 0) return { index: 0, offset: 0 };

  if (!state.readMarks.has(state.tracks[idx].id)) {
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

function coverHTML(work, className = 'cover') {
  if (work.cover_path) {
    return `<div class="${className}"><img src="works/${work.id}/cover?token=${encodeURIComponent(state.token)}" alt=""></div>`;
  }
  const initial = esc((work.title || '?').slice(0, 1));
  return `<div class="${className}">${initial}</div>`;
}

function cardHTML(work, progress, selectable = false) {
  const pct = progress && work.total_ms > 0
    ? Math.min(100, Math.round((progress.offset_ms / work.total_ms) * 100))
    : 0;

  return `
    <article class="card${selectable ? ' selectable' : ''}" data-id="${work.id}">
      ${selectable ? `<input type="checkbox" class="pick" data-pick="${work.id}">` : ''}
      ${coverHTML(work)}
      <div class="card-body">
        <div class="card-title" title="${esc(work.title)}">${esc(work.title)}</div>
        <div class="card-meta">${esc(work.author || '未知作者')} · ${work.track_count} 章</div>
        ${pct > 0 ? `<div class="progress-track"><div class="progress-fill" style="width:${pct}%"></div></div>` : ''}
      </div>
    </article>`;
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

async function loadShelf() {
  const [data, colData] = await Promise.all([
    api('/works?limit=500'),
    api('/collections').catch(() => ({ collections: [] })),
  ]);

  state.works = data.works;
  state.collections = colData.collections;
  state.editMode = false;
  state.selected = new Set();

  renderShelf();
  showView('shelf');
}

// groupShelf 把作品按系列分开：属于系列的归到系列卡片，其余单列。
function groupShelf() {
  const bySeries = new Map();
  for (const c of state.collections) {
    bySeries.set(c.id, { collection: c, works: [] });
  }

  const loose = [];
  for (const w of state.works) {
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
    ? `<img src="works/${first.id}/cover?token=${encodeURIComponent(state.token)}" alt="">`
    : esc((group.collection.title || '?').slice(0, 1));

  return `
    <article class="card series-card" data-series="${group.collection.id}">
      <div class="cover series-cover">
        ${cover}
        <span class="series-chip" title="系列 · ${count} 部">▤ ${count}</span>
      </div>
      <div class="card-body">
        <div class="card-title" title="${esc(group.collection.title)}">${esc(group.collection.title)}</div>
        <div class="card-meta">${count} 部 · 系列</div>
      </div>
    </article>`;
}

function shelfBarHTML() {
  if (!state.member.admin) return '';

  if (!state.editMode) {
    return `<div class="shelf-bar"><button id="toggle-edit" class="ghost">编辑</button></div>`;
  }

  return `<div class="shelf-bar">
    <button id="toggle-edit" class="ghost">完成</button>
    <span class="muted" id="sel-count">已选 0 部</span>
    <input id="series-name" placeholder="系列名称" style="width:150px">
    <button id="assign-series" class="primary">归入系列</button>
    <button id="remove-series">移出系列</button>
    <button id="auto-group" class="ghost">自动归组</button>
  </div>`;
}

function renderShelf() {
  const root = $('#view-shelf');
  const { series, loose } = groupShelf();

  // 系列和单本混在一个网格里，系列卡片右上角带一个小标记。
  const cards = [
    ...series.map((g) => seriesCardHTML(g)),
    ...loose.map((w) => cardHTML(w, null, state.editMode)),
  ];

  root.innerHTML = `
    ${shelfBarHTML()}
    ${cards.length
      ? `<div class="grid">${cards.join('')}</div>`
      : '<p class="empty">书库是空的。到「管理」里添加媒体源并扫描。</p>'}
  `;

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
        toast(`已归入 ${r.works} 部作品，新建 ${r.collections} 个系列`);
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
  if (label) label.textContent = `已选 ${state.selected.size} 部`;
}

async function assignToSeries() {
  const name = $('#series-name').value.trim();
  const ids = [...state.selected];

  if (!name) return toast('先填系列名称');
  if (!ids.length) return toast('先勾选作品');

  try {
    let collectionID = (state.collections.find((c) => c.title === name) || {}).id;
    if (!collectionID) {
      const created = await api('/collections', { method: 'POST', body: { title: name } });
      collectionID = created.id;
    }

    for (const id of ids) {
      await api('/works/' + id, { method: 'PATCH', body: { collection_id: collectionID } });
    }

    toast(`已把 ${ids.length} 部归入「${name}」`);
    await loadShelf();
  } catch (ex) {
    toast(ex.message);
  }
}

async function removeFromSeries() {
  const ids = [...state.selected];
  if (!ids.length) return toast('先勾选作品');

  try {
    for (const id of ids) {
      await api('/works/' + id, { method: 'PATCH', body: { clear_collection: true } });
    }
    toast(`已把 ${ids.length} 部移出系列`);
    await loadShelf();
  } catch (ex) {
    toast(ex.message);
  }
}

async function openSeries(id) {
  const collection = state.collections.find((c) => c.id === id);
  const data = await api(`/collections/${id}/works?limit=200`);

  const root = $('#view-shelf');
  root.innerHTML = `
    <div class="row" style="border:0;padding:0 0 14px">
      <button id="back-shelf" class="ghost">← 书架</button>
      <strong style="font-size:16px">${esc(collection ? collection.title : '')}</strong>
      <span class="muted">${data.total} 部</span>
    </div>
    ${data.works.length
      ? `<div class="grid">${data.works.map((w) => cardHTML(w)).join('')}</div>`
      : '<p class="empty">这个系列下还没有作品</p>'}`;

  $('#back-shelf').addEventListener('click', loadShelf);
  bindCards(root);
  showView('shelf');
}

async function loadFavorites() {
  const data = await api('/favorites?limit=120');
  const root = $('#view-favorites');
  root.innerHTML = data.works.length
    ? `<div class="grid">${data.works.map((w) => cardHTML(w)).join('')}</div>`
    : `<p class="empty">还没有收藏。</p>`;

  bindCards(root);
  showView('favorites');
}

async function loadRecent() {
  const [data, summary] = await Promise.all([
    api('/recent?limit=100'),
    api('/history/summary').catch(() => ({ books: 0, chapters: 0, position_ms: 0 })),
  ]);

  const root = $('#view-recent');
  root.innerHTML = `
    <div class="stat-row">
      <div class="stat"><strong>${fmtDur(summary.position_ms)}</strong><span>累计收听</span></div>
      <div class="stat"><strong>${summary.books}</strong><span>听过的作品</span></div>
      <div class="stat"><strong>${summary.chapters}</strong><span>已读章节</span></div>
    </div>
    ${data.items.length
      ? `<div class="list">${data.items.map(recentRowHTML).join('')}</div>`
      : '<p class="empty">还没有收听记录。</p>'}
  `;

  bindListRows(root);
  showView('recent');
}

async function loadPlaylists() {
  const root = $('#view-playlists');
  const data = await api('/playlists');

  const rows = data.playlists.map((pl) => `
    <div class="row">
      <span class="grow"><strong>${esc(pl.title)}</strong>
        <span class="muted"> ${pl.item_count} 部</span></span>
      <button data-open="${pl.id}">打开</button>
      <button data-drop="${pl.id}" class="ghost">删除</button>
    </div>`).join('');

  root.innerHTML = `
    <div class="panel">
      <h2>我的书单</h2>
      ${rows || '<p class="empty">还没有书单，先建一个</p>'}
      <div class="row" style="margin-top:12px">
        <input id="new-playlist" placeholder="书单名称" class="grow">
        <button id="add-playlist" class="primary">新建</button>
      </div>
    </div>
    <div id="playlist-content"></div>
  `;

  $('#add-playlist').addEventListener('click', async () => {
    const title = $('#new-playlist').value.trim();
    if (!title) return;
    try {
      await api('/playlists', { method: 'POST', body: { title } });
      toast('书单已创建');
      await loadPlaylists();
    } catch (ex) { toast(ex.message); }
  });

  $$('[data-drop]', root).forEach((btn) => {
    btn.addEventListener('click', async () => {
      if (!confirm('删除这个书单？')) return;
      try {
        await api('/playlists/' + btn.dataset.drop, { method: 'DELETE' });
        await loadPlaylists();
      } catch (ex) { toast(ex.message); }
    });
  });

  $$('[data-open]', root).forEach((btn) => {
    btn.addEventListener('click', () => openPlaylist(Number(btn.dataset.open)));
  });

  showView('playlists');
}

async function openPlaylist(id) {
  try {
    const data = await api('/playlists/' + id);
    const box = $('#playlist-content');
    box.innerHTML = data.works.length
      ? `<div class="grid">${data.works.map((w) => cardHTML(w)).join('')}</div>`
      : `<p class="empty">这个书单还是空的。</p>`;
    bindCards(box);
  } catch (ex) {
    toast(ex.message);
  }
}

/* ---------- 详情 ---------- */

async function openWork(id) {
  try {
    const detail = await api('/works/' + id);
    state.current = detail.work;
    state.position = detail.position;

    const trackData = await api(`/works/${id}/tracks`);
    state.tracks = trackData.tracks;

    const readData = await api(`/works/${id}/read-marks`).catch(() => ({ track_ids: [] }));
    state.readMarks = new Set(readData.track_ids || []);
    state.chapterEdit = false;

    // 管理员在详情页可以直接改系列，这里把可选系列一起拿下来。
    let collections = [];
    if (state.member.admin) {
      try {
        collections = (await api('/collections')).collections;
      } catch (_) { /* 拿不到就先不给选，不影响播放 */ }
    }
    state.detailCollections = collections;

    renderDetail(detail, collections);
    showView('detail');
  } catch (ex) {
    toast(ex.message);
  }
}

// orderedTracks 在编辑态返回草稿顺序，否则就是服务端给的顺序。
function orderedTracks() {
  if (!state.chapterEdit || !state.chapterDraft) return state.tracks;

  const byID = new Map(state.tracks.map((t) => [t.id, t]));
  return state.chapterDraft.order.map((id) => byID.get(id)).filter(Boolean);
}

function renderDetail(detail, collections = []) {
  const w = detail.work;
  const labels = (detail.labels || []).map((l) => `<span class="muted">#${esc(l)}</span>`).join(' ');

  const tracksHTML = orderedTracks().map((t, i) => {
    const read = state.readMarks.has(t.id);
    if (state.chapterEdit) {
      const title = state.chapterDraft.titles.get(t.id) ?? t.title;
      return `
      <div class="track editing${read ? ' read' : ''}" data-i="${i}" data-track="${t.id}">
        <input type="checkbox" class="pick-ch" data-ch="${t.id}"${read ? ' checked' : ''}>
        <span class="track-idx">${i + 1}</span>
        <input class="ch-title" data-title="${t.id}" value="${esc(title)}">
        <span class="track-dur">${fmtDur(t.duration_ms)}</span>
        <span class="ch-move">
          <button class="ghost" data-move="${t.id}" data-dir="-1" title="上移"${i === 0 ? ' disabled' : ''}>↑</button>
          <button class="ghost" data-move="${t.id}" data-dir="1" title="下移"${i === state.tracks.length - 1 ? ' disabled' : ''}>↓</button>
        </span>
      </div>`;
    }
    return `
      <div class="track${read ? ' read' : ''}" data-i="${i}" data-track="${t.id}">
        <span class="track-idx">${t.ordinal}</span>
        <span class="track-title">${esc(t.title)}${read ? '<span class="read-tag">已读</span>' : ''}</span>
        <span class="track-dur">${fmtDur(t.duration_ms)}</span>
        <button class="ghost" data-play="${i}">播放</button>
      </div>`;
  }).join('');

  const chapterBar = `
    <div class="chapter-bar">
      <button id="toggle-chapter-edit" class="ghost">${state.chapterEdit ? '完成' : '编辑'}</button>
      ${state.chapterEdit ? `
        <span class="muted" id="ch-count">已选 0 章</span>
        <button id="mark-read">标记已读</button>
        <button id="mark-unread">取消已读</button>
        <button id="select-all-chapters" class="ghost">全选</button>
      ` : `<span class="muted">${state.readMarks.size} / ${state.tracks.length} 章已读</span>`}
    </div>`;

  const root = $('#view-detail');
  root.innerHTML = `
    <div class="detail-head">
      ${coverHTML(w)}
      <div>
        <h1 class="detail-title">${esc(w.title)}</h1>
        <p class="muted">${esc(w.author || '未知作者')}${w.narrator ? ' · 演播 ' + esc(w.narrator) : ''}</p>
        <p class="muted">${w.track_count} 章 · ${fmtDur(w.total_ms)}</p>
        ${labels ? `<p>${labels}</p>` : ''}
        ${w.summary ? `<p>${esc(w.summary)}</p>` : ''}
        <div class="detail-actions">
          <button class="primary" id="play-from-start">从头播放</button>
          ${state.position && state.position.track_id ? `<button id="play-resume">继续收听</button>` : ''}
          <button id="toggle-fav">${detail.favorite ? '取消收藏' : '收藏'}</button>
          ${state.member.admin ? `<button id="delete-work" class="ghost danger">从库中移除</button>` : ''}
          ${state.member.admin ? `
            <span class="muted" style="align-self:center">系列</span>
            <select id="series-select" style="min-width:150px">
              <option value="">（无）</option>
              ${collections.map((c) => `<option value="${c.id}"${c.id === w.collection_id ? ' selected' : ''}>${esc(c.title)}</option>`).join('')}
              <option value="__new">＋ 新建系列…</option>
            </select>
            <button id="save-series">保存</button>` : ''}
        </div>
      </div>
    </div>
    <div class="panel" style="padding:0;overflow:hidden">
      ${chapterBar}
      ${tracksHTML || '<p class="empty">这部作品还没有音轨</p>'}
    </div>
  `;

  $('#play-from-start').addEventListener('click', () => startPlayback(0, 0));

  const resumeBtn = $('#play-resume');
  if (resumeBtn) {
    resumeBtn.addEventListener('click', () => {
      const pos = state.position || {};
      const next = pickResume(pos.track_id, pos.offset_ms || 0);
      startPlayback(next.index, next.offset);
    });
  }

  $('#toggle-fav').addEventListener('click', async () => {
    try {
      if (detail.favorite) {
        await api('/favorites/' + w.id, { method: 'DELETE' });
        detail.favorite = false;
        toast('已取消收藏');
      } else {
        await api('/favorites/' + w.id, { method: 'PUT' });
        detail.favorite = true;
        toast('已收藏');
      }
      renderDetail(detail);
    } catch (ex) {
      toast(ex.message);
    }
  });

  const deleteWork = $('#delete-work');
  if (deleteWork) {
    deleteWork.addEventListener('click', async () => {
      const ok = confirm(
        '从库中移除《' + w.title + '》？\n\n'
        + '磁盘上的音频文件不会被删除，只是不再显示，重新扫描也不会再出现。',
      );
      if (!ok) return;

      try {
        await api('/works/' + w.id, { method: 'DELETE' });
        toast('已从库中移除');
        await loadShelf();
        showView('shelf');
      } catch (ex) { toast(ex.message); }
    });
  }

  const saveSeries = $('#save-series');
  if (saveSeries) {    saveSeries.addEventListener('click', async () => {
      const value = $('#series-select').value;
      try {
        let collectionID = null;

        if (value === '__new') {
          const title = prompt('新系列名称');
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

        toast('系列已更新');
        await openWork(w.id);
      } catch (ex) {
        toast(ex.message);
      }
    });
  }

  $$('.track', root).forEach((row) => {
    row.addEventListener('click', (e) => {
      if (!state.chapterEdit) {
        startPlayback(Number(row.dataset.i), 0);
        e.stopPropagation();
        return;
      }

      const box = row.querySelector('.pick-ch');

      // 点勾选框、输入框或按钮时浏览器已经处理过了，这里直接放行，
      // 否则会把用户刚点的勾又翻回去、或者抢走输入框焦点。
      if (e.target === box || e.target.closest('button, input')) {
        e.stopPropagation();
        return;
      }

      if (box) {
        box.checked = !box.checked;
        syncChapterCount();
      }
      e.stopPropagation();
    });
  });

  bindChapterBar(root, detail);
}

function syncChapterCount() {
  const picked = $$('.pick-ch').filter((b) => b.checked).length;
  const label = $('#ch-count');
  if (label) label.textContent = `已选 ${picked} 章`;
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
        titles: new Map(state.tracks.map((t) => [t.id, t.title])),
      };
      renderDetail(detail, state.detailCollections || []);
    });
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
    if (renamed.length || reordered) toast('章节已更新');
  } catch (ex) {
    toast(ex.message);
  }

  await openWork(detail.work.id);
}

async function setChaptersRead(detail, read) {
  const ids = $$('.pick-ch').filter((b) => b.checked).map((b) => Number(b.dataset.ch));
  if (!ids.length) return toast('先勾选章节');

  try {
    await Promise.all(ids.map((id) => api(
      `/works/${detail.work.id}/read-marks/${id}`,
      { method: read ? 'PUT' : 'DELETE' },
    )));

    ids.forEach((id) => (read ? state.readMarks.add(id) : state.readMarks.delete(id)));
    toast(read ? `已标记 ${ids.length} 章为已读` : `已取消 ${ids.length} 章的已读`);
    renderDetail(detail, state.detailCollections || []);
  } catch (ex) {
    toast(ex.message);
  }
}

/* ---------- 播放 ---------- */

const audio = $('#audio');

function startPlayback(index, offsetMs) {
  if (!state.tracks[index]) return;

  state.index = index;
  const track = state.tracks[index];
  const resumeAt = Math.max(0, (offsetMs || 0) / 1000);

  loadTrackSource(track, resumeAt, false);

  $('#player').hidden = false;
  $('#p-title').textContent = state.current ? state.current.title : '';
  $('#p-chapter').textContent = `第 ${track.ordinal} 章 · ${track.title}`;
  $('#p-dur').textContent = fmtDur(track.duration_ms);

  highlightTrack(index);
  startSaving();
}

// loadTrackSource 先走原文件直出；浏览器解不了就自动切到服务端转码。
function loadTrackSource(track, resumeAt, transcoded) {
  const token = encodeURIComponent(state.token);
  const url = transcoded
    ? `tracks/${track.id}/transcode?token=${token}`
    : `tracks/${track.id}/audio?token=${token}`;

  audio.onerror = null;
  if (!transcoded) {
    audio.onerror = () => {
      audio.onerror = null;
      toast('当前格式浏览器放不了，正在服务端转码，稍等一下…');
      loadTrackSource(track, resumeAt, true);
    };
  }

  audio.src = url;

  if (resumeAt > 0) {
    const seek = () => {
      audio.removeEventListener('loadedmetadata', seek);
      try { audio.currentTime = resumeAt; } catch (_) { /* 元数据没好就先算了 */ }
    };
    audio.addEventListener('loadedmetadata', seek);
  }

  audio.play().catch(() => { /* 被自动播放策略拦了，等用户点播放 */ });
}

function highlightTrack(index) {
  $$('.track').forEach((row, i) => row.classList.toggle('playing', i === index));
}

function startSaving() {
  stopSaving();
  state.saveTimer = setInterval(savePosition, 5000);
}

function stopSaving() {
  if (state.saveTimer) {
    clearInterval(state.saveTimer);
    state.saveTimer = null;
  }
}

async function savePosition(finished = false) {
  if (!state.current) return;
  const track = state.tracks[state.index];
  if (!track) return;

  const offset = Math.max(0, Math.floor(audio.currentTime * 1000));

  try {
    const res = await fetch(`works/${state.current.id}/position`, {
      method: 'PUT',
      headers: {
        Authorization: 'Bearer ' + state.token,
        'Content-Type': 'application/json',
      },
      body: JSON.stringify({
        track_id: track.id,
        offset_ms: offset,
        revision: state.position ? state.position.revision : 0,
        finished,
      }),
    });

    if (res.status === 409) {
      const data = await res.json();
      state.position = data.current;
      toast('另一台设备更新了进度，已同步');
      return;
    }
    if (res.ok) state.position = await res.json();
  } catch (_) {
    /* 网络抖动时静默失败，下次心跳会重试 */
  }
}

$('#p-toggle').addEventListener('click', () => {
  if (audio.paused) audio.play();
  else audio.pause();
});

$('#p-prev').addEventListener('click', () => {
  if (state.index > 0) startPlayback(state.index - 1, 0);
});

$('#p-next').addEventListener('click', () => {
  if (state.index < state.tracks.length - 1) startPlayback(state.index + 1, 0);
});

audio.addEventListener('play', () => { $('#p-toggle').textContent = '⏸'; });
audio.addEventListener('pause', () => {
  $('#p-toggle').textContent = '▶';
  savePosition();
});

audio.addEventListener('timeupdate', () => {
  if (state.seeking) return;
  const dur = audio.duration || 0;
  if (!dur) return;
  $('#p-cur').textContent = fmtDur(audio.currentTime * 1000);
  $('#p-dur').textContent = fmtDur(dur * 1000);
  setSeekValue(Math.round((audio.currentTime / dur) * 1000));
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

audio.addEventListener('ended', () => {
  savePosition(true);
  if (state.index < state.tracks.length - 1) startPlayback(state.index + 1, 0);
});

$('#p-rate').addEventListener('change', () => {
  audio.playbackRate = Number($('#p-rate').value);
});

window.addEventListener('beforeunload', () => {
  if (state.current) navigator.sendBeacon
    ? savePosition()
    : null;
});

/* ---------- 搜索 ---------- */

let searchTimer = null;
$('#search').addEventListener('input', () => {
  clearTimeout(searchTimer);
  searchTimer = setTimeout(async () => {
    const q = $('#search').value.trim();
    if (!q) return loadShelf();

    const data = await api('/works?limit=120&q=' + encodeURIComponent(q));
    const root = $('#view-shelf');
    root.innerHTML = data.works.length
      ? `<div class="grid">${data.works.map((w) => cardHTML(w)).join('')}</div>`
      : `<p class="empty">没有匹配「${esc(q)}」的作品。</p>`;
    bindCards(root);
    showView('shelf');
  }, 260);
});

/* ---------- 统计 ---------- */

async function loadStats() {
  try {
    const s = await api('/stats');
    $('#stats-line').textContent =
      `${s.works} 部作品 · ${s.tracks} 章 · ${(s.total_bytes / 1048576).toFixed(0)} MB`;
  } catch (_) { /* 非管理员也能读，失败就算了 */ }
}

const sleep = (ms) => new Promise((r) => setTimeout(r, ms));

/* ---------- 管理 ---------- */

function kindLabel(kind) {
  if (kind === 'webdav') return 'WebDAV';
  if (kind === 'strm') return 'STRM';
  return '本地';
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
      updateScanProgress(sourceId, st.processed, st.total, '索引');
    } else if (st.phase === 'probe') {
      stable = 0;
      updateScanProgress(sourceId, st.processed, st.total, '读取时长');
    } else {
      if (++stable >= 3) {
        updateScanProgress(sourceId, 1, 1, '完成');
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

async function loadAdmin() {
  const root = $('#view-admin');
  root.innerHTML = '<p class="empty">加载中…</p>';
  loadRootOptions();

  const [sources, members, stats] = await Promise.all([
    api('/library/sources'),
    state.member.admin ? api('/members') : Promise.resolve({ members: [] }),
    api('/stats'),
  ]);

  const sourceRows = sources.sources.map((s) => `
    <div class="source-item">
      <div class="row">
        <span class="grow"><strong>${esc(s.title)}</strong><br>
          <span class="muted">${esc(s.root_path)}</span></span>
        <span class="muted">${kindLabel(s.kind)} · ${s.layout === 'book' ? '按书' : '按目录'}</span>
        <span class="muted">${s.scanned_at ? '已扫描 ' + esc(s.scanned_at.slice(0, 10)) : '未扫描'}</span>
        <button data-scan="${s.id}">扫描</button>
        <button data-edit-source="${s.id}">编辑</button>
        <button data-del-source="${s.id}" class="ghost">删除</button>
      </div>
      <div class="row scan-line" data-progress="${s.id}" hidden>
        <span class="muted scan-label" style="min-width:130px">准备中…</span>
        <div class="progress-track" style="flex:1;margin:0">
          <div class="progress-fill" style="width:0%"></div>
        </div>
      </div>
    </div>`).join('');

  const sourceName = (id) => {
    const hit = sources.sources.find((s) => s.id === id);
    return hit ? hit.title : `#${id}`;
  };

  const memberRows = members.members.map((m) => {
    const access = (m.allowed_sources || []).length
      ? '可访问：' + m.allowed_sources.map(sourceName).join('、')
      : '全部媒体源';

    return `
      <div class="row">
        <span class="grow">${esc(m.handle)} <span class="muted">${esc(m.display_name || '')}</span></span>
        <span class="muted">${access}</span>
        <span class="muted">${m.admin ? '管理员' : '普通用户'}</span>
        <button data-edit-member="${m.id}">编辑</button>
      </div>`;
  }).join('');

  root.innerHTML = `
    <div class="panel">
      <h2>概况</h2>
      <div class="kv">
        <div><strong>${stats.works}</strong><span>作品</span></div>
        <div><strong>${stats.tracks}</strong><span>音轨</span></div>
        <div><strong>${stats.members}</strong><span>用户</span></div>
        <div><strong>${fmtDur(stats.total_ms)}</strong><span>总时长</span></div>
        <div><strong>${(stats.total_bytes / 1048576).toFixed(0)} MB</strong><span>占用</span></div>
      </div>
    </div>

    <div class="panel">
      <h2>媒体源</h2>
      ${sourceRows || '<p class="empty">还没有媒体源</p>'}
      <div class="row" style="margin-top:12px">
        <input id="new-source-title" placeholder="名称" style="width:120px">
        <select id="new-source-kind">
          <option value="local">本地目录</option>
          <option value="strm">STRM 目录</option>
          <option value="webdav">WebDAV</option>
        </select>
        <select id="new-source-layout">
          <option value="book">按书目录</option>
          <option value="dir">按音频目录</option>
        </select>
        <input id="new-source-target" placeholder="/path/to/audiobooks" class="grow" list="root-options">
      </div>
      <div class="row" id="webdav-extra" hidden>
        <input id="new-source-user" placeholder="用户名（可选）" style="width:150px">
        <input id="new-source-pass" type="password" placeholder="密码（可选）" style="width:150px">
      </div>
      <div class="row">
        <button id="add-source" class="primary">添加</button>
        <span class="muted" id="layout-hint"></span>
      </div>
    </div>

    ${state.member.admin ? `
    <div class="panel">
      <h2>用户</h2>
      ${memberRows || '<p class="empty">没有用户</p>'}
      <div class="row" style="margin-top:12px">
        <input id="new-member-handle" placeholder="账号" style="width:110px">
        <input id="new-member-secret" type="password" placeholder="密码" style="width:130px">
        <input id="new-member-name" placeholder="显示名（可选）" style="width:130px">
        <select id="new-member-role">
          <option value="user">普通用户</option>
          <option value="admin">管理员</option>
        </select>
        <button id="add-member" class="primary">添加用户</button>
      </div>
      <div style="margin-top:10px">
        <span class="muted" style="font-size:12px">可访问的媒体源（不选 = 全部，管理员不受限制）</span>
        <div class="check-list" id="new-member-sources" style="margin-top:8px">
          ${sources.sources.map((s) => `
            <label class="check-item">
              <input type="checkbox" value="${s.id}"><span>${esc(s.title)}</span>
            </label>`).join('') || '<span class="muted">还没有媒体源</span>'}
        </div>
      </div>
    </div>` : ''}

    <div class="panel">
      <h2>运维</h2>
      <div class="row">
        <span class="grow muted">查看最近的运行日志，排查扫描、播放、WebDAV 之类的问题</span>
        <button id="open-logs" class="primary">查看系统日志</button>
      </div>
      <div class="row" style="margin-top:10px">
        <span class="grow muted">备份包含数据库和配置；恢复后服务会自动重启</span>
        <a class="btn-like" href="admin/backup?token=${encodeURIComponent(state.token)}" download>下载备份</a>
        <button id="restore-backup" class="ghost">从备份恢复</button>
        <input id="restore-file" type="file" accept=".gz,.tgz,.tar.gz" hidden>
      </div>
    </div>
  `;

  $$('[data-scan]', root).forEach((btn) => {
    btn.addEventListener('click', async () => {
      const sourceId = Number(btn.dataset.scan);
      btn.disabled = true;
      btn.textContent = '扫描中…';
      updateScanProgress(sourceId, 0, 0, '索引中…');

      // 扫描期间这个按钮兼作「取消」，省得再摆一个按钮。
      const cancel = document.createElement('button');
      cancel.textContent = '取消';
      cancel.className = 'ghost';
      cancel.addEventListener('click', async () => {
        cancel.disabled = true;
        try {
          await api(`/library/sources/${sourceId}/scan`, { method: 'DELETE' });
          toast('已请求取消');
        } catch (ex) { toast(ex.message); }
      });
      btn.after(cancel);

      try {
        const r = await api(`/library/sources/${sourceId}/scan`, { method: 'POST' });
        await pollScan(sourceId);
        toast(`扫描完成：${r.works} 部作品 / ${r.tracks} 章`);
        await loadShelf();
        await loadAdmin();
      } catch (ex) {
        toast(ex.message);
        await pollScan(sourceId);
        btn.disabled = false;
        btn.textContent = '扫描';
        cancel.remove();
      }
    });
  });

  $$('[data-edit-source]', root).forEach((btn) => {
    btn.addEventListener('click', () => {
      const src = sources.sources.find((s) => s.id === Number(btn.dataset.editSource));
      if (src) openSourceEditor(src);
    });
  });

  $$('[data-del-source]', root).forEach((btn) => {
    btn.addEventListener('click', async () => {
      if (!confirm('删除媒体源会连同它下面的作品一起删除，确认？')) return;
      try {
        await api('/library/sources/' + btn.dataset.delSource, { method: 'DELETE' });
        await loadAdmin();
      } catch (ex) { toast(ex.message); }
    });
  });

  const kindSelect = $('#new-source-kind');
  const layoutSelect = $('#new-source-layout');

  function syncSourceForm() {
    const isRemote = kindSelect.value === 'webdav';
    $('#webdav-extra').hidden = !isRemote;
    $('#new-source-target').placeholder = isRemote
      ? 'https://dav.example.com/books'
      : '/path/to/audiobooks';

    $('#layout-hint').textContent = layoutSelect.value === 'book'
      ? '按书目录：源下一级目录算一部书，内部分卷会合并'
      : '按音频目录：每个含音频文件的目录各算一部';
  }

  if (kindSelect) {
    kindSelect.addEventListener('change', syncSourceForm);
    layoutSelect.addEventListener('change', syncSourceForm);
    syncSourceForm();
  }

  const addSource = $('#add-source');
  if (addSource) {
    addSource.addEventListener('click', async () => {
      const kind = $('#new-source-kind').value;
      const target = $('#new-source-target').value.trim();
      const payload = {
        title: $('#new-source-title').value.trim() || '媒体库',
        kind,
        layout: $('#new-source-layout').value,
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
        toast('已添加，点「扫描」开始索引');
        await loadAdmin();
      } catch (ex) { toast(ex.message); }
    });
  }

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
        toast('用户已创建');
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

  const openLogs = $('#open-logs', root);
  if (openLogs) openLogs.addEventListener('click', loadLogs);

  bindRestore(root);

  showView('admin');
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
      '恢复会用备份覆盖当前数据（旧数据会留在数据目录的 .pre-restore-* 里）。\n'
      + '服务将自动重启，需要重新登录。确认继续？',
    );
    if (!ok) { input.value = ''; return; }

    const form = new FormData();
    form.append('file', file);

    btn.disabled = true;
    btn.textContent = '上传中…';

    try {
      const res = await fetch('admin/backup/restore', {
        method: 'POST',
        headers: { Authorization: 'Bearer ' + state.token },
        body: form,
      });
      if (!res.ok) {
        const detail = await res.json().catch(() => null);
        throw new Error((detail && detail.error && detail.error.message) || '恢复失败');
      }
      const data = await res.json();
      toast(data.message || '备份已接收，服务即将重启');
      btn.textContent = '等待重启…';
    } catch (ex) {
      toast(ex.message);
      btn.disabled = false;
      btn.textContent = '从备份恢复';
      input.value = '';
    }
  });
}

/* ---------- 系统日志 ---------- */

function loadLogs() {
  const root = $('#view-logs');

  root.innerHTML = `
    <div class="row" style="border:0;padding:0 0 12px">
      <button id="back-admin" class="ghost">← 管理</button>
      <strong style="font-size:16px">系统日志</strong>
      <select id="log-level">
        <option value="info" selected>info 及以上</option>
        <option value="warn">warn 及以上</option>
        <option value="error">error</option>
        <option value="debug">debug</option>
      </select>
      <button id="load-logs">刷新</button>
      <a class="btn-like" id="download-logs" href="logs/download?limit=1000" download>导出</a>
      <label class="check-item" style="margin-left:auto">
        <input type="checkbox" id="log-follow" checked><span>自动刷新</span>
      </label>
    </div>
    <pre class="log-view log-view-full" id="log-view">加载中…</pre>
  `;

  // 导出走普通链接，但带不上 Authorization 头，所以把 token 拼在查询串里。
  $('#download-logs', root).setAttribute(
    'href',
    '/logs/download?limit=1000&token=' + encodeURIComponent(state.token),
  );

  $('#back-admin', root).addEventListener('click', () => {
    stopLogFollow();
    loadAdmin();
  });

  bindLogs(root);
  showView('logs');
}

function stopLogFollow() {
  if (state.logTimer) {
    clearInterval(state.logTimer);
    state.logTimer = null;
  }
}

function fmtLogEntry(e) {
  const when = (e.time || '').replace('T', ' ').slice(0, 19);
  const extra = Object.entries(e.attrs || {})
    .filter(([k]) => k !== 'time' && k !== 'level' && k !== 'msg')
    .map(([k, v]) => `${k}=${v}`)
    .join(' ');
  const level = (e.level || '').padEnd(5, ' ');
  return `${when}  ${level}  ${e.message}${extra ? '  ' + extra : ''}`;
}

function bindLogs(root) {
  const view = $('#log-view', root);
  const levelSelect = $('#log-level', root);
  const follow = $('#log-follow', root);
  if (!view) return;

  const refresh = async () => {
    try {
      const data = await api(`/logs?limit=200&level=${levelSelect.value}`);
      const lines = (data.entries || []).map(fmtLogEntry);
      const atBottom = view.scrollTop + view.clientHeight >= view.scrollHeight - 24;

      view.textContent = lines.length ? lines.join('\n') : '（暂无日志）';
      if (atBottom) view.scrollTop = view.scrollHeight;
    } catch (ex) {
      view.textContent = ex.message;
    }
  };

  $('#load-logs', root).addEventListener('click', refresh);
  levelSelect.addEventListener('change', refresh);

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

  back.addEventListener('click', (e) => {
    if (e.target === back) back.remove();
  });

  onMount(back);
  return back;
}

function openMemberEditor(member, sources) {
  const list = sources.sources || [];
  const selected = member.allowed_sources || [];

  const sourceItems = list.map((s) => `
    <label class="check-item">
      <input type="checkbox" value="${s.id}"${selected.includes(s.id) ? ' checked' : ''}>
      <span>${esc(s.title)}</span>
    </label>`).join('') || '<span class="muted">还没有媒体源</span>';

  showModal(`
    <h3 style="margin:0 0 18px">编辑用户 ${esc(member.handle)}</h3>

    <div class="form-grid">
      <label>显示名
        <input id="ed-name" value="${esc(member.display_name || '')}">
      </label>
      <label>新密码（留空表示不修改）
        <input id="ed-secret" type="password" placeholder="••••••">
      </label>
      <label>角色
        <select id="ed-role">
          <option value="user"${member.admin ? '' : ' selected'}>普通用户</option>
          <option value="admin"${member.admin ? ' selected' : ''}>管理员</option>
        </select>
      </label>
    </div>

    <p class="muted" style="margin:16px 0 8px;font-size:12px">可访问的媒体源（不勾选 = 全部）</p>
    <div class="check-list">${sourceItems}</div>

    <div class="row" style="border:0;justify-content:flex-end;margin-top:20px">
      <button type="button" data-cancel class="ghost">取消</button>
      <button type="button" data-save class="primary">保存</button>
    </div>
  `, (el) => {
    el.querySelector('[data-cancel]').addEventListener('click', () => el.remove());

    el.querySelector('[data-save]').addEventListener('click', async () => {
      const picked = Array.from(el.querySelectorAll('.check-item input:checked'))
        .map((i) => Number(i.value));

      const body = {
        display_name: el.querySelector('#ed-name').value.trim(),
        admin: el.querySelector('#ed-role').value === 'admin',
        allowed_sources: picked,
      };

      const secret = el.querySelector('#ed-secret').value;
      if (secret) body.secret = secret;

      try {
        await api('/members/' + member.id, { method: 'PATCH', body });
        toast('已保存');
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
    <h3 style="margin:0 0 18px">编辑媒体源</h3>

    <div class="form-grid">
      <label>名称
        <input id="src-title" value="${esc(src.title)}">
      </label>

      <label>${isRemote ? 'WebDAV 地址' : '目录'}
        <span class="input-row">
          <input id="src-path" value="${esc(src.root_path)}" list="root-options">
          ${isRemote ? '' : '<button type="button" id="src-browse" class="ghost">浏览…</button>'}
        </span>
      </label>

      ${isRemote ? `
      <label>用户名
        <input id="src-user" value="${esc(src.username || '')}" placeholder="可选">
      </label>
      <label>密码（留空表示不修改）
        <input id="src-pass" type="password" placeholder="••••••">
      </label>` : ''}

      <label>分组方式
        <select id="src-layout">
          <option value="book"${src.layout === 'book' ? ' selected' : ''}>按书目录（一级目录算一部书）</option>
          <option value="dir"${src.layout === 'dir' ? ' selected' : ''}>按音频目录（每个目录各算一部）</option>
        </select>
      </label>

      <label>状态
        <select id="src-enabled">
          <option value="1"${src.enabled ? ' selected' : ''}>启用</option>
          <option value="0"${src.enabled ? '' : ' selected'}>停用（暂停扫描与播放）</option>
        </select>
      </label>
    </div>

    <div class="row" style="border:0;padding:14px 0 0">
      <button type="button" id="src-test" class="ghost">测试连接</button>
      <span class="muted" id="src-test-result"></span>
    </div>

    <div class="row" style="border:0;justify-content:flex-end;margin-top:16px">
      <button type="button" data-cancel class="ghost">取消</button>
      <button type="button" data-save class="primary">保存</button>
    </div>
  `, () => {});

  loadRootOptions();
  const el = back.querySelector('.modal');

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
    out.textContent = '测试中…';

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
      toast('已保存，重新扫描后生效');
      back.remove();
      await loadAdmin();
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
    head.innerHTML = '<p class="empty">读取中…</p>';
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
        <h3 style="margin:0 0 4px">选择目录</h3>
        <p class="muted" style="font-size:12px">这里是服务端能看到的路径。Docker 部署时请确认目录已挂载进容器。</p>`;
      list.innerHTML = (data.roots || []).map((r) => `
        <div class="folder-row" data-go="${esc(r)}">
          <span class="folder-icon">▸</span><span>${esc(r)}</span>
        </div>`).join('') || '<p class="empty">没有可用的起点</p>';
      bindRows(list, open, onPick, back);
      return;
    }

    head.innerHTML = `
      <div class="row" style="border:0;padding:0 0 8px">
        <button type="button" class="ghost" id="fp-back">${data.parent ? '← 上一级' : '← 起点'}</button>
        <span class="grow muted" style="font-size:12px;word-break:break-all">${esc(data.path)}</span>
      </div>
      ${data.error ? `<p class="error">${esc(data.error)}</p>` : ''}
      <div class="row" style="border:0;padding:0 0 8px">
        <button type="button" class="primary" id="fp-pick">选择这个目录</button>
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
        ${e.has_tracks ? '<span class="muted" style="font-size:11px">含音频</span>' : ''}
      </div>`).join('') || '<p class="empty">这里没有子目录</p>';

    bindRows(list, open, onPick, back);
  };

  open(startPath || '');
}

function bindRows(list, open, onPick, back) {
  list.querySelectorAll('[data-go]').forEach((row) => {
    row.addEventListener('click', () => open(row.dataset.go));
  });
}
