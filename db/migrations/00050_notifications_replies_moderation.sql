-- +goose Up
-- Расширение уведомлений на сайте (ADR 0096, флаг in_app_notifications): ответы на комментарии к сериям и статьям,
-- санкции (вынесена / снята) и решения по апелляциям. Существующие строки episode_published не меняются.
-- Текст комментариев, причины и заметки модераторов, их личности и данные жалобщиков здесь не хранятся:
-- страница собирает сообщение и ссылку из структурированных ссылок на объекты.

ALTER TABLE viewer_notifications ALTER COLUMN anime_id DROP NOT NULL;

ALTER TABLE viewer_notifications
  ADD COLUMN comment_id         bigint REFERENCES episode_comments (id) ON DELETE SET NULL,
  ADD COLUMN article_id         bigint REFERENCES articles (id) ON DELETE CASCADE,
  ADD COLUMN article_comment_id bigint REFERENCES article_comments (id) ON DELETE SET NULL,
  ADD COLUMN sanction_id        bigint REFERENCES viewer_sanctions (id) ON DELETE CASCADE,
  ADD COLUMN appeal_id          bigint REFERENCES sanction_appeals (id) ON DELETE CASCADE;

ALTER TABLE viewer_notifications DROP CONSTRAINT viewer_notifications_kind_check;
ALTER TABLE viewer_notifications ADD CONSTRAINT viewer_notifications_kind_check CHECK (kind IN (
  'episode_published',
  'episode_comment_reply',
  'article_comment_reply',
  'moderation_sanction',
  'moderation_sanction_revoked',
  'moderation_appeal_approved',
  'moderation_appeal_rejected'
));

-- Согласованность вида и ссылок: у новых серий и ответов к сериям есть anime_id, у ответов к статьям — article_id,
-- у санкций — sanction_id, у решений по апелляциям — appeal_id.
ALTER TABLE viewer_notifications ADD CONSTRAINT viewer_notifications_kind_refs_chk CHECK (
  (kind IN ('episode_published', 'episode_comment_reply') AND anime_id IS NOT NULL) OR
  (kind = 'article_comment_reply' AND article_id IS NOT NULL) OR
  (kind IN ('moderation_sanction', 'moderation_sanction_revoked') AND sanction_id IS NOT NULL) OR
  (kind IN ('moderation_appeal_approved', 'moderation_appeal_rejected') AND appeal_id IS NOT NULL)
);

-- Права goanime_app не меняются: SELECT, INSERT и UPDATE (read_at).

-- +goose Down
DELETE FROM viewer_notifications WHERE kind <> 'episode_published';
ALTER TABLE viewer_notifications DROP CONSTRAINT IF EXISTS viewer_notifications_kind_refs_chk;
ALTER TABLE viewer_notifications DROP CONSTRAINT IF EXISTS viewer_notifications_kind_check;
ALTER TABLE viewer_notifications ADD CONSTRAINT viewer_notifications_kind_check CHECK (kind IN ('episode_published'));
ALTER TABLE viewer_notifications
  DROP COLUMN IF EXISTS comment_id,
  DROP COLUMN IF EXISTS article_id,
  DROP COLUMN IF EXISTS article_comment_id,
  DROP COLUMN IF EXISTS sanction_id,
  DROP COLUMN IF EXISTS appeal_id;
ALTER TABLE viewer_notifications ALTER COLUMN anime_id SET NOT NULL;
