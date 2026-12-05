# Вход через Google, Яндекс ID и VK ID (ADR 0090)

Провайдер включается только ключами. Без файла ключей кнопок и маршрутов нет.

## Что создать в консолях провайдеров

| Провайдер | Где | Тип приложения | Redirect URI | Доступ (scope) | Переменные |
|---|---|---|---|---|---|
| Google | Google Cloud Console → APIs & Services → Credentials → OAuth client ID | Web application; экран согласия: домен `lainlinux.ru`, ссылки на `/privacy` и `/terms` | `https://lainlinux.ru/account/oauth/google/callback` | `openid`, `email` | `APP_OAUTH_GOOGLE_CLIENT_ID`, `APP_OAUTH_GOOGLE_CLIENT_SECRET` |
| Яндекс ID | oauth.yandex.ru → «Создать приложение» → веб-сервисы | Веб-сервис | `https://lainlinux.ru/account/oauth/yandex/callback` | «Доступ к адресу электронной почты» (`login:email`) | `APP_OAUTH_YANDEX_CLIENT_ID`, `APP_OAUTH_YANDEX_CLIENT_SECRET` |
| VK ID | id.vk.ru → кабинет VK ID для бизнеса → приложение | Web; базовый домен `lainlinux.ru` | доверенный Redirect URL `https://lainlinux.ru/account/oauth/vk/callback` | Почта (`email`) | `APP_OAUTH_VK_CLIENT_ID` (только ID приложения; секрет не нужен) |

## Установка ключей на сервере

1. Значения передаются только через защищённую форму, не в чат и не в git.
2. Файл `/root/goanime-oauth.env`, владелец root, права 0600; строки `ИМЯ=значение`. Провайдер без строк — выключен; заданный наполовину (id без секрета) — сервис не стартует (`journalctl -u goanime`: «oauth: неполная настройка провайдера»).
3. `systemctl restart goanime`. В журнале: `вход через провайдеров providers=[...]` (значения ключей не выводятся).
4. Проверка: на `/account/login` появилась кнопка; вход реальным аккаунтом делает владелец сам.

## Откат

Удалить строки провайдера из файла и `systemctl restart goanime` — кнопка и маршруты исчезают. Все сразу — `oauth_login.default: false` в `config/flags.yaml`. Привязки остаются в БД; зрители без пароля задают его через «Забыли пароль?».

## Ротация секрета

Создать новый секрет в консоли, заменить строку в файле, перезапустить, удалить старый секрет в консоли.
