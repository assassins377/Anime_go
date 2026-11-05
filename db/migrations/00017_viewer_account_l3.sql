-- L3, этап 1: никнейм зрителя и управление своими сессиями (docs/adr/0016-viewer-account-l3.md).
-- Никнейм необязателен, уникален без учёта регистра, виден только владельцу (публичных профилей в L3 нет).
-- У сессии появляется непрозрачный номер (для формы «завершить») и короткая метка устройства
-- («Firefox · Linux»), полный User-Agent и IP не хранятся.
-- +goose Up
ALTER TABLE viewer_users
  ADD COLUMN nickname text CHECK (nickname IS NULL OR (char_length(nickname) BETWEEN 3 AND 24 AND nickname = btrim(nickname)));
CREATE UNIQUE INDEX viewer_users_nickname_key ON viewer_users (lower(nickname)) WHERE nickname IS NOT NULL;

ALTER TABLE viewer_sessions
  ADD COLUMN id bigint NOT NULL GENERATED ALWAYS AS IDENTITY,
  ADD COLUMN device text NOT NULL DEFAULT '' CHECK (char_length(device) <= 60);
ALTER TABLE viewer_sessions ADD CONSTRAINT viewer_sessions_id_key UNIQUE (id);

GRANT UPDATE (nickname) ON viewer_users TO goanime_app;

-- +goose Down
REVOKE UPDATE (nickname) ON viewer_users FROM goanime_app;
ALTER TABLE viewer_sessions DROP COLUMN device, DROP COLUMN id;
DROP INDEX viewer_users_nickname_key;
ALTER TABLE viewer_users DROP COLUMN nickname;
