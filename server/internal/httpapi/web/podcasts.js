'use strict';

let podcastPlayback;
let podcastPage;
// 当前播客页的订阅和搜索词，顶栏搜索框切换回播客时要能还原。
let podcastFeedID = 0;
let podcastQuery = '';

function closePodcastPlayback() {
  podcastPlayback?.close();
}

function playPodcast(episode, queue = []) {
  closePodcastPlayback();
  const player = document.createElement('dialog');
  player.className = 'podcast-player panel';
  player.innerHTML = `<h3>${esc(episode.title)}</h3><span class="media-spinner" role="status" aria-label="${htmlText("加载中…")}"></span><audio controls autoplay></audio><button>${htmlText("关闭")}</button>`;
  const media = $('audio', player);
  const loading = $('.media-spinner', player);
  media.onwaiting = () => { loading.hidden = false; };
  media.oncanplay = () => { loading.hidden = true; };
  media.onplaying = () => { loading.hidden = true; };
  const endpoint = `/podcast-episodes/${episode.id}`;
  media.src = `${endpoint.slice(1)}/audio?token=${encodeURIComponent(state.token)}`;
  let last = episode.finished ? 0 : episode.offset_seconds;
  let lastFinished = episode.finished;
  let writes = Promise.resolve();
  function save(finished = false) {
    const offset_seconds = Math.floor(media.currentTime);
    if (!state.token || !Number.isFinite(offset_seconds) || media.readyState === 0 || (offset_seconds === last && finished === lastFinished)) return;
    last = offset_seconds;
    lastFinished = finished;
    episode.offset_seconds = offset_seconds;
    episode.finished = finished;
    writes = writes.then(() => api(endpoint, {method: 'PATCH', body: {offset_seconds, finished}})).catch(() => {});
  }
  media.onloadedmetadata = () => { media.currentTime = last < media.duration ? last : 0; };
  media.onplay = () => {
    audio.pause();
    if (navigator.mediaSession) navigator.mediaSession.metadata = null;
  };
  media.ontimeupdate = () => { if (Math.abs(media.currentTime - last) >= 15) save(); };
  media.onseeked = () => save(media.ended);
  media.onpause = () => save(media.ended);
  media.onerror = () => {
    loading.hidden = true;
    toast(tr("播放失败"));
  };
  media.onended = () => {
    save(true);
    const index = queue.findIndex(item => item.id === episode.id);
    const next = index < 0 ? null : queue[index + 1];
    if (next) playPodcast(next, queue);
  };
  $('button', player).onclick = () => player.close();
  player.onclose = () => {
    save(media.ended);
    media.pause();
    media.removeAttribute('src');
    media.load();
    player.remove();
    if (podcastPlayback === player) {
      podcastPlayback = null;
      highlightCurrentSong();
      if (state.playback) renderPlayerDetails(state.playback);
      const route = currentRoute;
      writes.then(() => {
        if (!podcastPlayback && route === currentRoute && route?.view === 'podcasts' && state.token) {
          return loadPodcasts(route.feedID, route.offset);
        }
      }).catch(error => toast(error.message));
    }
  };
  podcastPlayback = player;
  highlightCurrentSong();
  document.body.append(player);
  player.showModal();
}

