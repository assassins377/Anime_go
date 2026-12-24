package migtest

import (
	"context"
	"sort"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	dbfiles "goanime/db"
	"goanime/internal/catalog"
	"goanime/internal/db"
	"goanime/internal/dbrole"
)

// expectedAppPrivs — полная матрица прав goanime_app на объекты схемы public (ADR 0003).
// Любая новая таблица, представление или последовательность без записи здесь роняет тест:
// права решаются явно, в миграции и в этом списке. Пустая строка — «никаких прав».
var expectedAppPrivs = map[string]string{
	"table:anime":                      "SELECT,INSERT,DELETE",        // + UPDATE по колонкам (00010, админка; без slug/featured_rank)
	"table:anime_frames":               "SELECT,INSERT,UPDATE,DELETE", // 00042, ADR 0073
	"sequence:anime_frames_id_seq":     "",
	"table:anime_genres":               "SELECT,INSERT,DELETE",
	"table:anime_relations":            "SELECT,INSERT,DELETE",
	"table:anime_studios":              "SELECT,INSERT,DELETE",
	"table:episodes":                   "SELECT,INSERT,DELETE", // + UPDATE (number, title, title_en — 00032, status, published_at, updated_at)
	"table:admin_audit_log":            "SELECT,INSERT",        // только дополняется (00010): UPDATE/DELETE/TRUNCATE запрещены правами и триггером
	"sequence:admin_audit_log_id_seq":  "",
	"table:genres":                     "SELECT,INSERT,DELETE", // + UPDATE (name, name_en — 00032; slug неизменен)
	"table:studios":                    "SELECT,INSERT,DELETE", // + UPDATE (name, name_en — 00032; slug неизменен)
	"table:goose_db_version":           "",
	"table:admin_users":                "SELECT",        // disabled — admin_set_moderator_disabled (00039); role — admin_set_staff_role (00040)
	"table:admin_sessions":             "SELECT,INSERT", // + UPDATE (last_seen_at, revoked_at) — по колонкам, см. TestAdminAuthAsAppRole
	"table:login_throttle":             "SELECT,INSERT", // + UPDATE (window_start, failures)
	"sequence:admin_users_id_seq":      "",
	"table:admin_recovery_codes":       "SELECT,INSERT", // + UPDATE (used_at); TOTP-колонки admin_users/admin_sessions — по колонкам (00008)
	"sequence:anime_id_seq":            "",
	"sequence:episodes_id_seq":         "",
	"sequence:genres_id_seq":           "",
	"sequence:studios_id_seq":          "",
	"sequence:goose_db_version_id_seq": "",
	"table:media_sources":              "SELECT", // создаёт/удаляет только bin/admin (00013, ADR 0011)
	"table:media_jobs":                 "SELECT", // + UPDATE (state, attempts, run_after, last_error, updated_at, finished_at)
	"sequence:media_sources_id_seq":    "",
	"sequence:media_jobs_id_seq":       "",
	// Аккаунты зрителей (00015, ADR 0014): UPDATE только по колонкам, DELETE — только CLI-уборка под мигратором.
	"table:viewer_users":               "SELECT,INSERT", // + UPDATE (password_hash, password_changed_at, disabled, nickname — 00017; email_confirmed_at — 00019; remember_progress, show_continue_watching — 00025; locale — 00032; episode_notify_opt_out_at — 00035; public_id, profile_public, bio, avatar_key — 00036; favorites_public — 00037; avatar_pending_key, avatar_pending_at, avatar_reject_reason, avatar_rejected_at — 00043; watchlist_public — 00044; last_active_at, inactive_warned_at — 00045; password_set — 00047)
	"table:viewer_sessions":            "SELECT,INSERT", // + UPDATE (last_seen_at, revoked_at)
	"table:viewer_invites":             "SELECT,INSERT", // + UPDATE (used_at, revoked_at, user_id)
	"table:viewer_password_resets":     "SELECT,INSERT", // + UPDATE (used_at)
	"table:viewer_email_confirmations": "SELECT,INSERT", // + UPDATE (used_at); L3 (00019, ADR 0018)
	"sequence:viewer_users_id_seq":     "",
	"sequence:viewer_invites_id_seq":   "",
	// Вход через провайдеров (00047, ADR 0090): state и незавершённые регистрации — одноразовые (DELETE…RETURNING);
	// привязки — + UPDATE (last_login_at, email); на viewer_users — + UPDATE (password_set).
	"table:viewer_oauth_identities":           "SELECT,INSERT,DELETE",
	"sequence:viewer_oauth_identities_id_seq": "",
	"table:oauth_states":                      "SELECT,INSERT,DELETE",
	"table:oauth_pending_signups":             "SELECT,INSERT,DELETE",
	"sequence:viewer_sessions_id_seq":         "",                     // L3 (00017): identity, INSERT не требует USAGE
	"table:viewer_watch_progress":             "SELECT,INSERT,DELETE", // L3 (00018, ADR 0017): + UPDATE (position_sec, duration_sec, updated_at; continue_hidden_at — 00026)
	// Права на материал (00016, ADR 0015): не удаляются рантаймом; UPDATE только (state, state_reason, updated_at).
	"table:content_rights":           "SELECT,INSERT",
	"sequence:content_rights_id_seq": "",
	// Обратная связь (00020, ADR 0019): без DELETE; UPDATE только (state, note, updated_at).
	"table:feedback_messages":           "SELECT,INSERT", // + UPDATE (state, note, updated_at); locale — только INSERT (00034)
	"sequence:feedback_messages_id_seq": "",
	// Ответы на обращения (00034, ADR 0050): без UPDATE/DELETE.
	"table:feedback_replies":           "SELECT,INSERT",
	"sequence:feedback_replies_id_seq": "",
	// Ключи доступа администратора (00021, ADR 0023): + UPDATE (sign_count, backup_state, last_used_at);
	// вызовы — одноразовые строки, + UPDATE (user_id, data, expires_at) для повторного запроса той же сессии.
	"table:admin_webauthn_credentials":           "SELECT,INSERT,DELETE",
	"sequence:admin_webauthn_credentials_id_seq": "",
	"table:admin_webauthn_challenges":            "SELECT,INSERT,DELETE",
	"table:admin_webauthn_action_challenges":     "SELECT,INSERT,DELETE",
	// Коды регистрации первого ключа (00023, ADR 0027): выдаёт только bin/admin; рантайм — проверка и UPDATE (used_at).
	"table:admin_passkey_enrollments": "SELECT",
	// Выключатель публикации в БД (00024, ADR 0028): меняет только владелец схемы (bin/admin publication).
	"table:kill_switches":                       "SELECT",
	"sequence:admin_passkey_enrollments_id_seq": "",
	// Оценки тайтлов (00027, ADR 0031): своя строка — INSERT/DELETE; UPDATE только (score, updated_at).
	"table:anime_ratings": "SELECT,INSERT,DELETE",
	// Статьи (00028, ADR 0034): статьи без DELETE (архив); правки только INSERT; комментарии без DELETE (мягкое удаление колонками);
	// лайки и закладки — своя строка INSERT/DELETE.
	"table:articles":                    "SELECT,INSERT", // + UPDATE (slug, title, title_en, lead, lead_en, body, body_en, anime_id, status, published_at, updated_at — EN fields 00032)
	"table:article_revisions":           "SELECT,INSERT",
	"table:article_comments":            "SELECT,INSERT", // + UPDATE (body, hidden_*, deleted_at, reported_*, updated_at, edited_at)
	"table:article_likes":               "SELECT,INSERT,DELETE",
	"table:article_bookmarks":           "SELECT,INSERT,DELETE",
	"sequence:articles_id_seq":          "",
	"sequence:article_revisions_id_seq": "",
	"sequence:article_comments_id_seq":  "",
	// Модерация (00029, ADR 0036): жалобы и санкции без DELETE/TRUNCATE; комментарии к сериям — мягкое удаление колонками.
	"table:episode_comments":           "SELECT,INSERT", // + UPDATE (body, hidden_*, deleted_at, updated_at, edited_at)
	"table:comment_reports":            "SELECT,INSERT", // + UPDATE (status, handled_*, note)
	"table:viewer_sanctions":           "SELECT,INSERT", // + UPDATE (revoked_*)
	"table:sanction_appeals":           "SELECT,INSERT", // + UPDATE (status, decided_*, note)
	"sequence:episode_comments_id_seq": "",
	"sequence:comment_reports_id_seq":  "",
	"sequence:viewer_sanctions_id_seq": "",
	"sequence:sanction_appeals_id_seq": "",
	// Просмотры «В тренде» (00031, ADR 0040): сырые события только INSERT/SELECT/DELETE; агрегат + UPDATE (views).
	"table:anime_view_events": "SELECT,INSERT,DELETE",
	"table:anime_view_daily":  "SELECT,INSERT,DELETE", // + UPDATE (views)
	// Письма о новых сериях (00035, ADR 0052): подписка — своя строка INSERT/DELETE; очередь без DELETE;
	// UPDATE только перечисленных колонок; releases — UPDATE (enqueued_at).
	"table:anime_follows":                 "SELECT,INSERT,DELETE",
	"table:episode_notification_releases": "SELECT,INSERT", // + UPDATE (enqueued_at, inapp_enqueued_at)
	// Уведомления на сайте (00048, ADR 0092): SELECT, INSERT и UPDATE (read_at); без DELETE.
	"table:viewer_notifications": "SELECT,INSERT",
	// Пользовательский mute (00049, ADR 0094): строки только SELECT/INSERT/DELETE, без UPDATE.
	"table:viewer_mutes":                        "SELECT,INSERT,DELETE",
	"sequence:viewer_notifications_id_seq":      "",
	"table:episode_notification_jobs":           "SELECT,INSERT", // + UPDATE (state, attempts, run_after, last_error, unsub_token_hash, sent_at, updated_at)
	"sequence:episode_notification_jobs_id_seq": "",
	// Избранное (00037, ADR 0056): строки только INSERT/SELECT/DELETE; UPDATE (favorites_public) на viewer_users.
	"table:viewer_favorites":           "SELECT,INSERT,DELETE",
	"sequence:viewer_favorites_id_seq": "",
	// «Буду смотреть» (00044, ADR 0080): строки только INSERT/SELECT/DELETE; UPDATE (watchlist_public) на viewer_users.
	"table:viewer_watchlist":           "SELECT,INSERT,DELETE",
	"sequence:viewer_watchlist_id_seq": "",
	// Письма-предупреждения о неактивности (00045, ADR 0086): ставит и удаляет только bin/admin; рантайм-воркер
	// читает и UPDATE (state, attempts, run_after, last_error, sent_at, updated_at); на viewer_users —
	// UPDATE (last_active_at, inactive_warned_at): триггер сессий и отметка об отправке.
	"table:inactive_account_warnings":           "SELECT",
	"sequence:inactive_account_warnings_id_seq": "",
}

