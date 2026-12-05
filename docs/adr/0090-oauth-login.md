# ADR 0090. Вход зрителей через Google, Яндекс ID и VK ID

- Дата: 2026-12-05
- Статус: принято (решение владельца 2026-12-05: «Делай все три: Google, Яндекс и VK ID»; умолчания 1–6 из отчёта приняты). Юрист текст не проверял.
- Связано: [ADR 0014](0014-viewer-accounts.md), [ADR 0018](0018-open-registration.md), [ADR 0036](0036-moderation.md), [ADR 0087](0087-account-self-service.md), флаг — [ADR 0091](0091-oauth-login-flag-exception.md), спецификация `docs/spec/L4.md` (OAuth/OIDC).

## Решение

**Провайдеры и ключи.** Пакет `internal/oauth`. Провайдер включён, только если в окружении есть его ключи (`/root/goanime-oauth.env`, root, 0600; `goanime.service` → `EnvironmentFile=-/root/goanime-oauth.env`): `APP_OAUTH_GOOGLE_CLIENT_ID` + `APP_OAUTH_GOOGLE_CLIENT_SECRET`, `APP_OAUTH_YANDEX_CLIENT_ID` + `APP_OAUTH_YANDEX_CLIENT_SECRET`, `APP_OAUTH_VK_CLIENT_ID` (VK ID — публичный клиент с PKCE, секрет не нужен). Частично заданный провайдер — ошибка запуска. Без ключей нет кнопки и маршрутов. Redirect URI = `APP_BASE_URL` + `/account/oauth/{google|yandex|vk}/callback`.

- **Google** — OpenID Connect: discovery `https://accounts.google.com/.well-known/openid-configuration` (кэш сутки; issuer обязан быть Google, S256 в `code_challenge_methods_supported`), scope `openid email`, `id_token` проверяется самим приложением на стандартной библиотеке: только `RS256`, ключ по `kid` из JWKS (кэш 6 ч, обновление при неизвестном `kid` не чаще раза в минуту), `iss` ∈ {`https://accounts.google.com`, `accounts.google.com`}, `aud` содержит наш client_id (при нескольких `aud` или при `azp` — `azp` наш), `exp`/`iat` с допуском 2 мин, `nonce` равен сохранённому, `sub` по формату. Адрес подтверждён по `email_verified`.
- **Яндекс ID** — `oauth.yandex.ru/authorize` с `code_challenge` S256, scope `login:email`; обмен кода на `oauth.yandex.ru/token` (client_id/secret в Basic, `code_verifier`); данные — `login.yandex.ru/info?format=json` с `Authorization: OAuth`. Проверка: `client_id` ответа равен нашему (аналог audience). `default_email` считается подтверждённым Яндексом (решение владельца).
- **VK ID** — OAuth 2.1 `id.vk.ru/authorize` (PKCE S256 обязателен, scope `email`); возврат с `code`, `state`, `device_id`; обмен на `id.vk.ru/oauth2/auth` с `code_verifier`, `device_id`, `state` — `state` ответа обязан совпасть; данные — `id.vk.ru/oauth2/user_info`; `user_id` токена и данных обязан совпасть. Адрес VK не считается подтверждённым.

**State, PKCE, nonce, replay, mix-up.** Таблица `oauth_states` (миграция 00047): ключ — sha256(state), 32 случайных байта; `code_verifier` и `nonce` — по 32 случайных байта; срок 10 минут. Начало входа — только POST с CSRF и проверкой Origin/Fetch Metadata. Браузер получает cookie привязки `__Host-hp_oauth` (HttpOnly, Secure, SameSite=Lax, 10 мин; в БД только хеш). Возврат: строка state гасится `DELETE … RETURNING` в любом исходе (повтор того же URL — отказ), затем сверяются cookie привязки, провайдер пути (у каждого провайдера свой redirect URI — защита от mix-up), срок, параметр `iss` (RFC 9207; для Google — только Google, для остальных присланный `iss` — отказ). Обмен кода только на сервере, ответ ограничен 1 МБ, редиректы не следуются, тела ошибок провайдера не логируются. Лимит старта и возврата — 1 запрос в 5 с на IP, запас 10 (429 + `Retry-After`). Страница возврата ничего не рисует: только 303 (VK ID требует, чтобы на ней не было скриптов и встроенного контента); `Referrer-Policy: no-referrer`.