async function loadPodcasts(feedID = 0, offset = 0, q = '') {
  const render = {};
  podcastPage = render;
  podcastFeedID = feedID;
  podcastQuery = q;
  const limit = 30;
  const queue = feedID === 'queue';
  const endpoint = queue ? '/podcast-queue' : feedID ? `/podcasts/${feedID}/episodes` : '/podcasts/episodes';
  const [{feeds}, {episodes}, continuing] = await Promise.all([
    api('/podcasts'), api(`${endpoint}?offset=${offset}&limit=${limit}`),
    feedID === 0 && offset === 0 ? api('/podcasts/episodes?view=continue&limit=5') : null,
  ]);
  if (podcastPage !== render) return;
  // 服务端没有节目搜索接口，这里按标题在当前这批节目里过滤。
  const needle = q.toLocaleLowerCase();
  const visible = needle
    ? episodes.filter(ep => `${ep.title || ''} ${ep.feed_title || ''}`.toLocaleLowerCase().includes(needle))
    : episodes;
  const root = $('#view-podcasts');
  const feed = feeds.find(item => item.id === feedID);
  root.innerHTML = `${libraryHeading("podcasts")}
    <section class="panel">
      <form id="subscribe-podcast" class="row">
        <input name="url" class="grow" type="url" required maxlength="4096" aria-label="${htmlText("播客 RSS 地址")}" placeholder="${htmlText("播客 RSS 地址")}">
        <button class="primary">${htmlText("订阅")}</button>
      </form>
      <div class="detail-actions podcast-subscriptions">
        <button data-feed="0" aria-pressed="${feedID === 0}">${htmlText("最新节目")}</button>
        <button data-feed="queue" aria-pressed="${queue}">${htmlText("播放队列")}</button>
        ${feeds.map(item => `<button data-feed="${item.id}" aria-pressed="${item.id === feedID}">${esc(item.title)}</button>`).join('')}
      </div>
    </section>
    ${feed ? `<section class="panel"><h2>${esc(feed.title)}</h2>
      <form id="podcast-settings" class="row">
        <label>${htmlText("间隔（分钟，0 为停用）")} <input name="interval" type="number" min="0" max="525600" required value="${feed.interval_minutes}"></label>
        <label>${htmlText("保留下载数")} <input name="keep" type="number" min="1" max="100" required value="${feed.keep_count}"></label>
        <button>${htmlText("保存")}</button>
        <button type="button" data-refresh>${htmlText("刷新")}</button>
        <button type="button" class="ghost" data-unsubscribe>${htmlText("取消订阅")}</button>
      </form>
      ${feed.last_check ? `<p class="muted">${htmlText("上次检查：{0}", esc(new Date(feed.last_check).toLocaleString()))}</p>` : ''}
      ${feed.last_error ? `<p class="muted">${esc(feed.last_error)}</p>` : ''}
      </section>` : ''}
    ${continuing?.episodes.length ? `<section class="panel">
      <h2>${htmlText("继续收听")}</h2>
      ${continuing.episodes.map((ep, index) => `<div class="row podcast-episode">
        <div class="grow"><strong>${esc(ep.title || tr("未命名节目"))}</strong><p class="muted">${esc(ep.feed_title)} · ${fmtDur(ep.offset_seconds * 1000)}</p></div>
        <button data-continue="${index}">${htmlText("播放")}</button>
      </div>`).join('')}
    </section>` : ''}
    <section class="panel">
      <h2>${htmlText(queue ? "播放队列" : feed ? "节目" : "最新节目")}</h2>
      ${visible.length ? visible.map(ep => `<div class="row podcast-episode" data-episode="${ep.id}">
        <div class="grow"><strong>${esc(ep.title || tr("未命名节目"))}</strong>
          <p class="muted">${[!feed && ep.feed_title, ep.published && new Date(ep.published).toLocaleDateString(),
            ep.offset_seconds && !ep.finished && fmtDur(ep.offset_seconds * 1000)].filter(Boolean).map(esc).join(' · ')}</p></div>
        <button data-play>${htmlText("播放")}</button>
        <details class="row-actions"><summary>${htmlText("更多")}</summary>
          <div class="row-action-menu">
            <a class="btn-like" download="${esc(ep.title || tr("未命名节目"))}" href="podcast-episodes/${ep.id}/audio?token=${encodeURIComponent(state.token)}">${htmlText("下载")}</a>
            ${ep.downloaded ? `<button data-delete-download>${htmlText("删除下载")}</button>` : `<button data-download>${htmlText("缓存到服务器")}</button>`}
            <button data-queue>${htmlText(ep.queued_at ? "移出队列" : "加入队列")}</button>
          </div>
        </details>
      </div>`).join('') : `<p class="muted">${htmlText(needle ? "没有匹配的节目" : queue ? "队列为空" : "暂无节目")}</p>`}
      <div class="row">
        ${offset > 0 ? `<button data-offset="${Math.max(0, offset - limit)}">${htmlText("上一页")}</button>` : ''}
        ${!needle && episodes.length === limit ? `<button data-offset="${offset + limit}">${htmlText("下一页")}</button>` : ''}
      </div>
    </section>`;
  async function act(button, callback, nextFeed = feedID, nextOffset = offset) {
    button.disabled = true;
    try {
      await callback();
      if (currentRoute?.view === 'podcasts' && podcastPage === render) await loadPodcasts(nextFeed, nextOffset);
    } catch (error) {
      toast(error.message);
    } finally {
      button.disabled = false;
    }
  }
  const subscribe = $('#subscribe-podcast', root);
  subscribe.onsubmit = event => {
    event.preventDefault();
    const button = $('button', subscribe);
    button.disabled = true;
    api('/podcasts', {method: 'POST', body: {url: subscribe.elements.url.value}})
      .then(result => {
        if (currentRoute?.view === 'podcasts' && podcastPage === render) return loadPodcasts(result.id);
      })
      .catch(error => toast(error.message))
      .finally(() => { button.disabled = false; });
  };
  bindMode(root);
  $$('[data-continue]', root).forEach(button => button.onclick = () =>
    playPodcast(continuing.episodes[Number(button.dataset.continue)]));
  $$('[data-feed]', root).forEach(button => button.onclick = () => loadPodcasts(button.dataset.feed === 'queue' ? 'queue' : Number(button.dataset.feed)).catch(error => toast(error.message)));
  $$('[data-offset]', root).forEach(button => button.onclick = () => loadPodcasts(feedID, Number(button.dataset.offset)).catch(error => toast(error.message)));
  if (feed) {
    const settings = $('#podcast-settings', root);
    settings.onsubmit = event => {
      event.preventDefault();
      act(event.submitter || $('button', settings), () => api(`/podcasts/${feedID}/settings`, {
        method: 'PUT', body: {interval_minutes: settings.elements.interval.valueAsNumber, keep_count: settings.elements.keep.valueAsNumber},
      }));
    };
    $('[data-refresh]', root).onclick = event => act(event.currentTarget, () => api(`/podcasts/${feedID}/refresh`, {method: 'POST'}), feedID, 0);
    $('[data-unsubscribe]', root).onclick = event => {
      if (confirm(tr("取消订阅并删除已下载节目？"))) act(event.currentTarget, () => api(`/podcasts/${feedID}`, {method: 'DELETE'}), 0, 0);
    };
  }
  $$('[data-episode]', root).forEach((row, index) => {
    const ep = visible[index];
    const url = `/podcast-episodes/${ep.id}`;
    $('[data-play]', row)?.addEventListener('click', () => playPodcast(ep, queue ? episodes : []));
    $('[data-download]', row)?.addEventListener('click', e => act(e.currentTarget, () => api(url + '/download', {method: 'POST'})));
    $('[data-delete-download]', row)?.addEventListener('click', e => act(e.currentTarget, () => api(url + '/download', {method: 'DELETE'})));
    $('[data-queue]', row).onclick = e => act(e.currentTarget, () => api(url, {method: 'PATCH', body: {queued: !ep.queued_at}}));
  });
  showView('podcasts', {feedID, offset});
}
