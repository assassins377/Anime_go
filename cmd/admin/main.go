// Command admin управляет учётными записями администраторов (ADR 0005). Работает под ролью-мигратором
// (MIGRATE_DATABASE_URL, на сервере — /opt/anime_go/.env.migrate): рантайм-роль приложения
// создавать и менять учётки не может. Пароль читается из stdin (на терминале — без эха) и нигде не печатается.
//
//	admin create <имя>    — новая учётка, пароль из stdin
//	admin passwd <имя>    — смена пароля (все сессии отзываются)
//	admin disable <имя>   — блокировка (все сессии отзываются); admin enable <имя>
//	admin revoke <имя>    — отзыв всех сессий
//	admin totp-reset <имя> — сброс TOTP и кодов восстановления (при следующем входе — новая настройка), сессии отзываются
//	admin delete <имя>    — удаление учётки и её сессий
//	admin passkey-enroll <имя> — одноразовый код регистрации первого ключа доступа (ADR 0027): 15 минут,
//	                        печатается один раз, в БД — только sha256; прежние неиспользованные коды учётки отзываются.
//	                        Код вводится на <APP_BASE_URL>/admin/enroll и даёт доступ только к регистрации ключа.
//	admin passkey-reset <имя> — утеря всех ключей: удаление ключей и вызовов, отзыв кодов регистрации и сессий;
//	                        затем passkey-enroll
//	admin list            — список (имя, заблокирована, создана, активных сессий)
//	admin cleanup         — удаление старых сессий и счётчиков неудачных входов
//	admin audit-purge     — удаление записей журнала старше AUDIT_RETENTION_DAYS (по умолчанию 365, минимум 30)
//	admin views-purge      — удаление сырых событий старше 30 дней и агрегатов старше 90 дней (ADR 0040, ADR 0060)
//	admin avatars-gc      — удаление осиротевших файлов в avatars/pending/ старше суток (ADR 0079);
//	                        заявки с живой строкой не трогает, печатает число заявок старше 7 суток
//	admin invite <email>  — приглашение зрителя (ADR 0014): печатает одноразовую ссылку (APP_BASE_URL) для передачи
//	                        адресату; прежние неиспользованные приглашения адреса отзываются. Письмо отправляет админка.
//	admin publication on|off|status — выключатель публикации в БД (ADR 0028): сразу, для приложения и ручного SQL;
//	                        журнал пишет триггер. APP_PUBLICATION в .env приложения действует как прежде.
//	admin mail-test <адрес> — одно тестовое письмо через mail.SMTP (те же APP_MAIL*/APP_SMTP_*);
//	                        без БД и без создания зрителей. Пароль в вывод не попадает.
//	admin geoip-check <файл.mmdb> [ip[=CC] ...] — проверка локальной базы MMDB (ADR 0022): открытие,
//	                        Verify, контрольные lookups; без БД и без сети. Адрес зрителя никуда не уходит.
//	admin notify-status    — глубина очереди писем о сериях и число провалов (ADR 0052); без адресов и токенов.
//	                        Нужен APP_DATABASE_URL (роль приложения).
//	admin demo-seed        — демонстрационные карточки каталога (ADR 0072): ~20 тайтлов 2025–2026,
//	                        свои описания, программные постеры «ДЕМО», без серий и без записей прав.
//	admin demo-purge [--dry-run|--yes] — список (по умолчанию / --dry-run) или удаление (--yes) карточек
//	                        со слагом demo-*
//	admin viewer-delete <email> — удаление аккаунта зрителя по запросу (ADR 0087): та же функция БД, что у
//	                      самостоятельного и неактивного удаления; файл аватара удалит avatars-gc; адрес в журнал не пишется
//	admin viewers         — список зрителей (адрес, заблокирован, создан, активных сессий)
//	admin media-import <id эпизода> <файл> [--replace] — исходное видео эпизода в APP_MEDIA_DIR/sources и задача
//	                        проверки для media-worker (ADR 0011); группа файла MEDIA_GROUP (по умолчанию goanime-media,
//	                        пусто — не менять), предел MEDIA_MAX_BYTES (по умолчанию 8 ГиБ)
//
// Каждое изменяющее действие пишется в admin_audit_log той же транзакцией (ADR 0008): автор — «cli:<пользователь ОС>»,
// без паролей и кодов.
package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"

	"goanime/internal/auth"
	"goanime/internal/db"
	"goanime/internal/migrate"
	"goanime/internal/poster"
	"goanime/internal/trending"
	"goanime/internal/viewer"
)

