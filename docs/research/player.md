# Видеоплеер для anime_GO: как сделать правильно и безопасно (2025–2026)

Контекст: Go (Echo, templ), Caddy, media-worker с FFmpeg, HLS 480p/720p, `<video>` + hls.js (на Safari нативный HLS), vanilla JS, строгий CSP, CDN пока нет, собственный контент, 18+.

## 1. Функции плеера и как их сделать через hls.js
| Функция | Реализация |
|---|---|
| Качество/ABR | `hls.levels`, `hls.currentLevel = i` (ручной выбор), `-1` = авто. `capLevelToPlayerSize: true`. Меню строить по `MANIFEST_PARSED`, текущее значение обновлять по `LEVEL_SWITCHED`. На Safari ручного выбора качества нет, там только авто. |
| Аудиодорожки | `hls.audioTracks` / `hls.audioTrack = i`, событие `AUDIO_TRACKS_UPDATED`. На Safari `video.audioTracks[i].enabled`. |
| Субтитры WebVTT | `hls.subtitleTracks` / `hls.subtitleTrack = i` (`-1` выключает), `hls.subtitleDisplay`. Стили через `video::cue { … }` в своём CSS-файле. Свой слой рендера на `textContent` (не `innerHTML`) даёт полный контроль над размером и фоном. |
| Продолжение просмотра (L3) | Раз в 10–15 с, а также на `pause`/`visibilitychange` отправлять `POST /api/progress` (с CSRF-токеном, без `sendBeacon` с внешними данными). При загрузке передать `startPosition` в конфиг hls.js или выставить `video.currentTime`. Сервер ограничивает значения до `[0, duration]`. |
| Горячие клавиши | Один `keydown` на контейнере плеера: Space/K, ←/→ ±5 с, J/L ±10 с, ↑/↓ громкость, M, F, C, `<`/`>` скорость. Игнорировать, если фокус в input. |
| Полный экран | `container.requestFullscreen()`; на iOS `video.webkitEnterFullscreen()`. |
| PiP | `video.requestPictureInPicture()` при `document.pictureInPictureEnabled`. |
| Скорость | `video.playbackRate` (0.5–2), с сохранением в localStorage. |
| Доступность | Настоящие `<button>` с `aria-label`, `aria-pressed`. Ползунки как `<input type=range>`, видимый фокус, `aria-live` для статуса, управление без мыши. |
| Мобильные | Атрибут `playsinline`, крупные зоны нажатия, двойной тап для ±10 с, `preload="metadata"`. |
| Эпизоды | Только ручные кнопки «пред./след. серия» (ссылки SSR), без автоперехода по `ended`. |
| Ошибки | `hls.on(Hls.Events.ERROR)`: при `fatal` с `NETWORK_ERROR` вызвать `startLoad()` 1–2 раза, при `MEDIA_ERROR` вызвать `recoverMediaError()`. При ответе 401/403 показать «Сессия истекла, войдите снова». Пользователю выводить только общий текст, детали отправлять в лог. |

Безопасная инициализация: `if (Hls.isSupported()) {hls.js} else if (video.canPlayType('application/vnd.apple.mpegurl')) {video.src=…}`. Нативный HLS на Safari сам отправляет same-origin cookies.

## 2. Упаковка в FFmpeg
- **fMP4 (CMAF) лучше TS**: `-hls_segment_type fmp4 -hls_fmp4_init_filename init.mp4`. Один формат подходит и для HLS, и для будущего DASH/DRM, его поддерживают hls.js и Safari.
- **Сегменты по 4–6 с** (Apple рекомендует 6). `-hls_playlist_type vod -hls_list_size 0 -hls_flags independent_segments`.
- **Выравнивание ключевых кадров** обязательно для переключения качества: `-force_key_frames "expr:gte(t,n_forced*6)" -sc_threshold 0`, `-g`/`-keyint_min` = fps×6. Все варианты кодировать **одним процессом** через `split` и `scale=-2:H`.
- Профиль: H.264 High, `yuv420p`, AAC-LC 48 кГц stereo. Для 720p ≈ 2.5–3 Мбит/с, для 480p ≈ 1–1.2 Мбит/с, `-maxrate` около 107%, `-bufsize` 2× битрейта.
- **Несколько аудиодорожек**: отдельные аудиопотоки в общей группе: `-var_stream_map "a:0,agroup:aud,language:jpn,default:yes a:1,agroup:aud,language:rus v:0,agroup:aud v:1,agroup:aud"`.
- **Субтитры**: конвертировать ASS/SRT в WebVTT (`-c:s webvtt`). В FFmpeg субтитры нельзя сделать отдельным вариантом, поэтому проще генерировать VTT-плейлисты самому (Go) и дописывать `#EXT-X-MEDIA:TYPE=SUBTITLES` в master. Перед публикацией валидировать VTT.
- Проверять результат через ffprobe (ключевые кадры кратны 6 с) и Apple `mediastreamvalidator`.
- Worker: без сети, с лимитами CPU/времени, вход проверять через ffprobe, `-protocol_whitelist file`, без чтения внешних URL из входного файла (защита от SSRF/LFI через плейлисты внутри загрузки).

