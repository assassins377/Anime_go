// Package manage — админка каталога (L2, этап 3, ADR 0007): CRUD аниме и эпизодов, публикация и снятие.
// Каждое изменение и запись в журнал admin_audit_log выполняются в одной транзакции: нет изменения без записи.
package manage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"goanime/internal/db"
	"goanime/internal/frame"
	"goanime/internal/mail"
	"goanime/internal/mediasrc"
	"goanime/internal/poster"
)

var (
	// ErrNotFound — объекта нет (или уже удалён).
	ErrNotFound = errors.New("manage: не найдено")
	// ErrConflict — слаг или номер эпизода уже заняты.
	ErrConflict = errors.New("manage: уже существует")
	// ErrNoChange — статус уже такой (повторная публикация/снятие).
	ErrNoChange = errors.New("manage: без изменений")
	// ErrNoRights — нет действующей записи прав на материал (ADR 0015).
	ErrNoRights = errors.New("manage: нет действующих прав на материал")
	// ErrPublishOff — публикация выключена (APP_PUBLICATION=false, ADR 0020, или kill_switches.publication
	// в БД, ADR 0028); снятие и удаление работают.
	ErrPublishOff = errors.New("manage: публикация выключена")
)

// Invalid — ошибки полей формы (поле → сообщение).
type Invalid map[string]string

func (v Invalid) Error() string { return "manage: неверные поля" }

// Actor — кто выполняет действие (для журнала).
type Actor struct {
	ID   int64
	Name string
	IP   string
}

// DB — пул или соединение с транзакциями (*pgxpool.Pool).
type DB interface {
	db.DBTX
	Begin(ctx context.Context) (pgx.Tx, error)
}

// Service — use case админки.
type Service struct {
	DB      DB
	Posters *poster.Store   // nil — загрузка постеров выключена (APP_POSTER_UPLOAD_DIR не задан)
	Frames  *frame.Store    // nil — загрузка кадров выключена (APP_FRAME_UPLOAD_DIR не задан)
	Media   *mediasrc.Store // nil — хранилище исходного видео не настроено (только bin/admin, ADR 0011)
	// PublishOff — выключатель публикации (APP_PUBLICATION=false, ADR 0020): запрещает только перевод
	// тайтла и эпизода в published; снятие, удаление и отзыв прав не затрагивает.
	PublishOff bool
	// Mail — исходящая почта для ответа на обращение (ADR 0050); nil — ответы не отправляются.
	Mail         mail.Sender
	ContactEmail string // APP_CONTACT_EMAIL, заголовок Reply-To
	// OnEpisodePublished — в той же транзакции после перевода серии в published (ADR 0052). nil — пропуск.
	OnEpisodePublished func(ctx context.Context, q *db.Queries, episodeID int64) error
}

const PageSize = 50

// AnimeInput — поля формы тайтла (строки как пришли из формы).
type AnimeInput struct {
	Slug, Title, TitleEn, Synopsis, SynopsisEn, Kind, Year, AgeRating, ReleaseStatus string
	// AltTitles — «Другие названия», по одному в строке.
	AltTitles string
}

// MaxAltTitles — сколько «Других названий» можно указать; каждое — до 256 символов.
const MaxAltTitles = 10

// altTitles нормализует «Другие названия»: строки без пробелов по краям, без пустых и повторов
// (без учёта регистра), без управляющих символов; совпадающие с основным названием отбрасываются.
func altTitles(raw, title string) (string, bool) {
	seen := map[string]bool{strings.ToLower(title): true}
	var out []string
	for _, l := range strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n") {
		t, ok := clean(l, false)
		if !ok || runes(t) > 256 {
			return "", false
		}
		if t == "" || seen[strings.ToLower(t)] {
			continue
		}
		seen[strings.ToLower(t)] = true
		out = append(out, t)
	}
	if len(out) > MaxAltTitles {
		return "", false
	}
	return strings.Join(out, "\n"), true
}

// EpisodeInput — поля формы эпизода.
type EpisodeInput struct {
	Number, Title, TitleEn string
}

var slugRe = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// Kinds, ReleaseStatuses, AgeRatings — допустимые значения (совпадают с типами БД).
var (
	Kinds           = []string{"tv", "movie", "ova", "ona"}
	ReleaseStatuses = []string{"announced", "ongoing", "completed", "paused", "cancelled"}
	AgeRatings      = []string{"18+", "16+"}
)