const usage = "usage: admin create|passwd|disable|enable|revoke|totp-reset|passkey-enroll|passkey-reset|delete <имя> | list | cleanup | audit-purge | views-purge | posters-gc | avatars-gc [--dry-run] | retention-purge [--dry-run] | posters-webp | media-import <id эпизода> <файл> [--replace] | invite <email> | viewers | viewer-delete <email> | publication on|off|status | mail-test <адрес> | geoip-check <файл.mmdb> [ip[=CC] ...] | notify-status | demo-seed | demo-purge [--dry-run|--yes] | webp-selftest | commands"

// commands — поддерживаемые команды; по ним обёртка таймера обслуживания пропускает команды,
// которых нет в установленном (например, откаченном) бинарнике.
var commands = []string{"create", "passwd", "disable", "enable", "revoke", "totp-reset", "passkey-enroll", "passkey-reset", "delete", "list", "cleanup", "audit-purge", "views-purge", "posters-gc", "avatars-gc", "retention-purge", "posters-webp", "media-import", "invite", "viewers", "viewer-delete", "publication", "mail-test", "geoip-check", "notify-status", "demo-seed", "demo-purge", "webp-selftest"}

// orphanGrace — постер без ссылки из anime удаляется не раньше чем через сутки: файл пишется до
// транзакции в БД, запас исключает гонку с идущей загрузкой.
const orphanGrace = 24 * time.Hour

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "admin:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	if len(args) == 0 {
		return errors.New(usage)
	}
	if len(args) == 1 && args[0] == "commands" {
		fmt.Println(strings.Join(commands, "\n"))
		return nil
	}
	if args[0] == "mail-test" {
		return mailTest(args[1:])
	}
	if args[0] == "geoip-check" {
		return geoipCheck(args[1:])
	}
	if args[0] == "webp-selftest" {
		return webpSelftest()
	}
	if args[0] == "notify-status" {
		return notifyStatus(args[1:])
	}
	dsn := os.Getenv("MIGRATE_DATABASE_URL")
	if dsn == "" {
		return errors.New("MIGRATE_DATABASE_URL не задан (роль goanime_migrator; на сервере: set -a; . ./.env.migrate; set +a)")
	}
	user, _, err := migrate.ParseDSN(dsn)
	if err != nil {
		return err
	}
	if user == migrate.AppRole || dsn == os.Getenv("APP_DATABASE_URL") {
		return errors.New("нужна роль-мигратор, а не рантайм-роль приложения")
	}
	if args[0] == "media-import" {
		return mediaImport(dsn, args[1:])
	}
	if args[0] == "publication" {
		return publication(dsn, args)
	}
	if args[0] == "demo-seed" || args[0] == "demo-purge" {
		return demoCatalog(dsn, args)
	}
	if args[0] == "invite" || args[0] == "viewers" || args[0] == "viewer-delete" {
		return viewers(dsn, args)
	}
	if args[0] == "retention-purge" {
		return retentionPurge(dsn, args[1:])
	}
	dryRun := false
	if len(args) == 2 && args[0] == "avatars-gc" && args[1] == "--dry-run" {
		dryRun, args = true, args[:1]
	}
	cmd, name := args[0], ""
	needName := map[string]bool{"create": true, "passwd": true, "disable": true, "enable": true, "revoke": true, "delete": true, "totp-reset": true, "passkey-enroll": true, "passkey-reset": true}
	if needName[cmd] {
		if len(args) != 2 {
			return errors.New(usage)
		}
		var ok bool
		if name, ok = auth.NormalizeUsername(args[1]); !ok {
			return errors.New("имя: 3–32 символа a-z 0-9 . _ -, начинается с буквы или цифры")
		}
	} else if len(args) != 1 || (cmd != "list" && cmd != "cleanup" && cmd != "audit-purge" && cmd != "views-purge" && cmd != "posters-gc" && cmd != "avatars-gc" && cmd != "posters-webp") {
		return errors.New(usage)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return errors.New("не удалось подключиться к БД (MIGRATE_DATABASE_URL)") // DSN не печатаем
	}
	defer conn.Close(context.Background())
	q := db.New(conn)
	// tx — действие и запись журнала атомарно; n == 0 (учётка не найдена) — откат без записи.
	tx := func(action string, f func(q *db.Queries) (n int64, id int64, det map[string]any, err error)) (int64, error) {
		t, err := conn.Begin(ctx)
		if err != nil {
			return 0, err
		}
		defer t.Rollback(ctx) //nolint:errcheck
		qt := q.WithTx(t)
		n, id, det, err := f(qt)
		if err != nil || n == 0 {
			return n, err
		}
		if det == nil {
			det = map[string]any{}
		}
		if name != "" {
			det["username"] = name
		}
		if err := audit(ctx, qt, action, id, det); err != nil {
			return 0, fmt.Errorf("журнал: %w", err)
		}
		return n, t.Commit(ctx)
	}
	uid := func(qt *db.Queries) (int64, error) {
		u, err := qt.GetAdminUserByUsername(ctx, name)
		if errors.Is(err, pgx.ErrNoRows) {
			return 0, nil
		}
		return u.ID, err
	}
	one := func(n int64, err error, what string) error {
		if err != nil {
			return err
		}
		if n == 0 {
			return fmt.Errorf("учётная запись %q не найдена", name)
		}
		fmt.Printf("%s: %s\n", name, what)
		return nil
	}
	// byName — действие над существующей учёткой: id для журнала, затем f.
	byName := func(action string, f func(qt *db.Queries) (map[string]any, error)) (int64, error) {
		return tx(action, func(qt *db.Queries) (int64, int64, map[string]any, error) {
			id, err := uid(qt)
			if err != nil || id == 0 {
				return 0, 0, nil, err
			}
			det, err := f(qt)
			return 1, id, det, err
		})
	}
	switch cmd {
	case "create", "passwd":
		pw, err := readPassword()
		if err != nil {
			return err
		}
		h, err := auth.HashPassword(pw)
		if err != nil {
			return err
		}
		if cmd == "create" {
			if _, err := tx("admin.create", func(qt *db.Queries) (int64, int64, map[string]any, error) {
				id, err := qt.CreateAdminUser(ctx, db.CreateAdminUserParams{Username: name, PasswordHash: h})
				return 1, id, nil, err
			}); err != nil {
				return fmt.Errorf("создание: %w", err)
			}
			fmt.Printf("%s: создана\n", name)
			return nil
		}
		n, err := byName("admin.passwd", func(qt *db.Queries) (map[string]any, error) {
			if _, err := qt.SetAdminPassword(ctx, db.SetAdminPasswordParams{Username: name, PasswordHash: h}); err != nil {
				return nil, err
			}
			r, err := qt.RevokeAdminUserSessions(ctx, name)
			return map[string]any{"sessions_revoked": r}, err
		})
		return one(n, err, "пароль изменён, сессии отозваны")
	case "disable", "enable":
		n, err := byName("admin."+cmd, func(qt *db.Queries) (map[string]any, error) {
			if _, err := qt.SetAdminDisabled(ctx, db.SetAdminDisabledParams{Username: name, Disabled: cmd == "disable"}); err != nil {
				return nil, err
			}
			if cmd == "enable" {
				return nil, nil
			}
			r, err := qt.RevokeAdminUserSessions(ctx, name)
			return map[string]any{"sessions_revoked": r}, err
		})
		return one(n, err, map[string]string{"disable": "заблокирована, сессии отозваны", "enable": "разблокирована"}[cmd])
	case "revoke":
		var r int64
		n, err := byName("admin.revoke", func(qt *db.Queries) (map[string]any, error) {
			var err error
			r, err = qt.RevokeAdminUserSessions(ctx, name)
			return map[string]any{"sessions_revoked": r}, err
		})
		if err != nil || n == 0 {
			return one(n, err, "")
		}
		fmt.Printf("%s: отозвано сессий: %d\n", name, r)
		return nil
	case "totp-reset":
		n, err := byName("admin.totp_reset", func(qt *db.Queries) (map[string]any, error) {
			if _, err := qt.ResetAdminTOTP(ctx, name); err != nil {
				return nil, err
			}
			if _, err := qt.DeleteAdminRecoveryCodes(ctx, name); err != nil {
				return nil, err
			}
			r, err := qt.RevokeAdminUserSessions(ctx, name)
			return map[string]any{"sessions_revoked": r}, err
		})
		return one(n, err, "TOTP сброшен, коды восстановления удалены, сессии отозваны")
	case "passkey-enroll":
		// Код печатается один раз и нигде не хранится открыто; в журнал — номер кода и срок, без кода.
		code, hash, err := auth.NewEnrollCode()
		if err != nil {
			return err
		}
		var exp time.Time
		n, err := byName("admin.passkey_enroll_issue", func(qt *db.Queries) (map[string]any, error) {
			u, err := qt.GetAdminUserRole(ctx, name)
			if err != nil {
				return nil, err
			}
			if u.Disabled {
				return nil, errors.New("учётка заблокирована")
			}
			old, err := qt.RevokeAdminEnrollments(ctx, u.ID)
			if err != nil {
				return nil, err
			}
			r, err := qt.InsertAdminEnrollment(ctx, db.InsertAdminEnrollmentParams{UserID: u.ID, CodeHash: hash, TtlSecs: auth.EnrollTTL.Seconds()})
			if err != nil {
				return nil, err
			}
			exp = r.ExpiresAt.Time
			return map[string]any{"enrollment_id": r.ID, "expires_at": exp.UTC().Format(time.RFC3339), "revoked_codes": old, "role": u.Role}, nil
		})
		if err != nil || n == 0 {
			return one(n, err, "")
		}
		base := strings.TrimRight(os.Getenv("APP_BASE_URL"), "/")
		fmt.Printf("%s: код регистрации ключа доступа (один раз, до %s UTC):\n\n    %s\n\n", name, exp.UTC().Format("2006-01-02 15:04"), code)
		fmt.Printf("Откройте %s/admin/enroll и введите код. Код даёт доступ только к регистрации ключа этой учётки.\n", base)
		return nil
	case "passkey-reset":
		n, err := byName("admin.passkey_reset", func(qt *db.Queries) (map[string]any, error) {
			u, err := qt.GetAdminUserRole(ctx, name)
			if err != nil {
				return nil, err
			}
			keys, err := qt.DeleteAdminPasskeysByUser(ctx, u.ID)
			if err != nil {
				return nil, err
			}
			if _, err := qt.DeleteWebAuthnChallengesByUser(ctx, pgtype.Int8{Int64: u.ID, Valid: true}); err != nil {
				return nil, err
			}
			codes, err := qt.RevokeAdminEnrollments(ctx, u.ID)
			if err != nil {
				return nil, err
			}
			r, err := qt.RevokeAdminUserSessions(ctx, name)
			return map[string]any{"passkeys_removed": keys, "enroll_codes_revoked": codes, "sessions_revoked": r}, err
		})
		return one(n, err, "ключи доступа удалены, коды регистрации и сессии отозваны; новый ключ — admin passkey-enroll "+name)
	case "delete":
		n, err := byName("admin.delete", func(qt *db.Queries) (map[string]any, error) {
			_, err := qt.DeleteAdminUser(ctx, name)
			return nil, err
		})
		return one(n, err, "удалена")
	case "list":
		us, err := q.ListAdminUsers(ctx)
		if err != nil {
			return err
		}
		nokey := 0
		for _, u := range us {
			fmt.Printf("%-32s role=%-9s disabled=%-5v totp=%-5v passkeys=%d recovery_left=%d created=%s active_sessions=%d\n", u.Username, u.Role, u.Disabled, u.Totp, u.Passkeys, u.RecoveryLeft, u.CreatedAt.Time.UTC().Format(time.RFC3339), u.ActiveSessions)
			if !u.Disabled && u.Passkeys == 0 {
				nokey++
			}
		}
		fmt.Printf("всего: %d\n", len(us))
		// L3 (docs/spec/L3.md:38): при APP_ADMIN_PASSKEY_REQUIRED=true учётки без ключа входят по коду с коротким
		// сроком (резерв, ADR 0027) — первый ключ: admin passkey-enroll <имя>.
		fmt.Printf("активных без ключа доступа: %d\n", nokey)
		return nil
	case "cleanup":
		var s, t int64
		_, err := tx("admin.cleanup", func(qt *db.Queries) (int64, int64, map[string]any, error) {
			var err error
			if s, err = qt.DeleteStaleAdminSessions(ctx); err != nil {
				return 0, 0, nil, err
			}
			if t, err = qt.DeleteStaleLoginThrottle(ctx); err != nil {
				return 0, 0, nil, err
			}
			vs, err := qt.DeleteStaleViewerSessions(ctx)
			if err != nil {
				return 0, 0, nil, err
			}
			vr, err := qt.DeleteStaleViewerResets(ctx)
			if err != nil {
				return 0, 0, nil, err
			}
			vc, err := qt.DeleteStaleViewerEmailConfirms(ctx)
			if err != nil {
				return 0, 0, nil, err
			}
			s += vs + vr + vc
			if s+t == 0 {
				return 0, 0, nil, nil // нечего убирать — без записи в журнал
			}
			return 1, 0, map[string]any{"sessions": s, "throttle": t}, nil
		})
		if err != nil {
			return err
		}
		fmt.Printf("удалено сессий: %d, счётчиков: %d\n", s, t)
		return nil
	case "audit-purge":
		days, err := retentionDays(os.Getenv("AUDIT_RETENTION_DAYS"))
		if err != nil {
			return err
		}
		var purged int64
		if _, err := tx("audit.purge", func(qt *db.Queries) (int64, int64, map[string]any, error) {
			if err := qt.EnableAuditPurge(ctx); err != nil {
				return 0, 0, nil, err
			}
			var err error
			if purged, err = qt.PurgeAdminAudit(ctx, int32(days)); err != nil {
				return 0, 0, nil, err
			}
			// Запись об очистке — всегда (в том числе «удалено 0»), чтобы был виден сам факт проверки.
			return 1, 0, map[string]any{"deleted": purged, "retention_days": days}, nil
		}); err != nil {
			return err
		}
		fmt.Printf("журнал: удалено записей старше %d дн.: %d\n", days, purged)
		return nil
	case "views-purge":
		var events, daily int64
		if _, err := tx("views.purge", func(qt *db.Queries) (int64, int64, map[string]any, error) {
			var err error
			if events, err = qt.DeleteOldViewEvents(ctx, trending.EventRetainDays); err != nil {
				return 0, 0, nil, err
			}
			if daily, err = qt.DeleteOldViewDaily(ctx, trending.DailyRetainDays); err != nil {
				return 0, 0, nil, err
			}
			n := events + daily
			if n == 0 {
				n = 1 // факт проверки попадает в журнал даже при нуле удалений
			}
			return n, 0, map[string]any{"events": events, "daily": daily, "event_retention_days": trending.EventRetainDays, "daily_retention_days": trending.DailyRetainDays}, nil
		}); err != nil {
			return err
		}
		fmt.Printf("просмотры: удалено событий старше %d дн.: %d, агрегатов старше %d дн.: %d\n", trending.EventRetainDays, events, trending.DailyRetainDays, daily)
		return nil
	case "posters-webp":
		// Перевод постеров, загруженных до перехода на WebP (ADR 0008): <ключ>.jpg → новый <ключ>.webp,
		// замена ключа в anime и запись журнала в одной транзакции, старый файл — после фиксации.
		// Идемпотентна: постеры без .jpg пропускаются. Запускается install.sh до перезапуска приложения.
		dir := os.Getenv("APP_POSTER_UPLOAD_DIR")
		if dir == "" {
			fmt.Println("постеры: APP_POSTER_UPLOAD_DIR не задан — пропуск")
			return nil
		}
		st, err := poster.Open(dir)
		if err != nil {
			return err
		}
		defer st.Root.Close()
		rows, err := q.ListPosterKeys(ctx)
		if err != nil {
			return err
		}
		var done, failed int
		for _, r := range rows {
			old := r.PosterKey
			data, err := st.ReadLegacy(old)
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err == nil {
				err = convertPoster(ctx, conn, st, old, data)
			}
			if err != nil {
				fmt.Fprintf(os.Stderr, "постер %s (%s): %v\n", r.Slug, old, err)
				failed++
				continue
			}
			done++
		}
		fmt.Printf("постеры: переведено в WebP: %d, ошибок: %d\n", done, failed)
		if failed > 0 {
			return fmt.Errorf("не переведено постеров: %d (старые файлы оставлены и продолжают отдаваться)", failed)
		}
		return nil
	case "posters-gc":
		dir := os.Getenv("APP_POSTER_UPLOAD_DIR")
		if dir == "" {
			fmt.Println("постеры: APP_POSTER_UPLOAD_DIR не задан — пропуск")
			return nil
		}
		st, err := poster.Open(dir)
		if err != nil {
			return err
		}
		defer st.Root.Close()
		// Сначала список файлов, затем ссылки из БД: файл, привязанный после листинга, уже в БД.
		cands, err := st.Stale(orphanGrace, time.Now())
		if err != nil {
			return err
		}
		rows, err := q.ListPosterKeys(ctx)
		if err != nil {
			return err
		}
		used := make(map[string]bool, len(rows))
		for _, r := range rows {
			used[r.PosterKey] = true
		}
		var removed []string
		for _, c := range cands {
			if c.Key != "" && used[c.Key] {
				continue
			}
			if err := st.RemoveFile(c.Name); err != nil {
				return fmt.Errorf("удаление %s: %w", c.Name, err)
			}
			removed = append(removed, c.Name)
		}
		if len(removed) > 0 {
			det := map[string]any{"deleted": len(removed), "grace_hours": int(orphanGrace.Hours())}
			if len(removed) <= 100 {
				det["files"] = removed
			}
			if _, err := tx("poster.gc", func(*db.Queries) (int64, int64, map[string]any, error) { return 1, 0, det, nil }); err != nil {
				return err
			}
		}
		fmt.Printf("постеры: удалено файлов без ссылки (старше %s): %d\n", orphanGrace, len(removed))
		return nil
	case "avatars-gc":
		dir := os.Getenv("APP_AVATAR_UPLOAD_DIR")
		if dir == "" {
			fmt.Println("аватары: APP_AVATAR_UPLOAD_DIR не задан — пропуск")
			return nil
		}
		st, err := poster.Open(dir)
		if err != nil {
			return err
		}
		defer st.Root.Close()
		// Сначала список файлов, затем ключи из БД: файл, привязанный после листинга, уже в БД.
		cands, err := st.StalePending(orphanGrace, time.Now())
		if err != nil {
			return err
		}
		rows, err := q.ListPendingAvatarKeys(ctx)
		if err != nil {
			return err
		}
		used := make(map[string]bool, len(rows))
		for _, k := range rows {
			used[k] = true
		}
		if dryRun {
			n := 0
			for _, c := range cands {
				if c.Key == "" || !used[c.Key] {
					n++
				}
			}
			fmt.Printf("аватары (проверка): к удалению файлов без заявки: %d\n", n)
			return avatarsOrphanGC(ctx, q, st, tx, true)
		}
		var removed []string
		for _, c := range cands {
			if c.Key != "" && used[c.Key] {
				continue
			}
			// Повторная проверка строки перед unlink: заявка могла появиться после листинга.
			if c.Key != "" {
				ok, err := q.PendingAvatarKeyExists(ctx, c.Key)
				if err != nil {
					return err
				}
				if ok {
					continue
				}
			}
			if err := st.RemovePendingFile(c.Name); err != nil {
				return fmt.Errorf("удаление %s: %w", c.Name, err)
			}
			removed = append(removed, c.Name)
		}
		if len(removed) > 0 {
			det := map[string]any{"deleted": len(removed), "grace_hours": int(orphanGrace.Hours())}
			if len(removed) <= 100 {
				det["files"] = removed
			}
			if _, err := tx("viewer.avatar_pending_gc", func(*db.Queries) (int64, int64, map[string]any, error) { return 1, 0, det, nil }); err != nil {
				return err
			}
		}
		fmt.Printf("аватары: удалено файлов без заявки (старше %s): %d\n", orphanGrace, len(removed))
		if err := avatarsOrphanGC(ctx, q, st, tx, false); err != nil {
			return err
		}
		oldN, err := q.CountOldPendingAvatars(ctx, pgtype.Timestamptz{Time: time.Now().Add(-viewer.PendingStaleAge), Valid: true})
		if err != nil {
			return err
		}
		fmt.Printf("аватары: заявок в очереди старше %s: %d\n", viewer.PendingStaleAge, oldN)
		return nil
	}
	return errors.New(usage)
}

