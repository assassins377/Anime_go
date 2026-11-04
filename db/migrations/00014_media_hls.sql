-- L2, этап 6: задача HLS (два профиля) и результат на исходнике (docs/adr/0012-hls-transcoding.md).
-- +goose Up
ALTER TABLE media_jobs DROP CONSTRAINT media_jobs_kind_check;
ALTER TABLE media_jobs ADD CONSTRAINT media_jobs_kind_check CHECK (kind IN ('probe', 'hls'));

-- Готовый HLS: каталог APP_MEDIA_DIR/hls/<hls_key> (master.m3u8 + <профиль>/index.m3u8 + сегменты).
-- Пишет только воркер, одной транзакцией с завершением своей задачи; заменяется целиком.
ALTER TABLE media_sources
  ADD COLUMN hls_key text UNIQUE CHECK (hls_key ~ '^[0-9a-f]{32}$'),
  ADD COLUMN hls_profiles text CHECK (hls_profiles ~ '^[0-9]{3,4}p(,[0-9]{3,4}p){0,3}$'),
  ADD COLUMN hls_bytes bigint CHECK (hls_bytes > 0),
  ADD COLUMN hls_at timestamptz,
  ADD CONSTRAINT media_sources_hls_all CHECK ((hls_key IS NULL) = (hls_profiles IS NULL)
    AND (hls_key IS NULL) = (hls_bytes IS NULL) AND (hls_key IS NULL) = (hls_at IS NULL));

-- Постановка HLS воркером после успешной проверки. Вместо INSERT на media_jobs (тогда воркер мог бы
-- ставить любые задачи) — функция владельца схемы: только kind='hls', только для исходника,
-- чья последняя проверка succeeded; без дублей активных задач.
-- +goose StatementBegin
CREATE FUNCTION media_enqueue_hls(p_source bigint) RETURNS bigint
LANGUAGE sql SECURITY DEFINER SET search_path = public, pg_temp AS $$
  INSERT INTO media_jobs (kind, source_id)
  SELECT 'hls', p_source
  WHERE EXISTS (SELECT 1 FROM media_jobs WHERE source_id = p_source AND kind = 'probe' AND state = 'succeeded')
  ON CONFLICT (source_id, kind) WHERE state IN ('queued', 'processing') DO NOTHING
  RETURNING id
$$;
-- +goose StatementEnd
REVOKE ALL ON FUNCTION media_enqueue_hls(bigint) FROM PUBLIC;
GRANT EXECUTE ON FUNCTION media_enqueue_hls(bigint) TO goanime_worker;

GRANT SELECT (hls_key) ON media_sources TO goanime_worker;
GRANT UPDATE (hls_key, hls_profiles, hls_bytes, hls_at) ON media_sources TO goanime_worker;

-- +goose Down
DROP FUNCTION media_enqueue_hls(bigint);
DELETE FROM media_jobs WHERE kind = 'hls';
ALTER TABLE media_sources DROP CONSTRAINT media_sources_hls_all,
  DROP COLUMN hls_at, DROP COLUMN hls_bytes, DROP COLUMN hls_profiles, DROP COLUMN hls_key;
ALTER TABLE media_jobs DROP CONSTRAINT media_jobs_kind_check;
ALTER TABLE media_jobs ADD CONSTRAINT media_jobs_kind_check CHECK (kind IN ('probe'));
