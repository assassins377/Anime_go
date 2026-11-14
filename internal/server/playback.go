package server

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/netip"
	"os"
	"path"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/labstack/echo/v5"

	"goanime/internal/geoip"
	"goanime/internal/hls"
	"goanime/internal/manage"
	"goanime/internal/ratelimit"
	"goanime/web/view"
)

// Playback — готовый HLS опубликованного эпизода (ADR 0013). ErrNotFound (manage.ErrNotFound) —
// эпизода нет, он или тайтл не опубликован, HLS ещё не готов.
type Playback interface {
	PlayableHLS(ctx context.Context, episodeID int64, country string) (string, error)
}

// viewerCountry — страна зрителя по локальной GeoIP-базе (ADR 0022). Адрес — только тот, что даёт
// ratelimit.ClientIP: прямое соединение или X-Forwarded-For от доверенного прокси на loopback;
// CF-IPCountry и подобные заголовки не читаются. Нет базы, служебный адрес, ошибка — "" (только права WW).
// Ни адрес, ни страна не логируются и не сохраняются.
func viewerCountry(r *http.Request, d Deps) string {
	if d.Geo == nil {
		return ""
	}
	ip, err := netip.ParseAddr(ratelimit.ClientIP(r, d.TrustLoopbackProxy))
	if err != nil {
		return ""
	}
	return geoip.Code(d.Geo.Country(ip))
}

// HLSPrefix — URL HLS-ресурсов: /media/hls/<id эпизода>/<файл>. Ключ каталога наружу не выдаётся.
const HLSPrefix = "/media/hls/"

// hlsFile — только файлы, которые пишет media-worker (internal/hls): master, плейлисты профилей,
// init- и медиасегменты fMP4. Без «..», точек в начале, лишних каталогов и кодированных символов.
// Плюс альтернативные аудиодорожки a0…a3 и субтитры subs/s0…s3 (ADR 0026) — тот же белый список,
// что проверяет worker (hls.FileRe), и те же права/гео/сессия на каждый файл.
var hlsFile = hls.FileRe

var hlsTypes = map[string]string{".m3u8": "application/vnd.apple.mpegurl", ".mp4": "video/mp4", ".m4s": "video/iso.segment", ".vtt": "text/vtt; charset=utf-8"}

var hlsKeyRe = regexp.MustCompile(`^[0-9a-f]{32}$`)

// viewer — кто может смотреть: зритель с действующей сессией (ADR 0014) или администратор
// с подтверждённым вторым фактором. Проверка на каждом запросе: выход, отзыв сессии, блокировка
// учётки и истечение срока действуют сразу. who — ключ лимита частоты (v:<id> / a:<id>).
func viewerOK(c *echo.Context, d Deps) (who string, ok bool) {
	if d.Admin == nil {
		return "", false
	}
	if s, ok := viewerSession(c, d); ok {
		if !s.Confirmed {
			return "", false
		}
		return fmt.Sprintf("v:%d", s.UserID), true
	}
	ck, err := c.Cookie(adminCookieName(d.SecureCookies))
	if err != nil || ck.Value == "" {
		return "", false
	}
	ctx, cancel := context.WithTimeout(c.Request().Context(), 3*time.Second)
	defer cancel()
	s, err := d.Admin.Session(ctx, ck.Value)
	if err == nil && s.MFA && s.HasTOTP {
		return fmt.Sprintf("a:%d", s.UserID), true
	}
	return "", false
}

// playbackOn — выключатель APP_PLAYBACK и наличие всего нужного.
func playbackOn(d Deps) bool {
	return !d.PlaybackOff && d.Playback != nil && d.HLS != nil && d.Admin != nil
}