func in(v string, set []string) bool {
	for _, s := range set {
		if s == v {
			return true
		}
	}
	return false
}

func runes(s string) int { return utf8.RuneCountInString(s) }

// clean — обрезка пробелов и запрет управляющих символов (кроме перевода строки в описании).
func clean(s string, multiline bool) (string, bool) {
	s = strings.TrimSpace(strings.ReplaceAll(s, "\r\n", "\n"))
	if !utf8.ValidString(s) {
		return s, false
	}
	for _, r := range s {
		if (r < 0x20 && !(multiline && (r == '\n' || r == '\t'))) || r == 0x7f {
			return s, false
		}
	}
	return s, true
}

func (in_ AnimeInput) validate(create bool) (db.AdminCreateAnimeParams, error) {
	bad := Invalid{}
	var p db.AdminCreateAnimeParams
	if create {
		p.Slug = strings.ToLower(strings.TrimSpace(in_.Slug))
		if !slugRe.MatchString(p.Slug) || len(p.Slug) > 128 {
			bad["slug"] = "Слаг: латиница в нижнем регистре, цифры и дефисы, до 128 символов."
		}
	}
	var ok bool
	if p.Title, ok = clean(in_.Title, false); !ok || runes(p.Title) < 1 || runes(p.Title) > 256 {
		bad["title"] = "Название: от 1 до 256 символов."
	}
	if p.Synopsis, ok = clean(in_.Synopsis, true); !ok || runes(p.Synopsis) > 5000 {
		bad["synopsis"] = "Описание: до 5000 символов."
	}
	if p.TitleEn, ok = clean(in_.TitleEn, false); !ok || runes(p.TitleEn) > 256 {
		bad["title_en"] = "Название (EN): до 256 символов."
	}
	if p.SynopsisEn, ok = clean(in_.SynopsisEn, true); !ok || runes(p.SynopsisEn) > 5000 {
		bad["synopsis_en"] = "Описание (EN): до 5000 символов."
	}
	if p.AltTitles, ok = altTitles(in_.AltTitles, p.Title); !ok {
		bad["alt_titles"] = "Другие названия: по одному в строке, до 10 названий по 256 символов."
	}
	if !in(in_.Kind, Kinds) {
		bad["kind"] = "Выберите тип."
	}
	p.Kind = db.AnimeKind(in_.Kind)
	y, err := strconv.Atoi(strings.TrimSpace(in_.Year))
	if err != nil || y < 1950 || y > 2100 {
		bad["year"] = "Год: от 1950 до 2100."
	}
	p.Year = int16(y)
	if !in(in_.AgeRating, AgeRatings) {
		bad["age_rating"] = "Выберите возрастную отметку."
	}
	p.AgeRating = in_.AgeRating
	if !in(in_.ReleaseStatus, ReleaseStatuses) {
		bad["release_status"] = "Выберите статус выхода."
	}
	p.ReleaseStatus = db.ReleaseStatus(in_.ReleaseStatus)
	if len(bad) > 0 {
		return p, bad
	}
	return p, nil
}

func (in_ EpisodeInput) validate() (int32, string, string, error) {
	bad := Invalid{}
	n, err := strconv.Atoi(strings.TrimSpace(in_.Number))
	if err != nil || n < 1 || n > 10000 {
		bad["number"] = "Номер: от 1 до 10000."
	}
	t, ok := clean(in_.Title, false)
	if !ok || runes(t) > 256 {
		bad["title"] = "Название: до 256 символов."
	}
	te, ok := clean(in_.TitleEn, false)
	if !ok || runes(te) > 256 {
		bad["title_en"] = "Название (EN): до 256 символов."
	}
	if len(bad) > 0 {
		return 0, "", "", bad
	}
	return int32(n), t, te, nil
}

func mapErr(err error) error {
	var pe *pgconn.PgError
	switch {
	case err == nil:
		return nil
	case errors.Is(err, pgx.ErrNoRows):
		return ErrNotFound
	case errors.As(err, &pe) && pe.Code == "23505":
		return ErrConflict
	case errors.As(err, &pe) && pe.Code == "HPP01":
		// Выключатель публикации в БД (kill_switches, миграция 00024, ADR 0028).
		return ErrPublishOff
	}
	return err
}

