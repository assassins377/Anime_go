// Плеер серии (ADR 0013): <video> + hls.js (web/static/vendor, закреплённая версия), на Safari — нативный HLS.
// Без автозапуска и без перехода к следующей серии: соседние серии — обычные ссылки на странице.
(function () {
  'use strict';
  var box = document.querySelector('[data-hls-player]');
  if (!box) return;
  var video = box.querySelector('video');
  var src = box.getAttribute('data-src');
  var quality = box.querySelector('select');
  var status = box.querySelector('[data-status]');
  // Только адрес этого сайта: плейлист не берётся из параметров страницы.
  if (!src || src.charAt(0) !== '/' || src.charAt(1) === '/') return;
  function say(t) { status.textContent = t; }
  function option(value, label) {
    var o = document.createElement('option');
    o.value = String(value);
    o.textContent = label;
    quality.appendChild(o);
  }
  // Продолжение просмотра (ADR 0017): позиция сохраняется на сервере только для вошедшего зрителя.
  var save = box.getAttribute('data-save');
  var resume = parseInt(box.getAttribute('data-resume') || '0', 10) || 0;
  var restart = box.querySelector('[data-restart]');
  if (save && (save.indexOf('/account/progress/') !== 0)) save = null;
  function clock(t) {
    t = Math.floor(t); var h = Math.floor(t / 3600), m = Math.floor(t / 60) % 60, s = t % 60;
    return (h ? h + ':' + (m < 10 ? '0' : '') : '') + m + ':' + (s < 10 ? '0' : '') + s;
  }
  if (resume > 0) {
    video.addEventListener('loadedmetadata', function once() {
      video.removeEventListener('loadedmetadata', once);
      if (!video.duration || resume < video.duration - 5) {
        video.currentTime = resume;
        say('Продолжаем с ' + clock(resume) + '.');
        if (restart) {
          restart.hidden = false;
          restart.addEventListener('click', function () { video.currentTime = 0; restart.hidden = true; say(''); });
        }
      }
    });
  }
  if (save) {
    var last = -1, lastAt = 0;
    var send = function (keep) {
      var pos = Math.floor(video.currentTime || 0), dur = Math.floor(isFinite(video.duration) ? video.duration : 0);
      if (pos === last || (pos < 5 && last < 0)) return;
      last = pos; lastAt = Date.now();
      try {
        fetch(save, { method: 'POST', credentials: 'same-origin', keepalive: !!keep,
          headers: { 'Content-Type': 'application/x-www-form-urlencoded', 'X-HP-Progress': '1' },
          body: 'pos=' + pos + '&dur=' + dur }).catch(function () {});
      } catch (e) { /* без сохранения */ }
    };
    video.addEventListener('timeupdate', function () { if (!video.paused && Date.now() - lastAt > 15000) send(false); });
    video.addEventListener('pause', function () { send(false); }); // в конце серии браузер тоже ставит паузу
    window.addEventListener('pagehide', function () { send(true); });
  }
  if (window.Hls && window.Hls.isSupported()) {
    var Hls = window.Hls;
    var hls = new Hls({ capLevelToPlayerSize: true, maxBufferLength: 30 });
    var retries = 0;
    hls.on(Hls.Events.MANIFEST_PARSED, function () {
      quality.textContent = '';
      option(-1, 'Авто');
      hls.levels.forEach(function (l, i) { option(i, l.height + 'p'); });
      quality.disabled = false;
      say('');
    });
    quality.addEventListener('change', function () { hls.currentLevel = parseInt(quality.value, 10); });
    hls.on(Hls.Events.ERROR, function (_, d) {
      if (!d.fatal) return;
      var code = d.response && d.response.code;
      if (code === 403) { say('Сессия истекла — войдите снова.'); hls.destroy(); return; }
      if (d.type === Hls.ErrorTypes.NETWORK_ERROR && code !== 404 && retries++ < 2) { hls.startLoad(); return; }
      if (d.type === Hls.ErrorTypes.MEDIA_ERROR && retries++ < 2) { hls.recoverMediaError(); return; }
      say('Не удалось воспроизвести видео.');
      hls.destroy();
    });
    hls.loadSource(src);
    hls.attachMedia(video);
  } else if (video.canPlayType('application/vnd.apple.mpegurl')) {
    video.src = src; // Safari: качество выбирается автоматически
    quality.hidden = true;
    say('');
  } else {
    say('Браузер не поддерживает воспроизведение этого видео.');
  }
})();