**Привязка аккаунтов.** Таблица `viewer_oauth_identities` (провайдер, `subject`, адрес у провайдера, даты), уникальны (провайдер, subject) и (зритель, провайдер). Правила:

1. Автоматической привязки по адресу нет (ни по подтверждённому, ни по неподтверждённому): если адрес провайдера уже есть у аккаунта (в том числе неподтверждённого — защита от pre-hijacking), вход отказывает с подсказкой «войдите паролем и привяжите в настройках».
2. Привязка — только из своей сессии: POST `/account/oauth/{p}/link` с CSRF и повторным подтверждением; state хранит id зрителя и хеш сессии, на возврате сессия обязана быть той же.
3. Повторное подтверждение (привязка, отвязка, выгрузка, удаление): текущий пароль (лимит 5 за 15 мин, как ADR 0087); у аккаунта без пароля — вход через провайдера не раньше чем 10 минут назад (`ErrReauthStale` → «выйдите и войдите заново»).
4. Отвязка оставляет хотя бы один способ входа (пароль или другой провайдер).
5. Повторная открытая регистрация неподтверждённого адреса (ADR 0018) снимает привязки прежнего владельца.

**Новый аккаунт.** Если внешний аккаунт не привязан: по приглашению (cookie ссылки приглашения на момент старта; адрес аккаунта — адрес приглашения, приглашение гасится) или при `open_registration` (адрес провайдера). Затем страница `/account/oauth/complete` (одноразовый токен в `__Host-hp_oauth_su`, 15 мин): согласие 18+ с условиями и политикой — как при обычной регистрации. Аккаунт создаётся без пароля (`viewer_users.password_set = false`, случайный хеш; вход по паролю закрыт), адрес подтверждён, если его подтвердил провайдер или приглашение; иначе (VK ID) — письмо со ссылкой подтверждения, до подтверждения видео закрыто (ADR 0018). Пароль можно задать позже по ссылке «Забыли пароль?» (`password_set` становится true).

**Персонал, санкции.** Персонал — отдельная таблица `admin_users`: вход через провайдеров создаёт и открывает только сессии зрителей; вход в админку остаётся паролем + TOTP/ключом доступа. Блокировка и санкция «вход» действуют так же, как при входе паролем (санкция — страница входа с причиной и сроком).

**Данные и журнал.** Выгрузка (ADR 0087) — раздел `oauth_identities` (провайдер, subject, адрес, даты) и `profile.password_set`. Удаление — каскадом (`ON DELETE CASCADE`), функция `delete_viewer_accounts` не менялась. Журнал `admin_audit_log`: `viewer.oauth_signup`, `viewer.oauth_link`, `viewer.oauth_unlink` (исполнитель `viewer:self`, только провайдер — без адреса и IP). Устаревшие строки state и незавершённых регистраций удаляются при создании новых.

## Последствия

- Схема 47: колонка `viewer_users.password_set`, таблицы `viewer_oauth_identities`, `oauth_states`, `oauth_pending_signups`. Откат: `goose down`.
- Маршруты (только при флаге и ключах провайдера): `POST /account/oauth/{p}/start|link|unlink`, `GET /account/oauth/{p}/callback`, `GET|POST /account/oauth/complete`.
- Что создаёт владелец в консолях провайдеров — `docs/runbooks/oauth-login.md`.

## Проверки

`internal/oauth` (подставные провайдеры, ключ RSA теста): подпись, `alg`, неизвестный `kid`, `iss`, `aud`/`azp`, `exp`, `nonce`, client_id Яндекса, `state` и `user_id` VK, настройка из окружения. `TestViewerOAuth` (migtest, настоящая БД под `goanime_app`): чужой браузер, mix-up, повтор state, срок, вход, санкция, отказ по занятому адресу, приглашение, привязка из сессии и чужой сессии, отвязка последнего способа, пароль у аккаунта без пароля, свежесть, выгрузка, каскад удаления, повторная открытая регистрация. `TestOAuth*` (server): флаг выключен или нет ключей — нет маршрутов и кнопок; полный проход входа с подставным Google; неверный state, повтор возврата, mix-up, `iss`.