## 3. Варианты защиты: что они реально защищают
| Способ | Что защищает | Чего НЕ защищает |
|---|---|---|
| **Проверка сессионной cookie на каждом запросе** (manifest, variant, сегмент, VTT, init, HEAD, Range) | Доступ только у авторизованного 18+ пользователя. Logout, revoke и unpublish срабатывают мгновенно. Ссылку нельзя передать другому. | Запись экрана и скачивание самим пользователем (yt-dlp с его cookie). |
| **Подписанные короткоживущие URL/токены** (HMAC, TTL 1–5 мин, привязка к user/episode) | Хорошо работают с CDN и снижают нагрузку на БД. | Пока не истёк TTL, ссылка работает у любого: после logout/unpublish остаётся окно доступа. Токен утекает в логи, Referer и историю. По спецификации неугадываемый URL не считается авторизацией. |
| **HLS AES-128 + endpoint ключа** | Сегменты на диске или в CDN без ключа бесполезны. Защищает от утечки бэкапа или хранилища. | Ключ отдаётся браузеру, и любой загрузчик его получит. Это не DRM. |
| **DRM (Widevine/FairPlay/PlayReady)** | Ключи в CDM, усложняет копирование, на L1/HW даже запись экрана. | Дорого (лицензионный сервер, EME, CMAF cbcs, договоры). На десктопе обычно Widevine L3, который ломается. Для собственного контента маленького сайта избыточно. |

**Рекомендация:** L1–L3: **cookie-сессия + проверка на каждом запросе в Go** (уже требует спецификация). При желании добавить AES-128 с ключом через тот же авторизованный endpoint (`Cache-Control: no-store`) как защиту хранилища. Подписанные URL — только при появлении CDN, и только как дополнительный слой поверх короткой проверки сессии. DRM отложить, пока нет лицензиара, который его требует.

## 4. Реализация на Go (набросок)
```go
// /media/:episode/*file  — все HLS-артефакты
func (h *Media) Serve(c echo.Context) error {
    s, ok := auth.Session(c)              // cookie HttpOnly; Secure; SameSite=Lax
    if !ok || !s.AgeConfirmed { return c.NoContent(401) }
    ep, err := h.q.GetPlayableEpisode(ctx, c.Param("episode")) // published && !killswitch
    if err != nil { return c.NoContent(404) }                  // одинаково для "нет" и "снят"
    name := path.Clean("/" + c.Param("file"))
    if !allowedRe.MatchString(name) { return c.NoContent(404) } // ^/[a-z0-9_]+\.(m3u8|m4s|mp4|vtt)$
    f, err := h.root.Open(filepath.Join(ep.Dir, name))         // os.Root (Go 1.24+) против traversal
    if err != nil { return c.NoContent(404) }
    defer f.Close()
    st, _ := f.Stat()
    hd := c.Response().Header()
    hd.Set("Content-Type", mimeFor(name))   // m3u8: application/vnd.apple.mpegurl, m4s: video/iso.segment, vtt: text/vtt
    hd.Set("X-Content-Type-Options", "nosniff")
    hd.Set("Cache-Control", "private, no-store")
    hd.Set("Content-Disposition", "inline")
    hd.Set("Cross-Origin-Resource-Policy", "same-origin")
    http.ServeContent(c.Response(), c.Request(), "", st.ModTime(), f) // GET/HEAD/Range/If-Range
    return nil
}
```
- `http.ServeContent` сам обрабатывает Range, HEAD и 206/416. Middleware стоит на всей группе, поэтому HEAD и Range проходят ту же проверку.
- **Caddy**: проще всего проксировать `/media/*` в Go целиком (`reverse_proxy`). Если нужна отдача файлов самим Caddy, использовать `forward_auth app:8080 { uri /internal/media-auth }` перед `file_server` с `root` на каталог медиа. Плюс в том, что Caddy отдаёт Range, но авторизация всё равно идёт на каждый запрос. Аналога X-Accel-Redirect «из коробки» в Caddy нет, его роль играет forward_auth. Обязательно `header -Server` и тот же `Cache-Control`.
- **Сессии**: проверка через БД или кэш с инвалидацией (revoke и logout сразу удаляют запись). Кэш в памяти держать не дольше нескольких секунд.
- **CORS**: заголовков `Access-Control-*` не ставить (same-origin). **CSP**: `default-src 'self'; script-src 'self'; connect-src 'self'; media-src 'self' blob:; worker-src 'self' blob:; img-src 'self' data: blob:; style-src 'self'; object-src 'none'; frame-ancestors 'none'; base-uri 'none'`. Без blob-worker можно задать `enableWorker: false` или `workerPath: '/static/hls.worker.js'` (в hls.js ≥1.5), тогда достаточно `worker-src 'self'`.
- **Rate limiting** (per-user и per-IP, token bucket, например `golang.org/x/time/rate`): manifest ~30/мин, сегменты ~300/мин, не больше 2–3 одновременных потоков на пользователя. При превышении отдавать 429 без деталей.