// tx выполняет изменение и запись журнала атомарно.
func (s Service) tx(ctx context.Context, f func(q *db.Queries) error) error {
	t, err := s.DB.Begin(ctx)
	if err != nil {
		return err
	}
	defer t.Rollback(ctx) //nolint:errcheck
	if err := f(db.New(t)); err != nil {
		return mapErr(err)
	}
	return t.Commit(ctx)
}

// RunTx выполняет изменение и запись журнала атомарно на переданном пуле.
func RunTx(ctx context.Context, d DB, f func(q *db.Queries) error) error {
	t, err := d.Begin(ctx)
	if err != nil {
		return err
	}
	defer t.Rollback(ctx) //nolint:errcheck
	if err := f(db.New(t)); err != nil {
		return mapErr(err)
	}
	return t.Commit(ctx)
}

// Audit пишет запись в журнал (вызывать в той же транзакции, что и изменение).
func Audit(ctx context.Context, q *db.Queries, a Actor, action, objType string, objID int64, details map[string]any) error {
	return audit(ctx, q, a, action, objType, objID, details)
}

func audit(ctx context.Context, q *db.Queries, a Actor, action, objType string, objID int64, details map[string]any) error {
	if details == nil {
		details = map[string]any{}
	}
	b, err := json.Marshal(details)
	if err != nil {
		return err
	}
	ip := a.IP
	if len(ip) > 64 {
		ip = ip[:64]
	}
	return q.InsertAdminAudit(ctx, db.InsertAdminAuditParams{
		ActorID: pgtype.Int8{Int64: a.ID, Valid: a.ID != 0}, Actor: a.Name, Action: action,
		ObjectType: objType, ObjectID: pgtype.Int8{Int64: objID, Valid: true}, Ip: ip, Details: b,
	})
}

// ListAnime — страница списка (page с 1) и общее число.
func (s Service) ListAnime(ctx context.Context, query string, page int) ([]db.AdminListAnimeRow, int, error) {
	q := db.New(s.DB)
	query = strings.TrimSpace(query)
	if runes(query) > 100 {
		query = string([]rune(query)[:100])
	}
	if page < 1 || page > 10000 {
		page = 1
	}
	rows, err := q.AdminListAnime(ctx, db.AdminListAnimeParams{Q: query, Lim: PageSize, Off: int32((page - 1) * PageSize)})
	if err != nil {
		return nil, 0, err
	}
	n, err := q.AdminCountAnime(ctx, query)
	return rows, int(n), err
}

// Anime — тайтл и его эпизоды.
func (s Service) Anime(ctx context.Context, id int64) (db.AdminGetAnimeRow, []db.AdminListEpisodesRow, error) {
	q := db.New(s.DB)
	a, err := q.AdminGetAnime(ctx, id)
	if err != nil {
		return a, nil, mapErr(err)
	}
	eps, err := q.AdminListEpisodes(ctx, id)
	return a, eps, err
}

// CreateAnime создаёт черновик тайтла.
func (s Service) CreateAnime(ctx context.Context, a Actor, in_ AnimeInput) (int64, error) {
	p, err := in_.validate(true)
	if err != nil {
		return 0, err
	}
	var id int64
	err = s.tx(ctx, func(q *db.Queries) error {
		if id, err = q.AdminCreateAnime(ctx, p); err != nil {
			return err
		}
		return audit(ctx, q, a, "anime.create", "anime", id, map[string]any{"slug": p.Slug, "title": p.Title})
	})
	return id, err
}

