# EXPLAIN каталога и поиска на seed (срез 6, 2026-10-30)

Окружение: PostgreSQL 17 (docker, 127.0.0.1:5433), seed — 18 тайтлов (16 published), миграции 00001–00003. `EXPLAIN (ANALYZE, COSTS OFF, TIMING OFF)`.

| Запрос | План на seed | Индекс, рассчитанный на рост |
|---|---|---|
| Каталог `sort=new` (`published_at DESC, id DESC LIMIT 24`) | Bitmap Index Scan по частичному индексу + Sort (16 строк, 25 kB) | `anime_pub_published_idx` (00002) — Index Scan без сортировки при большом объёме |
| Фильтр `kind=ova` | Index Scan `anime_pub_kind_idx` + Sort (3 строки) | тот же |
| Фильтр `genre=drama` | `genres_slug_key` → `anime_genres_genre_idx` → Nested Loop по anime | тот же |
| Фильтр `year` | `anime_pub_year_idx` | тот же |
| `sort=title` | — | `anime_pub_title_idx (title, id)` (00003) |
| Поиск `q` (`title ILIKE '%…%'`) | Bitmap Scan по частичному B-tree + Filter (15 строк отброшено) — на 16 строках это дешевле | `anime_pub_title_trgm_idx` (GIN pg_trgm, 00003): проверено, что планировщик выбирает его, когда B-tree недоступны, в т.ч. для кириллицы |

Выводы:
- На seed все запросы < 1 мс; планы выбираются по объёму данных, выводы о производительности на 16 строках не делаются (spec: performance.md — измерять на целевом сервере).
- `CountCatalog` выполняется отдельным запросом с теми же условиями; при росте каталога (> 10⁵) рассмотреть оценку количества или кэш.
- Сортировка в SQL через `CASE WHEN sqlc.arg(sort) = …`: при больших объёмах планировщик не использует индекс под каждую сортировку; при необходимости разнести на три sqlc-запроса (`ListCatalogByNew/Year/Title`).
- Повторить EXPLAIN на реалистичном объёме (например, 50 000 сгенерированных тайтлов) перед L2.
