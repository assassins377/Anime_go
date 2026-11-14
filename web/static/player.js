// Плеер серии (ADR 0013): <video> + hls.js (web/static/vendor, закреплённая версия), на Safari — нативный HLS.
// Без автозапуска и без перехода к следующей серии: соседние серии — обычные ссылки на странице.
(function () {
  'use strict';
  var lang = (document.documentElement.lang || 'ru').toLowerCase();
  var L = {
    off: 'Выкл.',
    track: 'Дорожка ',
    resume: 'Продолжаем с ',
    auto: 'Авто',
    expired: 'Сессия истекла — войдите снова.',
    fail: 'Не удалось воспроизвести видео.',
    unsupported: 'Браузер не поддерживает воспроизведение этого видео.'
  };
  if (lang === 'en') {
    L = {
      off: 'Off',
      track: 'Track ',
      resume: 'Resuming at ',
      auto: 'Auto',
      expired: 'Session expired — please sign in again.',
      fail: 'The video could not be played.',
      unsupported: 'This browser cannot play this video.'
    };
  }
  var trackEn = { 'Русский': 'Russian', 'Японский': 'Japanese', 'Английский': 'English', 'Китайский': 'Chinese', 'Корейский': 'Korean' };
  function trackName(n, i) {
    if (!n) return L.track + (i + 1);
    if (lang === 'en' && trackEn[n]) return trackEn[n];
    return n;
  }
  var box = document.querySelector('[data-hls-player]');
  if (!box) return;
  var video = box.querySelector('video');
  var src = box.getAttribute('data-src');
  var quality = box.querySelector('#player-q');
  // Дорожки (ADR 0026): меню только из дорожек, которые есть в master.m3u8 этой серии; подписи — от сервера.
  var audioBox = box.querySelector('[data-audio]'), audioSel = box.querySelector('#player-a');
  var subsBox = box.querySelector('[data-subs]'), subsSel = box.querySelector('#player-s');
  var status = box.querySelector('[data-status]');
  // Только адрес этого сайта: плейлист не берётся из параметров страницы.
  if (!src || src.charAt(0) !== '/' || src.charAt(1) === '/') return;
  function say(t) { status.textContent = t; }
  function option(value, label, sel) {
    var o = document.createElement('option');
    o.value = String(value);
    o.textContent = label;
    (sel || quality).appendChild(o);
  }
  function fill(wrap, sel, tracks, current, off) {
    sel.textContent = '';
    if (off) option(-1, L.off, sel);
    tracks.forEach(function (t, i) { option(i, trackName(t.name, i), sel); });
    sel.value = String(current);
    wrap.hidden = tracks.length < (off ? 1 : 2);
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
        say(L.resume + clock(resume) + '.');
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
      var body = 'pos=' + pos + '&dur=' + dur;
      try {
        if (keep && navigator.sendBeacon) {
          var sent = false;
          try { sent = navigator.sendBeacon(save, new Blob([body], { type: 'application/x-www-form-urlencoded' })); } catch (e) { sent = false; }
          if (sent) return;
        }
        fetch(save, { method: 'POST', credentials: 'same-origin', keepalive: !!keep,
          headers: { 'Content-Type': 'application/x-www-form-urlencoded', 'X-HP-Progress': '1' },
          body: body }).catch(function () {});
      } catch (e) { /* без сохранения */ }
    };
    video.addEventListener('timeupdate', function () { if (!video.paused && Date.now() - lastAt > 15000) send(false); });
    video.addEventListener('pause', function () { send(false); }); // в конце серии браузер тоже ставит паузу
    window.addEventListener('pagehide', function () { send(true); });
  }
  // «В тренде» (ADR 0040): один маяк на событие playing, не при загрузке страницы.
  var viewURL = box.getAttribute('data-view');
  if (viewURL && viewURL.indexOf('/views/') !== 0) viewURL = null;
  if (viewURL) {
    var viewed = false;
    video.addEventListener('playing', function once() {
      video.removeEventListener('playing', once);
      if (viewed) return;
      viewed = true;
      try {
        fetch(viewURL, { method: 'POST', credentials: 'same-origin',
          headers: { 'X-HP-View': '1' } }).catch(function () {});
      } catch (e) { /* без учёта */ }
    });
  }
  if (window.Hls && window.Hls.isSupported()) {
    var Hls = window.Hls;
    var hls = new Hls({ capLevelToPlayerSize: true, maxBufferLength: 30, subtitleDisplay: false });
    var retries = 0;
    hls.on(Hls.Events.MANIFEST_PARSED, function () {
      quality.textContent = '';
      option(-1, L.auto);
      hls.levels.forEach(function (l, i) { option(i, l.height + 'p'); });
      quality.disabled = false;
      say('');
    });
    quality.addEventListener('change', function () { hls.currentLevel = parseInt(quality.value, 10); });
    hls.on(Hls.Events.AUDIO_TRACKS_UPDATED, function () { fill(audioBox, audioSel, hls.audioTracks, hls.audioTrack, false); });
    hls.on(Hls.Events.AUDIO_TRACK_SWITCHED, function () { audioSel.value = String(hls.audioTrack); });
    audioSel.addEventListener('change', function () { hls.audioTrack = parseInt(audioSel.value, 10); });
    hls.on(Hls.Events.SUBTITLE_TRACKS_UPDATED, function () {
      fill(subsBox, subsSel, hls.subtitleTracks, hls.subtitleDisplay ? hls.subtitleTrack : -1, true);
    });
    subsSel.addEventListener('change', function () {
      var i = parseInt(subsSel.value, 10);
      hls.subtitleTrack = i;
      hls.subtitleDisplay = i >= 0; // «Выкл.» — субтитры не показываются и не загружаются
    });
    hls.on(Hls.Events.ERROR, function (_, d) {
      if (!d.fatal) return;
      var code = d.response && d.response.code;
      if (code === 403) { say(L.expired); hls.destroy(); return; }
      if (d.type === Hls.ErrorTypes.NETWORK_ERROR && code !== 404 && retries++ < 2) { hls.startLoad(); return; }
      if (d.type === Hls.ErrorTypes.MEDIA_ERROR && retries++ < 2) { hls.recoverMediaError(); return; }
      say(L.fail);
      hls.destroy();
    });
    hls.loadSource(src);
    hls.attachMedia(video);
  } else if (video.canPlayType('application/vnd.apple.mpegurl')) {
    video.src = src; // Safari: качество выбирается автоматически
    quality.hidden = true; // дорожки звука и субтитров — в меню самого Safari
    say('');
  } else {
    say(L.unsupported);
  }
})();
