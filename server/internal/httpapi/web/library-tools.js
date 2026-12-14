'use strict';

function showSchedule(title, endpoint, retention) {
  return api(endpoint).then(job => {
    const units = [[10080, "周"], [1440, "天"], [60, "小时"], [1, "分钟"]];
    const minutes = job.interval_minutes || 360;
    const unit = units.find(([n]) => minutes % n === 0)[0];
    showModal(`<h3>${htmlText(title)}</h3>
      <form class="form-grid">
        ${retention ? `<label>${htmlText("间隔（分钟，0 为停用）")}<input name="interval" type="number" min="0" max="525600" required value="${job.interval_minutes}"></label>` : `
        <label class="scrape-option"><input type="checkbox" name="enabled" ${job.interval_minutes ? 'checked' : ''}>${htmlText("启用定时增量扫描")}</label>
        <label>${htmlText("每隔")}<span class="scrape-inline">
          <input name="interval" type="number" min="1" required value="${minutes / unit}">
          <select name="unit">${units.map(([n,label]) => `<option value="${n}" ${n === unit ? 'selected' : ''}>${htmlText(label)}</option>`).join('')}</select>
        </span></label>
        <label class="scrape-option"><input name="auto" type="checkbox" ${job.auto_scrape ? 'checked' : ''}>${htmlText("扫描后自动增量刮削")}</label>
        <small class="muted">${htmlText("只刮削新增或替换的音频。同类刮削正在运行时，定时任务会顺延。")}</small>`}
        ${retention ? `<label>${htmlText("保留份数")}<input name="keep" type="number" min="1" max="100" required value="${job.keep_count}"></label>` : ''}
        <div class="scrape-footer"><button type="button" data-close>${htmlText("关闭")}</button><button class="primary">${htmlText("保存")}</button></div>
      </form>
      <p class="muted">${htmlText("上次成功：{0}", esc(job.last_success ? new Date(job.last_success).toLocaleString() : '—'))}</p>
      ${job.last_error ? `<p class="muted">${esc(job.last_error)}</p>` : ''}
      ${(job.files || []).map(name => `<p><a href="admin/backup/files/${encodeURIComponent(name)}?token=${encodeURIComponent(state.token)}" download>${esc(name)}</a></p>`).join('')}`,
    back => {
      $('[data-close]', back).onclick = () => back.remove();
      const form = $('form', back);
      const fields = form.elements;
      if (!retention) {
        const refresh = () => {
          fields.interval.disabled = fields.unit.disabled = fields.auto.disabled = !fields.enabled.checked;
          fields.interval.max = Math.floor(525600 / Number(fields.unit.value));
        };
        fields.enabled.onchange = fields.unit.onchange = refresh;
        refresh();
      }
      form.onsubmit = async event => {
        event.preventDefault();
        const button = $('button.primary', form);
        button.disabled = true;
        try {
          await api(endpoint, {method: 'PUT', body: {
            interval_minutes: retention ? fields.interval.valueAsNumber :
              fields.enabled.checked ? fields.interval.valueAsNumber * Number(fields.unit.value) : 0,
            ...(!retention && {auto_scrape: fields.enabled.checked && fields.auto.checked}),
            keep_count: retention ? form.elements.keep.valueAsNumber : 7,
          }});
          back.remove();
        } catch (error) {
          toast(error.message);
          button.disabled = false;
        }
      };
    });
  });
}

function renderEbookLinks(workID) {
  const root = $('#ebook-links');
  if (!root) return;
  api(`/works/${workID}/ebooks`).then(data => {
    if (!root.isConnected) return;
    for (const book of data.ebooks || []) {
      const button = document.createElement('button');
      button.textContent = tr("阅读 {0}", book.name);
      button.onclick = () => openEbook(workID, book);
      root.append(button);
    }
  }).catch(() => {});
}

