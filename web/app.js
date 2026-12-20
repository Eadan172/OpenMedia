(function () {
  'use strict';

  var tokenMeta = document.querySelector('meta[name="openmedia-token"]');
  var token = tokenMeta ? tokenMeta.getAttribute('content') : '';

  var state = {
    tasks: [],
    history: [],
    settings: null,
    attested: false
  };

  var statusText = {
    queued: '排队中',
    inspecting: '解析中',
    downloading: '下载中',
    merging: '合并中',
    transcoding: '转码中',
    completed: '已完成',
    failed: '失败',
    cancelled: '已取消',
    duplicate: '重复',
    interrupted: '已中断'
  };

  function $(id) {
    return document.getElementById(id);
  }

  function esc(value) {
    return String(value === undefined || value === null ? '' : value)
      .replace(/&/g, '&amp;')
      .replace(/</g, '&lt;')
      .replace(/>/g, '&gt;')
      .replace(/"/g, '&quot;')
      .replace(/'/g, '&#39;');
  }

  async function api(path, options) {
    var opts = options || {};
    var headers = Object.assign({ 'X-OpenMedia-Token': token }, opts.headers || {});
    if (opts.body && !(typeof FormData !== 'undefined' && opts.body instanceof FormData)) {
      headers['Content-Type'] = 'application/json';
    }
    var response;
    try {
      response = await fetch(path, {
        method: opts.method || 'GET',
        headers: headers,
        body: opts.body
      });
    } catch (err) {
      throw new Error('无法连接本地服务（' + ((err && err.message) || '网络错误') +
        '）。请确认 OpenMedia 仍在运行，并刷新本页面后重试');
    }
    var text = await response.text();
    var data = null;
    if (text) {
      try {
        data = JSON.parse(text);
      } catch (err) {
        data = { error: text };
      }
    }
    if (!response.ok) {
      throw new Error((data && data.error) || ('请求失败：' + response.status));
    }
    return data;
  }

  function formatTime(value) {
    if (!value) {
      return '—';
    }
    var date = new Date(value);
    if (isNaN(date.getTime())) {
      return '—';
    }
    return date.toLocaleString();
  }

  function setState(id, message, isError) {
    var node = $(id);
    if (!node) {
      return;
    }
    node.textContent = message || '';
    node.className = isError ? 'status bad' : 'muted';
  }

  // ---------- 标签页 ----------

  document.querySelectorAll('.tab').forEach(function (tab) {
    tab.addEventListener('click', function () {
      document.querySelectorAll('.tab').forEach(function (item) {
        item.classList.remove('active');
      });
      document.querySelectorAll('.panel').forEach(function (panel) {
        panel.classList.remove('active');
      });
      tab.classList.add('active');
      var panel = $('tab-' + tab.dataset.tab);
      if (panel) {
        panel.classList.add('active');
      }
      if (tab.dataset.tab === 'history') {
        refreshHistory();
      }
      if (tab.dataset.tab === 'tasks') {
        refreshTasks();
      }
    });
  });

  // ---------- 授权声明 ----------

  function renderAttestation() {
    var box = $('attest-box');
    var button = $('attest-btn');
    if (state.attested) {
      setState('attest-state', '已确认授权声明，可以提交下载');
      box.checked = true;
      box.disabled = true;
      button.disabled = true;
    } else {
      setState('attest-state', '未确认时无法提交下载任务');
      box.disabled = false;
      button.disabled = false;
    }
  }

  $('attest-btn').addEventListener('click', async function () {
    if (!$('attest-box').checked) {
      setState('attest-state', '请先勾选确认', true);
      return;
    }
    try {
      await api('/api/attest', {
        method: 'POST',
        body: JSON.stringify({ acknowledged: true })
      });
      state.attested = true;
      renderAttestation();
    } catch (err) {
      setState('attest-state', err.message, true);
    }
  });

  // ---------- 解析预览 ----------

  $('preview-btn').addEventListener('click', async function () {
    var url = $('url-input').value.trim().split(/\s+/)[0];
    if (!url) {
      setState('download-state', '请先粘贴一个链接', true);
      return;
    }
    setState('download-state', '解析中…');
    try {
      var data = await api('/api/preview', {
        method: 'POST',
        body: JSON.stringify({ url: url })
      });
      renderPreview(data);
      setState('download-state', '解析完成');
    } catch (err) {
      setState('download-state', err.message, true);
    }
  });

  function renderPreview(data) {
    var box = $('preview-result');
    var formats = (data.formats || []).map(function (format) {
      var label = format.height ? format.height + 'p' : '未知画质';
      var extra = [];
      if (format.fps) {
        extra.push(format.fps + 'fps');
      }
      if (format.vcodec) {
        extra.push(format.vcodec);
      }
      return '<li><strong>' + esc(label) + '</strong> · ' + esc(format.ext) +
        (extra.length ? ' · ' + esc(extra.join(' / ')) : '') + '</li>';
    }).join('');

    box.innerHTML =
      '<h3>' + esc(data.title) + '</h3>' +
      '<dl>' +
      '<dt>平台</dt><dd>' + esc(data.extractor || '未知') + '</dd>' +
      '<dt>作者</dt><dd>' + esc(data.uploader || '未知') + '</dd>' +
      '<dt>时长</dt><dd>' + esc(formatDuration(data.duration)) + '</dd>' +
      '<dt>媒体 ID</dt><dd>' + esc(data.media_id || '未知') + '</dd>' +
      '<dt>可用画质</dt><dd>' + esc((data.resolutions || []).join(', ') || '未知') + '</dd>' +
      '<dt>规范链接</dt><dd>' + esc(data.canonical_url) + '</dd>' +
      '</dl>' +
      (formats ? '<ul class="plain">' + formats + '</ul>' : '') +
      '<p class="hint">' + esc(data.boundary_notice) + '</p>';
    box.classList.remove('hidden');
  }

  function formatDuration(seconds) {
    if (!seconds || seconds < 0) {
      return '未知';
    }
    var min = Math.floor(seconds / 60);
    var sec = seconds % 60;
    return min + ' 分 ' + sec + ' 秒';
  }

  // ---------- 提交下载 ----------

  $('download-btn').addEventListener('click', async function () {
    var raw = $('url-input').value.trim();
    if (!raw) {
      setState('download-state', '请先粘贴至少一个链接', true);
      return;
    }
    setState('download-state', '提交中…');
    try {
      var data = await api('/api/download', {
        method: 'POST',
        body: JSON.stringify({
          urls: [raw],
          quality: $('quality').value,
          subtitles: $('opt-subs').checked,
          thumbnail: $('opt-thumb').checked,
          force: $('opt-force').checked
        })
      });
      var parts = [];
      parts.push('已加入队列 ' + data.accepted.length + ' 个');
      if (data.duplicates.length) {
        parts.push('重复 ' + data.duplicates.length + ' 个');
      }
      if (data.rejected.length) {
        parts.push('被拒 ' + data.rejected.length + ' 个');
      }
      setState('download-state', parts.join('，') + '。' + (data.message || ''));
      refreshTasks();
    } catch (err) {
      setState('download-state', err.message, true);
    }
  });

  // ---------- 批量导入 ----------

  function renderImportSummary(data) {
    var box = $('import-summary');
    var blocks = [];

    blocks.push(
      '<h3>导入结果</h3>' +
      '<dl>' +
      '<dt>根目录</dt><dd>' + esc(data.root_path) + '</dd>' +
      '<dt>清单行数</dt><dd>' + esc(data.total_lines) + '</dd>' +
      '<dt>链接总数</dt><dd>' + esc(data.total_entries) + '</dd>' +
      '<dt>目录数量</dt><dd>' + esc(data.folders) + '</dd>' +
      '<dt>已提交</dt><dd>' + esc((data.accepted || []).length) + '</dd>' +
      '<dt>重复跳过</dt><dd>' + esc((data.duplicates || []).length) + '</dd>' +
      '<dt>拒绝</dt><dd>' + esc((data.rejected || []).length + (data.errors || []).length) + '</dd>' +
      '</dl>'
    );

    var problems = (data.rejected || []).concat(data.errors || []);
    if (problems.length) {
      blocks.push('<ul class="plain">' + problems.slice(0, 20).map(function (item) {
        return '<li>第 ' + esc(item.line) + ' 行：' + esc(item.reason) + '</li>';
      }).join('') + '</ul>');
    }

    if (data.preview && data.preview.length) {
      blocks.push('<ul class="plain">' + data.preview.slice(0, 40).map(function (entry) {
        return '<li>' + esc((entry.folders || []).join(' / ')) + ' → ' + esc(entry.url) + '</li>';
      }).join('') + '</ul>');
    }

    if (data.message) {
      blocks.push('<p class="hint">' + esc(data.message) + '</p>');
    }
    box.innerHTML = blocks.join('');
    box.classList.remove('hidden');
  }

  async function submitImport(dryRun) {
    var file = $('import-file').files[0];
    var text = $('import-text').value.trim();
    if (!file && !text) {
      setState('import-state', '请选择文件或粘贴清单内容', true);
      return;
    }

    setState('import-state', dryRun ? '解析中…' : '提交中…');
    try {
      var data;
      if (file) {
        var form = new FormData();
        form.append('file', file);
        form.append('quality', $('import-quality').value);
        form.append('subtitles', $('import-subs').checked ? '1' : '0');
        form.append('thumbnail', $('import-thumb').checked ? '1' : '0');
        form.append('dry_run', dryRun ? '1' : '0');
        data = await api('/api/import', { method: 'POST', body: form });
      } else {
        data = await api('/api/import', {
          method: 'POST',
          body: JSON.stringify({
            filename: '粘贴导入-' + new Date().toISOString().slice(0, 10) + '.txt',
            content: text,
            quality: $('import-quality').value,
            subtitles: $('import-subs').checked,
            thumbnail: $('import-thumb').checked,
            dry_run: dryRun
          })
        });
      }

      renderImportSummary(data);
      setState('import-state', dryRun ? '解析完成' : '已提交，开始下载');
      if (!dryRun) {
        refreshTasks();
        var tasksTab = document.querySelector('.tab[data-tab="tasks"]');
        if (tasksTab) {
          tasksTab.click();
        }
      }
    } catch (err) {
      setState('import-state', err.message, true);
    }
  }

  $('import-start').addEventListener('click', function () {
    submitImport(false);
  });
  $('import-preview').addEventListener('click', function () {
    submitImport(true);
  });
  $('import-file').addEventListener('change', function () {
    var file = $('import-file').files[0];
    $('import-file-state').textContent = file
      ? '已选择：' + file.name
      : '未选择文件，将使用下方粘贴内容';
  });

  // ---------- 任务中心 ----------

  async function refreshTasks() {
    try {
      var data = await api('/api/tasks');
      state.tasks = data.tasks || [];
      if (document.activeElement !== $('concurrency-select')) {
        $('concurrency-select').value = String(data.concurrency);
      }
      renderTasks();
    } catch (err) {
      setTasksMessage('任务查询失败：' + err.message);
    }
  }

  function setTasksMessage(message) {
    $('task-rows').innerHTML = '<tr><td colspan="6" class="muted">' + esc(message) + '</td></tr>';
  }

  function renderTasks() {
    if (!state.tasks.length) {
      setTasksMessage('暂无任务');
      return;
    }
    $('task-rows').innerHTML = state.tasks.map(function (task) {
      var percent = Math.max(0, Math.min(100, Math.round(task.progress || 0)));
      var actions = [];
      if (task.status === 'queued' || task.status === 'downloading' || task.status === 'inspecting' || task.status === 'merging' || task.status === 'transcoding') {
        actions.push('<button class="danger" data-action="cancel" data-id="' + esc(task.id) + '">取消</button>');
      }
      if (task.status === 'failed' || task.status === 'cancelled' || task.status === 'interrupted' || task.status === 'duplicate') {
        actions.push('<button data-action="retry" data-id="' + esc(task.id) + '">继续</button>');
      }
      if (task.status === 'completed' && task.output_path) {
        actions.push('<button data-action="reveal" data-target="file" data-id="' + esc(task.id) + '">文件</button>');
        actions.push('<button data-action="reveal" data-target="folder" data-id="' + esc(task.id) + '">目录</button>');
      }
      var note = task.error_message || (task.output_path || '');
      return '<tr>' +
        '<td><div>' + esc(task.title || task.url) + '</div><div class="muted">' + esc(task.extractor || '待识别') +
        (task.uploader ? ' · ' + esc(task.uploader) : '') + '</div></td>' +
        '<td><span class="pill ' + esc(task.status) + '">' + esc(statusText[task.status] || task.status) + '</span></td>' +
        '<td><progress max="100" value="' + percent + '"></progress><div class="muted">' + percent + '%</div></td>' +
        '<td class="muted">' + esc([task.speed, task.eta].filter(Boolean).join(' / ') || '—') + '</td>' +
        '<td class="muted">' + esc(note) + '</td>' +
        '<td>' + actions.join(' ') + '</td>' +
        '</tr>';
    }).join('');
  }

  $('task-rows').addEventListener('click', async function (event) {
    var button = event.target.closest('button[data-action]');
    if (!button) {
      return;
    }
    var action = button.dataset.action;
    var id = button.dataset.id;
    button.disabled = true;
    try {
      if (action === 'cancel') {
        await api('/api/tasks/' + id + '/cancel', { method: 'POST' });
      } else if (action === 'reveal') {
        await api('/api/tasks/' + id + '/reveal', {
          method: 'POST',
          body: JSON.stringify({ target: button.dataset.target || 'file' })
        });
      } else {
        await api('/api/tasks/' + id + '/retry', { method: 'POST' });
      }
      refreshTasks();
    } catch (err) {
      setTasksMessage(err.message);
    }
  });

  $('refresh-tasks').addEventListener('click', refreshTasks);

  $('concurrency-select').addEventListener('change', async function () {
    var value = Number($('concurrency-select').value);
    try {
      await saveSettings({ max_concurrency: value });
      setTasksMessage('并发数已更新为 ' + value);
      refreshTasks();
    } catch (err) {
      alert(err.message);
    }
  });

  // ---------- 历史 ----------

  async function refreshHistory() {
    var query = $('history-search').value.trim();
    try {
      var data = await api('/api/history?limit=200&q=' + encodeURIComponent(query));
      state.history = data.tasks || [];
      renderHistory();
    } catch (err) {
      $('history-rows').innerHTML = '<tr><td colspan="5" class="muted">' + esc(err.message) + '</td></tr>';
    }
  }

  function renderHistory() {
    if (!state.history.length) {
      $('history-rows').innerHTML = '<tr><td colspan="7" class="muted">暂无记录</td></tr>';
      return;
    }
    $('history-rows').innerHTML = state.history.map(function (task) {
      var actions = [
        '<button data-history="copy" data-url="' + esc(task.url) + '">复制链接</button>',
        '<button class="danger" data-history="delete" data-id="' + esc(task.id) + '">删除记录</button>'
      ];
      if (task.status === 'completed' && task.output_path) {
        actions.unshift('<button data-history="reveal" data-target="folder" data-id="' + esc(task.id) + '">目录</button>');
      }
      var checkbox = task.status === 'completed'
        ? '<input type="checkbox" class="history-pick" data-id="' + esc(task.id) + '">'
        : '';
      var coverSrc = '/api/history/' + encodeURIComponent(task.id) + '/cover?token=' + encodeURIComponent(token);
      var initial = (task.extractor || task.title || '?').trim().charAt(0).toUpperCase();
      var coverCell =
        '<div class="thumb-cell">' +
        '<span class="thumb-fallback">' + esc(initial) + '</span>' +
        (task.status === 'completed' ? '<img class="thumb" loading="lazy" alt="封面" src="' + esc(coverSrc) + '">' : '') +
        '</div>';
      return '<tr>' +
        '<td>' + checkbox + '</td>' +
        '<td class="w-cover">' + coverCell + '</td>' +
        '<td><div>' + esc(task.title || task.url) + '</div><div class="muted">' + esc(task.extractor || '未知平台') + '</div></td>' +
        '<td><span class="pill ' + esc(task.status) + '">' + esc(statusText[task.status] || task.status) + '</span></td>' +
        '<td class="muted">' + esc(formatTime(task.created_at)) + '</td>' +
        '<td class="muted">' + esc(task.output_path || '—') + '</td>' +
        '<td>' + actions.join(' ') + '</td>' +
        '</tr>';
    }).join('');
  }

  // 图片加载失败时移除 img，露出同尺寸占位块，避免破图与错位。
  $('history-rows').addEventListener('error', function (event) {
    var target = event.target;
    if (target && target.classList && target.classList.contains('thumb')) {
      target.remove();
    }
  }, true);

  // ---------- 删除确认与 Toast ----------

  var pendingDeleteId = '';

  function openDeleteModal(task) {
    pendingDeleteId = task.id;
    $('delete-detail').textContent = (task.title || task.url) + ' · ' + (task.extractor || '未知平台');
    $('delete-media').checked = true;
    $('confirm-modal').classList.remove('hidden');
    $('delete-confirm').focus();
  }

  function closeDeleteModal() {
    pendingDeleteId = '';
    $('confirm-modal').classList.add('hidden');
  }

  $('delete-cancel').addEventListener('click', closeDeleteModal);
  $('confirm-modal').addEventListener('click', function (event) {
    if (event.target === $('confirm-modal')) {
      closeDeleteModal();
    }
  });
  document.addEventListener('keydown', function (event) {
    if (event.key === 'Escape' && !$('confirm-modal').classList.contains('hidden')) {
      closeDeleteModal();
    }
  });

  $('delete-confirm').addEventListener('click', async function () {
    if (!pendingDeleteId) {
      return;
    }
    var id = pendingDeleteId;
    var withMedia = $('delete-media').checked ? '1' : '0';
    $('delete-confirm').disabled = true;
    try {
      var result = await api('/api/history/' + encodeURIComponent(id) + '?purge=1&media=' + withMedia, { method: 'DELETE' });
      closeDeleteModal();
      await refreshHistory();
      showToast('删除成功');
      if (result.warnings && result.warnings.length) {
        setExportState('部分文件删除失败：' + result.warnings.join('；'), true);
      }
    } catch (err) {
      closeDeleteModal();
      alert(err.message);
    } finally {
      $('delete-confirm').disabled = false;
    }
  });

  var toastTimer = null;

  function showToast(message) {
    var toast = $('toast');
    toast.textContent = message;
    toast.classList.remove('hidden');
    if (toastTimer) {
      clearTimeout(toastTimer);
    }
    toastTimer = setTimeout(function () {
      toast.classList.add('hidden');
      toastTimer = null;
    }, 2000);
  }

  $('history-rows').addEventListener('click', async function (event) {
    var button = event.target.closest('button[data-history]');
    if (!button) {
      return;
    }
    if (button.dataset.history === 'copy') {
      try {
        await navigator.clipboard.writeText(button.dataset.url);
        button.textContent = '已复制';
      } catch (err) {
        alert('复制失败，请手动选择链接文本');
      }
      return;
    }
    if (button.dataset.history === 'reveal') {
      try {
        await api('/api/tasks/' + button.dataset.id + '/reveal', {
          method: 'POST',
          body: JSON.stringify({ target: button.dataset.target || 'folder' })
        });
      } catch (err) {
        alert(err.message);
      }
      return;
    }
    if (button.dataset.history === 'delete') {
      var task = state.history.filter(function (item) {
        return item.id === button.dataset.id;
      })[0];
      if (task) {
        openDeleteModal(task);
      }
      return;
    }
  });

  $('history-check-all').addEventListener('change', function () {
    var checked = $('history-check-all').checked;
    document.querySelectorAll('.history-pick').forEach(function (box) {
      box.checked = checked;
    });
  });

  $('history-export').addEventListener('click', async function () {
    var ids = [];
    document.querySelectorAll('.history-pick:checked').forEach(function (box) {
      ids.push(box.dataset.id);
    });
    if (!ids.length) {
      setExportState('请先勾选要导出的已完成记录', true);
      return;
    }
    setExportState('打包中…');
    try {
      var data = await api('/api/export', {
        method: 'POST',
        body: JSON.stringify({ ids: ids })
      });
      setExportState('已导出 ' + data.file_count + ' 个文件到：' + data.archive);
    } catch (err) {
      setExportState(err.message, true);
    }
  });

  function setExportState(message, isError) {
    var node = $('export-state');
    node.textContent = message;
    node.className = isError ? 'status bad' : 'muted';
  }

  $('history-search-btn').addEventListener('click', refreshHistory);
  $('history-refresh').addEventListener('click', refreshHistory);
  $('history-search').addEventListener('keydown', function (event) {
    if (event.key === 'Enter') {
      refreshHistory();
    }
  });

  // ---------- 设置 ----------

  function renderSettings(data) {
    var settings = data.settings || {};
    state.settings = settings;
    $('set-ytdlp').value = settings.ytdlp_path || '';
    $('set-ffmpeg').value = settings.ffmpeg_path || '';
    $('set-output').value = settings.output_dir || '';
    $('set-import-root').value = settings.import_root || '';
    $('set-quality').value = settings.quality || 'best';
    $('set-concurrency').value = String(settings.max_concurrency || 2);
    $('set-sublangs').value = settings.subtitle_languages || '';
    $('set-template').value = settings.filename_template || '';
    $('set-subs').checked = !!settings.download_subtitles;
    $('set-thumb').checked = !!settings.download_thumbnail;
    $('set-compat').checked = !!settings.compatibility_transcode;
    $('set-cookies-browser').value = settings.cookies_browser || '';
    $('set-cookies-file').value = settings.cookies_file || '';
    state.attested = !!data.attested;
    renderAttestation();
  }

  async function loadSettings() {
    try {
      var data = await api('/api/settings');
      renderSettings(data);
    } catch (err) {
      setState('settings-state', err.message, true);
    }
  }

  function collectSettings() {
    var current = state.settings || {};
    return Object.assign({}, current, {
      ytdlp_path: $('set-ytdlp').value.trim(),
      ffmpeg_path: $('set-ffmpeg').value.trim(),
      output_dir: $('set-output').value.trim(),
      import_root: $('set-import-root').value.trim(),
      quality: $('set-quality').value,
      max_concurrency: Number($('set-concurrency').value),
      subtitle_languages: $('set-sublangs').value.trim(),
      filename_template: $('set-template').value.trim(),
      download_subtitles: $('set-subs').checked,
      download_thumbnail: $('set-thumb').checked,
      compatibility_transcode: $('set-compat').checked,
      cookies_browser: $('set-cookies-browser').value,
      cookies_file: $('set-cookies-file').value.trim()
    });
  }

  async function saveSettings(partial) {
    var payload = Object.assign(collectSettings(), partial || {});
    var data = await api('/api/settings', {
      method: 'PUT',
      body: JSON.stringify(payload)
    });
    renderSettings(data);
    return data;
  }

  $('settings-save').addEventListener('click', async function () {
    setState('settings-state', '保存中…');
    try {
      await saveSettings({});
      setState('settings-state', '已保存到本机');
      loadHealth();
    } catch (err) {
      setState('settings-state', err.message, true);
    }
  });

  $('logs-btn').addEventListener('click', async function () {
    var view = $('log-view');
    view.classList.remove('hidden');
    view.textContent = '读取日志中…';
    try {
      var data = await api('/api/logs?lines=300');
      view.textContent = (data.lines || []).join('\n') || '（日志为空）';
      setState('settings-state', '日志文件：' + data.path);
    } catch (err) {
      view.textContent = '读取日志失败：' + err.message;
    }
  });

  $('app-quit').addEventListener('click', async function () {
    if (!window.confirm('确定要退出 OpenMedia 吗？进行中的任务会被标记为中断，下次启动可继续。')) {
      return;
    }
    try {
      await api('/api/shutdown', { method: 'POST' });
    } catch (err) {
      // 服务停止瞬间连接可能被重置，此处忽略即可。
    }
    document.body.innerHTML = '<div style="padding:48px;font-size:16px">OpenMedia 已退出，可以关闭此页面。</div>';
  });

  // ---------- 依赖状态 ----------

  async function loadHealth() {
    try {
      var data = await api('/api/health');
      state.attested = data.attested;
      renderAttestation();

      var badge = document.querySelector('.badge');
      if (badge && data.version) {
        badge.textContent = 'v' + data.version;
      }

      var status = $('dep-status');
      if (data.ready) {
        status.textContent = '依赖就绪';
        status.className = 'status ok';
      } else {
        status.textContent = '依赖缺失，下载功能受限';
        status.className = 'status bad';
      }

      $('dependency-list').innerHTML = (data.tools || []).map(function (tool) {
        return '<li><strong>' + esc(tool.name) + '</strong>：' +
          (tool.available ? esc(tool.version) : '不可用（' + esc(tool.error || '未知原因') + '）') +
          '<br><span class="muted">' + esc(tool.path || '未找到可执行文件') + '</span></li>';
      }).join('') +
        '<li><strong>数据目录</strong>：' + esc(data.data_dir) + '</li>' +
        '<li><strong>输出目录</strong>：' + esc(data.output_dir) + '</li>' +
        '<li><strong>边界提示</strong>：' + esc(data.boundary_notice) + '</li>';
    } catch (err) {
      $('dep-status').textContent = '依赖检查失败：' + err.message;
      $('dep-status').className = 'status bad';
    }
  }

  // ---------- 初始化 ----------

  async function init() {
    try {
      var session = await api('/api/session');
      $('terms-text').textContent = session.terms;
      state.attested = session.attested;
      renderAttestation();
    } catch (err) {
      setState('attest-state', '无法读取会话信息：' + err.message, true);
    }
    await Promise.all([loadHealth(), loadSettings(), refreshTasks()]);
    setInterval(refreshTasks, 1500);
  }

  init();
})();
