package manage

import (
	"context"
	"errors"
	"slices"
	"strconv"
	"strings"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"goanime/internal/db"
	"goanime/internal/poster"
)

// Этап 4 (ADR 0008): жанры, студии, связи, «Подборка», постер.

var (
	// ErrInUse — жанр/студия привязаны к тайтлам (удаление запрещено, ON DELETE RESTRICT).
	ErrInUse = errors.New("manage: используется")
	// ErrNoPosters — хранилище постеров не настроено.
	ErrNoPosters = errors.New("manage: загрузка постеров выключена")
	// ErrSelf — связь тайтла с самим собой.
	ErrSelf = errors.New("manage: связь с самим собой")
)

// RelationKinds — виды связей (тип relation_kind).
var RelationKinds = []string{"sequel", "prequel", "side_story", "spin_off", "movie", "alternative", "other"}

func isFK(err error) bool {
	var pe *pgconn.PgError
	return errors.As(err, &pe) && pe.Code == "23503"
}

// Term — жанр или студия.
type Term struct {
	ID         int64
	Slug, Name string
	NameEn     string
	Uses       int
}

// TermKind — "genre" | "studio".
type TermKind string

const (
	Genre  TermKind = "genre"
	Studio TermKind = "studio"
)

func (k TermKind) maxName() int {
	if k == Genre {
		return 64
	}
	return 128
}

func validTerm(k TermKind, slug, name, nameEn string, create bool) (string, string, string, error) {
	bad := Invalid{}
	slug = strings.ToLower(strings.TrimSpace(slug))
	if create && (!slugRe.MatchString(slug) || len(slug) > 64) {
		bad["slug"] = "Слаг: латиница в нижнем регистре, цифры и дефисы, до 64 символов."
	}
	n, ok := clean(name, false)
	if !ok || runes(n) < 1 || runes(n) > k.maxName() {
		bad["name"] = "Название: от 1 до " + strconv.Itoa(k.maxName()) + " символов."
	}
	ne, ok := clean(nameEn, false)
	if !ok || runes(ne) > k.maxName() {
		bad["name_en"] = "Название (EN): до " + strconv.Itoa(k.maxName()) + " символов."
	}
	if len(bad) > 0 {
		return "", "", "", bad
	}
	return slug, n, ne, nil
}

// Terms — все жанры или студии с числом тайтлов.
func (s Service) Terms(ctx context.Context, k TermKind) ([]Term, error) {
	q := db.New(s.DB)
	var out []Term
	if k == Genre {
		rows, err := q.AdminListGenres(ctx)
		for _, r := range rows {
			out = append(out, Term{ID: r.ID, Slug: r.Slug, Name: r.Name, NameEn: r.NameEn, Uses: int(r.Uses)})
		}
		return out, err
	}
	rows, err := q.AdminListStudios(ctx)
	for _, r := range rows {
		out = append(out, Term{ID: r.ID, Slug: r.Slug, Name: r.Name, NameEn: r.NameEn, Uses: int(r.Uses)})
	}
	return out, err
}

// CreateTerm добавляет жанр или студию.
func (s Service) CreateTerm(ctx context.Context, a Actor, k TermKind, slug, name, nameEn string) (int64, error) {
	slug, name, nameEn, err := validTerm(k, slug, name, nameEn, true)
	if err != nil {
		return 0, err
	}
	var id int64
	err = s.tx(ctx, func(q *db.Queries) error {
		if k == Genre {
			id, err = q.AdminCreateGenre(ctx, db.AdminCreateGenreParams{Slug: slug, Name: name, NameEn: nameEn})
		} else {
			id, err = q.AdminCreateStudio(ctx, db.AdminCreateStudioParams{Slug: slug, Name: name, NameEn: nameEn})
		}
		if err != nil {
			return err
		}
		return audit(ctx, q, a, string(k)+".create", string(k), id, map[string]any{"slug": slug, "name": name, "name_en": nameEn})
	})
	return id, err
}

// RenameTerm меняет название (слаг неизменен).
func (s Service) RenameTerm(ctx context.Context, a Actor, k TermKind, id int64, name, nameEn string) error {
	_, name, nameEn, err := validTerm(k, "", name, nameEn, false)
	if err != nil {
		return err
	}
	return s.tx(ctx, func(q *db.Queries) error {
		var slug string
		if k == Genre {
			slug, err = q.AdminRenameGenre(ctx, db.AdminRenameGenreParams{ID: id, Name: name, NameEn: nameEn})
		} else {
			slug, err = q.AdminRenameStudio(ctx, db.AdminRenameStudioParams{ID: id, Name: name, NameEn: nameEn})
		}
		if err != nil {
			return err
		}
		return audit(ctx, q, a, string(k)+".update", string(k), id, map[string]any{"slug": slug, "name": name, "name_en": nameEn})
	})
}