// convertPoster — один постер: WebP под новым ключом, замена ключа + журнал атомарно, затем удаление .jpg.
func convertPoster(ctx context.Context, conn *pgx.Conn, st *poster.Store, old string, data []byte) error {
	img, err := poster.Transcode(data)
	if err != nil {
		return err
	}
	key, err := st.Save(img)
	if err != nil {
		return err
	}
	t, err := conn.Begin(ctx)
	if err != nil {
		_ = st.Remove(key)
		return err
	}
	defer t.Rollback(ctx) //nolint:errcheck
	qt := db.New(conn).WithTx(t)
	row, err := qt.ReplacePosterKey(ctx, db.ReplacePosterKeyParams{NewKey: key, OldKey: old})
	if err == nil {
		det, _ := json.Marshal(map[string]any{"slug": row.Slug, "old_key": old, "new_key": key, "old_bytes": len(data), "new_bytes": len(img)})
		err = qt.InsertAdminAudit(ctx, db.InsertAdminAuditParams{Actor: cliActor(), Action: "anime.poster_webp", ObjectType: "anime",
			ObjectID: pgtype.Int8{Int64: row.ID, Valid: true}, Details: det})
	}
	if err == nil {
		err = t.Commit(ctx)
	}
	if err != nil {
		_ = st.Remove(key) // ключ не сменился — новый файл не нужен, старый остаётся
		return err
	}
	if err := st.RemoveLegacy(old); err != nil {
		fmt.Fprintf(os.Stderr, "постер %s: старый файл не удалён (уберёт posters-gc): %v\n", old, err)
	}
	fmt.Printf("постер %s: %d → %d байт (WebP)\n", row.Slug, len(data), len(img))
	return nil
}

