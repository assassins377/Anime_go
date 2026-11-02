-- Фактические привилегии ролей (аналог \du, \dn+, \dp, \ddp). Только чтение.
--   psql "$ADMIN_DATABASE_URL" -X -f scripts/db/inspect-privileges.sql
-- Ожидание (docs/adr/0003-db-roles.md): goanime_app — не super, без CREATE в схеме, SELECT на 7 таблиц каталога и admin_users; admin_sessions/login_throttle/admin_recovery_codes — SELECT, INSERT, UPDATE отдельных колонок; admin_users — UPDATE TOTP-колонок (00007/00008);
-- ничего на goose_db_version и последовательности; владелец всех объектов public — goanime_migrator.
\pset footer off
\echo '== Атрибуты ролей'
SELECT rolname, rolsuper, rolcreatedb, rolcreaterole, rolreplication, rolbypassrls, rolinherit, rolcanlogin, rolconnlimit, rolconfig
FROM pg_roles WHERE rolname !~ '^pg_' ORDER BY 1;
\echo '== Членство в ролях'
SELECT r.rolname AS role, m.rolname AS member_of FROM pg_auth_members a
JOIN pg_roles r ON r.oid = a.member JOIN pg_roles m ON m.oid = a.roleid
WHERE r.rolname !~ '^pg_' ORDER BY 1, 2;
\echo '== База данных'
SELECT datname, pg_get_userbyid(datdba) AS owner, datacl FROM pg_database WHERE datname = current_database();
\echo '== Схема public'
SELECT nspname, pg_get_userbyid(nspowner) AS owner, nspacl,
  has_schema_privilege('goanime_app', 'public', 'USAGE')  AS app_usage,
  has_schema_privilege('goanime_app', 'public', 'CREATE') AS app_create,
  has_schema_privilege('public', 'public', 'CREATE') AS public_create
FROM pg_namespace WHERE nspname = 'public';
\echo '== Таблицы, представления, последовательности: владелец и ACL'
SELECT c.relname, c.relkind, pg_get_userbyid(c.relowner) AS owner, c.relacl
FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
WHERE n.nspname = 'public' AND c.relkind IN ('r','p','v','m','f','S') ORDER BY 2, 1;
\echo '== Эффективные права goanime_app на таблицы'
SELECT c.relname,
  has_table_privilege('goanime_app', c.oid, 'SELECT') AS sel,
  has_table_privilege('goanime_app', c.oid, 'INSERT') AS ins,
  has_table_privilege('goanime_app', c.oid, 'UPDATE') AS upd,
  has_table_privilege('goanime_app', c.oid, 'DELETE') AS del,
  has_table_privilege('goanime_app', c.oid, 'TRUNCATE') AS trunc,
  has_table_privilege('goanime_app', c.oid, 'REFERENCES') AS refs,
  has_table_privilege('goanime_app', c.oid, 'TRIGGER') AS trig
FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
WHERE n.nspname = 'public' AND c.relkind IN ('r','p','v','m','f') ORDER BY 1;
\echo '== Эффективные права goanime_app на последовательности'
SELECT c.relname,
  has_sequence_privilege('goanime_app', c.oid, 'USAGE')  AS usage,
  has_sequence_privilege('goanime_app', c.oid, 'SELECT') AS sel,
  has_sequence_privilege('goanime_app', c.oid, 'UPDATE') AS upd
FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
WHERE n.nspname = 'public' AND c.relkind = 'S' ORDER BY 1;
\echo '== Явные гранты (information_schema)'
SELECT grantee, table_name, string_agg(privilege_type, ',' ORDER BY privilege_type) AS privs
FROM information_schema.role_table_grants WHERE table_schema = 'public'
GROUP BY 1, 2 ORDER BY 1, 2;
\echo '== Гранты по колонкам (goanime_app, goanime_worker — ADR 0011: только media_jobs/media_sources)'
SELECT grantee, table_name, privilege_type, string_agg(column_name, ',' ORDER BY column_name) AS columns
FROM information_schema.column_privileges
WHERE table_schema = 'public' AND grantee IN ('goanime_app', 'goanime_worker')
  AND (grantee, table_name, privilege_type) NOT IN (
    SELECT grantee, table_name, privilege_type FROM information_schema.role_table_grants WHERE table_schema = 'public')
GROUP BY 1, 2, 3 ORDER BY 1, 2, 3;
\echo '== Функции public с EXECUTE для PUBLIC (не из расширений)'
SELECT p.oid::regprocedure FROM pg_proc p JOIN pg_namespace n ON n.oid = p.pronamespace
WHERE n.nspname = 'public' AND has_function_privilege('public', p.oid, 'EXECUTE')
  AND NOT EXISTS (SELECT 1 FROM pg_depend d WHERE d.objid = p.oid AND d.deptype = 'e');
\echo '== Права по умолчанию (\ddp)'
SELECT pg_get_userbyid(defaclrole) AS owner, defaclobjtype, defaclacl FROM pg_default_acl ORDER BY 1, 2;
