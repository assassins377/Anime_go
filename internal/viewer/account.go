package viewer

// Настройки аккаунта зрителя (L3, этап 1; ADR 0016): никнейм и свои сессии. Владелец всегда
// определяется токеном сессии из cookie, номер сессии из формы проверяется вместе с user_id
// в одном UPDATE — чужой номер неотличим от несуществующего.

import (
	"context"
	"errors"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"goanime/internal/auth"
	"goanime/internal/db"
)

var (
	// ErrNickname — никнейм не подходит по правилам.
	ErrNickname = errors.New("viewer: никнейм не подходит")
	// ErrNicknameTaken — никнейм занят (без учёта регистра).
	ErrNicknameTaken = errors.New("viewer: никнейм занят")
)

// Nickname limits.
const (
	NicknameMin = 3
	NicknameMax = 24
)

// reservedNicks — имена, которые нельзя занять (сравнение без регистра).
var reservedNicks = map[string]bool{
	"admin": true, "administrator": true, "moderator": true, "mod": true, "root": true, "system": true,
	"support": true, "hentaiplus": true, "staff": true, "owner": true, "админ": true, "администратор": true,
	"модератор": true, "поддержка": true,
}

// NormalizeNickname — никнейм без крайних пробелов; "" — убрать никнейм. Разрешены буквы
// (латиница и кириллица), цифры, «_», «-», «.»; начинается с буквы или цифры; 3–24 символа;
// без смешения латиницы и кириллицы (защита от подделки похожими буквами).
func NormalizeNickname(s string) (string, error) {
	n := strings.TrimSpace(s)
	if n == "" {
		return "", nil
	}
	if !utf8.ValidString(n) {
		return "", ErrNickname
	}
	l := utf8.RuneCountInString(n)
	if l < NicknameMin || l > NicknameMax {
		return "", ErrNickname
	}
	var lat, cyr bool
	for i, r := range n {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z':
			lat = true
		case unicode.Is(unicode.Cyrillic, r) && unicode.IsLetter(r):
			cyr = true
		case r >= '0' && r <= '9':
		case (r == '_' || r == '-' || r == '.') && i > 0:
		default:
			return "", ErrNickname
		}
	}
	if lat && cyr {
		return "", ErrNickname
	}
	if reservedNicks[strings.ToLower(n)] {
		return "", ErrNickname
	}
	return n, nil
}

type deviceKey struct{}

// WithDevice — метка устройства (из User-Agent) для новой сессии входа/регистрации/смены пароля.
func WithDevice(ctx context.Context, userAgent string) context.Context {
	return context.WithValue(ctx, deviceKey{}, DeviceLabel(userAgent))
}

func deviceFrom(ctx context.Context) string {
	d, _ := ctx.Value(deviceKey{}).(string)
	return d
}

// DeviceLabel — короткая метка «Браузер · Система» из User-Agent; полный UA не хранится.
func DeviceLabel(ua string) string {
	if len(ua) > 512 {
		ua = ua[:512]
	}
	browser := ""
	switch {
	case strings.Contains(ua, "Edg/"):
		browser = "Edge"
	case strings.Contains(ua, "OPR/"), strings.Contains(ua, "Opera"):
		browser = "Opera"
	case strings.Contains(ua, "YaBrowser/"):
		browser = "Яндекс Браузер"
	case strings.Contains(ua, "Firefox/"), strings.Contains(ua, "FxiOS/"):
		browser = "Firefox"
	case strings.Contains(ua, "Chrome/"), strings.Contains(ua, "CriOS/"):
		browser = "Chrome"
	case strings.Contains(ua, "Safari/"):
		browser = "Safari"
	}
	osName := ""
	switch {
	case strings.Contains(ua, "iPhone"):
		osName = "iPhone"
	case strings.Contains(ua, "iPad"):
		osName = "iPad"
	case strings.Contains(ua, "Android"):
		osName = "Android"
	case strings.Contains(ua, "Windows"):
		osName = "Windows"
	case strings.Contains(ua, "Mac OS X"), strings.Contains(ua, "Macintosh"):
		osName = "macOS"
	case strings.Contains(ua, "Linux"):
		osName = "Linux"
	}
	switch {
	case browser != "" && osName != "":
		return browser + " · " + osName
	case browser != "":
		return browser
	default:
		return osName
	}
}

// SessionInfo — строка списка своих сессий.
type SessionInfo struct {
	ID       int64
	Device   string
	Created  time.Time
	LastSeen time.Time
	Expires  time.Time
	Current  bool
}

// SetNickname — задать или убрать ("") свой никнейм.
func (s Service) SetNickname(ctx context.Context, tok, nickname string) (string, error) {
	se, err := s.Session(ctx, tok)
	if err != nil {
		return "", err
	}
	n, err := NormalizeNickname(nickname)
	if err != nil {
		return "", err
	}
	_, err = db.New(s.DB).SetViewerNickname(ctx, db.SetViewerNicknameParams{ID: se.UserID, Nickname: pgtype.Text{String: n, Valid: n != ""}})
	var pe *pgconn.PgError
	if errors.As(err, &pe) && pe.Code == "23505" {
		return "", ErrNicknameTaken
	}
	if errors.As(err, &pe) && pe.Code == "23514" {
		return "", ErrNickname
	}
	if err != nil {
		return "", err
	}
	return n, nil
}

// Sessions — свои действующие сессии (не больше 50), текущая отмечена.
func (s Service) Sessions(ctx context.Context, tok string) ([]SessionInfo, error) {
	se, err := s.Session(ctx, tok)
	if err != nil {
		return nil, err
	}
	p := s.Policy.withDefaults()
	rows, err := db.New(s.DB).ListViewerSessions(ctx, db.ListViewerSessionsParams{UserID: se.UserID, IdleAfter: ts(s.now().Add(-p.IdleTimeout))})
	if err != nil {
		return nil, err
	}
	out := make([]SessionInfo, 0, len(rows))
	for _, r := range rows {
		out = append(out, SessionInfo{ID: r.ID, Device: r.Device, Created: r.CreatedAt.Time, LastSeen: r.LastSeenAt.Time, Expires: r.ExpiresAt.Time, Current: r.ID == se.ID})
	}
	return out, nil
}

// RevokeSession — завершить одну свою сессию по номеру. Чужая, уже завершённая или
// несуществующая — ErrNotFound. Возвращает current=true, если завершена текущая.
func (s Service) RevokeSession(ctx context.Context, tok string, id int64) (current bool, err error) {
	se, err := s.Session(ctx, tok)
	if err != nil {
		return false, err
	}
	n, err := db.New(s.DB).RevokeOwnViewerSession(ctx, db.RevokeOwnViewerSessionParams{ID: id, UserID: se.UserID})
	if err != nil {
		return false, err
	}
	if n == 0 {
		return false, ErrNotFound
	}
	return id == se.ID, nil
}

// RevokeOtherSessions — завершить все свои сессии, кроме текущей.
func (s Service) RevokeOtherSessions(ctx context.Context, tok string) (int64, error) {
	se, err := s.Session(ctx, tok)
	if err != nil {
		return 0, err
	}
	return db.New(s.DB).RevokeOtherViewerSessions(ctx, db.RevokeOtherViewerSessionsParams{UserID: se.UserID, Keep: auth.HashToken(tok)})
}

// LogoutAll — выход на всех устройствах, включая текущее.
func (s Service) LogoutAll(ctx context.Context, tok string) (int64, error) {
	se, err := s.Session(ctx, tok)
	if err != nil {
		return 0, err
	}
	return db.New(s.DB).RevokeViewerSessions(ctx, se.UserID)
}
