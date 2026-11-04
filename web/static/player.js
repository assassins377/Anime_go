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