// DeleteTerm удаляет неиспользуемый жанр/студию (используемый — ErrInUse).
func (s Service) DeleteTerm(ctx context.Context, a Actor, k TermKind, id int64) error {
	err := s.tx(ctx, func(q *db.Queries) error {
		var slug, name string
		if k == Genre {
			r, err := q.AdminDeleteGenre(ctx, id)
			if err != nil {
				return err
			}
			slug, name = r.Slug, r.Name
		} else {
			r, err := q.AdminDeleteStudio(ctx, id)
			if err != nil {
				return err
			}
			slug, name = r.Slug, r.Name
		}
		return audit(ctx, q, a, string(k)+".delete", string(k), id, map[string]any{"slug": slug, "name": name})
	})
	if isFK(err) {
		return ErrInUse
	}
	return err
}

// Links — жанры, студии и связи тайтла.
type Links struct {
	Genres, Studios []int64
	Relations       []db.AdminListRelationsRow
}

// AnimeLinks — текущие привязки тайтла.
func (s Service) AnimeLinks(ctx context.Context, id int64) (Links, error) {
	q := db.New(s.DB)
	g, err := q.AdminAnimeGenreIDs(ctx, id)
	if err != nil {
		return Links{}, err
	}
	st, err := q.AdminAnimeStudioIDs(ctx, id)
	if err != nil {
		return Links{}, err
	}
	r, err := q.AdminListRelations(ctx, id)
	return Links{Genres: g, Studios: st, Relations: r}, err
}

func uniq(ids []int64) []int64 {
	out := slices.Clone(ids)
	slices.Sort(out)
	return slices.Compact(out)
}

// SetTerms заменяет жанры и студии тайтла; в журнал — добавленные и убранные id.
func (s Service) SetTerms(ctx context.Context, a Actor, id int64, genres, studios []int64) error {
	genres, studios = uniq(genres), uniq(studios)
	if len(genres) > 50 || len(studios) > 50 {
		return Invalid{"terms": "Слишком много жанров или студий."}
	}
	err := s.tx(ctx, func(q *db.Queries) error {
		if _, err := q.AdminGetAnime(ctx, id); err != nil {
			return err
		}
		oldG, err := q.AdminAnimeGenreIDs(ctx, id)
		if err != nil {
			return err
		}
		oldS, err := q.AdminAnimeStudioIDs(ctx, id)
		if err != nil {
			return err
		}
		if slices.Equal(oldG, genres) && slices.Equal(oldS, studios) {
			return nil
		}
		if err := q.AdminClearAnimeGenres(ctx, id); err != nil {
			return err
		}
		if err := q.AdminAddAnimeGenres(ctx, db.AdminAddAnimeGenresParams{AnimeID: id, Ids: genres}); err != nil {
			return err
		}
		if err := q.AdminClearAnimeStudios(ctx, id); err != nil {
			return err
		}
		if err := q.AdminAddAnimeStudios(ctx, db.AdminAddAnimeStudiosParams{AnimeID: id, Ids: studios}); err != nil {
			return err
		}
		return audit(ctx, q, a, "anime.terms", "anime", id, map[string]any{"genres_old": oldG, "genres": genres, "studios_old": oldS, "studios": studios})
	})
	if isFK(err) {
		return Invalid{"terms": "Жанр или студия не найдены (обновите страницу)."}
	}
	return err
}

// AddRelation связывает тайтл с другим (по слагу).
func (s Service) AddRelation(ctx context.Context, a Actor, id int64, relatedSlug, kind string) error {
	relatedSlug = strings.ToLower(strings.TrimSpace(relatedSlug))
	if !in(kind, RelationKinds) {
		return Invalid{"kind": "Выберите вид связи."}
	}
	if !slugRe.MatchString(relatedSlug) || len(relatedSlug) > 128 {
		return Invalid{"related": "Укажите слаг существующего тайтла."}
	}
	return s.tx(ctx, func(q *db.Queries) error {
		if _, err := q.AdminGetAnime(ctx, id); err != nil {
			return err
		}
		rid, err := q.AdminGetAnimeIDBySlug(ctx, relatedSlug)
		if err != nil {
			if mapErr(err) == ErrNotFound {
				return Invalid{"related": "Тайтл с таким слагом не найден."}
			}
			return err
		}
		if rid == id {
			return ErrSelf
		}
		if err := q.AdminAddRelation(ctx, db.AdminAddRelationParams{AnimeID: id, RelatedID: rid, Kind: db.RelationKind(kind)}); err != nil {
			return err
		}
		return audit(ctx, q, a, "anime.relate", "anime", id, map[string]any{"related_id": rid, "related": relatedSlug, "kind": kind})
	})
}

