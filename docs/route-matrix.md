# Матрица маршрутов

Источник: `docs/spec/L0.md`, `L1.md`, `matrix-1.3.md`, `playback.md`, ADR 0001/0002. Имена маршрутов подтверждены владельцем (2026-10-30).

**Машиночитаемая часть.** Таблица «Реестр» сверяется тестом `internal/server/routes_test.go` с маршрутами, зарегистрированными в Echo:
- зарегистрированный маршрут без строки со статусом `есть` ломает CI;
- строка со статусом `есть`, которой нет в Echo, тоже ломает CI.

Формат пути: `{param}` (в Echo — `:param`), `*` — хвост. Маршрут с выключенным флагом или уровнем выше текущего **не регистрируется** (rules.md, раздел 1): для пользователя это обычный 404.

## Реестр

| Маршрут | Метод | Доступ | CSRF | Флаг | Уровень | Статус |
|---|---|---|---|---|---|---|
| `/livez` | GET | все | — | — | L0 | есть |
| `/readyz` | GET | все | — | — | L0 | есть |
| `/static*` | GET | все | — | — | L0 | есть |
| `/media/posters/*` | GET | age gate (без cookie: картинка → 403, переход → 303 /age) | — | — | L1 | есть |
| `/media/frames/*` | GET | флаг `title_frames`; age gate (как у постеров); имя `<32 hex>.webp` или `<32 hex>-thumb.webp`; публично — только `anime_frames_public_ok` (права тайтла, `promo`); персонал с MFA — предпросмотр; иначе 404 | — | `title_frames` | L3 | есть |
| `/media/avatars/*` | GET | age gate (без cookie: картинка → 403, переход → 303 /age); флаг `public_profiles` (ADR 0054); иначе маршрут не регистрируется; только имена `<32 hex>.webp` без `/` — файлы на проверке (`pending/…`) отвечают 404 (ADR 0076) | — | `public_profiles` | L3 | есть |
| `/u/{code}` | GET | age gate, noindex, `private, no-store`; флаг `public_profiles` (ADR 0054); скрытый, неизвестный, заблокированный и неверный формат кода — одинаковый 404; без флага маршрут не регистрируется; блок избранного — только при флагах `favorites` и `public_profiles`, публичном профиле и включённом переключателе (ADR 0056), пагинация `?before=`; блок «Буду смотреть» — только при флагах `watchlist` и `public_profiles`, публичном профиле и включённом переключателе (ADR 0080), пагинация `?watchlist_before=`; в списках только опубликованные тайтлы с правами stream в стране посетителя | — | `public_profiles` | L3 | есть |
| `/` | GET | age gate; гость без `trending_auto` — `public, max-age=60` и `Vary: Cookie` без персональных данных; при флаге `trending_auto` гость — `private, max-age=60` (выдача зависит от страны, ADR 0040); вошедший зритель — `private, no-store` и `Vary: Cookie`, блок «Продолжить просмотр» и CSRF-токен формы «Убрать» (ADR 0030); при флаге `ratings` — «Топ по оценкам» вместо «Новые в каталоге», если есть тайтлы от 10 оценок, иначе «Новые в каталоге» (ADR 0031); при `trending_auto` ручная «Подборка» заменяется блоком «В тренде» (просмотры за 7 дней) или запасным списком новейших доступных в стране | — | `trending_auto` (блок и кэш) | L1 | есть |
| `/age` | GET | все | — | — | L1 | есть |
| `/age` | POST | все | да | — | L1 | есть |
| `/catalog` | GET | age gate; при флаге `pwa` гостевой ответ без иного Cache-Control — `public, max-age=60, must-revalidate` и `Vary: Cookie` (для SW, ADR 0048) | — | — | L1 | есть |
| `/search` | GET | age gate | — | — | L1 | есть |
| `/genres` | GET | age gate | — | — | L1 | есть |
| `/genres/{slug}` | GET | age gate | — | — | L1 | есть |
| `/years/{year}` | GET | age gate | — | — | L1 | есть |
| `/anime/{slug}` | GET | age gate; при флаге `ratings` (ADR 0031, включён по ADR 0032) — блок «Оценка» (★ 1–5): гостю средняя и ссылка на вход, без Set-Cookie; вошедшему — своя оценка, форма и CSRF-токен, `private, no-store` и `Vary: Cookie` | — | — | L1 | есть |
| `/anime/{slug}/episodes/{n}` | GET | age gate | — | — | L1 | есть |
| `/help` | GET | все | — | — | L1 | есть |
| `/privacy` | GET | все | — | — | L1 | есть |
| `/terms` | GET | все | — | — | L1 | есть |
| `/robots.txt` | GET | все | — | — | L1 | есть |
| `/sitemap.xml` | GET | все | — | — | L1 | есть |
| `/manifest.webmanifest` | GET | все (вне age gate); `lang` из cookie, `Vary: Cookie`; `X-Robots-Tag: noindex` | — | `pwa` | L3 | есть |
| `/sw.js` | GET | все (вне age gate); `Cache-Control: max-age=0, must-revalidate`; `X-Robots-Tag: noindex` | — | `pwa` | L3 | есть |
| `/offline` | GET | все (вне age gate); публичный короткий кэш, noindex; параметр `hl` (`ru` или `en`) для предзагрузки языка | — | `pwa` | L3 | есть |
| `/login` | GET | age gate; с сессией → 303 `/admin` | — | `APP_ADMIN` | L2 | staging |
| `/login` | POST | age gate, Origin/Fetch Metadata, лимит в PostgreSQL | да | `APP_ADMIN` | L2 | staging |
| `/login/passkey/options` | POST | age gate, Origin/Fetch Metadata, CSRF; флаг `admin_passkey_login` и `APP_WEBAUTHN_*` (ADR 0062); JSON-параметры usernameless WebAuthn (`no-store`), одноразовый вызов на 3 мин, привязан к cookie; лимит IP как у `POST /login`; не раскрывает наличие учеток | да | `admin_passkey_login`, `APP_ADMIN` + `APP_WEBAUTHN_*` | L3 | staging |
| `/login/passkey` | POST | то же; ответ ключа (поле `credential`): подпись, Origin, RP ID, UV, счётчик/клон; лимит IP и имени как у пароля; успех — сессия без MFA и 303 `/admin` (далее TOTP), отказ — то же сообщение, что у пароля, без перечисления учеток (ADR 0062) | да | `admin_passkey_login`, `APP_ADMIN` + `APP_WEBAUTHN_*` | L3 | staging |
| `/logout` | POST | age gate, Origin/Fetch Metadata | да | `APP_ADMIN` | L2 | staging |
| `/admin` | GET | сессия с подтверждённым TOTP (нет сессии → 303 `/login`, нет TOTP → 303 `/admin/totp` или `/admin/totp/setup`) | — | `APP_ADMIN` | L2 | staging |
| `/admin/stats` | GET | сессия с подтверждённым TOTP; флаг `view_stats` (ADR 0060); график просмотров по дням за 7/30/90 суток UTC (весь сайт), Admin и Moderator; `days` только 7, 30 или 90 (иначе 400), по умолчанию 30 | — | `APP_ADMIN` | L3 | staging |
| `/admin/stats.csv` | GET | то же; CSV выбранного периода (без персональных данных, экранирование формул) | — | `APP_ADMIN` | L3 | staging |
| `/admin/anime/{id}/stats.csv` | GET | то же; CSV просмотров тайтла за период; нет тайтла → 404 | — | `APP_ADMIN` | L3 | staging |
| `/admin/totp` | GET | сессия после пароля, TOTP включён | — | `APP_ADMIN` | L2 | staging |
| `/admin/totp` | POST | то же; лимит кодов в PostgreSQL, защита от повтора | да | `APP_ADMIN` | L2 | staging |
| `/admin/totp/setup` | GET | сессия после пароля, TOTP ещё не включён (обязательная настройка) | — | `APP_ADMIN` | L2 | staging |
| `/admin/totp/setup` | POST | то же | да | `APP_ADMIN` | L2 | staging |
| `/admin/passkey/options` | POST | сессия после пароля с включённым TOTP, без второго фактора; параметры WebAuthn (JSON, `no-store`), одноразовый вызов на 3 мин, привязан к сессии (ADR 0023) | да | `APP_ADMIN` + `APP_WEBAUTHN_*` | L3 | staging |
| `/admin/passkey` | POST | то же; ответ ключа (поле `credential`) вместо кода: подпись, Origin, RP ID, UV, владение, счётчик; общий лимит второго фактора; успех — ротация сессии, отказ — 401 без новой сессии (ADR 0023) | да | `APP_ADMIN` + `APP_WEBAUTHN_*` | L3 | staging |
| `/admin/passkeys` | GET | сессия с подтверждённым вторым фактором; свои ключи доступа (ADR 0023) | — | `APP_ADMIN` + `APP_WEBAUTHN_*` | L3 | staging |
| `/admin/passkeys/options` | POST | то же и повторный код TOTP; параметры регистрации (JSON, `no-store`), не больше 10 ключей (ADR 0023) | да | `APP_ADMIN` + `APP_WEBAUTHN_*` | L3 | staging |
| `/admin/passkeys` | POST | то же; ответ устройства на вызов регистрации этой сессии; ключ + журнал в одной транзакции (ADR 0023) | да | `APP_ADMIN` + `APP_WEBAUTHN_*` | L3 | staging |
| `/admin/passkeys/{id}/revoke` | POST | то же и повторный код TOTP; только свой ключ (чужой → 404) + журнал (ADR 0023); при `APP_ADMIN_PASSKEY_REQUIRED` последний ключ не удаляется (ADR 0027) | да | `APP_ADMIN` + `APP_WEBAUTHN_*` | L3 | staging |
| `/admin/enroll` | GET | без сессии; форма одноразового кода регистрации первого ключа из `bin/admin passkey-enroll` (ADR 0027) | — | `APP_ADMIN` + `APP_WEBAUTHN_*` | L3 | staging |
| `/admin/enroll` | POST | без сессии; проверка кода (15 мин, одноразовый, в БД только SHA-256), лимит попыток с адреса (429); код — в cookie `HttpOnly`, `SameSite=Strict`, `Path=/admin/enroll`; админку не открывает (ADR 0027) | да | `APP_ADMIN` + `APP_WEBAUTHN_*` | L3 | staging |
| `/admin/enroll/key` | GET | cookie кода; страница регистрации ключа (`no-store`) (ADR 0027) | — | `APP_ADMIN` + `APP_WEBAUTHN_*` | L3 | staging |
| `/admin/enroll/options` | POST | cookie кода; параметры регистрации WebAuthn (JSON, `no-store`), вызов привязан к коду; лимит (ADR 0027) | да | `APP_ADMIN` + `APP_WEBAUTHN_*` | L3 | staging |
| `/admin/enroll/key` | POST | cookie кода; ответ устройства; в одной транзакции: код погашен, ключ, отзыв всех сессий учётки, журнал `auth.passkey_enroll`; лимит (ADR 0027) | да | `APP_ADMIN` + `APP_WEBAUTHN_*` | L3 | staging |
| `/admin/staff` | GET | сессия с подтверждённым вторым фактором; список персонала. **Только Admin** (ADR 0027) | — | `APP_ADMIN` | L3 | staging |
| `/admin/staff` | POST | то же и повторный код TOTP; создание модератора (имя; пароль генерируется и показывается один раз, `no-store`) + журнал `staff.create_moderator`; модератор не создаёт персонал (ADR 0027) | да | `APP_ADMIN` | L3 | staging |
| `/admin/staff/{id}/disable` | POST | сессия с MFA; только Admin; свежий TOTP; CSRF; блокировка модератора (не себя, не Admin), отзыв сессий + журнал `staff.disable` (ADR 0036). При флаге `admin_action_passkey_confirm` — ключ доступа вместо кода, TOTP не принимается (ADR 0064) | да | `APP_ADMIN` | L3 | staging |
| `/admin/staff/{id}/enable` | POST | сессия с MFA; только Admin; свежий TOTP; CSRF; разблокировка модератора + журнал `staff.enable` (ADR 0036). При флаге `admin_action_passkey_confirm` — ключ доступа вместо кода, TOTP не принимается (ADR 0064) | да | `APP_ADMIN` | L3 | staging |
| `/admin/staff/roles` | GET | сессия с MFA; только Admin; флаг `admin_role_management` (ADR 0066); страница назначения и снятия роли администратора. Модератору 403 | — | `admin_role_management`, `APP_ADMIN` | L3 | staging |
| `/admin/staff/{id}/grant-admin` | POST | то же; CSRF; ключ доступа (действие `staff.grant_admin`, цель, `{"role":"admin"}`), без запасного TOTP; `moderator` → `admin`; письмо без секретов; журнал `staff.grant_admin` | да | `admin_role_management`, `APP_ADMIN` + `APP_WEBAUTHN_*` | L3 | staging |
| `/admin/staff/{id}/revoke-admin` | POST | то же; ключ (`staff.revoke_admin`, `{"role":"moderator"}`); `admin` → `moderator`; нельзя себя и последнего действующего admin; письмо; журнал `staff.revoke_admin` | да | `admin_role_management`, `APP_ADMIN` + `APP_WEBAUTHN_*` | L3 | staging |
| `/admin/action-passkey/options` | POST | сессия с MFA; Admin — все действия ADR 0064/0066, Moderator — только `anime.delete`/`episode.delete`/`anime.frame_delete` при `admin_action_passkey_confirm` (ADR 0069/0073), иначе 403; CSRF; флаг `admin_action_passkey_confirm` или `admin_role_management` и `APP_WEBAUTHN_*` (ADR 0064/0066); JSON-параметры WebAuthn (`no-store`) для подтверждения действия: одноразовый вызов на 3 мин, привязан к сессии, действию, цели и параметрам | да | `admin_action_passkey_confirm` или `admin_role_management`, `APP_ADMIN` + `APP_WEBAUTHN_*` | L3 | staging |
| `/admin/anime/new` | GET | сессия с подтверждённым TOTP (ADR 0007) | — | `APP_ADMIN` | L2 | staging |
| `/admin/anime` | POST | сессия с подтверждённым TOTP; создание черновика + запись в журнал | да | `APP_ADMIN` | L2 | staging |
| `/admin/anime/{id}` | GET | сессия с подтверждённым TOTP; при флаге `view_stats` — блок просмотров, `days` = 7, 30 или 90 (иначе 400), по умолчанию 30 | — | `APP_ADMIN` | L2 | staging |
| `/admin/anime/{id}` | POST | сессия с подтверждённым TOTP; правка + журнал | да | `APP_ADMIN` | L2 | staging |
| `/admin/anime/{id}/publish` | POST | сессия с подтверждённым TOTP; публикация + журнал | да | `APP_ADMIN` | L2 | staging |
| `/admin/anime/{id}/unpublish` | POST | сессия с подтверждённым TOTP + повторный код TOTP; снятие + журнал | да | `APP_ADMIN` | L2 | staging |
| `/admin/anime/{id}/delete` | POST | сессия с подтверждённым TOTP + повторный код TOTP (Admin; Moderator при выключенном флаге) или только ключ доступа (Moderator при `admin_action_passkey_confirm`, ADR 0069); удаление + журнал | да | `APP_ADMIN` | L2 | staging |
| `/admin/anime/{id}/episodes` | POST | сессия с подтверждённым TOTP; новый эпизод + журнал | да | `APP_ADMIN` | L2 | staging |
| `/admin/episodes/{id}` | GET | сессия с подтверждённым TOTP | — | `APP_ADMIN` | L2 | staging |
| `/admin/episodes/{id}` | POST | сессия с подтверждённым TOTP; правка + журнал | да | `APP_ADMIN` | L2 | staging |
| `/admin/episodes/{id}/publish` | POST | сессия с подтверждённым TOTP; публикация + журнал | да | `APP_ADMIN` | L2 | staging |
| `/admin/episodes/{id}/unpublish` | POST | сессия с подтверждённым TOTP + повторный код TOTP; снятие + журнал | да | `APP_ADMIN` | L2 | staging |
| `/admin/episodes/{id}/delete` | POST | сессия с подтверждённым TOTP + повторный код TOTP (Admin; Moderator при выключенном флаге) или только ключ доступа (Moderator при `admin_action_passkey_confirm`, ADR 0069); удаление + журнал | да | `APP_ADMIN` | L2 | staging |
| `/admin/anime/{id}/terms` | POST | сессия с подтверждённым TOTP; жанры и студии тайтла + журнал (ADR 0008) | да | `APP_ADMIN` | L2 | staging |
| `/admin/anime/{id}/featured` | POST | сессия с подтверждённым TOTP; позиция в «Подборке» + журнал | да | `APP_ADMIN` | L2 | staging |
| `/admin/anime/{id}/relations` | POST | сессия с подтверждённым TOTP; новая связь + журнал | да | `APP_ADMIN` | L2 | staging |
| `/admin/anime/{id}/relations/{rid}/delete` | POST | сессия с подтверждённым TOTP; связь убрана + журнал | да | `APP_ADMIN` | L2 | staging |
| `/admin/anime/{id}/poster` | POST | сессия с подтверждённым TOTP; multipart до 5 МБ, проверка декодированием, перекодирование в WebP + журнал | да | `APP_ADMIN` | L2 | staging |
| `/admin/anime/{id}/poster/delete` | POST | сессия с подтверждённым TOTP + повторный код TOTP; + журнал | да | `APP_ADMIN` | L2 | staging |
| `/admin/anime/{id}/frames` | POST | сессия с MFA; флаг `title_frames`; Admin и Moderator (`CapContent`); multipart до 5 МБ, перекодирование WebP 16:9 + журнал; демо-слаг и 9-й кадр — отказ | да | `title_frames`, `APP_ADMIN` | L3 | staging |
| `/admin/anime/{id}/frames/{fid}/move` | POST | то же; CSRF; `dir=up` или `down`; журнал `anime.frame_reorder` | да | `title_frames`, `APP_ADMIN` | L3 | staging |
| `/admin/anime/{id}/frames/{fid}/delete` | POST | то же; модератор при `admin_action_passkey_confirm` — только ключ (`anime.frame_delete`); Admin — повторный код TOTP; журнал | да | `title_frames`, `APP_ADMIN` | L3 | staging |
| `/admin/genres` | GET | сессия с подтверждённым TOTP | — | `APP_ADMIN` | L2 | staging |
| `/admin/genres` | POST | сессия с подтверждённым TOTP; новый жанр + журнал | да | `APP_ADMIN` | L2 | staging |
| `/admin/genres/{id}` | POST | сессия с подтверждённым TOTP; переименование + журнал | да | `APP_ADMIN` | L2 | staging |
| `/admin/genres/{id}/delete` | POST | сессия с подтверждённым TOTP + повторный код TOTP; только неиспользуемый + журнал | да | `APP_ADMIN` | L2 | staging |
| `/admin/studios` | GET | сессия с подтверждённым TOTP | — | `APP_ADMIN` | L2 | staging |
| `/admin/studios` | POST | сессия с подтверждённым TOTP; новая студия + журнал | да | `APP_ADMIN` | L2 | staging |
| `/admin/studios/{id}` | POST | сессия с подтверждённым TOTP; переименование + журнал | да | `APP_ADMIN` | L2 | staging |
| `/admin/studios/{id}/delete` | POST | сессия с подтверждённым TOTP + повторный код TOTP; только неиспользуемая + журнал | да | `APP_ADMIN` | L2 | staging |
| `/admin/audit` | GET | сессия с подтверждённым TOTP; журнал только для чтения | — | `APP_ADMIN` | L2 | staging |
| `/admin/media` | GET | сессия с подтверждённым TOTP; задачи media-worker, последние 100 (ADR 0011); `?state=failed` — раздел «Ошибки обработки» (ADR 0012) | — | `APP_ADMIN` | L2 | staging |
| `/admin/media/jobs/{id}/retry` | POST | сессия с подтверждённым TOTP; failed/cancelled → queued + журнал; `from=episode` — возврат на эпизод, `from=failed` — в «Ошибки обработки» | да | `APP_ADMIN` | L2 | staging |
| `/admin/media/jobs/{id}/cancel` | POST | сессия с подтверждённым TOTP; queued/processing → cancelled + журнал | да | `APP_ADMIN` | L2 | staging |
| `/admin/*` | GET | роль + capability + 2FA | — | — | L2 | скрыт |
| `/admin/*` | POST | роль + capability + 2FA | да | — | L2 | скрыт |
| `/media/hls/{episode}/*` | GET | age gate; сессия зрителя (ADR 0014) или администратора с подтверждённым TOTP на каждый запрос, включая HEAD и Range; лимит частоты на учётку и IP (429 + `Retry-After`); эпизод и тайтл опубликованы, HLS готов, действующие права покрывают страну зрителя по локальной GeoIP-базе или весь мир (неизвестная страна — только WW; ADR 0022); имена файлов по шаблону; `private, no-store`; гость → 403, иначе → одинаковый 404; `APP_PLAYBACK=false` → 404 (ADR 0013) | — | `APP_ADMIN` | L2 | staging |
| `/admin/anime/{id}/rights` | GET | сессия с подтверждённым TOTP; записи прав на материал тайтла и форма новой записи (ADR 0015) | — | `APP_ADMIN` | L2 | staging |
| `/admin/anime/{id}/rights` | POST | сессия с подтверждённым TOTP; новая запись прав (тайтл или эпизод по номеру) + журнал; со state=approved — повторный код (ADR 0021) и только Admin (модератору 403 до проверки кода, ADR 0027) | да | `APP_ADMIN` | L2 | staging |
| `/admin/rights/{id}/approve` | POST | сессия с подтверждённым TOTP и повторный код (ADR 0021); pending → approved + журнал **Только Admin** (модератору 403, ADR 0027). | да | `APP_ADMIN` | L2 | staging |
| `/admin/rights/{id}/reject` | POST | сессия с подтверждённым TOTP; pending → rejected, причина обязательна + журнал | да | `APP_ADMIN` | L2 | staging |
| `/admin/rights/{id}/revoke` | POST | сессия с подтверждённым TOTP и повторный код; approved → revoked, причина обязательна + журнал; публикация и просмотр закрываются сразу | да | `APP_ADMIN` | L2 | staging |
| `/admin/viewers` | GET | сессия с подтверждённым TOTP; приглашения и аккаунты зрителей (ADR 0014) **Только Admin** (модератору 403, ADR 0027). | — | `APP_ADMIN` | L2 | staging |
| `/admin/viewers/invites` | POST | сессия с подтверждённым TOTP и повторный код (ADR 0021); приглашение на адрес + письмо + журнал; ссылка показывается один раз **Только Admin** (модератору 403, ADR 0027). | да | `APP_ADMIN` | L2 | staging |
| `/admin/viewers/invites/{id}/revoke` | POST | сессия с подтверждённым TOTP; отзыв неиспользованного приглашения + журнал **Только Admin** (модератору 403, ADR 0027). | да | `APP_ADMIN` | L2 | staging |
| `/admin/viewers/{id}/disable` | POST | сессия с подтверждённым TOTP и повторный код (ADR 0021); блокировка зрителя, все его сессии отзываются + журнал **Только Admin** (модератору 403, ADR 0027). При флаге `admin_action_passkey_confirm` — ключ доступа вместо кода, TOTP не принимается (ADR 0064) | да | `APP_ADMIN` | L2 | staging |
| `/admin/viewers/{id}/enable` | POST | сессия с подтверждённым TOTP и повторный код (ADR 0021); разблокировка + журнал **Только Admin** (модератору 403, ADR 0027). При флаге `admin_action_passkey_confirm` — ключ доступа вместо кода, TOTP не принимается (ADR 0064) | да | `APP_ADMIN` | L2 | staging |
| `/admin/viewers/{id}/sessions/revoke` | POST | сессия с подтверждённым TOTP; отзыв всех сессий зрителя + журнал **Только Admin** (модератору 403, ADR 0027). | да | `APP_ADMIN` | L2 | staging |
| `/admin/profiles` | GET | сессия с подтверждённым TOTP; список профилей без почты (никнейм, код, «О себе»/аватар есть или нет); флаг `public_profiles`. **Admin и Moderator** (CapModeration, ADR 0054). | — | `APP_ADMIN` | L3 | staging |
| `/admin/profiles/{id}/name/clear` | POST | сессия с подтверждённым TOTP; очистка никнейма + журнал без почты; флаг `public_profiles`. **Admin и Moderator** (CapModeration). | да | `APP_ADMIN` | L3 | staging |
| `/admin/profiles/{id}/bio/clear` | POST | сессия с подтверждённым TOTP; очистка «О себе» + журнал без текста и почты; флаг `public_profiles`. **Admin и Moderator** (CapModeration). | да | `APP_ADMIN` | L3 | staging |
| `/admin/profiles/{id}/avatar/clear` | POST | сессия с подтверждённым TOTP; удаление аватара + журнал; флаг `public_profiles`. **Admin и Moderator** (CapModeration). | да | `APP_ADMIN` | L3 | staging |
| `/admin/avatars` | GET | сессия с подтверждённым TOTP; очередь аватаров на проверке (миниатюра, никнейм, время; без почты); флаги `public_profiles` и `avatar_premoderation`, иначе 404. **Admin и Moderator** (CapModeration, ADR 0076). | — | `APP_ADMIN` | L3 | staging |
| `/admin/avatars/pending/{key}` | GET | сессия с подтверждённым TOTP; файл заявки `pending/<ключ>.webp` (`private, no-store`, `nosniff`); публичного URL у заявки нет; флаги `public_profiles` и `avatar_premoderation`. **Admin и Moderator** (CapModeration, ADR 0076). | — | `APP_ADMIN` | L3 | staging |
| `/admin/avatars/{id}/approve` | POST | сессия с подтверждённым TOTP; одобрить заявку (ключ файла в форме сверяется с БД под блокировкой, файл переносится из `pending/`) + журнал `viewer.avatar_approve` без почты; ключ доступа не требуется (ADR 0076). **Admin и Moderator** (CapModeration). | да | `APP_ADMIN` | L3 | staging |
| `/admin/avatars/{id}/reject` | POST | сессия с подтверждённым TOTP; отклонить заявку с обязательной причиной (3–300 символов), файл удаляется, прежний аватар остаётся + журнал `viewer.avatar_reject` (ключ файла и причина, без почты); ключ доступа не требуется (ADR 0076). **Admin и Moderator** (CapModeration). | да | `APP_ADMIN` | L3 | staging |
| `/account` | GET | age gate; сессия зрителя (нет → 303 `/account/login`); адрес, никнейм, смена пароля, свои сессии, выход (ADR 0014, 0016) | — | `APP_ADMIN` | L2 | staging |
| `/account/login` | GET | age gate; с сессией → 303 `/account`; `?next=` — только локальный путь | — | `APP_ADMIN` | L2 | staging |
| `/account/login` | POST | age gate, Origin/Fetch Metadata, лимит в PostgreSQL (IP и адрес); один ответ для неизвестного адреса, неверного пароля, заблокированного и неподтверждённого (ADR 0018) | да | `APP_ADMIN` | L2 | staging |
| `/account/logout` | POST | age gate, Origin/Fetch Metadata | да | `APP_ADMIN` | L2 | staging |
| `/account/invite` | GET | ссылка из письма (вне age gate): `?t=` переносится в HttpOnly cookie на час, 303 `/account/register` | — | `APP_ADMIN` | L2 | staging |
| `/account/register` | GET | age gate; приглашение из cookie или (флаг `open_registration`) открытая форма; иначе 404; флаг включён до приёмки L3 по исключению ADR 0075 | — | `APP_ADMIN` | L2 | staging |
| `/account/register` | POST | age gate, Origin/Fetch Metadata, лимит в PostgreSQL; приглашение или открытая регистрация (флаг); согласие 18+; открытая — 303 `/account/login?ok=checkmail` без cookie сессии во всех исходах (нет перечисления адресов, ADR 0018); флаг включён до приёмки L3 по исключению ADR 0075 | да | `APP_ADMIN` | L2 | staging |
| `/account/confirm` | GET | ссылка из письма (вне age gate): `?t=` → cookie, 303 `/account/email/confirm` (ADR 0018) | — | `APP_ADMIN` | L3 | staging |
| `/account/email/confirm` | GET | age gate; страница с кнопкой «Подтвердить адрес» (ничего не меняет); недействительная ссылка — 404 | — | `APP_ADMIN` | L3 | staging |
| `/account/email/confirm` | POST | age gate, Origin/Fetch Metadata, CSRF; подтверждение из cookie, прежние сессии отозваны, новая сессия, 303 `/account?ok=confirmed`; иначе 404 | да | `APP_ADMIN` | L3 | staging |
| `/account/confirm/resend` | GET | age gate; форма повторной отправки письма подтверждения | — | `APP_ADMIN` | L3 | staging |
| `/account/confirm/resend` | POST | age gate, Origin/Fetch Metadata, CSRF; один ответ для любого адреса; для вошедшего неподтверждённого — по сессии | да | `APP_ADMIN` | L3 | staging |
| `/account/password/forgot` | GET | age gate | — | `APP_ADMIN` | L2 | staging |
| `/account/password/forgot` | POST | age gate, Origin/Fetch Metadata, лимит в PostgreSQL; один ответ для любого адреса | да | `APP_ADMIN` | L2 | staging |
| `/account/reset` | GET | ссылка из письма (вне age gate): `?t=` переносится в HttpOnly cookie на час, 303 `/account/password/reset` | — | `APP_ADMIN` | L2 | staging |
| `/account/password/reset` | GET | age gate; действующая ссылка сброса из cookie, иначе 404 | — | `APP_ADMIN` | L2 | staging |
| `/account/password/reset` | POST | age gate, Origin/Fetch Metadata, лимит в PostgreSQL; ссылка одноразовая, все сессии отзываются | да | `APP_ADMIN` | L2 | staging |
| `/account/password` | POST | age gate, Origin/Fetch Metadata; сессия зрителя и текущий пароль, лимит; все сессии отзываются, выдаётся новая | да | `APP_ADMIN` | L2 | staging |
| `/account/nickname` | POST | age gate, Origin/Fetch Metadata; сессия зрителя; никнейм 3–24 символа по правилам ADR 0016, уникален без регистра, пусто — убрать | да | `APP_ADMIN` | L3 | staging |
| `/account/profile` | POST | age gate, Origin/Fetch Metadata, CSRF, лимит; сессия зрителя; флаг `public_profiles`: публикация/скрытие (код выдаётся при первом включении и сохраняется при скрытии) и «О себе» (до 200 символов, без ссылок и HTML) | да | `APP_ADMIN` | L3 | staging |
| `/account/profile/avatar` | POST | age gate, Origin/Fetch Metadata, CSRF, лимит загрузки; сессия зрителя; флаг `public_profiles`; JPEG/PNG/WebP, перекодирование в WebP без метаданных; при флаге `avatar_premoderation` файл уходит в `pending/` на проверку, публично виден прежний аватар, лимит 6 в час (ADR 0076) | да | `APP_ADMIN` | L3 | staging |
| `/account/profile/avatar/delete` | POST | age gate, Origin/Fetch Metadata, CSRF, лимит; сессия зрителя; флаг `public_profiles`; удалить аватар и заявку на проверке | да | `APP_ADMIN` | L3 | staging |
| `/account/profile/avatar/dismiss` | POST | age gate, Origin/Fetch Metadata, CSRF, лимит; сессия зрителя; флаг `public_profiles`; закрыть сообщение об отклонении нового аватара (ADR 0076) | да | `APP_ADMIN` | L3 | staging |
| `/account/profile/regenerate` | POST | age gate, Origin/Fetch Metadata, CSRF, лимит; сессия зрителя; флаг `public_profiles`; новый публичный код, старый отвечает 404 | да | `APP_ADMIN` | L3 | staging |
| `/account/sessions/{id}/revoke` | POST | age gate, Origin/Fetch Metadata; сессия зрителя; только своя сессия (`id` + `user_id` в одном UPDATE), чужой/неверный номер — как несуществующий | да | `APP_ADMIN` | L3 | staging |
| `/account/sessions/revoke-others` | POST | age gate, Origin/Fetch Metadata; сессия зрителя; завершить все свои сессии, кроме текущей | да | `APP_ADMIN` | L3 | staging |
| `/account/logout-all` | POST | age gate, Origin/Fetch Metadata; сессия зрителя; выход на всех устройствах, включая текущее | да | `APP_ADMIN` | L3 | staging |
| `/account/favorites` | GET | age gate; сессия зрителя (нет → 303 `/account/login`); своё избранное с постерами и ключевой пагинацией (`?before=`, по 24), только опубликованное с правами stream в стране зрителя; noindex, `private, no-store`; переключатель видимости на профиле — при флаге `public_profiles`; регистрируется только при флаге `favorites` (ADR 0056); флаг включён до приёмки L3 по исключению ADR 0057 | — | `favorites`, `APP_ADMIN` | L3 | staging |
| `/account/favorites/privacy` | POST | age gate, Origin/Fetch Metadata, CSRF, лимит; сессия зрителя; включает или выключает показ избранного на публичном профиле (`favorites_public`, по умолчанию выкл.); регистрируется только при флаге `favorites` (ADR 0056) | да | `favorites`, `APP_ADMIN` | L3 | staging |
| `/account/favorites/{slug}` | POST | age gate, Origin/Fetch Metadata, CSRF, лимит 1 запрос/с запас 10 (429 + `Retry-After`); сессия зрителя (нет → 303 `/account/login?next=/anime/{slug}`); переключает избранное опубликованного тайтла; неверный slug / не опубликован — 404; при добавлении и включённом `episode_notifications` создаётся подписка (`anime_follows`, без дубля); удаление подписку не снимает; с списка (`from=list`) — 303 `/account/favorites`, иначе 303 `/anime/{slug}?ok=`; регистрируется только при флаге `favorites` (ADR 0056) | да | `favorites`, `APP_ADMIN` | L3 | staging |
| `/account/oauth/{provider}/start` | POST | age gate, Origin/Fetch Metadata, CSRF, лимит 1 запрос в 5 с на IP (запас 10); одноразовый state (10 мин) + PKCE S256 + nonce, cookie привязки `__Host-hp_oauth` (Lax, 10 мин); 303 на провайдера; регистрируется только при флаге `oauth_login` и ключах провайдера (ADR 0090, 0091) | да | `oauth_login`, `APP_ADMIN`, `APP_OAUTH_*` | L4 | скрыт |
| `/account/oauth/{provider}/callback` | GET | age gate, no-store, `Referrer-Policy: no-referrer`, лимит по IP; state гасится в любом исходе, сверка cookie привязки, провайдера пути (mix-up) и `iss`; серверный обмен кода; вход / начало регистрации / привязка; только 303 (кроме санкции входа) (ADR 0090) | — (state) | `oauth_login`, `APP_ADMIN`, `APP_OAUTH_*` | L4 | скрыт |
| `/account/oauth/{provider}/link` | POST | age gate, Origin/Fetch Metadata, CSRF, лимит по IP; сессия зрителя; текущий пароль или вход через провайдера не старше 10 мин; state хранит зрителя и сессию (ADR 0090) | да | `oauth_login`, `APP_ADMIN`, `APP_OAUTH_*` | L4 | скрыт |
| `/account/oauth/{provider}/unlink` | POST | age gate, Origin/Fetch Metadata, CSRF; сессия зрителя; повторное подтверждение; остаётся пароль или другой провайдер (409) (ADR 0090) | да | `oauth_login`, `APP_ADMIN`, `APP_OAUTH_*` | L4 | скрыт |
| `/account/oauth/complete` | GET | age gate, noindex, no-store; незавершённая регистрация из cookie `__Host-hp_oauth_su` (15 мин), иначе 404 (ADR 0090) | — | `oauth_login`, `APP_ADMIN`, `APP_OAUTH_*` | L4 | скрыт |
| `/account/oauth/complete` | POST | age gate, Origin/Fetch Metadata, CSRF, лимит в PostgreSQL; согласие 18+; аккаунт без пароля, привязка, сессия; адрес приглашения или провайдера (ADR 0090) | да | `oauth_login`, `APP_ADMIN`, `APP_OAUTH_*` | L4 | скрыт |
| `/account/export` | POST | age gate, Origin/Fetch Metadata, CSRF, лимит 1 запрос в 10 с на аккаунт; сессия зрителя (нет → 303 `/account/login`); текущий пароль (неверный → 401, лимит попыток → 429 `Retry-After: 900`); не чаще 1 выгрузки в час на аккаунт (429 `Retry-After: 3600`); ZIP `data.json` + файлы аватара, `Cache-Control: no-store`, `Content-Disposition: attachment`, `nosniff`; факт — в журнал без адреса и IP; регистрируется только при флаге `account_self_service` (ADR 0087) | да | `account_self_service`, `APP_ADMIN` | L4 | staging |
| `/account/delete` | GET | age gate, noindex, `no-store`; страница последствий (нет сессии → 303 `/account/login`; при действующей санкции без формы); регистрируется только при флаге `account_self_service` (ADR 0087, 0088) | да | `account_self_service`, `APP_ADMIN` | L4 | staging |
| `/account/delete` | POST | age gate, `no-store`; Origin/Fetch Metadata, CSRF, лимит, сессия, текущий пароль (401) и слово «удалить» (422), лимит попыток (429), действующая санкция → 403; успех — удаление общей функцией БД, сессии завершены, cookie сброшены, 303 `/account/deleted`; регистрируется только при флаге `account_self_service` (ADR 0087, 0088) | да | `account_self_service`, `APP_ADMIN` | L4 | staging |
| `/account/deleted` | GET | age gate, noindex, `no-store`; страница «Аккаунт удалён», сессия не нужна; регистрируется только при флаге `account_self_service` (ADR 0087) | да | `account_self_service`, `APP_ADMIN` | L4 | staging |
| `/account/watchlist` | GET | age gate; сессия зрителя (нет → 303 `/account/login`); свой список «Буду смотреть» с постерами и ключевой пагинацией (`?before=`, по 24), только опубликованное с правами stream в стране зрителя; noindex, `private, no-store`; переключатель видимости на профиле — при флаге `public_profiles`; регистрируется только при флаге `watchlist` (ADR 0080); флаг включён до приёмки L3 по исключению ADR 0081 | — | `watchlist`, `APP_ADMIN` | L3 | staging |
| `/account/watchlist/privacy` | POST | age gate, Origin/Fetch Metadata, CSRF, лимит; сессия зрителя; включает или выключает показ списка на публичном профиле (`watchlist_public`, по умолчанию выкл.); регистрируется только при флаге `watchlist` (ADR 0080) | да | `watchlist`, `APP_ADMIN` | L3 | staging |
| `/account/watchlist/{slug}` | POST | age gate, Origin/Fetch Metadata, CSRF, лимит 1 запрос/с запас 10 (429 + `Retry-After`); сессия зрителя (нет → 303 `/account/login?next=/anime/{slug}`); переключает тайтл в списке «Буду смотреть»; неверный slug / не опубликован — 404; если по тайтлу уже есть прогресс — 303 с уведомлением, строка не создаётся; с списка (`from=list`) — 303 `/account/watchlist`, иначе 303 `/anime/{slug}?ok=`; регистрируется только при флаге `watchlist` (ADR 0080) | да | `watchlist`, `APP_ADMIN` | L3 | staging |
| `/account/history` | GET | age gate; сессия зрителя (нет → 303 `/account/login`); свои последние просмотры (до 50, только опубликованное), `no-store`, noindex (ADR 0017) | — | `APP_ADMIN` | L3 | staging |
| `/account/history/clear` | POST | age gate, Origin/Fetch Metadata, CSRF; сессия зрителя; удаляет только свой прогресс | да | `APP_ADMIN` | L3 | staging |
| `/account/history/title/{slug}/clear` | POST | age gate, Origin/Fetch Metadata, CSRF; сессия зрителя; удаляет только свой прогресс серий этого тайтла; неверный slug — 404; нет сессии — 303 `/account/login`; с страницы тайтла (`from=title`) — 303 `/anime/{slug}?ok=progress_cleared`, иначе 303 `/account/history?ok=title_cleared`; регистрируется только при флаге `watch_progress` (ADR 0044); флаг включён до приёмки L3 по исключению ADR 0045 | да | `watch_progress`, `APP_ADMIN` | L3 | staging |
| `/account/continue/{episode}` | POST | age gate, Origin/Fetch Metadata, CSRF; сессия зрителя; скрывает карточку «Продолжить просмотр» (`continue_hidden_at`), прогресс и история остаются; новое сохранение прогресса снова показывает карточку; чужая/отсутствующая строка — тот же 303 `/`; неверный номер — 404; нет сессии — 303 `/account/login` (ADR 0030) | да | `APP_ADMIN` | L3 | staging |
| `/account/ratings/{slug}` | POST | age gate, Origin/Fetch Metadata, CSRF; сессия подтверждённого зрителя (нет сессии → 303 `/account/login?next=/anime/{slug}`, адрес не подтверждён → 403); лимит 1 запрос в 3 с на зрителя, запас 10 (429 + `Retry-After`); `score` 1–5 (звёзды) ставит или меняет свою оценку, `score=0` снимает её (иначе 400); владелец только из cookie, `user_id`/`anime_id` в форме игнорируются; тайтл не опубликован, нет действующих прав stream в стране зрителя или неверный slug → 404; успех → 303 `/anime/{slug}#rating`; регистрируется только при флаге `ratings` и аккаунтах зрителей (ADR 0031); флаг включён до приёмки L3 по исключению ADR 0032 | да | `ratings`, `APP_ADMIN` | L3 | staging |
| `/account/watch-prefs` | POST | age gate, Origin/Fetch Metadata, CSRF; сессия зрителя; `remember`/`show_continue` = 1 включает сохранение прогресса и показ блока на главной (ADR 0030); владелец только из cookie | да | `APP_ADMIN` | L3 | staging |
| `/account/follows/{slug}` | POST | age gate, Origin/Fetch Metadata, CSRF; сессия зрителя (нет → 303 `/account/login?next=/anime/{slug}`); переключает подписку на опубликованный тайтл; неверный slug / не опубликован — 404; неподтверждённый может подписаться (письма не уходят, редирект с просьбой подтвердить); успех → 303 `/anime/{slug}`; регистрируется только при флаге `episode_notifications` (ADR 0052); флаг включён до приёмки L3 по исключению ADR 0068 | да | `episode_notifications`, `APP_ADMIN` | L3 | staging |
| `/account/notifications/opt-in` | POST | age gate, Origin/Fetch Metadata, CSRF; сессия зрителя; снимает общий отказ от писем о сериях; успех → 303 `/account`; регистрируется только при флаге `episode_notifications` (ADR 0052); флаг включён до приёмки L3 по исключению ADR 0068 | да | `episode_notifications`, `APP_ADMIN` | L3 | staging |
| `/account/notifications/unsubscribe` | GET | вне возрастного барьера; токен из письма (`?t=`), без входа; неверный/неизвестный токен — одна и та же страница «ссылка недействительна» (без перечисления аккаунта); регистрируется только при флаге `episode_notifications` (ADR 0052); флаг включён до приёмки L3 по исключению ADR 0068 | — | `episode_notifications`, `APP_ADMIN` | L3 | staging |
| `/account/notifications/unsubscribe` | POST | вне возрастного барьера и без CSRF / same-origin: секрет — токен; тело `List-Unsubscribe=One-Click` (RFC 8058) или форма со страницы отключает все письма о сериях; `unfollow=1` дополнительно снимает подписку на этот тайтл; регистрируется только при флаге `episode_notifications` (ADR 0052); флаг включён до приёмки L3 по исключению ADR 0068 | да | `episode_notifications`, `APP_ADMIN` | L3 | staging |
| `/account/notifications` | GET | age gate, no-store, Origin/Fetch Metadata, CSRF-cookie; сессия зрителя (нет → 303 `/account/login?next=%2Faccount%2Fnotifications`); постраничный список уведомлений на сайте (`page` 1–1000, иначе 400), по 20; регистрируется только при флаге `in_app_notifications` (ADR 0092); флаг включён до приёмки L3 по исключению ADR 0093 | — | `in_app_notifications`, `APP_ADMIN` | L4 | staging |
| `/account/notifications/read-all` | POST | age gate, Origin/Fetch Metadata, CSRF; сессия зрителя; лимит частоты; отмечает все непрочитанные уведомления зрителя прочитанными; успех → 303 `/account/notifications?ok=read_all`; регистрируется только при флаге `in_app_notifications` (ADR 0092); флаг включён до приёмки L3 по исключению ADR 0093 | да | `in_app_notifications`, `APP_ADMIN` | L4 | staging |
| `/account/notifications/{id}/read` | POST | age gate, Origin/Fetch Metadata, CSRF; сессия зрителя; лимит частоты; неверный `id` → 404; отмечает прочитанным только своё уведомление (`user_id` из cookie); успех → 303 `/account/notifications?ok=read` (с сохранением `page`); регистрируется только при флаге `in_app_notifications` (ADR 0092); флаг включён до приёмки L3 по исключению ADR 0093 | да | `in_app_notifications`, `APP_ADMIN` | L4 | staging |
| `/account/mutes` | GET | age gate, no-store, Origin/Fetch Metadata, CSRF-cookie; сессия зрителя (нет → 303 `/account/login?next=%2Faccount%2Fmutes`); постраничный список «Скрытые пользователи» (по 20, `page` 1–1000, иначе 400), только публичные поля без почты; регистрируется только при флаге `user_mute` (ADR 0094); флаг включён до приёмки L3 по исключению ADR 0095 | — | `user_mute`, `APP_ADMIN` | L4 | staging |
| `/account/mutes/{id}/unmute` | POST | age gate, Origin/Fetch Metadata, CSRF зрителя; сессия зрителя; лимит частоты; неверный `id` → 404; снимает скрытие только из своего списка (`user_id` из cookie), чужой или отсутствующий `id` ничего не меняет; успех → 303 `/account/mutes?ok=user_unmuted`; регистрируется только при флаге `user_mute` (ADR 0094) | да | `user_mute`, `APP_ADMIN` | L4 | staging |
| `/anime/{slug}/episodes/{n}/comments/{id}/mute` | POST | age gate, Origin/Fetch Metadata, CSRF `_csrf_comments`; подтверждённый зритель (гость → 303 на вход, неподтверждённый → 303 `/account`); лимит частоты; скрывает автора видимого комментария для себя (повтор идемпотентен); свой комментарий → 403; нет комментария или предел 500 → 404/409; успех → 303 на серию `?ok=user_muted#c{id}`; регистрируется только при флагах `user_mute` и `episode_comments` (ADR 0094) | да | `user_mute`, `episode_comments`, `APP_ADMIN` | L4 | staging |
| `/anime/{slug}/episodes/{n}/comments/{id}/unmute` | POST | как mute; снимает скрытие автора комментария; успех → 303 на серию `?ok=user_unmuted#c{id}` | да | `user_mute`, `episode_comments`, `APP_ADMIN` | L4 | staging |
| `/articles/{slug}/comments/{id}/mute` | POST | age gate, Origin/Fetch Metadata, CSRF `_csrf_articles`; подтверждённый зритель; лимит частоты; скрывает автора видимого комментария опубликованной статьи для себя; свой → 403; нет комментария → 404; предел 500 → 409; успех → 303 на статью `?ok=user_muted#c{id}`; регистрируется только при флагах `user_mute` и `articles` (ADR 0094) | да | `user_mute`, `articles`, `APP_ADMIN` | L4 | staging |
| `/articles/{slug}/comments/{id}/unmute` | POST | как mute; снимает скрытие автора комментария; успех → 303 на статью `?ok=user_unmuted#c{id}` | да | `user_mute`, `articles`, `APP_ADMIN` | L4 | staging |
| `/u/{code}/mute` | POST | age gate, no-store, Origin/Fetch Metadata, CSRF `_csrf_profile` (`Path=/u`); сессия зрителя (нет → 303 на вход); лимит частоты; неверный код или не открытый/заблокированный профиль → 404; себя → 403; предел 500 → 303 `?e=limit`; успех → 303 `/u/{code}?ok=user_muted`; регистрируется только при флагах `user_mute` и `public_profiles`; при выключенном `user_mute` — заглушки GET и POST с ответом 404 (ADR 0094) | да | `user_mute`, `public_profiles` | L4 | staging |
| `/u/{code}/unmute` | POST | как mute; снимает скрытие владельца профиля; успех → 303 `/u/{code}?ok=user_unmuted` | да | `user_mute`, `public_profiles` | L4 | staging |
| `/feed` | GET | age gate, `no-store`, `noindex`; лента активности: новые опубликованные серии, видимые комментарии серий и статей, открытое избранное зрителей с открытым профилем, опубликованные статьи (новые сверху); фильтр `kind` = `all`, `episodes`, `comments`, `favorites`, `articles` (иное → 400), `page` 1–1000 по 20 (иное → 400); права `content_rights` по стране посетителя для серий, комментариев серий и избранного; скрытые и удалённые комментарии и заблокированные авторы не показываются; избранное только при `profile_public AND favorites_public`; ссылка на `/u/{код}` только при открытом профиле; при `user_mute` вошедший зритель не видит записи скрытых им пользователей; источники с выключенным флагом пропускаются; без почты и внутренних id; вход не нужен; регистрируется только при флаге `social_feed` и настроенной БД (ADR 0097); флаг включён до приёмки L3 по исключению ADR 0098 | — | `social_feed` | L5 | есть |
| `/account/progress/{episode}` | POST | age gate; Origin обязателен и свой, Sec-Fetch-Site если есть — same-origin; заголовок `X-HP-Progress: 1` или `Content-Type: application/x-www-form-urlencoded` (sendBeacon на pagehide); сессия подтверждённого зрителя (нет или адрес не подтверждён → 403); персонал с MFA — 204 без записи; лимит частоты; только серия, которую можно смотреть (иначе 404); 204, `no-store` (ADR 0017, ADR 0044) | да | `APP_ADMIN` | L3 | staging |
| `/feedback` | GET | age gate; форма обратной связи, `no-store`, noindex; регистрируется только при флаге `feedback` и настроенной БД (ADR 0019); флаг включён до приёмки L3 по исключению ADR 0033 | — | `feedback` | L3 | есть |
| `/feedback` | POST | age gate, Origin/Fetch Metadata, CSRF; проверка полей на сервере (422), лимит 5 за 15 мин с IP в PostgreSQL (429 + `Retry-After`); ответ — номер обращения `FB-XXXXXXXX` (случайный); владелец — только из сессии зрителя; писем не отправляет; флаг включён по ADR 0033 | да | `feedback` | L3 | есть |
| `/admin/feedback` | GET | сессия с подтверждённым TOTP; очередь обращений, фильтры `category`/`state` из allowlist (иное — «все»), `before`/`after` — число ≥ 1, не вместе (иначе 400), по 50 (ADR 0019, 0050) | — | `APP_ADMIN` | L3 | staging |
| `/admin/feedback/{id}` | GET | сессия с подтверждённым TOTP; карточка: тема, текст, почта для ответа, аккаунт, история ответов; несуществующее — 404 | — | `APP_ADMIN` | L3 | staging |
| `/admin/feedback/{id}/state` | POST | сессия с подтверждённым TOTP; `state` = new/closed/spam (иное — 400; `answered` только после письма) + журнал `feedback.state` | да | `APP_ADMIN` | L3 | staging |
| `/admin/feedback/{id}/note` | POST | сессия с подтверждённым TOTP; внутренняя заметка до 2000 символов + журнал `feedback.note` (без текста) | да | `APP_ADMIN` | L3 | staging |
| `/admin/feedback/{id}/reply` | POST | сессия с подтверждённым TOTP; флаг `feedback_replies`; CSRF; ответ письмом (From сайта, Reply-To `APP_CONTACT_EMAIL`), лимит 10/15 мин на сотрудника, журнал `feedback.reply` (без текста и адреса); нет почты или ошибка SMTP — без смены состояния; маршрут есть при включённом флаге (ADR 0050, исключение ADR 0051) | да | `APP_ADMIN` | L3 | staging |
| `/account/progress/{episode}` | POST | age gate; Origin обязателен и свой, Sec-Fetch-Site same-origin, заголовок `X-HP-Progress: 1` (вместо токена формы); сессия подтверждённого зрителя (нет или адрес не подтверждён → 403); лимит частоты; только серия, которую можно смотреть из страны зрителя, как HLS (иначе 404; ADR 0022); 204, `no-store` (ADR 0017) | да | `APP_ADMIN` | L3 | staging |
| `/views/{episode}` | POST | Origin обязателен и свой, Sec-Fetch-Site same-origin, заголовок `X-HP-View: 1`; событие `playing` в плеере (не загрузка страницы); подтверждённый зритель без сессии персонала; серия воспроизводима в стране зрителя; дедупликация раз в сутки UTC; без `APP_VIEW_KEY` — 204 без записи; персонал, гость — 204 без записи; невоспроизводимая серия — 404; `no-store`, noindex (ADR 0040). Регистрируется только при флаге `trending_auto` (включён до приёмки L3 по исключению ADR 0041) | заголовок | `trending_auto` | L4 | есть |
| `/feedback` | GET | все | — | `feedback` | L3 | есть |
| `/feedback` | POST | все | да | `feedback` | L3 | есть |
| `/articles` | GET | age gate; только подтверждённый зритель (гость → 303 `/account/login?next=…` до поиска слага, неподтверждённый → 303 `/account`); фильтры `year` (год UTC) и `anime` (слаг тайтла), `page` 1–500 (неверное значение → 400); пустой список — 200; `noindex`, `no-store`; не входит в sitemap (ADR 0001); лимит частоты списка как у каталога, если задан ListLimiter; регистрируется при флаге `articles`, аккаунтах зрителей и `APP_ADMIN` (ADR 0034); флаг включён до приёмки L3 по исключению ADR 0035 | — | `articles`, `APP_ADMIN` | L4 | staging |
| `/articles/{slug}` | GET | age gate; только подтверждённый зритель (как `/articles`); опубликованная и `published_at <= now()` — 200, карточка связанного тайтла если есть; черновик, расписание в будущем, архив, отсутствие и неверный слаг — одинаковый 404; `noindex`, `no-store`; не в sitemap | — | `articles`, `APP_ADMIN` | L4 | staging |
| `/articles/{slug}/comments` | POST | age gate, Origin/Fetch Metadata, CSRF `_csrf_articles`; подтверждённый зритель; тело 3–2000 символов (иначе 422); ответ одного уровня (`parent`); лимит 5 за 15 мин (429); успех → 303 на статью | да | `articles`, `APP_ADMIN` | L4 | staging |
| `/articles/{slug}/comments/{id}/edit` | POST | как комментарий; только свой комментарий в течение 15 минут (иначе 403); успех → 303 | да | `articles`, `APP_ADMIN` | L4 | staging |
| `/articles/{slug}/comments/{id}/delete` | POST | как комментарий; мягкое удаление своего комментария; успех → 303 | да | `articles`, `APP_ADMIN` | L4 | staging |
| `/articles/{slug}/comments/{id}/report` | POST | как комментарий; причина из allowlist (`spam`/`abuse`/`spoiler`/`other`), пояснение до 500; жалоба в очередь `comment_reports`; одна открытая на цель; лимит 5/15 мин; успех → 303 (ADR 0036) | да | `articles`, `APP_ADMIN` | L4 | staging |
| `/articles/{slug}/like` | POST | age gate, CSRF, подтверждённый зритель; переключатель отметки «нравится» (одна на зрителя); лимит 10 за 3 с (429); невидимая статья → 404; успех → 303 | да | `articles`, `APP_ADMIN` | L4 | staging |
| `/articles/{slug}/bookmark` | POST | как лайк; переключатель закладки; успех → 303 | да | `articles`, `APP_ADMIN` | L4 | staging |
| `/account/bookmarks` | GET | age gate, CSRF зрителя; только подтверждённый зритель; список закладок статей, виден только владельцу (ADR 0034) | — | `articles`, `APP_ADMIN` | L4 | staging |
| `/admin/articles` | GET | сессия с MFA; только Admin (`CapArticles`); список, фильтр `status`/`q`/`page`; модератору 403 | — | `APP_ADMIN`, `articles` | L4 | staging |
| `/admin/articles/new` | GET | сессия с MFA; только Admin; форма новой статьи (черновик) | — | `APP_ADMIN`, `articles` | L4 | staging |
| `/admin/articles` | POST | сессия с MFA; только Admin; CSRF; создание черновика (неверные поля → 422, занятый слаг → 409) | да | `APP_ADMIN`, `articles` | L4 | staging |
| `/admin/articles/{id}` | GET | сессия с MFA; только Admin; форма правки и предпросмотр Markdown; нет записи → 404 | — | `APP_ADMIN`, `articles` | L4 | staging |
| `/admin/articles/{id}` | POST | сессия с MFA; только Admin; CSRF; сохранение полей без смены статуса | да | `APP_ADMIN`, `articles` | L4 | staging |
| `/admin/articles/{id}/publish` | POST | сессия с MFA; только Admin; CSRF; публикация сейчас (`published_at = now()`) | да | `APP_ADMIN`, `articles` | L4 | staging |
| `/admin/articles/{id}/schedule` | POST | сессия с MFA; только Admin; CSRF; `published_at` UTC; видимость с наступлением времени, без cron | да | `APP_ADMIN`, `articles` | L4 | staging |
| `/admin/articles/{id}/archive` | POST | сессия с MFA; только Admin; CSRF; снятие в архив (статья перестаёт быть видна) | да | `APP_ADMIN`, `articles` | L4 | staging |
| `/admin/articles/{id}/draft` | POST | сессия с MFA; только Admin; CSRF; возврат в черновик | да | `APP_ADMIN`, `articles` | L4 | staging |
| `/admin/articles/{id}/revisions` | GET | сессия с MFA; только Admin; история правок | — | `APP_ADMIN`, `articles` | L4 | staging |
| `/admin/articles/{id}/revisions/{rid}` | GET | сессия с MFA; только Admin; просмотр снимка (санитизированный Markdown) | — | `APP_ADMIN`, `articles` | L4 | staging |
| `/admin/articles/{id}/revisions/{rid}/restore` | POST | сессия с MFA; только Admin; CSRF; восстановление текста, статус и дата публикации не меняются | да | `APP_ADMIN`, `articles` | L4 | staging |
| `/admin/article-comments` | GET | сессия с MFA; Admin и Moderator (`CapModeration`); очередь комментариев к статьям, фильтры `reported`/`hidden`/`deleted` (ADR 0036) | — | `APP_ADMIN`, `articles` | L4 | staging |
| `/admin/article-comments/{id}/hide` | POST | сессия с MFA; `CapModeration`; CSRF; скрыть комментарий | да | `APP_ADMIN`, `articles` | L4 | staging |
| `/admin/article-comments/{id}/unhide` | POST | сессия с MFA; `CapModeration`; CSRF; снова показать | да | `APP_ADMIN`, `articles` | L4 | staging |
| `/admin/article-comments/{id}/delete` | POST | сессия с MFA; `CapModeration`; CSRF; мягкое удаление | да | `APP_ADMIN`, `articles` | L4 | staging |
| `/anime/{slug}/episodes/{n}/comments` | POST | age gate, Origin/Fetch Metadata, CSRF `_csrf_comments` (Path=/anime); подтверждённый зритель с правами на просмотр серии; тело 3–2000; ответ одного уровня; лимит 5/15 мин; без прав — 404; успех → 303 (ADR 0036) | да | `episode_comments`, `APP_ADMIN` | L4 | staging |
| `/anime/{slug}/episodes/{n}/comments/{id}/edit` | POST | как комментарий; только свой в течение 15 минут (иначе 403) | да | `episode_comments`, `APP_ADMIN` | L4 | staging |
| `/anime/{slug}/episodes/{n}/comments/{id}/delete` | POST | как комментарий; мягкое удаление своего | да | `episode_comments`, `APP_ADMIN` | L4 | staging |
| `/anime/{slug}/episodes/{n}/comments/{id}/report` | POST | как комментарий; причина из allowlist, пояснение до 500; одна открытая жалоба на цель | да | `episode_comments`, `APP_ADMIN` | L4 | staging |
| `/account/appeals/{id}` | GET | age gate, CSRF зрителя; вошедший зритель; форма апелляции на свою действующую санкцию; чужая или снятая — 404 (ADR 0036) | — | `APP_ADMIN` | L4 | staging |
| `/account/appeals/{id}` | POST | то же; CSRF; одна апелляция на санкцию; тело 3–2000; успех → 303 `/account` | да | `APP_ADMIN` | L4 | staging |
| `/admin/episode-comments` | GET | сессия с MFA; `CapModeration`; очередь комментариев к сериям, фильтры visible/reported/hidden/deleted | — | `APP_ADMIN`, `episode_comments` | L4 | staging |
| `/admin/episode-comments/{id}/hide` | POST | сессия с MFA; `CapModeration`; CSRF; скрыть | да | `APP_ADMIN`, `episode_comments` | L4 | staging |
| `/admin/episode-comments/{id}/unhide` | POST | сессия с MFA; `CapModeration`; CSRF; вернуть | да | `APP_ADMIN`, `episode_comments` | L4 | staging |
| `/admin/episode-comments/{id}/delete` | POST | сессия с MFA; `CapModeration`; CSRF; мягкое удаление | да | `APP_ADMIN`, `episode_comments` | L4 | staging |
| `/admin/reports` | GET | сессия с MFA; `CapModeration`; очередь жалоб, фильтр `status` | — | `APP_ADMIN`, `moderation` | L4 | staging |
| `/admin/reports/{id}` | GET | сессия с MFA; `CapModeration`; карточка жалобы (без почты зрителя) | — | `APP_ADMIN`, `moderation` | L4 | staging |
| `/admin/reports/{id}/resolve` | POST | сессия с MFA; `CapModeration`; CSRF; разобрать + журнал | да | `APP_ADMIN`, `moderation` | L4 | staging |
| `/admin/reports/{id}/reject` | POST | сессия с MFA; `CapModeration`; CSRF; отклонить + журнал | да | `APP_ADMIN`, `moderation` | L4 | staging |
| `/admin/sanctions` | GET | сессия с MFA; `CapModeration`; список санкций (никнейм, без почты) | — | `APP_ADMIN`, `moderation` | L4 | staging |
| `/admin/sanctions/new` | GET | сессия с MFA; `CapModeration`; форма новой санкции | — | `APP_ADMIN`, `moderation` | L4 | staging |
| `/admin/sanctions` | POST | сессия с MFA; `CapModeration`; CSRF; запрет входа и бессрочная — свежий TOTP; журнал `sanction.issue` | да | `APP_ADMIN`, `moderation` | L4 | staging |
| `/admin/sanctions/{id}` | GET | сессия с MFA; `CapModeration`; карточка санкции | — | `APP_ADMIN`, `moderation` | L4 | staging |
| `/admin/sanctions/{id}/revoke` | POST | сессия с MFA; `CapModeration`; CSRF; снять + журнал `sanction.revoke` | да | `APP_ADMIN`, `moderation` | L4 | staging |
| `/admin/appeals` | GET | сессия с MFA; `CapModeration`; очередь апелляций | — | `APP_ADMIN`, `moderation` | L4 | staging |
| `/admin/appeals/{id}` | GET | сессия с MFA; `CapModeration`; карточка апелляции | — | `APP_ADMIN`, `moderation` | L4 | staging |
| `/admin/appeals/{id}/approve` | POST | сессия с MFA; `CapModeration`; CSRF; удовлетворить и снять санкцию; модератор не решает свою; журнал | да | `APP_ADMIN`, `moderation` | L4 | staging |
| `/admin/appeals/{id}/reject` | POST | сессия с MFA; `CapModeration`; CSRF; отклонить с заметкой; журнал | да | `APP_ADMIN`, `moderation` | L4 | staging |
| `/top` | GET | все | — | `ratings` | L4 | скрыт |
| `/lang` | GET | все (в т.ч. без возрастного cookie): ставит cookie `lang` (`ru`/`en`) и перенаправляет на локальный `next` (ADR 0038); явно межсайтовый запрос (`Sec-Fetch-Site: cross-site/same-site`) ничего не меняет, язык в аккаунте не пишется (ADR 0070). Без флага `i18n_en` cookie не ставится, ответ всегда ведёт себя как русский. `noindex`, `no-store`, `Vary: Cookie`. Префикса `/en/` нет. | — | `i18n_en` | L4 | есть |
| `/lang` | POST | то же, что GET `/lang` (форма переключателя языка), но только со своего сайта: `Sec-Fetch-Site` → `Origin` → `Referer`, иначе 403 (ADR 0070); язык зрителя сохраняется в аккаунте. | — | `i18n_en` | L4 | есть |

