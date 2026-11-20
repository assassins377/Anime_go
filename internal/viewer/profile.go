package viewer

// Публичные профили зрителей (ADR 0054): opt-in, непрозрачный код, «О себе», аватар.

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"regexp"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"goanime/internal/db"
)

const (
	// BioMax — максимум символов «О себе» (как CHECK в 00036).
	BioMax = 200
	// publicIDTries — попытки при столкновении уникального кода.
	publicIDTries = 8
)

var (
	// ErrBio — «О себе» не подходит: длина, управляющие символы, разметка или ссылка.
	ErrBio = errors.New("viewer: текст «О себе» не подходит")
	// ErrProfileField — неизвестное поле очистки.
	ErrProfileField = errors.New("viewer: неизвестное поле профиля")

	publicIDRe = regexp.MustCompile(`^[0-9a-f]{32}$`)
	bioLinkRe  = regexp.MustCompile(`(?i)https?://|www\.|://`)
)

// PublicProfile — поля публичной страницы (без почты, подписок, истории и роли).
type PublicProfile struct {
	PublicID        string
	Nickname        string
	Bio             string
	AvatarKey       string
	CreatedAt       time.Time
	FavoritesPublic bool
}

// AccountProfile — настройки своего профиля.
type AccountProfile struct {
	PublicID        string
	Public          bool
	FavoritesPublic bool
	Nickname        string
	Bio             string
	AvatarKey       string
}

// ProfileRow — строка модерации профилей (без почты).
type ProfileRow struct {
	ID        int64
	PublicID  string
	Public    bool
	Nickname  string
	HasBio    bool
	HasAvatar bool
	Disabled  bool
}

// ValidPublicID — код из 32 шестнадцатеричных символов.
func ValidPublicID(s string) bool {
	return publicIDRe.MatchString(s)
}

// NewPublicID — 16 случайных байт, hex; не считается из id или почты.
func NewPublicID() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// NormalizeBio — простой текст без крайних пробелов; "" — убрать текст.
// HTML-скобки и URL отвергаются (не вырезаются молча). Переводы строк сохраняются,
// подряд идущие пустые строки сжимаются до одной.
func NormalizeBio(s string) (string, error) {
	s = strings.ReplaceAll(s, "\r\n", "\n")
	s = strings.ReplaceAll(s, "\r", "\n")
	s = strings.TrimSpace(s)
	if s == "" {
		return "", nil
	}
	if !utf8.ValidString(s) {
		return "", ErrBio
	}
	var b strings.Builder
	b.Grow(len(s))
	blank := 0
	for _, r := range s {
		if r == '\n' {
			blank++
			if blank > 2 {
				continue
			}
			b.WriteRune(r)
			continue
		}
		blank = 0
		if r == '\t' {
			b.WriteByte(' ')
			continue
		}
		if r == '<' || r == '>' || unicode.Is(unicode.Cc, r) {
			return "", ErrBio
		}
		b.WriteRune(r)
	}
	s = strings.TrimSpace(b.String())
	if s == "" {
		return "", nil
	}
	if utf8.RuneCountInString(s) > BioMax {
		return "", ErrBio
	}
	if bioLinkRe.MatchString(s) {
		return "", ErrBio
	}
	return s, nil
}

// PublicByCode — публичный профиль по коду. Скрытый, неизвестный и заблокированный — ErrNotFound.
func (s Service) PublicByCode(ctx context.Context, code string) (PublicProfile, error) {
	if !ValidPublicID(code) {
		return PublicProfile{}, ErrNotFound
	}
	r, err := db.New(s.DB).GetPublicProfile(ctx, code)
	if errors.Is(err, pgx.ErrNoRows) {
		return PublicProfile{}, ErrNotFound
	}
	if err != nil {
		return PublicProfile{}, err
	}
	return PublicProfile{PublicID: r.PublicID, Nickname: r.Nickname, Bio: r.Bio, AvatarKey: r.AvatarKey, CreatedAt: r.CreatedAt.Time, FavoritesPublic: r.FavoritesPublic}, nil
}

func (s Service) sessionProfile(ctx context.Context, tok string) (db.GetViewerProfileByIDRow, error) {
	se, err := s.Session(ctx, tok)
	if err != nil {
		return db.GetViewerProfileByIDRow{}, err
	}
	r, err := db.New(s.DB).GetViewerProfileByID(ctx, se.UserID)
	if errors.Is(err, pgx.ErrNoRows) {
		return db.GetViewerProfileByIDRow{}, ErrNoSession
	}
	if err != nil {
		return db.GetViewerProfileByIDRow{}, err
	}
	if r.Disabled {
		return db.GetViewerProfileByIDRow{}, ErrNoSession
	}
	return r, nil
}

// SessionProfile — настройки профиля текущего зрителя.
func (s Service) SessionProfile(ctx context.Context, tok string) (AccountProfile, error) {
	r, err := s.sessionProfile(ctx, tok)
	if err != nil {
		return AccountProfile{}, err
	}
	return AccountProfile{PublicID: r.PublicID, Public: r.ProfilePublic, FavoritesPublic: r.FavoritesPublic, Nickname: r.Nickname, Bio: r.Bio, AvatarKey: r.AvatarKey}, nil
}

