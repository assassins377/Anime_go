# Состояние работы

Обновляется в конце каждой сессии.

- **Текущий уровень:** L0 (L0-минимум для старта L1).
- **Активный срез:** L2 — техническая часть закрыта 2026-11-05: записи прав на материал (ADR 0015), IDOR-обход, тест восстановления БД вместе с постерами и видео; чек-лист `docs/acceptance/L2.md`. Запуск alpha и публичный запуск блокируют: почта (SMTP не выбран), сервер, юридический age gate, DPI, офлайн-копия `APP_TOTP_KEY`, бэкап вне машины и RPO/RTO, права на реальный контент.
- **Сделано:** спецификация v1.4 нарезана на `docs/spec/`, подготовлены `CLAUDE.md` и `PLAN_L0_L1.md`; срез 0 закрыт: приняты ADR 0001 и 0002; срез 1 закрыт (2026-10-29): Go/Echo с таймаутами, body limit и graceful shutdown, конфиг из env, `/livez`, `/readyz` (ping PostgreSQL), пустая templ-страница `/`, сборка CSS `make css`, Makefile, docker-compose с PostgreSQL 17 (127.0.0.1:5433), CI GitHub Actions. templ закреплён директивой `tool` в go.mod; goose и sqlc поставить в срезе 2 (версии в Makefile); срез 1б закрыт (2026-10-29): `make check-rules` (`scripts/check-rules.sh`, правила R1–R7) в `make check` и CI, заготовки тестов `internal/policy` (флаги старших уровней, лимит пагинации), черновик `docs/route-matrix.md`. Проверки sqlc (R6/R7) включатся автоматически с появлением `sqlc.yaml`.
- **Срез 2 закрыт (2026-10-29):** миграция goose `db/migrations/00001_catalog.sql` (genres, studios, anime, anime_genres, anime_studios, episodes; enum `draft/published`, CHECK на slug/год/published_at, FK с CASCADE для связей и RESTRICT для справочников, частичные индексы под опубликованное); 13 sqlc-запросов (`db/queries/catalog.sql` → `internal/db`); seed 16 опубликованных + 2 черновика, вымышленные названия; `cmd/migrate` (goose как библиотека, миграции встроены); тест up→down→up и seed на временной БД (`internal/db/migtest`); Makefile: migrate-up/down/status/reset, seed, db-reset, sqlc, sqlc-vet; CI: сервис postgres, sqlc v1.30.0, миграции+seed. Откат: Down удаляет всю схему каталога (на L0 данных нет; после L1 — forward-fix).
- **Срез 3 закрыт (2026-10-30), частично:** собственные SVG-заглушки `web/static/placeholders/` (20 обложек, 8 кадров, генератор `scripts/gen-placeholders.py`, README с источником); `preview/` (data.js, genres.html, title.html, docs/*) ссылается только на заглушки, исходные сторонние файлы на диске не удалены (gitignore); правило R8 в check-rules; токены `web/styles/00-tokens.css`; `config/flags.yaml` + `internal/flags`; тест `TestHigherLevelFlagsDisabled`. **Не сделано по решению владельца:** элементы выше L1 из макета не убраны (оценки ★, «Статьи», «Войти», админка и др.) — план требует скрыть их; делается при переносе в templ (срез 5) по флагам.
- **Срез 4 закрыт (2026-10-30):** `docs/route-matrix.md` — реестр маршрутов (статусы есть/план/скрыт), ответы для published/draft/несуществующей сущности и некорректного ввода, allowlist параметров; `internal/catalog/params.go` (allowlist и лимиты, сверяется с документом тестом); `internal/server/routes_test.go` сверяет маршруты Echo с реестром.
- **Срез 5 закрыт (2026-10-30):** templ-layout (шапка, поиск, навигация, подвал) и главная из БД: «Последние серии», «Подборка» (ручная, бейдж ТОП-1), «Новые в каталоге», боковая колонка жанры/годы/типы со счётчиками; DTO в `web/view`, сборка в `internal/home`; `server.New(Deps)` с pgxpool и флагами из `config/flags.yaml` (`APP_FLAGS`); элементы старших уровней скрыты по флагам; HTML-страницы 404/405/500 без деталей; тесты шаблонов, HTTP главной, расширен `TestHigherLevelFlagsDisabled`. Часть 1 (срезы 0–5, 1б) выполнена.
- **Аудит срезов 0–5 (2026-10-29):** HEAD для GET-маршрутов; главная при ошибке БД — 200 с пустыми блоками, `/readyz` 503; строгий `APP_ENV` (down/reset/seed только в dev или с `--force`); валидация конфига (`APP_BODY_LIMIT`, таймауты > 0, `APP_STATIC_DIR`, адрес по умолчанию 127.0.0.1:8081); рендер в буфер; `ReadHeaderTimeout` ≤ 5 с; «Новые в каталоге» по `published_at`, миграция 00002 с индексами; check-rules R2b (многострочный Sprintf), R4 в `.go`, R5 `.env.*`/`*.p12`/`*.pfx`; тесты БД обязательны при `CI=true`/`REQUIRE_DB=1`; `generate-check` в `make check`; `make setup` одной командой.
- **Срез 6 закрыт (2026-10-30):** `/catalog` и `/search` (статус «есть» в route-matrix), разбор параметров по allowlist в `internal/catalog` (400 на неверные значения и повторы, неизвестные игнорируются, page 1–500, размер 24), сортировка new/year/title в SQL через параметр, поиск ILIKE с экранированием `% _ \` и GIN pg_trgm (миграция 00003), фильтры жанр/год/тип HTML-формой без JS, пагинация, шаблон `catalog.templ`; `TestPaginationUpperLimit` наполнен; HTTP-тесты и тест сервиса на seed; заметки EXPLAIN — `docs/perf/catalog-explain.md`.
- **Срез 7 закрыт (2026-10-30):** `/anime/{slug}`, `/anime/{slug}/episodes/{n}` (только метаданные), `/genres`, `/genres/{slug}`, `/years/{year}`, `/help`, `/privacy`, `/terms` (черновики, требуют юр. проверки), `/age` GET/POST; одинаковый 404 для черновика/отсутствия/неверного ввода; age gate по ADR 0001 (cookie 30 дней, CSRF, локальный next, 303, исключения); страница 403; тесты маршрутов, состояний, барьера, HEAD и сервиса на seed. `robots.txt`/`sitemap.xml` — срез 8.
- **Срез 8 закрыт (2026-10-30):** `deploy/Caddyfile` (HTTPS ACME, reverse proxy 127.0.0.1:8081, таймауты, лимиты тела/заголовков; `caddy validate` OK); CSP без inline/unsafe, Permissions-Policy, COOP/CORP, HSTS только при `APP_HSTS=true` и HTTPS; `APP_BASE_URL` с валидацией (https в production); MaxHeaderBytes 64 KiB; `robots.txt` (Allow только /help, /privacy, /terms) и `sitemap.xml` (только эти три), решение в ADR 0001; meta noindex на всём, кроме юр. страниц; правило R9 (без inline-скриптов/стилей); staticcheck 2025.1.1 в `make check` и CI, govulncheck v1.1.4 (`make vuln`, CI); Go поднят до 1.26.10 (уязвимости stdlib 1.26.8).
- **Срез 9 закрыт (2026-10-29):** приёмочный обход всего реестра маршрутов на БД с seed (GET/HEAD, с cookie и без, published/draft/missing/bad, запрет элементов выше L1 и черновиков на всех страницах, счётчики только по опубликованному, sitemap); `make backup` / `make restore-test` и runbook `docs/runbooks/backup-restore.md` (тест восстановления OK); `make mobile-check` (Chromium 375px, исправлен перелив шапки), скриншоты в `/home/rosa/anime_go_screens/`; actions/checkout и setup-go → v7; чек-лист `docs/acceptance/L1.md`. **Публикация заблокирована:** юр. проверка, контакт владельца, реальный контент, домен/сервер.
- **Дальше:** владелец — выбор SMTP-провайдера, сервер, юридические gates (см. «Открыто» в `docs/acceptance/L2.md`); разработка — L3 после закрытия gates. Тестового сервера нет (2026-11-04) — проверка локально на ПК владельца.
- **Открытые решения:**
  - способ проверки возраста для L3: нужна юридическая консультация — launch gate ОТКРЫТ, `docs/legal/age-gate-launch-gate.md`;
- **Роли БД (2026-10-30, ADR 0003):** `goanime_migrator` (владелец схемы, миграции/seed) и `goanime_app` (рантайм: только SELECT на 7 таблиц каталога), `scripts/db/roles.sql`/`setup-roles.sh`/`inspect-privileges.sql`, миграция 00006 с явными GRANT, раздельные `APP_DATABASE_URL`/`MIGRATE_DATABASE_URL`/`ADMIN_DATABASE_URL`, проверка роли при старте вне dev (`internal/dbrole`), тест полной матрицы прав в CI. **Тестовый сервер ещё не переведён** — шаги в `docs/runbooks/deploy-test-server.md`.
- **Принятые ADR:**
  - `0001-age-policy.md`: сайт 18+, подтверждение при первом визите (2026-10-29);
  - `0002-content-rights-source.md`: собственный контент (2026-10-29);
  - `0003-db-roles.md`: роли PostgreSQL по минимальным привилегиям (2026-10-30).
  - `0009-log-retention.md`: срок хранения технических журналов 15 дней (2026-11-01).
  - `0010-alt-titles-episode-pages.md`: «Другие названия» и поиск по ним, страницы серий без обещаний (2026-11-01).
  - `0011-media-queue-worker.md`: очередь — своя таблица PostgreSQL (не River), media-worker, загрузка исходника через `bin/admin` (2026-11-02).
  - `0013-hls-playback.md`: HLS только через приложение с проверкой сессии на каждый запрос, hls.js 1.5.20 своей копией с SRI, выключатели просмотра/обработки/загрузки (2026-11-04).
  - `0014-viewer-accounts.md`: аккаунты зрителей по приглашению, отдельные сессии, сброс через почту (SMTP/outbox), доступ к HLS и лимит частоты (2026-11-04).
  - `0015-content-rights-records.md`: записи прав на материал, блокировка публикации эпизода и выдачи HLS без действующих прав, отзыв с кодом (2026-11-05).
  - `0012-hls-transcoding.md`: HLS 480p/720p fMP4 одним проходом ffmpeg, атомарная публикация, постановка через функцию владельца схемы, «Ошибки обработки» (2026-11-04).

## L2, права на материал, IDOR, восстановление с media (2026-11-05, ADR 0015)
- Миграция 00016: `content_rights` (тайтл или эпизод, основание own/licensed, правообладатель, документ, территории, способы, срок, состояние pending/approved/revoked/rejected), функция `episode_rights_ok`; `goanime_app` — SELECT, INSERT, UPDATE только состояния.
- Публикация эпизода и `PlayableHLS` (каждый запрос к HLS) требуют действующую запись прав; отзыв/истечение закрывает просмотр сразу. Админка `/admin/anime/{id}/rights`, подтверждение/отклонение/отзыв (отзыв — причина + код), журнал `rights.*` в той же транзакции.
- IDOR: `TestIDORRealStack` на настоящем стеке (два зрителя, админка, HLS); найдено и закрыто — HLS без записи прав.
- Бэкап: архив `hls/` + `sources/` с описью sha256, постеры из `APP_POSTER_UPLOAD_DIR`; restore-test распаковывает в новый каталог и сверяет ссылки БД → файлы; локальный прогон OK.
- Тесты: `TestContentRightsAsAppRole`, `TestIDORRealStack`, `TestAdminRightsFlow`, `TestAdminRightsRequiresMFA`, `TestEpisodePublishNoRights`, `TestRestoreTestMedia`; обновлены матрица прав, число таблиц, журнал каталога, `TestMediaHLSEndToEnd`.

## L2, аккаунты зрителей по приглашению (2026-11-04, ADR 0014)
- Миграция 00015: `viewer_users`, `viewer_sessions`, `viewer_invites`, `viewer_password_resets`; права `goanime_app` по колонкам, без DELETE.
- `internal/viewer`: приглашение (админка `/admin/viewers` и `bin/admin invite`, журнал), регистрация по ссылке, вход/выход, сброс и смена пароля с отзывом сессий, блокировка и «Завершить сессии» администратором. Токены — только sha256, одноразовые, со сроком; лимиты в `login_throttle`; ответы не раскрывают адрес.
- `internal/mail`: `smtp` (только TLS/STARTTLS) и `outbox` (только dev); `APP_MAIL*`, `APP_SMTP_*`.
- Страницы `/account`, `/account/login`, `/account/register`, `/account/password/forgot`, `/account/password/reset` (staging при `APP_ADMIN`); ссылки из писем `/account/invite`, `/account/reset` переносят токен в cookie.
- HLS: зритель с действующей сессией смотрит; лимит частоты на учётку и IP (`APP_HLS_RPS`, `APP_HLS_BURST`). Гостю — ссылка «Войти».
- Тесты: `TestViewerAccountsAsAppRole` (повтор/истечение ссылок, IDOR, блокировка, журнал, права), `TestViewerConcurrency` (одна ссылка — один аккаунт из 20, лимит Argon2id из 50 входов), HTTP-тесты `TestViewer*`, `TestAdminViewersPage`, почта и конфиг.
- Открыто: SMTP-провайдер и домен отправителя; маскирование `t` в логах Caddy; L3 — никнейм, свои сессии, resend.

## L2, этап 7 — выдача HLS и плеер (2026-11-04, ADR 0013)
- `/media/hls/{эпизод}/{файл}` (при `APP_ADMIN`): age gate, выключатель `APP_PLAYBACK`, сессия администратора с TOTP, строгий шаблон имени, опубликованность и готовность — на каждом запросе, включая HEAD и Range; `os.Root`, `http.ServeContent`, точные типы, `private, no-store`. Гость — 403, прочее — одинаковый 404.
- Плеер на странице серии: `<video>` + hls.js 1.5.20 (своя копия, SRI), нативный HLS на Safari, выбор качества, без автозапуска и автоперехода, сообщение без JS; гостю/не готово/выключено — пояснение. CSP не менялся.
- Выключатели: просмотр `APP_PLAYBACK`, обработка `MEDIA_PROCESSING`, загрузка `MEDIA_UPLOADS` (bin/admin). Unit приложения: чтение `media/hls` через группу, исходники недоступны.
- Тесты: `TestHLSAccessMatrix`, `TestPlaybackKillSwitch`, `TestEpisodePlayer`, `TestVendoredHLSJS`, `TestMediaUploadsKillSwitch`, `PlayableHLS` под ролью приложения в `TestMediaHLSEndToEnd`. Тест конфига больше не зависит от локального `.env`.
- Зрители и лимит частоты HLS — ADR 0014.

## L2, этап 6 — HLS в двух профилях и «Ошибки обработки» (2026-11-04, ADR 0012)
- Миграция 00014: вид задачи `hls`; на исходнике `hls_key`, `hls_profiles`, `hls_bytes`, `hls_at`; функция `media_enqueue_hls` (SECURITY DEFINER, EXECUTE только у `goanime_worker`) — воркер ставит только HLS и только после успешной проверки, без права INSERT на очередь.
- `internal/hls`: один проход ffmpeg — 480p и 720p без увеличения кадра, H.264 veryfast + AAC, fMP4 по 6 с, VOD-плейлисты и `master.m3u8`, 1 поток (`MEDIA_THREADS`). Сборка во `media/hls/.tmp-<ключ>`, проверка плейлистов и файлов, rename; ключ пишется одной транзакцией с `succeeded`; прежний каталог удаляется только после фиксации, при неудаче — новый.
- Админка: вкладка «Ошибки обработки» (`/admin/media?state=failed`), «Повторить» возвращает в неё (CSRF, TOTP-сессия, журнал `media.job_retry`); на странице эпизода — вид последней задачи и строка «HLS: профили · объём, готово …».
- Деплой: unit — `ReadWritePaths=media/hls`, `ReadOnlyPaths=media/sources`, `UMask=0027`, `MEDIA_THREADS=1`; `install.sh` создаёт `media/hls` (goanime-media, 0750). Runbook «Видео» дополнен.
- Тесты: `TestMediaHLSEndToEnd` (настоящий ffmpeg под ролью воркера: проверка → автопостановка → 2 профиля → фильтр ошибок → повтор с журналом → новый каталог, старый удалён), `TestPlanNoUpscale`, `TestArgs`, `TestCheckPlaylist`, матрицы прав воркера и приложения, `TestAdminMediaPages` (раздел ошибок, CSRF), `TestInstallMediaWorker`.
- Открыто: квота диска под HLS, уборка каталогов HLS без строки в БД (после `--replace`), HLS и исходники вне бэкапа; выдача HLS и плеер — этап 7.

## L2, этап 5 — очередь задач и media-worker (2026-11-02, ADR 0011)
- **Решение владельца:** очередь — своя таблица `media_jobs` (`FOR UPDATE SKIP LOCKED`, аренда 60 с с продлением каждые 20 с, backoff 30 с · 4^n до 1 ч, до 3 попыток), а не River. Спецификация (architecture.md 11.3), changelog и CLAUDE.md обновлены.
- Миграция 00013: `media_sources` (один исходник на эпизод, ключ 32 hex, контейнер по сигнатуре, сводка ffprobe), `media_jobs` (состояния queued/processing/succeeded/failed/cancelled, одна активная задача на исходник и вид). Роль `goanime_worker` (`scripts/db/roles.sql`, NOINHERIT, 5 соединений, `statement_timeout 5s`): права только на эти две таблицы и по колонкам. `goanime_app` — только чтение и «Повторить»/«Отменить».
- `cmd/media-worker`: захват, продление аренды, проверка ffprobe (формат = сигнатура, видеопоток, кодек, кадр, длительность, число потоков) и декодирование первых 30 с ffmpeg (пустое окружение, только протокол `file`, таймауты; ffmpeg 7 при ошибках декодирования выходит с 0 — ошибкой считается любой вывод при `-v error`). Отмена из админки или замена исходника прерывает обработку; остановка воркера возвращает задачу в очередь; в `last_error` — только безопасный текст. Вне dev проверка минимальных прав роли.
- Загрузка исходника — только с сервера: `bin/admin media-import <id эпизода> <файл> [--replace]` (Caddy ограничивает тело 1 МБ и `read_body` 10 с на весь сайт — ослаблять ради видео не стали). Копирование через временный файл и rename, группа `goanime-media`, 0640; запись и журнал `media.import` одной транзакцией.
- Админка: пункт «Видео» (`/admin/media`, последние 100 задач), блок «Исходное видео» на странице эпизода (размер, сводка, ошибка, команда загрузки), «Повторить»/«Отменить» с журналом `media.job_retry`/`media.job_cancel`. Маршруты в route-matrix (staging).
- Деплой: `goanime-media-worker.service` (пользователь `goanime-media`, CPUQuota 80 %, MemoryMax 1G, TasksMax 32, сеть только localhost, файловая система только для чтения, `.env`/`.env.migrate`/бэкапы недоступны); `install.sh` применяет `roles.sql` до миграций, создаёт пользователя и `media/sources`, включает воркер только при наличии `.env.worker`; при откате на релиз без воркера — останавливает его. Runbook «Видео». CI ставит ffmpeg (`REQUIRE_FFMPEG=1`).
- Тесты: `TestWorkerPrivilegeMatrix`, `TestWorkerRoleRuntime`, `TestMediaImportAndQueue` (два воркера — задачу берёт один, чужое продление/завершение отклоняется, отмена, повтор, замена), `TestMediaQueueRetryAndLease`, `TestMediaWorkerEndToEnd` (настоящие файлы ffmpeg под ролью воркера, отмена посреди проверки, остановка), `TestAdminCLIMediaImport`, `TestCheckRealFiles`, `TestAnalyze`, `TestAdminMediaPages`, `TestInstallMediaWorker` и др. Вручную: импорт + бинарник воркера на локальной БД → `succeeded` со сводкой.
- Не сделано / открыто: на тестовом сервере воркер ещё не настроен (нет ffmpeg, пароля роли, `.env.worker`); исходники не входят в резервную копию; нет квоты диска и уборки файлов без строки в БД; govulncheck в этой среде недоступен (сеть) — проверит CI. Найдено попутно: Caddy режет тело запроса до 1 МБ, а постер допускается до 5 МБ — предложено отдельной задачей.

## Доработка сайта, срез 2 (2026-11-02) — вид главной и каталога по макету
- Главная (коммиты d7842ba…12f306d, 2026-10-31…11-01): «Последние серии» — сетка на десктопе без обрезанной карточки, лента со свайпом на телефоне; годы в боковой колонке — последнее десятилетие списком, ранние свёрнуты (`details`, без JS); плашки возраста по рейтингу (16+ оранжевая, 18+ красная, контраст ≥ 4.5:1); убрана подсказка «Enter — искать»; статика с `?v=хеш` кэшируется на год (тест); типографика и размеры по макету (h1/h2, карточки от 140 px, чёрные основные кнопки).
- Каталог и поиск: заголовок над обеими колонками; поле «Название» — первой группой в форме фильтров; над выдачей одна строка «Найдено: N» слева и сортировка справа; при пустой выдаче выбранная сортировка уходит с формой скрытым полем; пагинация — круглые кнопки 36 px, текущая страница чёрная.
- Телефон (≤ 480 px): карточки вертикальные 2:3 по две в ряд, как в макете (вместо списка с обложкой слева); «Последние серии» остаются лентой. `make mobile-check` (375/390): горизонтальной прокрутки нет.
- Не перенесено из макета намеренно: несколько жанров флажками и диапазон лет «от/до» — в L1 фильтр по одному жанру и году (`docs/spec/L1.md`, allowlist в `docs/route-matrix.md`); расширение — изменением спецификации. Оценки ★, «Возраст», «Студия», «Оценка от» — выше L1.
- Тест: `TestCatalogLayout`. Текст «Найдено: N» сохранён — на него опираются `scripts/smoke.sh`, `restore-test.sh`, приёмочные тесты.

## Доработка сайта, срез 1 (2026-11-01, ADR 0010)
- Миграция 00012: `anime.alt_titles` («Другие названия», по одному в строке), перенос латинского префикса описаний в это поле (seed и данные сервера), GIN pg_trgm на `(E'\n' || alt_titles)`, `GRANT UPDATE (alt_titles)` для `goanime_app`.
- Поиск находит по другим названиям (Frieren, Spy x Family, Demon Slayer); короткий запрос — начало любого названия. Админка: поле в форме тайтла, нормализация, запись в журнал, поиск по ним в списке.
- Страница тайтла: «Другие названия» под заголовком; серии — сетка номеров (146 серий — 8 строк на десктопе вместо нескольких экранов), заглушки «Серия N» не дублируются.
- Страница серии: убран текст-обещание про видео; хлебные крошки, обложка, «Все серии». Правило R14 в `check-rules` запрещает такие тексты в шаблонах.
- Тесты: `TestSearchAltTitles`, `TestMigrationAltTitlesBackfill`, план поиска с двумя GIN, `TestAnimeAltTitlesAndEpisodeGrid`, `TestEpisodePageLayout`, `TestEpisodeTitle`, `TestAltTitlesNormalize`, журнал правки под `goanime_app`.
- Срез 2 доработки — выполнен, см. раздел выше.

## Срок хранения журналов 15 дней (2026-11-01, ADR 0009)
- Решение владельца: технические журналы (IP-адреса) — не дольше 15 дней; `/privacy` говорит то же.
- Caddy: `roll_disabled`, суточная ротация logrotate (`deploy/server/logrotate-goanime`, 14 архивов, `copytruncate`; старые архивы Caddy удаляются тем же сроком). journald всего сервера: `MaxFileSec=1day`, `MaxRetentionSec=14day`. rsyslog (если есть): `goanime`/`caddy` не пишутся в syslog; `SyslogIdentifier=goanime` в unit.
- `install.sh` ставит конфиги вне релиза, только при изменении, перезапускает journald/rsyslog только при изменении, проверяет `logrotate -d` и `rsyslogd -N1`; сбой — предупреждение без отката. Файл журнала Caddy создаётся заранее от `caddy` (Caddy 2.6 открывает его уже при validate).
- Проверено: Caddyfile валиден на Caddy 2.6.2 и 2.10.2; конфиг logrotate — `logrotate 3.22 -d` и принудительной ротацией (copytruncate, удаление архива старше 14 дней); тесты `TestInstallLogRetention*`, `TestLogRetentionConsistent`. rsyslog локально не проверялся — проверка `rsyslogd -N1` на сервере.
- Деплой `b42a8a1` (2026-11-01): журналы установлены без предупреждений, контакт владельца задан в `.env` сервера (в Git не хранится) и виден на юр. страницах. Копия бэкапа вне сервера — отложена владельцем.

## Приёмка L1 — пересверка (2026-11-01)
- `docs/acceptance/L1.md` обновлён под текущее состояние (L2 этапы 1–4, тестовый сервер hentaiplus.com.ru в production-конфигурации). Два ❌: изображения/материалы без подтверждённых прав.
- **Расхождение с правилом 6 и ADR 0002 зафиксировано как открытый блокер:** seed с коммита 9644c7c (2026-10-30) — 30 реальных тайтлов с реальными студиями и описаниями (не вымышленные, как записано в срезе 2), `deploy/server/fetch-posters.sh` кладёт на сервер обложки с AniList, `preview/data.js` — реальные названия и оценки. Решение владельца 2026-11-01: оставить как есть до публичного запуска.
- `APP_CONTACT_EMAIL` (необязательно; адрес проверяется, в ошибке не печатается): ссылка `mailto:` на `/help`, `/privacy`, `/terms`; без значения строки нет. Убрано обещание «контакт будет указан» с `/help`.
- `/privacy` (черновик): вместо «сбора персональных данных нет» — технические журналы (IP, время, страница, User-Agent; Caddy по объёму 5 × 50 МиБ, journald), ограничение попыток входа. Срок хранения журналов — решить с юристом.
- Тесты: `TestLegalContact`, `TestLoadContactEmail`, новые случаи в `TestLoadRejectsInvalid`.

## L2, этап 4 — постеры, справочники, журнал CLI, срок хранения журнала (2026-10-31, ADR 0008)
- Миграция 00011: `anime.poster_key`; гранты `goanime_app` на жанры/студии/связи/подборку; триггер журнала допускает очистку только владельцу с флагом транзакции и только записей старше 30 дней.
- Постер: до 5 МБ, JPEG/PNG/WebP по сигнатуре и декодированию, ≤ 16 Мпикс (замер: 24 Мпикс ~1,5 с / ~200 МБ на 1 CPU), перекодирование в WebP 600×900 без метаданных (чистый Go, `gen2brain/vpx`; старые JPEG переводит `bin/admin posters-webp` при деплое), случайное имя, каталог `media/uploads/posters` вне web root, старые файлы удаляются.
- `/admin/genres`, `/admin/studios`; жанры/студии, связи, «Подборка» на карточке тайтла.
- Доработка: таймер обслуживания в 04:30 по Якутску; `bin/admin posters-gc` (файлы без ссылки старше 24 ч, в журнал); постеры в `scripts/backup.sh` и проверке `restore-test.sh`; обёртка таймера вне релиза пропускает команды, которых нет в откаченном `bin/admin`.
- `bin/admin` пишет свои действия в журнал (`cli:<пользователь>`); `bin/admin audit-purge` (365 дней по умолчанию); `goanime-maintenance.timer` ежедневно — `cleanup` + `audit-purge`.

## L2, этап 3 — админка каталога и журнал действий (2026-10-31, ADR 0007)
- Миграция 00010: `admin_audit_log` (только дополняется: `goanime_app` — SELECT/INSERT, триггеры запрещают UPDATE/DELETE/TRUNCATE даже владельцу); `goanime_app` получает INSERT/DELETE и UPDATE отдельных колонок `anime`/`episodes`.
- `/admin` — список тайтлов с поиском; создание черновика, правка, публикация/снятие, удаление тайтлов и эпизодов; `/admin/audit` — журнал. Изменение и запись журнала — одной транзакцией (`internal/manage`).
- Снятие с публикации и удаление требуют повторного кода TOTP (лимит общий со входом). В журнал пишутся и вход/второй фактор/выход.

## L2, этап 2 — TOTP (2026-10-31, ADR 0006)
- Миграция 00009: частичный индекс `episodes_pub_number_idx (anime_id, number) WHERE status='published'` — соседние эпизоды двумя поисками `ORDER BY … LIMIT 1`. Лимиты входа и кодов TOTP резервируются атомарно до проверки.
- Миграция 00008: TOTP-колонки `admin_users` (секрет AES-256-GCM, последний шаг), `admin_sessions.mfa_at`/`totp_pending`, `admin_recovery_codes` (sha256, одноразовые).
- `/admin` только после второго фактора; `/admin/totp/setup` — обязательная настройка (QR SVG на сервере), `/admin/totp` — код или код восстановления; защита от повтора, лимит 5 кодов/15 мин, ротация сессии при повышении.
- `APP_TOTP_KEY` обязателен при `APP_ADMIN=true`; `bin/admin totp-reset`.

## L2, этап 1 — вход администратора (2026-10-31, ADR 0005)
- Миграция 00007: `admin_users`, `admin_sessions` (sha256 токена), `login_throttle`; гранты `goanime_app` минимальные (SELECT/INSERT, UPDATE отдельных колонок, без DELETE).
- `internal/auth`: Argon2id, вход с общим сообщением об ошибке и dummy-хешем, лимиты в PostgreSQL (имя 5/15 мин, адрес 20/15 мин → 429), сессии 12 ч / 30 мин простоя, ротация, отзыв.
- `/login`, `/logout`, `/admin` (заглушка) только при `APP_ADMIN=true` (статус `staging` в route-matrix); CSRF + Origin/Fetch Metadata; cookie `__Host-hp_admin` Secure/HttpOnly/SameSite=Lax.
- CLI `bin/admin` (create/passwd/disable/enable/revoke/delete/list/cleanup) под ролью-мигратором.
- Дальше: этап 2 — TOTP; этап 3 — админка с журналом действий; этап 4 — загрузка постеров.

## Аудит-фиксы поверх ef1949c (2026-10-29)
- Управляющие символы (NUL, \r, \n, \t, DEL, C1) и невалидный UTF-8 в параметрах → 400.
- Недоступность БД на каталоге/поиске/жанрах/тайтле/эпизоде/годах → 503 + Retry-After: 30, своя страница; главная по-прежнему отдаёт пустую страницу.
- preview/placeholders/ — копия заглушек (gen-placeholders.py пишет в оба места); макет работает и через file://, и с веб-сервером в корне preview/.
- `make backup` хранит BACKUP_KEEP последних копий (по умолчанию 7); restore-test без аргумента делает и удаляет свой временный дамп.
- h1 на главной (визуально скрыт), «Описание» на тайтле; композиция приближена к макету (двухрядная шапка, карточки серий, подзаголовки, «Все аниме →», годы по десятилетиям, фильтры слева 240px без JS, плитки жанров, хлебные крошки на тайтле).
- scripts/mobile-check.mjs: WIDTH/PREFIX/SUFFIX для скриншотов любой ширины.