func migratedAsOwner(t *testing.T) (adminURL string) {
	t.Helper()
	adminURL = tempDB(t)
	p, _ := provider(t, asRole(t, adminURL, migratorRole))
	if _, err := p.Up(context.Background()); err != nil {
		t.Fatalf("up как %s: %v", migratorRole, err)
	}
	return adminURL
}

func TestPrivilegeMatrix(t *testing.T) {
	ctx := context.Background()
	url := migratedAsOwner(t)
	pool, err := pgxpool.New(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()

	// Атрибуты ролей.
	for _, r := range []string{appRole, migratorRole} {
		var super, createRole, createDB, repl, bypass bool
		if err := pool.QueryRow(ctx, `SELECT rolsuper, rolcreaterole, rolcreatedb, rolreplication, rolbypassrls FROM pg_roles WHERE rolname = $1`, r).
			Scan(&super, &createRole, &createDB, &repl, &bypass); err != nil {
			t.Fatal(r, err)
		}
		if super || createRole || createDB || repl || bypass {
			t.Fatalf("%s: super=%v createrole=%v createdb=%v replication=%v bypassrls=%v", r, super, createRole, createDB, repl, bypass)
		}
	}
	var members int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM pg_auth_members a JOIN pg_roles r ON r.oid = a.member WHERE r.rolname = $1`, appRole).Scan(&members); err != nil || members != 0 {
		t.Fatalf("%s не должна входить в другие роли: %d %v", appRole, members, err)
	}

	// Схема и БД.
	var usage, create, pubCreate, dbCreate, dbTemp bool
	var owner string
	if err := pool.QueryRow(ctx, `SELECT has_schema_privilege($1, 'public', 'USAGE'), has_schema_privilege($1, 'public', 'CREATE'),
		has_schema_privilege('public', 'public', 'CREATE'),
		has_database_privilege($1, current_database(), 'CREATE'), has_database_privilege($1, current_database(), 'TEMPORARY'),
		(SELECT pg_get_userbyid(nspowner) FROM pg_namespace WHERE nspname = 'public')`, appRole).
		Scan(&usage, &create, &pubCreate, &dbCreate, &dbTemp, &owner); err != nil {
		t.Fatal(err)
	}
	if !usage || create || pubCreate || dbCreate || dbTemp || owner != migratorRole {
		t.Fatalf("схема/БД: usage=%v create=%v public_create=%v db_create=%v db_temp=%v owner=%s", usage, create, pubCreate, dbCreate, dbTemp, owner)
	}

	// Полная матрица: все таблицы, представления и последовательности public (кроме объектов расширений).
	rows, err := pool.Query(ctx, `
SELECT CASE WHEN c.relkind = 'S' THEN 'sequence:' ELSE 'table:' END || c.relname,
       pg_get_userbyid(c.relowner),
       array_remove(ARRAY[
         CASE WHEN c.relkind <> 'S' AND has_table_privilege($1, c.oid, 'SELECT')     THEN 'SELECT' END,
         CASE WHEN c.relkind <> 'S' AND has_table_privilege($1, c.oid, 'INSERT')     THEN 'INSERT' END,
         CASE WHEN c.relkind <> 'S' AND has_table_privilege($1, c.oid, 'UPDATE')     THEN 'UPDATE' END,
         CASE WHEN c.relkind <> 'S' AND has_table_privilege($1, c.oid, 'DELETE')     THEN 'DELETE' END,
         CASE WHEN c.relkind <> 'S' AND has_table_privilege($1, c.oid, 'TRUNCATE')   THEN 'TRUNCATE' END,
         CASE WHEN c.relkind <> 'S' AND has_table_privilege($1, c.oid, 'REFERENCES') THEN 'REFERENCES' END,
         CASE WHEN c.relkind <> 'S' AND has_table_privilege($1, c.oid, 'TRIGGER')    THEN 'TRIGGER' END,
         CASE WHEN c.relkind = 'S' AND has_sequence_privilege($1, c.oid, 'USAGE')    THEN 'USAGE' END,
         CASE WHEN c.relkind = 'S' AND has_sequence_privilege($1, c.oid, 'SELECT')   THEN 'SEQSELECT' END,
         CASE WHEN c.relkind = 'S' AND has_sequence_privilege($1, c.oid, 'UPDATE')   THEN 'SEQUPDATE' END
       ], NULL)
FROM pg_class c JOIN pg_namespace n ON n.oid = c.relnamespace
WHERE n.nspname = 'public' AND c.relkind IN ('r','p','v','m','f','S')
  AND NOT EXISTS (SELECT 1 FROM pg_depend d WHERE d.objid = c.oid AND d.deptype = 'e')`, appRole)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]string{}
	for rows.Next() {
		var name, own string
		var privs []string
		if err := rows.Scan(&name, &own, &privs); err != nil {
			t.Fatal(err)
		}
		if own != migratorRole {
			t.Errorf("%s: владелец %s, ожидался %s", name, own, migratorRole)
		}
		got[name] = strings.Join(privs, ",")
	}
	if err := rows.Err(); err != nil {
		t.Fatal(err)
	}
	var keys []string
	for k := range got {
		keys = append(keys, k)
	}
	for k := range expectedAppPrivs {
		if _, ok := got[k]; !ok {
			keys = append(keys, k)
		}
	}
	sort.Strings(keys)
	for _, k := range keys {
		want, known := expectedAppPrivs[k]
		have, exists := got[k]
		switch {
		case !known:
			t.Errorf("%s: новый объект без решения о правах: добавьте GRANT в миграцию и строку в expectedAppPrivs (сейчас %q)", k, have)
		case !exists:
			t.Errorf("%s: в expectedAppPrivs, но в схеме нет", k)
		case have != want:
			t.Errorf("%s: права %s = %q, ожидалось %q", k, appRole, have, want)
		}
	}

	// Функции public (не из расширений) не исполняются PUBLIC.
	var fn int
	if err := pool.QueryRow(ctx, `SELECT count(*) FROM pg_proc p JOIN pg_namespace n ON n.oid = p.pronamespace
		WHERE n.nspname = 'public' AND has_function_privilege('public', p.oid, 'EXECUTE')
		AND NOT EXISTS (SELECT 1 FROM pg_depend d WHERE d.objid = p.oid AND d.deptype = 'e')`).Scan(&fn); err != nil || fn != 0 {
		t.Fatalf("функции с EXECUTE для PUBLIC: %d %v", fn, err)
	}

	// Удаление учёток зрителей (00046, ADR 0087): рантайм вызывает только самостоятельное удаление
	// (владелец определяется сессией); общая функция — у роли-мигратора (bin/admin) и внутри SECURITY DEFINER.
	var selfOK, sharedOK, sharedMig bool
	if err := pool.QueryRow(ctx, `SELECT has_function_privilege($1, 'viewer_delete_self(bytea)', 'EXECUTE'),
		has_function_privilege($1, 'delete_viewer_accounts(bigint[])', 'EXECUTE'),
		has_function_privilege($2, 'delete_viewer_accounts(bigint[])', 'EXECUTE')`, appRole, migratorRole).Scan(&selfOK, &sharedOK, &sharedMig); err != nil {
		t.Fatal(err)
	}
	if !selfOK || sharedOK || !sharedMig {
		t.Fatalf("права на функции удаления: viewer_delete_self(app)=%v delete_viewer_accounts(app)=%v (migrator)=%v", selfOK, sharedOK, sharedMig)
	}
}

func TestAppRoleRuntime(t *testing.T) {
	ctx := context.Background()
	url := migratedAsOwner(t)
	seedPool, err := pgxpool.New(ctx, asRole(t, url, migratorRole))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := seedPool.Exec(ctx, dbfiles.Seed); err != nil {
		t.Fatalf("seed как %s: %v", migratorRole, err)
	}
	seedPool.Close()

	pool, err := pgxpool.New(ctx, asRole(t, url, appRole))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	var cur string
	if err := pool.QueryRow(ctx, `SELECT current_user`).Scan(&cur); err != nil || cur != appRole {
		t.Fatalf("current_user %q %v", cur, err)
	}
	if err := dbrole.CheckLeastPrivilege(ctx, pool); err != nil {
		t.Fatalf("рантайм-роль не прошла проверку: %v", err)
	}

	// Разрешено: все запросы приложения (sqlc, db/queries) через сервис.
	q := db.New(pool)
	svc := catalog.Service{Q: q}
	if l, err := svc.List(ctx, catalog.Query{Sort: "new", Page: 1}); err != nil || l.Total != 30 {
		t.Fatalf("каталог: %v %+v", err, l.Total)
	}
	if _, err := svc.List(ctx, catalog.Query{Q: "стальной", Genre: "drama", Status: "completed", Sort: "title", Page: 1}); err != nil {
		t.Fatalf("поиск и фильтры: %v", err)
	}
	a, err := svc.Anime(ctx, "frieren")
	if err != nil || len(a.Related) == 0 {
		t.Fatalf("тайтл и связанное: %v", err)
	}
	if _, err := svc.Episode(ctx, "frieren", a.Episodes[0].Number); err != nil {
		t.Fatalf("эпизод: %v", err)
	}
	if _, err := svc.GenreName(ctx, "drama"); err != nil {
		t.Fatalf("жанр: %v", err)
	}
	for name, f := range map[string]func() error{
		"ListLatestAnime":      func() error { _, err := q.ListLatestAnime(ctx, db.ListLatestAnimeParams{Limit: 5}); return err },
		"ListFeaturedAnime":    func() error { _, err := q.ListFeaturedAnime(ctx, 5); return err },
		"ListLatestEpisodes":   func() error { _, err := q.ListLatestEpisodes(ctx, 5); return err },
		"ListGenresWithCounts": func() error { _, err := q.ListGenresWithCounts(ctx); return err },
		"ListYearsWithCounts":  func() error { _, err := q.ListYearsWithCounts(ctx); return err },
		"ListKindsWithCounts":  func() error { _, err := q.ListKindsWithCounts(ctx); return err },
	} {
		if err := f(); err != nil {
			t.Errorf("%s под %s: %v", name, appRole, err)
		}
	}

	// Запрещено.
	forbidden := []string{
		`CREATE TABLE evil (id int)`,
		`CREATE TEMP TABLE evil_tmp (id int)`,
		`CREATE SCHEMA evil`,
		`CREATE FUNCTION evil() RETURNS int LANGUAGE sql AS 'SELECT 1'`,
		`DROP TABLE episodes`,
		`ALTER TABLE anime ADD COLUMN evil int`,
		`TRUNCATE anime_relations`,
		`CREATE INDEX evil_idx ON anime (title)`,
		`CREATE TRIGGER evil BEFORE INSERT ON anime FOR EACH ROW EXECUTE FUNCTION suppress_redundant_updates_trigger()`,
		`SELECT * FROM goose_db_version`,
		`DELETE FROM goose_db_version`,
		`SELECT nextval('anime_id_seq')`,
		`CREATE ROLE evil`,
	}
	// Каталог: запись — только через админку (00010/00011), но не слаги, не перенос эпизода/связи, без TRUNCATE.
	forbidden = append(forbidden,
		`UPDATE anime SET slug = slug`, `UPDATE anime SET created_at = now()`,
		`UPDATE episodes SET anime_id = anime_id`, `TRUNCATE anime`, `TRUNCATE episodes`,
		`UPDATE genres SET slug = slug`, `UPDATE studios SET slug = slug`, `UPDATE anime_relations SET kind = kind`,
		`UPDATE anime_genres SET genre_id = genre_id`, `TRUNCATE genres`, `TRUNCATE anime_relations`,
		`UPDATE admin_audit_log SET actor = 'x'`, `DELETE FROM admin_audit_log`, `TRUNCATE admin_audit_log`,
		`SELECT * FROM admin_audit_log FOR UPDATE`,
		// Медиа (00013): только просмотр и «Повторить»/«Отменить».
		`INSERT INTO media_sources (episode_id, storage_key, size_bytes, container) VALUES (1, repeat('a', 32), 1, 'mp4')`,
		`DELETE FROM media_sources`, `UPDATE media_sources SET probe = NULL`, `UPDATE media_jobs SET locked_by = 'x'`,
		`INSERT INTO media_jobs (kind, source_id) VALUES ('probe', 1)`, `DELETE FROM media_jobs`, `TRUNCATE media_jobs`,
		// HLS (00014): результат пишет только воркер, постановка — только воркер.
		`UPDATE media_sources SET hls_key = NULL`, `SELECT media_enqueue_hls(1)`,
		// Статьи (00028): без DELETE/TRUNCATE статей и правок; комментарии не удаляются жёстко.
		`DELETE FROM articles`, `TRUNCATE articles`, `DELETE FROM article_revisions`, `TRUNCATE article_revisions`,
		`DELETE FROM article_comments`, `TRUNCATE article_comments`,
		`UPDATE articles SET created_at = now()`, `UPDATE article_revisions SET title = title`,
		// Модерация (00029): без DELETE/TRUNCATE.
		`DELETE FROM episode_comments`, `TRUNCATE episode_comments`,
		`DELETE FROM comment_reports`, `TRUNCATE comment_reports`,
		`DELETE FROM viewer_sanctions`, `TRUNCATE viewer_sanctions`,
		`DELETE FROM sanction_appeals`, `TRUNCATE sanction_appeals`,
		`UPDATE episode_comments SET created_at = now()`, `UPDATE viewer_sanctions SET reason = reason`,
		// Письма о сериях (00035): очередь и releases без DELETE/TRUNCATE; UPDATE только разрешённых колонок.
		`DELETE FROM episode_notification_jobs`, `TRUNCATE episode_notification_jobs`,
		`DELETE FROM episode_notification_releases`, `TRUNCATE episode_notification_releases`,
		`UPDATE episode_notification_jobs SET created_at = now()`,
		`UPDATE episode_notification_releases SET visible_at = now()`,
		// Уведомления на сайте (00048): без DELETE/TRUNCATE, UPDATE только read_at.
		`DELETE FROM viewer_notifications`, `TRUNCATE viewer_notifications`,
		`UPDATE viewer_notifications SET created_at = now()`,
		// Пользовательский mute (00049): без UPDATE/TRUNCATE.
		`UPDATE viewer_mutes SET created_at = now()`, `TRUNCATE viewer_mutes`)
	for _, sql := range forbidden {
		tx, err := pool.Begin(ctx)
		if err != nil {
			t.Fatal(err)
		}
		_, err = tx.Exec(ctx, sql)
		_ = tx.Rollback(ctx)
		if err == nil {
			t.Errorf("под %s выполнилось запрещённое: %s", appRole, sql)
		} else if !strings.Contains(err.Error(), "42501") && !strings.Contains(err.Error(), "permission denied") {
			t.Errorf("%s: ожидалась ошибка прав (42501), получено %v", sql, err)
		}
	}
}

// grantAndCreateDB: GRANT без права grant option — лишь WARNING без эффекта; CREATE DATABASE — вне транзакции.
func TestAppRoleCannotGrantOrCreateDB(t *testing.T) {
	ctx := context.Background()
	url := migratedAsOwner(t)
	pool, err := pgxpool.New(ctx, asRole(t, url, appRole))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	_, _ = pool.Exec(ctx, `GRANT SELECT ON anime TO PUBLIC`)
	var pub bool
	if err := pool.QueryRow(ctx, `SELECT has_table_privilege('public', 'anime', 'SELECT')`).Scan(&pub); err != nil || pub {
		t.Fatalf("GRANT от %s подействовал: %v %v", appRole, pub, err)
	}
	if _, err := pool.Exec(ctx, `CREATE DATABASE evil_db`); err == nil || !strings.Contains(err.Error(), "42501") {
		t.Fatalf("CREATE DATABASE: %v", err)
	}
}

func TestCheckLeastPrivilegeRejectsOwner(t *testing.T) {
	ctx := context.Background()
	url := migratedAsOwner(t)
	for _, u := range []string{url, asRole(t, url, migratorRole)} {
		pool, err := pgxpool.New(ctx, u)
		if err != nil {
			t.Fatal(err)
		}
		err = dbrole.CheckLeastPrivilege(ctx, pool)
		pool.Close()
		if err == nil {
			t.Fatal("суперпользователь/владелец должен отвергаться")
		}
	}
}

// TestAppRoleCannotMigrate: рантайм-роль физически не может выполнить cmd/migrate
// (up/down/reset через goose, seed, DROP, TRUNCATE) — даже если ей по ошибке дать этот DSN.
func TestAppRoleCannotMigrate(t *testing.T) {
	ctx := context.Background()
	url := migratedAsOwner(t)
	p, _ := provider(t, asRole(t, url, appRole))
	if _, err := p.Down(ctx); err == nil {
		t.Error("down под рантайм-ролью выполнился")
	}
	if _, err := p.DownTo(ctx, 0); err == nil {
		t.Error("reset под рантайм-ролью выполнился")
	}
	if _, err := p.Up(ctx); err == nil {
		// Все миграции уже применены: Up без ошибки значит, что роль прочла goose_db_version.
		t.Error("up под рантайм-ролью прочёл goose_db_version")
	}
	pool, err := pgxpool.New(ctx, asRole(t, url, appRole))
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	for _, sql := range []string{dbfiles.Seed, `DROP TABLE anime CASCADE`, `TRUNCATE anime CASCADE`, `DROP SCHEMA public CASCADE`} {
		if _, err := pool.Exec(ctx, sql); err == nil {
			t.Errorf("под %s выполнилось: %.40s", appRole, sql)
		}
	}
	// Схема цела: версия миграций не изменилась.
	owner, _ := provider(t, asRole(t, url, migratorRole))
	if v, err := owner.GetDBVersion(ctx); err != nil || v == 0 {
		t.Fatalf("версия схемы после попыток: %d %v", v, err)
	}
}
