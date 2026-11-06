-- L3, этап 4: форма обратной связи с номером обращения (docs/adr/0019-feedback.md).
-- Номер обращения FB-XXXXXXXX — случайный (40 бит, base32 Crockford без I L O U), не порядковый:
-- не выдаёт объём обращений и не служит ключом доступа (публичного просмотра обращений нет).
-- Рантайм создаёт обращения и читает их в админке; правит только состояние и внутреннюю заметку.
-- Удаление — только под мигратором (персональные данные по запросу владельца адреса).
-- +goose Up
CREATE TABLE feedback_messages (
  id          bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  ref         text NOT NULL UNIQUE CHECK (ref ~ '^FB-[0-9A-HJKMNP-TV-Z]{8}$'),
  category    text NOT NULL CHECK (category IN ('question', 'suggestion', 'bug', 'other')),
  subject     text NOT NULL CHECK (char_length(subject) BETWEEN 3 AND 120),
  body        text NOT NULL CHECK (char_length(body) BETWEEN 10 AND 5000),
  reply_email text CHECK (reply_email IS NULL OR char_length(reply_email) BETWEEN 3 AND 254),
  viewer_id   bigint REFERENCES viewer_users (id) ON DELETE SET NULL,
  state       text NOT NULL DEFAULT 'open' CHECK (state IN ('open', 'closed', 'spam')),
  note        text NOT NULL DEFAULT '' CHECK (char_length(note) <= 2000),
  created_at  timestamptz NOT NULL DEFAULT now(),
  updated_at  timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX feedback_messages_state_idx ON feedback_messages (state, id DESC);

REVOKE ALL ON feedback_messages FROM PUBLIC;
GRANT SELECT, INSERT ON feedback_messages TO goanime_app;
GRANT UPDATE (state, note, updated_at) ON feedback_messages TO goanime_app;

-- +goose Down
DROP TABLE feedback_messages;
