-- L3: ответ на обращение из админки (docs/adr/0050-feedback-replies.md).
-- Состояния new/answered/closed (open → new); spam сохранён (ADR 0019).
-- locale обращения — язык письма; ответы — отдельная таблица (автор-сотрудник, время, текст).
-- +goose Up
ALTER TABLE feedback_messages DROP CONSTRAINT feedback_messages_state_check;
UPDATE feedback_messages SET state = 'new' WHERE state = 'open';
ALTER TABLE feedback_messages ALTER COLUMN state SET DEFAULT 'new';
ALTER TABLE feedback_messages ADD CONSTRAINT feedback_messages_state_check
  CHECK (state IN ('new', 'answered', 'closed', 'spam'));

ALTER TABLE feedback_messages ADD COLUMN locale text NOT NULL DEFAULT 'ru';
ALTER TABLE feedback_messages ADD CONSTRAINT feedback_messages_locale_check
  CHECK (locale IN ('ru', 'en'));

CREATE TABLE feedback_replies (
  id          bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  feedback_id bigint NOT NULL REFERENCES feedback_messages (id) ON DELETE CASCADE,
  author_id   bigint NOT NULL REFERENCES admin_users (id),
  body        text NOT NULL CHECK (char_length(body) BETWEEN 1 AND 5000),
  created_at  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX feedback_replies_feedback_id_idx ON feedback_replies (feedback_id, id);

REVOKE ALL ON feedback_replies FROM PUBLIC;
GRANT SELECT, INSERT ON feedback_replies TO goanime_app;

-- +goose Down
DROP TABLE feedback_replies;
ALTER TABLE feedback_messages DROP CONSTRAINT feedback_messages_locale_check;
ALTER TABLE feedback_messages DROP COLUMN locale;
ALTER TABLE feedback_messages DROP CONSTRAINT feedback_messages_state_check;
UPDATE feedback_messages SET state = 'open' WHERE state IN ('new', 'answered');
ALTER TABLE feedback_messages ALTER COLUMN state SET DEFAULT 'open';
ALTER TABLE feedback_messages ADD CONSTRAINT feedback_messages_state_check
  CHECK (state IN ('open', 'closed', 'spam'));