function openEbook(workID, book) {
  const base = `/works/${workID}/ebooks/${encodeURIComponent(book.name)}`;
  const pdf = book.format === 'pdf';
  showModal(`<h3>${esc(book.name)}</h3>
    <form class="row">
      ${pdf ? `<label>${htmlText("页码")} <input name="page" type="number" min="1" max="100000" value="${book.page}" required></label>
        <button class="primary">${htmlText("跳转并保存")}</button>` : `<button type="button" data-page="-1">${htmlText("上一章")}</button>
        <span data-page-label></span><button type="button" data-page="1">${htmlText("下一章")}</button>`}
      <button type="button" data-close>${htmlText("关闭")}</button>
    </form>
    <p data-reader-error class="muted" role="status"></p>
    ${pdf ? `<iframe class="ebook-pdf" title="${esc(book.name)}" referrerpolicy="no-referrer"></iframe>` : '<article class="ebook-text"></article>'}`,
  back => {
    $('.modal', back).classList.add('ebook-modal');
    const form = $('form', back);
    const content = pdf ? $('iframe', back) : $('article', back);
    const errorText = $('[data-reader-error]', back);
    const controls = $$('button[data-page], button.primary', form);
    let page = Math.max(1, book.page || 1);
    async function render(next, save = true) {
      controls.forEach(button => button.disabled = true);
      errorText.textContent = '';
      try {
        if (pdf) {
          page = next;
          content.src = `${base.slice(1)}/pdf?token=${encodeURIComponent(state.token)}#page=${page}`;
        } else {
          const data = await api(`${base}/chapter?page=${next}`);
          page = data.page;
          content.textContent = data.text;
          content.scrollTop = 0;
          $('[data-page-label]', form).textContent = `${page} / ${data.total}`;
          controls[0].dataset.disabled = String(page === 1);
          controls[1].dataset.disabled = String(page === data.total);
        }
        if (save && back.isConnected) {
          await api(`${base}/progress`, {method: 'PUT', body: {page}});
          book.page = page;
        }
      } catch (error) {
        errorText.textContent = error.message;
      } finally {
        controls.forEach(button => button.disabled = button.dataset.disabled === 'true');
      }
    }
    $('[data-close]', back).onclick = () => back.remove();
    form.onsubmit = event => {
      event.preventDefault();
      if (pdf) void render(form.elements.page.valueAsNumber);
    };
    if (!pdf) controls.forEach(button => button.onclick = () => render(page + Number(button.dataset.page)));
    void render(page, false);
  });
}

function loadEmbeddedChapters(playback, track) {
  if (playback.embedded?.id === track.id || playback.tracks.length !== 1) return;
  const entry = {id: track.id, chapters: []};
  playback.embedded = entry;
  api(`/tracks/${track.id}/chapters`).then(data => {
    if (state.playback !== playback || playback.embedded !== entry) return;
    entry.chapters = data.chapters || [];
    if (entry.chapters.length && nowPlaying.open && nowTab === 'chapters') renderNowPlaying();
  }).catch(() => {});
}

function bindEmbeddedChapterRows(content, chapters) {
  const current = Math.max(0, chapters.findLastIndex(chapter => chapter.start_ms <= audio.currentTime * 1000));
  content.innerHTML = chapters.map((chapter, index) => `<button class="now-row" data-chapter-offset="${chapter.start_ms}"${index === current ? ' aria-current="true"' : ''}>
    <span>${index + 1}</span><strong>${esc(chapterText(index + 1))}</strong><small>${fmtDur(chapter.end_ms - chapter.start_ms)}</small></button>`).join('');
  $$('[data-chapter-offset]', content).forEach(button => button.onclick = () => {
    audio.currentTime = Number(button.dataset.chapterOffset) / 1000;
    savePosition();
    syncNowProgress();
  });
  const row = $('[aria-current]', content);
  if (row) content.scrollTop = row.offsetTop - 48;
}