Статусы: `есть` — зарегистрирован; `staging` — L2, регистрируется только при `APP_ADMIN=true` (закрытый staging, ADR 0005; при включённом флаге `auth_ui` в шапке кнопка «Войти», иначе вход по прямой ссылке `/account/login`); `план` — L1, ещё не реализован; `скрыт` — уровень выше текущего или флаг выключен, регистрировать нельзя.

## Ответы по состояниям сущности (L1)

«Скрыт» = `draft` или любая будущая непубличная запись. Скрытая и несуществующая сущность неотличимы: одинаковый 404, одинаковое тело, без подсказок (playback.md). Черновики не попадают в списки, счётчики и sitemap.

| Маршрут | Параметры пути / запроса | Существует (published) | Скрыт (draft) | Не существует | Некорректный ввод |
|---|---|---|---|---|---|
| `/` | — | 200 | — | — | — |
| `/age` GET | `next` (локальный путь) | 200 форма | — | — | `next` не локальный → игнор, `/` |
| `/age` POST | `confirm=yes`, `next`, CSRF | 303 на `next`, cookie ~30 дн. (ADR 0001) | — | — | без CSRF → 403; без confirm → 200 форма снова |
| `/catalog` | см. allowlist | 200 (список может быть пуст) | не показывается | — | неизвестный параметр игнорируется; неверное значение → 400 |
| `/search` | `q` + allowlist | 200 (пусто → 200 «ничего не найдено») | не ищется | — | `q` > 100 символов → 400 |
| `/genres` | — | 200, счётчики только по published | — | — | — |
| `/genres/{slug}` | `slug` `^[a-z0-9-]{1,64}$`, `page` | 200 | — | 404 | неверный slug → 404 |
| `/years/{year}` | `year` 1950…2100, `page` | 200 (пусто → 200) | — | — | вне диапазона / не число → 404 |
| `/anime/{slug}` | `slug` `^[a-z0-9-]{1,128}$` | 200 | 404 | 404 | неверный slug → 404 |
| `/anime/{slug}/episodes/{n}` | `n` 1…10000 | 200, только метаданные (обложка тайтла, название, дата, соседние серии), без видео и без упоминания будущего видео | 404 (эпизод или тайтл draft) | 404 | не число → 404 |
| `/help`, `/privacy`, `/terms` | — | 200 статика | — | — | — |
| `/robots.txt` | — | 200 text/plain: `Allow` только `/help`, `/privacy`, `/terms`, остальное `Disallow: /` (ADR 0001) | — | — | — |
| `/sitemap.xml` | — | 200 XML: только `/help`, `/privacy`, `/terms`; тайтлы и эпизоды не включаются, пока каталог за age gate | исключён | — | — |
| `/manifest.webmanifest`, `/sw.js` | — | 200, noindex; флаг `pwa` выключен → 404 | — | — | — |
| `/offline` | `hl` (`ru` или `en`, необязательно) | 200 «Нет сети», noindex, публичный короткий кэш; флаг выключен → 404 | — | — | — |
| любой маршрут из «скрыт» | — | 404 | — | — | — |
| неизвестный путь | — | 404 | — | — | — |
| метод не разрешён | — | 405 | — | — | — |
| `/` и страницы за age gate без cookie | — | 303 на `/age?next=…` | — | — | — |

