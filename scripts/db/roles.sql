-- Роли БД по принципу минимальных привилегий (docs/adr/0003-db-roles.md).
-- Выполняет суперпользователь в целевой БД; идемпотентно. Пароли здесь не задаются
-- (scripts/db/setup-roles.sh или docker-entrypoint-initdb.d/10-roles.sh).
--   goanime_migrator — владелец схемы public и всех объектов, применяет миграции goose.
--   goanime_app      — рантайм веб-приложения: CONNECT, USAGE на схему и только гранты из миграций.
--   goanime_worker   — media-worker (ADR 0011): CONNECT, USAGE на схему, гранты только на media_jobs/media_sources.
DO $$
BEGIN
  IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'goanime_migrator') THEN
    CREATE ROLE goanime_migrator LOGIN;
  END IF;
  IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'goanime_app') THEN
    CREATE ROLE goanime_app LOGIN;
  END IF;
  IF NOT EXISTS (SELECT 1 FROM pg_roles WHERE rolname = 'goanime_worker') THEN
    CREATE ROLE goanime_worker LOGIN;
  END IF;
END $$;
ALTER ROLE goanime_migrator NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS INHERIT;
ALTER ROLE goanime_app NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS NOINHERIT CONNECTION LIMIT 50;
-- Приложению — короткие таймауты: долгий запрос или висящая транзакция не держат блокировки.
ALTER ROLE goanime_app SET statement_timeout = '5s';
ALTER ROLE goanime_app SET idle_in_transaction_session_timeout = '10s';
ALTER ROLE goanime_worker NOSUPERUSER NOCREATEDB NOCREATEROLE NOREPLICATION NOBYPASSRLS NOINHERIT CONNECTION LIMIT 5;
ALTER ROLE goanime_worker SET statement_timeout = '5s';
ALTER ROLE goanime_worker SET idle_in_transaction_session_timeout = '10s';

DO $$
DECLARE
  db text := current_database();
  r record;
BEGIN
  EXECUTE format('REVOKE ALL ON DATABASE %I FROM PUBLIC', db);
  EXECUTE format('GRANT CONNECT, CREATE, TEMPORARY ON DATABASE %I TO goanime_migrator', db); -- CREATE: CREATE EXTENSION pg_trgm (trusted)
  EXECUTE format('GRANT CONNECT ON DATABASE %I TO goanime_app', db);
  EXECUTE format('GRANT CONNECT ON DATABASE %I TO goanime_worker', db);
  -- Существующие объекты (сервер до разделения ролей) передаются мигратору.
  -- Объекты расширений (pg_trgm) не трогаем: ими владеет расширение.
  FOR r IN
    SELECT c.relname, c.relkind FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
    WHERE n.nspname = 'public' AND c.relkind IN ('r','p','v','m','f')
      AND pg_get_userbyid(c.relowner) <> 'goanime_migrator'
      AND NOT EXISTS (SELECT 1 FROM pg_depend d WHERE d.objid = c.oid AND d.deptype = 'e')
  LOOP
    EXECUTE format('ALTER TABLE public.%I OWNER TO goanime_migrator', r.relname); -- для view/matview тоже работает
  END LOOP;
  FOR r IN
    SELECT t.typname FROM pg_type t JOIN pg_namespace n ON n.oid = t.typnamespace
    WHERE n.nspname = 'public' AND t.typtype IN ('e','d','c') AND t.typrelid = 0
      AND pg_get_userbyid(t.typowner) <> 'goanime_migrator'
      AND NOT EXISTS (SELECT 1 FROM pg_depend d WHERE d.objid = t.oid AND d.deptype = 'e')
  LOOP
    EXECUTE format('ALTER TYPE public.%I OWNER TO goanime_migrator', r.typname);
  END LOOP;
  FOR r IN
    SELECT p.oid::regprocedure AS sig FROM pg_proc p JOIN pg_namespace n ON n.oid = p.pronamespace
    WHERE n.nspname = 'public' AND pg_get_userbyid(p.proowner) <> 'goanime_migrator'
      AND NOT EXISTS (SELECT 1 FROM pg_depend d WHERE d.objid = p.oid AND d.deptype = 'e')
  LOOP
    EXECUTE format('ALTER ROUTINE %s OWNER TO goanime_migrator', r.sig);
  END LOOP;
END $$;

ALTER SCHEMA public OWNER TO goanime_migrator;
REVOKE ALL ON SCHEMA public FROM PUBLIC;
GRANT USAGE ON SCHEMA public TO goanime_app; -- без CREATE
GRANT USAGE ON SCHEMA public TO goanime_worker; -- без CREATE

-- Будущие объекты мигратора: никому по умолчанию (PUBLIC теряет EXECUTE на функции).
-- Приложению права выдаются только явным GRANT в миграции, default privileges их не добавляют.
ALTER DEFAULT PRIVILEGES FOR ROLE goanime_migrator REVOKE ALL ON TABLES FROM PUBLIC;
ALTER DEFAULT PRIVILEGES FOR ROLE goanime_migrator REVOKE ALL ON SEQUENCES FROM PUBLIC;
ALTER DEFAULT PRIVILEGES FOR ROLE goanime_migrator REVOKE EXECUTE ON FUNCTIONS FROM PUBLIC;
