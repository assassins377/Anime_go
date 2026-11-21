# EXPLAIN каталога и поиска на seed (срез 6, 2026-10-30)

Окружение: PostgreSQL 17 (docker, 127.0.0.1:5433), seed — 18 тайтлов (16 published), миграции 00001–00003. `EXPLAIN (ANALYZE, COSTS OFF, TIMING OFF)`.

| Запрос | План на seed | Индекс, рассчитанный на рост |
|---|---|---|
| Каталог `sort=new` (`published_at DESC, id DESC LIMIT 24`) | Bitmap Index Scan по частичному индексу + Sort (16 строк, 25 kB) | `anime_pub_published_idx` (00002) — Index Scan без сортировки при большом объёме |
| Фильтр `kind=ova` | Index Scan `anime_pub_kind_idx` + Sort (3 строки) | тот же |
| Фильтр `genre=drama` | `genres_slug_key` → `anime_genres_genre_idx` → Nested Loop по anime | тот же |
| Фильтр `year` | `anime_pub_year_idx` | тот же |
| `sort=title` | — | `anime_pub_title_idx (title, id)` (00003) |
| `sort=rating` (2026-11-14) | LATERAL-агрегат `anime_ratings` + Sort; на seed без заполненных оценок индекс всё равно учитывается в плане | `anime_ratings_anime_idx` (00027). При `sort=new/year/title` планировщик убирает соединение с `anime_ratings` целиком. Сводной таблицы нет — при росте объёма, как в ADR 0031 |
| `sort=popular` (2026-11-21) | LATERAL-сумма `anime_view_daily` за 30 календарных суток UTC + Sort | PK `(anime_id, day)` (00031). При `sort=new/year/title/rating` соединение с `anime_view_daily` не читает таблицу (одноразовый фильтр). Отдельный 30-дневный агрегат не вводился (ADR 0058) |
| Поиск `q` (`title ILIKE '%…%'`) | Bitmap Scan по частичному B-tree + Filter (15 строк отброшено) — на 16 строках это дешевле | `anime_pub_title_trgm_idx` (GIN pg_trgm, 00003): проверено, что планировщик выбирает его, когда B-tree недоступны, в т.ч. для кириллицы |

Выводы:
- На seed все запросы < 1 мс; планы выбираются по объёму данных, выводы о производительности на 16 строках не делаются (spec: performance.md — измерять на целевом сервере).
- `CountCatalog` выполняется отдельным запросом с теми же условиями; при росте каталога (> 10⁵) рассмотреть оценку количества или кэш.
- Сортировка в SQL через `CASE WHEN sqlc.arg(sort) = …`: при больших объёмах планировщик не использует индекс под каждую сортировку; при необходимости разнести на отдельные sqlc-запросы (`ListCatalogByNew/Year/Title/Rating/Popular`). Для `sort=rating` порядок строится по агрегату, индекс сортировки на `anime` не применим; читается `anime_ratings_anime_idx`. Для `sort=popular` — сумма за 30 дней по PK `(anime_id, day)`; индекс порядка на `anime` тоже не применим.
- Повторить EXPLAIN на реалистичном объёме (например, 50 000 сгенерированных тайтлов) перед L2.

## Защита каталога и поиска (2026-10-30)

Повод: на каждый запрос каталога выполняются COUNT, страница и агрегаты фильтров; поиск — ILIKE по GIN pg_trgm; ограничения частоты не было.

- **Лимит частоты** (`internal/ratelimit`): token bucket на IP для `/catalog`, `/search`, `/genres/{slug}`, `/years/{year}` (маршруты не менялись). По умолчанию 2 запроса/с, запас 20 (`APP_RATE_RPS`, `APP_RATE_BURST`; `APP_RATE_RPS=0` — выключить). Память ограничена `APP_RATE_MAX_CLIENTS` (10 000 IP, вытеснение LRU). Превышение → 429 + `Retry-After` (секунды до следующего токена) и HTML-страница. IP берётся из `X-Forwarded-For` только для соединений с loopback (Caddy на том же хосте; последний адрес цепочки), `APP_TRUST_LOOPBACK_PROXY=false` — отключить; IPv6 агрегируется до /64. Лимит в памяти процесса: при нескольких экземплярах — на экземпляр.
- **Время SQL:** контекст страницы `APP_QUERY_TIMEOUT` (3 с) → при истечении 503 + Retry-After; роль `goanime_app` — `statement_timeout = 5s` на сервере (ADR 0003); запросы дольше `APP_SLOW_QUERY` (200 мс) пишутся в лог `slow sql query` с именем sqlc-запроса и `duration_ms`, без параметров (`internal/dbtrace`).
- **Короткие строки:** запрос короче 3 символов (`catalog.MinSubstringLen`) ищет только начало названия (`'xx%'`): для `'%xx%'` pg_trgm не извлекает триграмм и GIN читается целиком, а `'xx%'` даёт триграммы начала слова. С 3 символов — подстрока. Шаблон строит `catalog.SearchPattern` (экранирование `% _ \`), SQL — `title ILIKE $q`. С 00012 то же условие проверяет «Другие названия»: `(E'\n' || alt_titles) ILIKE $q_alt` (`catalog.AltSearchPattern`: подстрока — так же, короткий запрос — `'%\nxx%'`, т. е. начало любой строки), GIN pg_trgm `anime_pub_alt_titles_trgm_idx` на это выражение; `TestSearchPlansUseTrigramIndex` проверяет, что план берёт оба индекса (BitmapOr).
- **Фильтры:** жанры и годы со счётчиками кэшируются в процессе на `APP_FACET_TTL` (60 с), один загрузчик при промахе.
- **COUNT:** не ограничивался — при текущем объёме не нужен; страницы и так ограничены 500 × 24. При росте каталога (> 10⁵) — `count` по подзапросу с `LIMIT 12001` и надпись «более 12 000».
- **Проверки:** `internal/db/migtest/search_test.go` (CI) — короткий запрос = префикс; планы для 2-символьного префикса и подстрок используют `anime_pub_title_trgm_idx` (B-tree и seq scan в откатываемой транзакции сняты: на 30 строках планировщик иначе выбирает seq scan). Полный набор планов (короткие строки, сочетания фильтров, последняя страница, агрегаты): `scripts/db/explain-catalog.sql`, печатается в CI; на тестовом сервере — после перехода на роли.
- **Caddy (опционально):** в Caddy 2.6 из apt нет встроенного rate limit (нужен сторонний модуль `caddy-ratelimit` и сборка xcaddy), поэтому лимит в приложении. Достаточно, что Caddy сам ставит `X-Forwarded-For` и приложение слушает только 127.0.0.1.
