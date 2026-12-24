-- +goose Up
-- Пользовательский mute (ADR 0094, флаг user_mute): зритель скрывает для себя комментарии другого зрителя
-- в сериях и статьях. Действует только для того, кто скрыл; скрытый зритель не уведомляется.
-- Удаление любого из двух аккаунтов удаляет запись каскадом.

CREATE TABLE viewer_mutes (
  user_id       bigint NOT NULL REFERENCES viewer_users (id) ON DELETE CASCADE,
  muted_user_id bigint NOT NULL REFERENCES viewer_users (id) ON DELETE CASCADE,
  created_at    timestamptz NOT NULL DEFAULT now(),
  PRIMARY KEY (user_id, muted_user_id),
  CONSTRAINT viewer_mutes_not_self CHECK (user_id <> muted_user_id)
);
CREATE INDEX viewer_mutes_muted_idx ON viewer_mutes (muted_user_id);

REVOKE ALL ON viewer_mutes FROM PUBLIC;
GRANT SELECT, INSERT, DELETE ON viewer_mutes TO goanime_app;

-- +goose Down
DROP TABLE IF EXISTS viewer_mutes;