// retentionDays — срок хранения журнала: пусто — 365, допустимо 30–36500.
func retentionDays(v string) (int, error) {
	if v == "" {
		return 365, nil
	}
	d, err := strconv.Atoi(v)
	if err != nil || d < 30 || d > 36500 {
		return 0, errors.New("AUDIT_RETENTION_DAYS: целое число дней от 30 до 36500")
	}
	return d, nil
}

// cliActor — «cli:<пользователь>»: SUDO_USER (кто вызвал sudo), иначе USER/LOGNAME, иначе uid.
func cliActor() string {
	u := os.Getenv("SUDO_USER")
	if u == "" {
		u = os.Getenv("USER")
	}
	if u == "" {
		u = os.Getenv("LOGNAME")
	}
	if u == "" {
		u = "uid" + strconv.Itoa(os.Getuid())
	}
	var b strings.Builder
	for _, r := range u {
		if (r >= 'a' && r <= 'z') || (r >= 'A' && r <= 'Z') || (r >= '0' && r <= '9') || r == '-' || r == '_' || r == '.' {
			b.WriteRune(r)
		}
		if b.Len() >= 56 {
			break
		}
	}
	if b.Len() == 0 {
		return "cli"
	}
	return "cli:" + b.String()
}

func audit(ctx context.Context, q *db.Queries, action string, id int64, det map[string]any) error {
	b, err := json.Marshal(det)
	if err != nil {
		return err
	}
	ot := ""
	if id != 0 {
		ot = "admin_user"
	}
	return q.InsertAdminAudit(ctx, db.InsertAdminAuditParams{Actor: cliActor(), Action: action, ObjectType: ot,
		ObjectID: pgtype.Int8{Int64: id, Valid: id != 0}, Details: b})
}