// UpdateAnime меняет поля тайтла (слаг неизменен: на нём публичные адреса). В журнал — изменённые поля.
func (s Service) UpdateAnime(ctx context.Context, a Actor, id int64, in_ AnimeInput) error {
	p, err := in_.validate(false)
	if err != nil {
		return err
	}
	return s.tx(ctx, func(q *db.Queries) error {
		old, err := q.AdminGetAnime(ctx, id)
		if err != nil {
			return err
		}
		changed := []string{}
		for f, d := range map[string]bool{"title": old.Title != p.Title, "title_en": old.TitleEn != p.TitleEn, "alt_titles": old.AltTitles != p.AltTitles, "synopsis": old.Synopsis != p.Synopsis, "synopsis_en": old.SynopsisEn != p.SynopsisEn, "kind": old.Kind != p.Kind,
			"year": old.Year != p.Year, "age_rating": old.AgeRating != p.AgeRating, "release_status": old.ReleaseStatus != p.ReleaseStatus} {
			if d {
				changed = append(changed, f)
			}
		}
		if len(changed) == 0 {
			return nil
		}
		sort.Strings(changed)
		if _, err := q.AdminUpdateAnime(ctx, db.AdminUpdateAnimeParams{ID: id, Title: p.Title, Synopsis: p.Synopsis, Kind: p.Kind, Year: p.Year,
			AgeRating: p.AgeRating, ReleaseStatus: p.ReleaseStatus, AltTitles: p.AltTitles, TitleEn: p.TitleEn, SynopsisEn: p.SynopsisEn}); err != nil {
			return err
		}
		det := map[string]any{"fields": changed}
		if old.Title != p.Title {
			det["title_old"], det["title"] = old.Title, p.Title
		}
		return audit(ctx, q, a, "anime.update", "anime", id, det)
	})
}

func status(publish bool) db.ContentStatus {
	if publish {
		return db.ContentStatusPublished
	}
	return db.ContentStatusDraft
}

// SetAnimePublished публикует (true) или снимает с публикации (false).
func (s Service) SetAnimePublished(ctx context.Context, a Actor, id int64, publish bool) error {
	if publish && s.PublishOff {
		return ErrPublishOff
	}
	return s.tx(ctx, func(q *db.Queries) error {
		old, err := q.AdminGetAnime(ctx, id)
		if err != nil {
			return err
		}
		n, err := q.AdminSetAnimeStatus(ctx, db.AdminSetAnimeStatusParams{ID: id, Status: status(publish)})
		if err != nil {
			return err
		}
		if n == 0 {
			return ErrNoChange
		}
		act := map[bool]string{true: "anime.publish", false: "anime.unpublish"}[publish]
		return audit(ctx, q, a, act, "anime", id, map[string]any{"slug": old.Slug, "title": old.Title})
	})
}

// DeleteAnime удаляет тайтл с эпизодами и связями (каскад).
func (s Service) DeleteAnime(ctx context.Context, a Actor, id int64) error {
	var oldPoster string
	var frameKeys []string
	err := s.tx(ctx, func(q *db.Queries) error {
		keys, err := q.ListFrameKeysForAnime(ctx, id)
		if err != nil {
			return err
		}
		frameKeys = keys
		r, err := q.AdminDeleteAnime(ctx, id)
		if err != nil {
			return err
		}
		oldPoster = r.PosterKey.String
		return audit(ctx, q, a, "anime.delete", "anime", id, map[string]any{"slug": r.Slug, "title": r.Title})
	})
	if err == nil {
		s.removePoster(oldPoster)
		s.removeFrames(frameKeys)
	}
	return err
}

// Episode — эпизод с названием тайтла.
func (s Service) Episode(ctx context.Context, id int64) (db.AdminGetEpisodeRow, error) {
	e, err := db.New(s.DB).AdminGetEpisode(ctx, id)
	return e, mapErr(err)
}

// CreateEpisode добавляет черновик эпизода к существующему тайтлу.
func (s Service) CreateEpisode(ctx context.Context, a Actor, animeID int64, in_ EpisodeInput) (int64, error) {
	n, t, te, err := in_.validate()
	if err != nil {
		return 0, err
	}
	var id int64
	err = s.tx(ctx, func(q *db.Queries) error {
		if _, err := q.AdminGetAnime(ctx, animeID); err != nil {
			return err
		}
		if id, err = q.AdminCreateEpisode(ctx, db.AdminCreateEpisodeParams{AnimeID: animeID, Number: n, Title: t, TitleEn: te}); err != nil {
			return err
		}
		return audit(ctx, q, a, "episode.create", "episode", id, map[string]any{"anime_id": animeID, "number": n})
	})
	return id, err
}