// DeleteRelation убирает связь.
func (s Service) DeleteRelation(ctx context.Context, a Actor, id, relatedID int64) error {
	return s.tx(ctx, func(q *db.Queries) error {
		k, err := q.AdminDeleteRelation(ctx, db.AdminDeleteRelationParams{AnimeID: id, RelatedID: relatedID})
		if err != nil {
			return err
		}
		return audit(ctx, q, a, "anime.unrelate", "anime", id, map[string]any{"related_id": relatedID, "kind": string(k)})
	})
}

// SetFeatured ставит позицию в «Подборке» (1–100) или убирает (rank 0). Занятая позиция — ErrConflict.
func (s Service) SetFeatured(ctx context.Context, a Actor, id int64, rank int) error {
	if rank < 0 || rank > 100 {
		return Invalid{"featured": "Позиция: от 1 до 100 (пусто — убрать из подборки)."}
	}
	r := pgtype.Int2{Int16: int16(rank), Valid: rank > 0}
	return s.tx(ctx, func(q *db.Queries) error {
		old, err := q.AdminGetAnime(ctx, id)
		if err != nil {
			return err
		}
		if old.FeaturedRank == r || (!old.FeaturedRank.Valid && !r.Valid) {
			return nil
		}
		if _, err := q.AdminSetFeatured(ctx, db.AdminSetFeaturedParams{ID: id, Rank: r}); err != nil {
			return err
		}
		det := map[string]any{"rank": rank}
		if old.FeaturedRank.Valid {
			det["rank_old"] = old.FeaturedRank.Int16
		}
		return audit(ctx, q, a, "anime.featured", "anime", id, det)
	})
}

// PosterResult — новый постер.
type PosterResult struct {
	Slug, Key string
}

// SetPoster проверяет и перекодирует изображение (poster.Process), сохраняет под случайным ключом,
// записывает ключ и журнал одной транзакцией; прежний файл удаляется после фиксации, новый — при откате.
func (s Service) SetPoster(ctx context.Context, a Actor, id int64, img []byte, size int) (PosterResult, error) {
	if s.Posters == nil {
		return PosterResult{}, ErrNoPosters
	}
	key, err := s.Posters.Save(img)
	if err != nil {
		return PosterResult{}, err
	}
	var res PosterResult
	var old string
	err = s.tx(ctx, func(q *db.Queries) error {
		an, err := q.AdminGetAnime(ctx, id)
		if err != nil {
			return err
		}
		if _, err := q.AdminSetPoster(ctx, db.AdminSetPosterParams{ID: id, Key: pgtype.Text{String: key, Valid: true}}); err != nil {
			return err
		}
		old, res = an.PosterKey.String, PosterResult{Slug: an.Slug, Key: key}
		return audit(ctx, q, a, "anime.poster", "anime", id, map[string]any{"key": key, "key_old": old, "bytes_in": size, "bytes": len(img)})
	})
	if err != nil {
		_ = s.Posters.Remove(key)
		return PosterResult{}, err
	}
	s.removePoster(old)
	return res, nil
}

// DeletePoster убирает постер тайтла (на сайте снова заглушка).
func (s Service) DeletePoster(ctx context.Context, a Actor, id int64) (string, error) {
	var old, slug string
	err := s.tx(ctx, func(q *db.Queries) error {
		an, err := q.AdminGetAnime(ctx, id)
		if err != nil {
			return err
		}
		if !an.PosterKey.Valid {
			return ErrNoChange
		}
		if _, err := q.AdminSetPoster(ctx, db.AdminSetPosterParams{ID: id}); err != nil {
			return err
		}
		old, slug = an.PosterKey.String, an.Slug
		return audit(ctx, q, a, "anime.poster_delete", "anime", id, map[string]any{"key_old": old})
	})
	if err == nil {
		s.removePoster(old)
	}
	return slug, err
}

func (s Service) removePoster(key string) {
	if s.Posters == nil || key == "" {
		return
	}
	if err := s.Posters.Remove(key); err != nil {
		logRemoveErr(key, err)
	}
}

// PosterKeys — slug → ключ загруженного постера (для карты постеров при старте).
func (s Service) PosterKeys(ctx context.Context) (map[string]string, error) {
	rows, err := db.New(s.DB).ListPosterKeys(ctx)
	if err != nil {
		return nil, err
	}
	m := make(map[string]string, len(rows))
	for _, r := range rows {
		if poster.KeyRe.MatchString(r.PosterKey) {
			m[r.Slug] = r.PosterKey
		}
	}
	return m, nil
}

// PostersEnabled — настроено ли хранилище постеров.
func (s Service) PostersEnabled() bool { return s.Posters != nil }