// readPassword: на терминале — запрос дважды без эха (stty), иначе — первая строка stdin.
func readPassword() (string, error) {
	fi, err := os.Stdin.Stat()
	if err != nil {
		return "", err
	}
	r := bufio.NewReader(os.Stdin)
	if fi.Mode()&os.ModeCharDevice == 0 {
		return readLine(r)
	}
	stty := func(arg string) {
		c := exec.Command("stty", arg)
		c.Stdin = os.Stdin
		_ = c.Run()
	}
	stty("-echo")
	defer stty("echo")
	fmt.Fprint(os.Stderr, "Пароль: ")
	p1, err := readLine(r)
	fmt.Fprintln(os.Stderr)
	if err != nil {
		return "", err
	}
	fmt.Fprint(os.Stderr, "Ещё раз: ")
	p2, err := readLine(r)
	fmt.Fprintln(os.Stderr)
	if err != nil {
		return "", err
	}
	if p1 != p2 {
		return "", errors.New("пароли не совпадают")
	}
	return p1, nil
}

func readLine(r *bufio.Reader) (string, error) {
	s, err := r.ReadString('\n')
	if err != nil && s == "" {
		return "", errors.New("пароль не передан в stdin")
	}
	return strings.TrimRight(s, "\r\n"), nil
}

func notifyStatus(args []string) error {
	if len(args) != 0 {
		return errors.New(usage)
	}
	dsn := os.Getenv("APP_DATABASE_URL")
	if dsn == "" {
		return errors.New("APP_DATABASE_URL не задан")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return errors.New("не удалось подключиться к БД (APP_DATABASE_URL)") // DSN не печатаем
	}
	defer conn.Close(context.Background())
	s, err := db.New(conn).NotifyQueueStats(ctx)
	if err != nil {
		return errors.New("не удалось прочитать очередь рассылки")
	}
	fmt.Printf("queued=%d sending=%d failed=%d failed_last_hour=%d oldest_ready_seconds=%.0f\n",
		s.Queued, s.Sending, s.Failed, s.FailedLastHour, s.OldestReadySeconds)
	return nil
}