`/livez` → 200 (без БД); `/readyz` → 200 или 503 без деталей ошибки (ping PostgreSQL ≤ 2 с). Оба — `Cache-Control: no-store`, `X-Robots-Tag: noindex` (ADR 0024).

`/metrics` в публичном роутере нет (без cookie 303, с cookie 404). Метрики — отдельный listener `APP_METRICS_ADDR` только на loopback IP (по умолчанию выключен), GET/HEAD `/metrics`, прочее 404; pprof/debug нет (ADR 0024).

БД недоступна или схема не применена: `/` → 200 с пустыми блоками (ошибка только в лог), `/readyz` → 503.

Age gate (срез 7): cookie `age_ok` (HttpOnly, SameSite=Lax, Secure вне dev, 30 дней). Вне барьера: `/livez`, `/readyz`, `/static/*`, `/age`, `/help`, `/privacy`, `/terms`, `/robots.txt`, `/sitemap.xml`, при флаге `pwa` — `/sw.js`, `/manifest.webmanifest`, `/offline` (ADR 0048). Без cookie GET/HEAD → 303 `/age?next=<локальный путь>`, прочие методы → 403. CSRF на `/age`: cookie `_csrf` (Path=/age, SameSite=Strict), поле `_csrf`; неверный/отсутствующий → 403. `next` — только локальный путь, иначе `/`. На `/genres/{slug}` жанр задаётся путём (параметр `genre` игнорируется); `/years/{year}` аналогично.

