# Состояние работы

Обновляется в конце каждой сессии.

- **Текущий уровень:** L0 (L0-минимум для старта L1).
- **Активный срез:** срез 5 «Первая страница на данных» (см. `PLAN_L0_L1.md`).
- **Сделано:** спецификация v1.4 нарезана на `docs/spec/`, подготовлены `CLAUDE.md` и `PLAN_L0_L1.md`; срез 0 закрыт: приняты ADR 0001 и 0002; срез 1 закрыт (2026-10-29): Go/Echo с таймаутами, body limit и graceful shutdown, конфиг из env, `/livez`, `/readyz` (ping PostgreSQL), пустая templ-страница `/`, сборка CSS `make css`, Makefile, docker-compose с PostgreSQL 17 (127.0.0.1:5433), CI GitHub Actions. templ закреплён директивой `tool` в go.mod; goose и sqlc поставить в срезе 2 (версии в Makefile); срез 1б закрыт (2026-10-29): `make check-rules` (`scripts/check-rules.sh`, правила R1–R7) в `make check` и CI, заготовки тестов `internal/policy` (флаги старших уровней, лимит пагинации), черновик `docs/route-matrix.md`. Проверки sqlc (R6/R7) включатся автоматически с появлением `sqlc.yaml`.
- **Срез 2 закрыт (2026-10-29):** миграция goose `db/migrations/00001_catalog.sql` (genres, studios, anime, anime_genres, anime_studios, episodes; enum `draft/published`, CHECK на slug/год/published_at, FK с CASCADE для связей и RESTRICT для справочников, частичные индексы под опубликованное); 13 sqlc-запросов (`db/queries/catalog.sql` → `internal/db`); seed 16 опубликованных + 2 черновика, вымышленные названия; `cmd/migrate` (goose как библиотека, миграции встроены); тест up→down→up и seed на временной БД (`internal/db/migtest`); Makefile: migrate-up/down/status/reset, seed, db-reset, sqlc, sqlc-vet; CI: сервис postgres, sqlc v1.30.0, миграции+seed. Откат: Down удаляет всю схему каталога (на L0 данных нет; после L1 — forward-fix).
- **Срез 3 закрыт (2026-10-30), частично:** собственные SVG-заглушки `web/static/placeholders/` (20 обложек, 8 кадров, генератор `scripts/gen-placeholders.py`, README с источником); `preview/` (data.js, genres.html, title.html, docs/*) ссылается только на заглушки, исходные сторонние файлы на диске не удалены (gitignore); правило R8 в check-rules; токены `web/styles/00-tokens.css`; `config/flags.yaml` + `internal/flags`; тест `TestHigherLevelFlagsDisabled`. **Не сделано по решению владельца:** элементы выше L1 из макета не убраны (оценки ★, «Статьи», «Войти», админка и др.) — план требует скрыть их; делается при переносе в templ (срез 5) по флагам.
- **Срез 4 закрыт (2026-10-30):** `docs/route-matrix.md` — реестр маршрутов (статусы есть/план/скрыт), ответы для published/draft/несуществующей сущности и некорректного ввода, allowlist параметров; `internal/catalog/params.go` (allowlist и лимиты, сверяется с документом тестом); `internal/server/routes_test.go` сверяет маршруты Echo с реестром.
- **Дальше:** срез 5 «Первая страница на данных».
- **Открытые решения:**
  - способ проверки возраста для L3: нужна юридическая консультация;
  - backend очереди (кандидат River), нужен ADR до старта L2.
- **Принятые ADR:**
  - `0001-age-policy.md`: сайт 18+, подтверждение при первом визите (2026-10-29);
  - `0002-content-rights-source.md`: собственный контент (2026-10-29).