// SetProfilePublic — включить или скрыть профиль. При первом включении выдаётся public_id;
// при скрытии код сохраняется.
func (s Service) SetProfilePublic(ctx context.Context, tok string, on bool) (AccountProfile, error) {
	r, err := s.sessionProfile(ctx, tok)
	if err != nil {
		return AccountProfile{}, err
	}
	q := db.New(s.DB)
	if on && r.PublicID == "" {
		var last error
		for i := 0; i < publicIDTries; i++ {
			id, err := NewPublicID()
			if err != nil {
				return AccountProfile{}, err
			}
			err = q.SetViewerProfilePublic(ctx, db.SetViewerProfilePublicParams{ID: r.ID, ProfilePublic: true, Column3: id})
			var pe *pgconn.PgError
			if errors.As(err, &pe) && pe.Code == "23505" {
				last = err
				continue
			}
			if err != nil {
				return AccountProfile{}, err
			}
			last = nil
			break
		}
		if last != nil {
			return AccountProfile{}, last
		}
	} else {
		if err := q.SetViewerProfilePublic(ctx, db.SetViewerProfilePublicParams{ID: r.ID, ProfilePublic: on, Column3: r.PublicID}); err != nil {
			return AccountProfile{}, err
		}
	}
	return s.SessionProfile(ctx, tok)
}

// SetBio — сохранить или убрать «О себе».
func (s Service) SetBio(ctx context.Context, tok, bio string) error {
	r, err := s.sessionProfile(ctx, tok)
	if err != nil {
		return err
	}
	n, err := NormalizeBio(bio)
	if err != nil {
		return err
	}
	return db.New(s.DB).SetViewerBio(ctx, db.SetViewerBioParams{ID: r.ID, Column2: n})
}

// SetAvatarKey — записать ключ аватара (пусто — убрать). Возвращает прежний ключ (файл удаляет вызывающий).
func (s Service) SetAvatarKey(ctx context.Context, tok, key string) (string, error) {
	r, err := s.sessionProfile(ctx, tok)
	if err != nil {
		return "", err
	}
	if key != "" && !ValidPublicID(key) {
		return "", ErrNotFound
	}
	if err := db.New(s.DB).SetViewerAvatarKey(ctx, db.SetViewerAvatarKeyParams{ID: r.ID, Column2: key}); err != nil {
		return "", err
	}
	return r.AvatarKey, nil
}

// RotatePublicID — новый код; старый перестаёт открывать страницу.
func (s Service) RotatePublicID(ctx context.Context, tok string) (string, error) {
	r, err := s.sessionProfile(ctx, tok)
	if err != nil {
		return "", err
	}
	q := db.New(s.DB)
	var last error
	for i := 0; i < publicIDTries; i++ {
		id, err := NewPublicID()
		if err != nil {
			return "", err
		}
		n, err := q.RotateViewerPublicID(ctx, db.RotateViewerPublicIDParams{ID: r.ID, Column2: id})
		var pe *pgconn.PgError
		if errors.As(err, &pe) && pe.Code == "23505" {
			last = err
			continue
		}
		if err != nil {
			return "", err
		}
		if n == 0 {
			return "", ErrNoSession
		}
		return id, nil
	}
	return "", last
}

// ListProfiles — список для модерации (без почты).
func (s Service) ListProfiles(ctx context.Context) ([]ProfileRow, error) {
	rows, err := db.New(s.DB).ListProfileModeration(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]ProfileRow, 0, len(rows))
	for _, r := range rows {
		out = append(out, ProfileRow{
			ID: r.ID, PublicID: r.PublicID, Public: r.ProfilePublic, Nickname: r.Nickname,
			HasBio: r.HasBio, HasAvatar: r.HasAvatar, Disabled: r.Disabled,
		})
	}
	return out, nil
}

// ClearProfileField — сотрудник очищает имя, «О себе» или аватар. details журнала — поле и id, без почты и текста.
func (s Service) ClearProfileField(ctx context.Context, a Actor, id int64, field string) (oldAvatar string, err error) {
	switch field {
	case "name", "bio", "avatar":
	default:
		return "", ErrProfileField
	}
	err = s.tx(ctx, func(q *db.Queries) error {
		r, err := q.GetViewerProfileByID(ctx, id)
		if errors.Is(err, pgx.ErrNoRows) {
			return ErrNotFound
		}
		if err != nil {
			return err
		}
		var n int64
		switch field {
		case "name":
			n, err = q.ClearViewerNicknameAdmin(ctx, id)
		case "bio":
			n, err = q.ClearViewerBioAdmin(ctx, id)
		case "avatar":
			oldAvatar = r.AvatarKey
			n, err = q.ClearViewerAvatarAdmin(ctx, id)
		}
		if err != nil {
			return err
		}
		if n == 0 {
			return ErrNotFound
		}
		return audit(ctx, q, a, "viewer.profile_clear", id, map[string]any{"field": field})
	})
	return oldAvatar, err
}