HEAD обслуживается для всех GET-маршрутов тем же обработчиком без тела ответа (отдельных строк в реестре не требует).

## Allowlist параметров каталога и поиска

Источник истины в коде: `internal/catalog/params.go`; тест сверяет его с этой таблицей. Всё, что не в списке, игнорируется. Значения вне перечня, а также повтор параметра (`?page=1&page=2`) → 400, кроме `genre`, `exclude` и `studio` (несколько значений, до 10). `/search` без `q` — 200 с формой, без запроса к БД.

| Параметр | Маршруты | Тип / допустимые значения | По умолчанию |
|---|---|---|---|
| `q` | `/catalog`, `/search` | строка 1…100 символов, обрезка пробелов; поиск по названию (ILIKE, спецсимволы `%` `_` экранируются) | — |
| `genre` | `/catalog`, `/search` | один или несколько slug жанра `^[a-z0-9]+(-[a-z0-9]+)*$` (до 64, до 10 значений, OR); повтор ключа допустим (ADR 0046); на `/genres/{slug}` задаётся путём | — |
| `exclude` | `/catalog`, `/search`, `/genres/{slug}`, `/years/{year}` | slug исключаемых жанров, тот же формат, до 10, NOT ANY; пересечение с `genre` → 400; параметр только при флаге `catalog_filters` (выключен — игнорируется) | — |
| `studio` | `/catalog`, `/search`, `/genres/{slug}`, `/years/{year}` | slug студии, тот же формат, до 10, OR; при выключенном `catalog_filters` игнорируется | — |
| `year` | `/catalog`, `/search` | целое 1950…2100 (точный год); не сочетается с `year_from`/`year_to` (иначе 400); на `/years/{year}` задаётся путём | — |
| `year_from` | `/catalog`, `/search`, `/genres/{slug}` | целое 1950…2100, нижняя граница; `from > to` → 400; при выключенном `catalog_filters` игнорируется | — |
| `year_to` | `/catalog`, `/search`, `/genres/{slug}` | целое 1950…2100, верхняя граница; при выключенном `catalog_filters` игнорируется | — |
| `kind` | `/catalog`, `/search` | `tv`, `movie`, `ova`, `ona` | — |
| `status` | `/catalog`, `/search` | статус выхода: `announced`, `ongoing`, `completed`, `paused`, `cancelled` | — |
| `sort` | `/catalog`, `/search`, `/genres/{slug}`, `/years/{year}` | `new`, `year`, `title`, `rating`, `popular` (см. ниже) | `new` |
| `page` | все списки | целое 1…500 | `1` |