## 5. Подводные камни
- **Переписывание манифеста**: если плейлисты генерируются на лету (подстановка токена или путей), брать только идентификаторы из БД, использовать относительные URI и никогда не вставлять query-параметры пользователя (иначе получится инъекция строк `#EXT-X-KEY:URI=https://evil`). В статических плейлистах не должно быть абсолютных внешних URL.
- **Утечка токенов**: при подписанных URL выставить `Referrer-Policy: no-referrer` или `same-origin` и маскировать query в логах Caddy и Go. С cookie этой проблемы нет.
- **hls.js `xhrSetup` с `withCredentials`** нужен только для cross-origin. При same-origin cookies уходят и так. Не добавлять credentials к чужим доменам и не принимать URL манифеста из параметров страницы (`?src=`), иначе это open redirect/SSRF-гаджет.
- **Open redirect**: 302 на «медиа-хост» без allowlist недопустим. `next=` после логина проверять только как относительный путь.
- **MIME sniffing**: точный `Content-Type` + `nosniff`, `.m3u8` никогда не отдавать как `text/html`.
- **XSS в субтитрах**: VTT/ASS приходят от загрузчика. Санитизировать при импорте (удалять теги кроме `<i><b><u><c>`) и показывать только через нативный `<track>`/TextTrack или `textContent`. Названия дорожек (`NAME=`) экранировать в templ.
- **Ошибки**: не показывать пути, ID и стек. Ответы 404 для «нет доступа к опубликованному» и «не существует» должны быть одинаковыми.
- **Кэш**: `no-store` и на 401/403/404. Service worker медиа не кэширует.

## 6. Библиотеки UI (совместимость со строгим CSP)
| Вариант | Плюсы | Минусы |
|---|---|---|
| **hls.js + свой UI на vanilla JS** (рекомендуется) | Полный контроль, ~0 зависимостей кроме hls.js, легко соблюдать CSP и макет. | Доступность и мобильные сценарии придётся делать самому. |
| **Media Chrome** (web components, Mux) | Готовые доступные контролы, работает с любым `<video>` и hls.js (`hls-video-element`), стили через CSS-переменные. | Shadow DOM и стили через `adoptedStyleSheets`/`<style>` могут потребовать `style-src` с nonce. Надо проверить. |
| **Plyr** | Простой, красивый, доступный, легко сочетается с hls.js. | Развитие медленное, свои меню для качества и аудио делать через API, SVG-спрайт подключать локально. |
| **Video.js 8/10** | Зрелый, плагины, VHS встроен. | Тяжёлый. По их официальному гайду нужен `style-src 'unsafe-inline'`, что противоречит строгому CSP. |
| **Vidstack** | Современный, отличная доступность, layouts. | Проект перешёл в Video.js 10, будущее старой ветки неясно. Многое в Shadow DOM, инлайн-стили. |

**Итог:** голый hls.js + собственный тонкий UI (или Media Chrome после проверки CSP), cookie-авторизация на каждом медиа-запросе, fMP4 6 с с выровненными ключевыми кадрами, `private, no-store`, без CORS, `media-src`/`worker-src blob:`.

## Источники
- hls.js API: https://github.com/video-dev/hls.js/blob/master/docs/API.md
- hls.js API docs: https://hlsjs.video-dev.org/api-docs/
- hls.js CSP/worker blob: https://github.com/video-dev/hls.js/issues/1479
- Video.js CSP guide: https://videojs.org/docs/framework/html/guides/content-security-policy
- FFmpeg fMP4 HLS packaging: https://www.media-processing-workflows.com/media-processing-delivery-pipelines/adaptive-bitrate-video-streaming/packaging-hls-with-ffmpeg-and-fmp4-segments/
- Keyframe alignment: https://www.mediapipeline.org/media-delivery-publishing-automation/adaptive-bitrate-packaging/
- Субтитры в var_stream_map: https://stackoverflow.com/questions/67663932/how-to-add-a-subtitle-to-an-hls-playlist-using-ffmpeg
- fMP4/CMAF HLS: https://docs.unified-streaming.com/documentation/package/fmp4-hls.html
- Apple HLS Authoring Spec: https://developer.apple.com/documentation/http-live-streaming/hls-authoring-specification-for-apple-devices
- Go http.ServeContent: https://pkg.go.dev/net/http#ServeContent
- Caddy forward_auth: https://caddyserver.com/docs/caddyfile/directives/forward_auth
- Media Chrome: https://www.media-chrome.org/