// registerHLS: GET/HEAD /media/hls/:episode/* — проверка сессии, публикации и готовности на каждом
// запросе (master, плейлисты, init, сегменты, Range). Чужой, скрытый, неготовый, неверный путь — один 404.
func registerHLS(e *echo.Echo, d Deps) {
	if d.Admin == nil {
		return
	}
	e.GET(HLSPrefix+":episode/*", func(c *echo.Context) error {
		h := c.Response().Header()
		// Ни общий кэш, ни браузер не хранят ответ: доступ проверяется заново на каждый запрос.
		h.Set("Cache-Control", "private, no-store")
		h.Add("Vary", "Cookie")
		if !playbackOn(d) {
			return echo.NewHTTPError(http.StatusNotFound, "")
		}
		who, ok := viewerOK(c, d)
		if !ok {
			return echo.NewHTTPError(http.StatusForbidden, "")
		}
		req := c.Request()
		// Лимит частоты на учётку и на адрес (ADR 0014): защита от выкачивания и перебора.
		if l := d.HLSLimiter; l != nil {
			ok1, wait1 := l.Allow(who)
			ok2, wait2 := l.Allow("ip:" + ipKey(req, d.TrustLoopbackProxy))
			if !ok1 || !ok2 {
				h.Set("Retry-After", ratelimit.RetryAfterSeconds(max(wait1, wait2)))
				return echo.NewHTTPError(http.StatusTooManyRequests, "")
			}
		}
		id, err := strconv.ParseInt(c.Param("episode"), 10, 64)
		name := c.Param("*")
		if err != nil || id <= 0 || strconv.FormatInt(id, 10) != c.Param("episode") || req.URL.RawPath != "" || !hlsFile.MatchString(name) {
			return echo.NewHTTPError(http.StatusNotFound, "")
		}
		ctx, cancel := context.WithTimeout(req.Context(), 3*time.Second)
		key, err := d.Playback.PlayableHLS(ctx, id, viewerCountry(req, d))
		cancel()
		if errors.Is(err, manage.ErrNotFound) || (err == nil && !hlsKeyRe.MatchString(key)) {
			return echo.NewHTTPError(http.StatusNotFound, "")
		}
		if err != nil {
			return err
		}
		f, err := d.HLS.Open(key + "/" + name) // os.Root: симлинки и «..» за пределы каталога не открываются
		if err != nil {
			return echo.NewHTTPError(http.StatusNotFound, "")
		}
		defer f.Close()
		st, err := f.Stat()
		if err != nil || !st.Mode().IsRegular() {
			return echo.NewHTTPError(http.StatusNotFound, "")
		}
		h.Set("Content-Type", hlsTypes[path.Ext(name)])
		h.Set("X-Content-Type-Options", "nosniff")
		h.Set("Cross-Origin-Resource-Policy", "same-origin")
		h.Set("Content-Disposition", "inline")
		http.ServeContent(c.Response(), req, "", st.ModTime(), f) // HEAD, Range, 206/416, If-Modified-Since
		return nil
	})
}

// playerFor — блок плеера на странице серии; страница при этом не кэшируется общими кэшами.
func playerFor(c *echo.Context, d Deps, episodeID int64) view.Player {
	if d.Admin == nil {
		return view.Player{}
	}
	h := c.Response().Header()
	h.Set("Cache-Control", "private, no-store")
	h.Add("Vary", "Cookie")
	if !playbackOn(d) {
		return view.Player{State: view.PlayerOff}
	}
	if _, ok := viewerOK(c, d); !ok {
		p := view.Player{State: view.PlayerGuest}
		if d.Viewers != nil {
			p.Login = loginURL(c)
		}
		return p
	}
	ctx, cancel := context.WithTimeout(c.Request().Context(), 3*time.Second)
	defer cancel()
	credit := d.GeoCredit && d.Geo != nil
	if _, err := d.Playback.PlayableHLS(ctx, episodeID, viewerCountry(c.Request(), d)); err != nil {
		// Нет HLS, прав или прав в стране зрителя — одно сообщение; страна не показывается.
		return view.Player{State: view.PlayerNotReady, GeoCredit: credit}
	}
	pl := view.Player{State: view.PlayerReady, Src: fmt.Sprintf("%s%d/master.m3u8", HLSPrefix, episodeID), GeoCredit: credit}
	pl.Resume, pl.SaveURL = resumeFor(c, d, episodeID)
	if d.Flags.Enabled("trending_auto") && len(d.ViewKey) == 32 && !staffSessionPresent(c, d) {
		if s, ok := viewerSession(c, d); ok && s.Confirmed {
			pl.ViewURL = fmt.Sprintf("/views/%d", episodeID)
		}
	}
	return pl
}

// OpenHLS — каталог HLS для чтения (APP_HLS_DIR); пустой путь — nil.
func OpenHLS(dir string) (*os.Root, error) {
	if strings.TrimSpace(dir) == "" {
		return nil, nil
	}
	return os.OpenRoot(dir)
}