Размер страницы фиксирован на сервере: 24, верхний лимит 48; параметра `per_page` нет. Сортировка `rating` («По оценкам») — при флаге `ratings` (ADR 0031): тайтлы от 3 оценок — по средней, затем по числу оценок, затем `published_at DESC, id DESC`; остальные после них в порядке «Новые». При выключенном флаге `sort=rating` принимается и подменяется на `new` (200, не 400). Сортировка `popular` («По популярности») — при флаге `popular_sort` (ADR 0058): сумма уникальных просмотров `anime_view_daily` за последние 30 календарных суток UTC (включая сегодня), затем `published_at DESC, id DESC`; тайтлы без просмотров за окно — после них, с тем же разрывом ничьих. Каталог по-прежнему не фильтруется по территориальным правам. При выключенном флаге `sort=popular` принимается и подменяется на `new` (200, не 400).

**Роли (ADR 0027, принят).** Две роли персонала: Admin и Moderator (`admin_users.role`). Право проверяется на сервере для каждого маршрута `/admin/*` с подтверждённым вторым фактором по таблице `internal/server/admin_roles.go` (метод + шаблон пути); маршрут без записи — только Admin (fail-closed), полноту таблицы проверяет `TestAdminRouteCapsComplete`. Модератору запрещены (403 + `WARN` в логе): учётки зрителей (`/admin/viewers*` — почта, приглашения, отключение `disabled`, выгрузка сессий), подтверждение прав (`/admin/rights/{id}/approve` и новая запись сразу `approved`), персонал (`/admin/staff`), редактор статей (`/admin/articles*`); разрешены очереди комментариев, жалоб, санкций и апелляций (`CapModeration`, ADR 0036). Выключатели (`APP_PLAYBACK`, `APP_PUBLICATION`, `MEDIA_PROCESSING`, `MEDIA_UPLOADS`) — только в окружении, маршрутов нет, право `kill_switch` зарезервировано. Отрицательные проверки — `TestModeratorRouteMatrix`, `TestModeratorRealStack`. При `APP_ADMIN_PASSKEY_REQUIRED=true` учётка с ключом входит только по ключу; без ключа — резервный TOTP с короткой сессией (`auth_method=totp_fallback`, `APP_ADMIN_FALLBACK_TTL`, по умолчанию 1 ч).