// UpdateEpisode меняет номер и название.
func (s Service) UpdateEpisode(ctx context.Context, a Actor, id int64, in_ EpisodeInput) error {
	n, t, te, err := in_.validate()
	if err != nil {
		return err
	}
	return s.tx(ctx, func(q *db.Queries) error {
		old, err := q.AdminGetEpisode(ctx, id)
		if err != nil {
			return err
		}
		if old.Number == n && old.Title == t && old.TitleEn == te {
			return nil
		}
		if _, err := q.AdminUpdateEpisode(ctx, db.AdminUpdateEpisodeParams{ID: id, Number: n, Title: t, TitleEn: te}); err != nil {
			return err
		}
		return audit(ctx, q, a, "episode.update", "episode", id, map[string]any{"anime_id": old.AnimeID, "number_old": old.Number, "number": n, "title_changed": old.Title != t, "title_en_changed": old.TitleEn != te})
	})
}

// SetEpisodePublished публикует или снимает эпизод.
func (s Service) SetEpisodePublished(ctx context.Context, a Actor, id int64, publish bool) error {
	if publish && s.PublishOff {
		return ErrPublishOff
	}
	return s.tx(ctx, func(q *db.Queries) error {
		old, err := q.AdminGetEpisode(ctx, id)
		if err != nil {
			return err
		}
		if publish {
			// ADR 0015: без действующих прав эпизод не публикуется.
			ok, err := q.EpisodeRightsOK(ctx, id)
			if err != nil {
				return err
			}
			if !ok {
				return ErrNoRights
			}
		}
		n, err := q.AdminSetEpisodeStatus(ctx, db.AdminSetEpisodeStatusParams{ID: id, Status: status(publish)})
		if err != nil {
			return err
		}
		if n == 0 {
			return ErrNoChange
		}
		if publish && s.OnEpisodePublished != nil {
			if err := s.OnEpisodePublished(ctx, q, id); err != nil {
				return err
			}
		}
		act := map[bool]string{true: "episode.publish", false: "episode.unpublish"}[publish]
		return audit(ctx, q, a, act, "episode", id, map[string]any{"anime_id": old.AnimeID, "number": old.Number})
	})
}

// DeleteEpisode удаляет эпизод; возвращает id тайтла.
func (s Service) DeleteEpisode(ctx context.Context, a Actor, id int64) (int64, error) {
	var animeID int64
	err := s.tx(ctx, func(q *db.Queries) error {
		r, err := q.AdminDeleteEpisode(ctx, id)
		if err != nil {
			return err
		}
		animeID = r.AnimeID
		return audit(ctx, q, a, "episode.delete", "episode", id, map[string]any{"anime_id": r.AnimeID, "number": r.Number})
	})
	return animeID, err
}

// AuditEntry — строка журнала для показа.
type AuditEntry struct {
	db.ListAdminAuditRow
	Details string // JSON как текст
}

// Audit — до PageSize записей с id < before (0 — с последней).
func (s Service) Audit(ctx context.Context, before int64) ([]AuditEntry, error) {
	rows, err := db.New(s.DB).ListAdminAudit(ctx, db.ListAdminAuditParams{Before: before, Lim: PageSize})
	if err != nil {
		return nil, fmt.Errorf("manage: audit: %w", err)
	}
	out := make([]AuditEntry, len(rows))
	for i, r := range rows {
		out[i] = AuditEntry{ListAdminAuditRow: r, Details: string(r.Details)}
	}
	return out, nil
}

// LogAuth — запись события входа/безопасности (вход, второй фактор, повторная проверка) без изменения каталога.
func (s Service) LogAuth(ctx context.Context, a Actor, action string, details map[string]any) error {
	return s.tx(ctx, func(q *db.Queries) error {
		if details == nil {
			details = map[string]any{}
		}
		b, err := json.Marshal(details)
		if err != nil {
			return err
		}
		return q.InsertAdminAudit(ctx, db.InsertAdminAuditParams{ActorID: pgtype.Int8{Int64: a.ID, Valid: a.ID != 0}, Actor: a.Name, Action: action,
			ObjectType: "admin_user", ObjectID: pgtype.Int8{Int64: a.ID, Valid: a.ID != 0}, Ip: a.IP, Details: b})
	})
}

func logRemoveErr(key string, err error) {
	slog.Error("poster: не удалось удалить старый файл", "key", key, "err", err)
}
