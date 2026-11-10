// Package hls — подготовка HLS в media-worker (ADR 0012): один проход ffmpeg, H.264 + AAC,
// профили 480p и 720p (без увеличения кадра), сегменты fMP4 по 6 с, VOD-плейлисты и master.m3u8.
// Результат собирается во временном каталоге и публикуется переименованием целиком.
package hls

import (
	"bufio"
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"goanime/internal/mediajob"
	"goanime/internal/probe"
)

// Profile — профиль качества.
type Profile struct {
	Name      string // 480p
	Height    int
	VideoKbps int
	MaxKbps   int
	AudioKbps int
	BufKbits  int
}

// Profiles — профили по возрастанию (L2: минимум два, например 480p и 720p).
var Profiles = []Profile{
	{Name: "480p", Height: 480, VideoKbps: 1000, MaxKbps: 1100, AudioKbps: 96, BufKbits: 2000},
	{Name: "720p", Height: 720, VideoKbps: 2500, MaxKbps: 2750, AudioKbps: 128, BufKbits: 5000},
}

// Сегменты и пределы.
const (
	SegmentSeconds = 6
	MinTimeout     = 10 * time.Minute
	MaxTimeout     = 24 * time.Hour
)

// mapURI — init-сегмент fMP4: только имя файла в каталоге профиля.
var mapURI = regexp.MustCompile(`^#EXT-X-MAP:URI="([A-Za-z0-9_.-]+)"$`)

// KeyRe — ключ каталога HLS.
var KeyRe = regexp.MustCompile(`^[0-9a-f]{32}$`)

// Plan — профили для исходника высотой h: без увеличения кадра; ниже 480 строк — один 480p
// (кадр остаётся исходного размера).
func Plan(h int) []Profile {
	var out []Profile
	for _, p := range Profiles {
		if p.Height <= h {
			out = append(out, p)
		}
	}
	if len(out) == 0 {
		out = Profiles[:1]
	}
	return out
}

// Timeout — предел времени ffmpeg: 10 мин + 4× длительность (1 CPU, preset veryfast), не больше суток.
func Timeout(durationS float64) time.Duration {
	d := MinTimeout + time.Duration(durationS*4*float64(time.Second))
	return min(d, MaxTimeout)
}

// Args — аргументы ffmpeg: вход только по протоколу file, выход — в каталог out.
// alt — дорожки альтернативной аудиогруппы (AltAudio, ≥ 2): тогда профили без звука, звук — a0…aN.
func Args(in, out string, ps []Profile, audio bool, alt []probe.Track, threads int) []string {
	if len(alt) > 0 {
		audio = false
	}
	var fc strings.Builder
	fmt.Fprintf(&fc, "[0:v:0]split=%d", len(ps))
	for i := range ps {
		fmt.Fprintf(&fc, "[s%d]", i)
	}
	for i, p := range ps {
		// Без увеличения: min(высота профиля, исходная), вниз до чётной (x264 не принимает нечётную
		// высоту — исходник ниже профиля с нечётным числом строк); ширина чётная, пропорции сохраняются.
		fmt.Fprintf(&fc, ";[s%d]scale=-2:'trunc(min(%d,ih)/2)*2':flags=bicubic,setsar=1,format=yuv420p[v%d]", i, p.Height, i)
	}
	a := []string{"-nostdin", "-hide_banner", "-v", "error", "-protocol_whitelist", "file",
		"-i", "file:" + in, "-filter_complex", fc.String(), "-filter_complex_threads", "1"}
	var vsm []string
	for i, p := range ps {
		a = append(a, "-map", fmt.Sprintf("[v%d]", i))
		if audio {
			a = append(a, "-map", "0:a:0")
		}
		si := strconv.Itoa(i)
		a = append(a, "-b:v:"+si, fmt.Sprintf("%dk", p.VideoKbps), "-maxrate:v:"+si, fmt.Sprintf("%dk", p.MaxKbps),
			"-bufsize:v:"+si, fmt.Sprintf("%dk", p.BufKbits))
		if audio {
			a = append(a, "-b:a:"+si, fmt.Sprintf("%dk", p.AudioKbps))
			vsm = append(vsm, fmt.Sprintf("v:%d,a:%d,name:%s", i, i, p.Name))
		} else {
			vsm = append(vsm, fmt.Sprintf("v:%d,name:%s", i, p.Name))
		}
	}
	for i, t := range alt {
		si := strconv.Itoa(i)
		a = append(a, "-map", "0:a:"+strconv.Itoa(t.Index), "-b:a:"+si, fmt.Sprintf("%dk", AudioKbps))
		e := fmt.Sprintf("a:%d,agroup:aud,name:a%d", i, i)
		if t.Lang != "" {
			e += ",language:" + t.Lang // probe.Lang: только [a-z]{2,3}
		}
		if i == defaultAudio(alt) {
			e += ",default:yes"
		}
		vsm = append(vsm, e)
	}
	if len(alt) > 0 {
		for i := range ps {
			vsm[i] += ",agroup:aud"
		}
	}
	a = append(a, "-c:v", "libx264", "-preset", "veryfast", "-profile:v", "main",
		"-force_key_frames", fmt.Sprintf("expr:gte(t,n_forced*%d)", SegmentSeconds), "-sc_threshold", "0",
		"-threads", strconv.Itoa(threads), "-map_metadata", "-1", "-map_chapters", "-1")
	if audio || len(alt) > 0 {
		a = append(a, "-c:a", "aac", "-ac", "2", "-ar", "48000")
	}
	a = append(a, "-f", "hls", "-hls_time", strconv.Itoa(SegmentSeconds), "-hls_playlist_type", "vod",
		"-hls_flags", "independent_segments", "-hls_segment_type", "fmp4", "-hls_fmp4_init_filename", "init.mp4",
		"-hls_segment_filename", filepath.Join(out, "%v", "seg_%05d.m4s"),
		"-master_pl_name", "master.m3u8", "-var_stream_map", strings.Join(vsm, " "),
		filepath.Join(out, "%v", "index.m3u8"))
	return a
}

// Result — опубликованный результат.
type Result struct {
	Key       string
	Profiles  []string
	Bytes     int64
	Audio     int // аудиодорожек в альтернативной группе (0 — звук внутри профилей)
	Subtitles int // опубликованных дорожек субтитров
}

// ProfileNames — «480p,720p».
func (r Result) ProfileNames() string { return strings.Join(r.Profiles, ",") }

// Store — каталог HLS (<APP_MEDIA_DIR>/hls).
type Store struct{ Dir string }

// Open создаёт каталог при необходимости.
func Open(dir string) (*Store, error) {
	abs, err := filepath.Abs(dir)
	if err != nil {
		return nil, err
	}
	if err := os.MkdirAll(abs, 0o750); err != nil {
		return nil, err
	}
	return &Store{Dir: abs}, nil
}

func newKey() (string, error) {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

// CleanTemp удаляет недособранные каталоги (.tmp-*) — воркер один, чужих сборок нет.
func (s *Store) CleanTemp() {
	ents, _ := os.ReadDir(s.Dir)
	for _, e := range ents {
		if strings.HasPrefix(e.Name(), ".tmp-") {
			_ = os.RemoveAll(filepath.Join(s.Dir, e.Name()))
		}
	}
}

// Remove удаляет опубликованный каталог по ключу (неверный ключ и отсутствие — не ошибка).
func (s *Store) Remove(key string) error {
	if !KeyRe.MatchString(key) {
		return nil
	}
	return os.RemoveAll(filepath.Join(s.Dir, key))
}

// Build транскодирует in в новый каталог: .tmp-<key> → проверка → rename в <key>.
// При любой ошибке временный каталог удаляется. Ошибка ffmpeg на корректном (проверенном) файле —
// Permanent: повтор не поможет.
func (s *Store) Build(ctx context.Context, t probe.Tools, in string, sum probe.Summary, threads int) (Result, error) {
	key, err := newKey()
	if err != nil {
		return Result{}, err
	}
	ps := Plan(sum.Height)
	tmp := filepath.Join(s.Dir, ".tmp-"+key)
	if err := os.Mkdir(tmp, 0o750); err != nil {
		return Result{}, err
	}
	ok := false
	defer func() {
		if !ok {
			_ = os.RemoveAll(tmp)
		}
	}()
	alt := AltAudio(sum)
	dirs := []string{}
	for _, p := range ps {
		dirs = append(dirs, p.Name)
	}
	for i := range alt {
		dirs = append(dirs, "a"+strconv.Itoa(i))
	}
	for _, d := range dirs {
		if err := os.Mkdir(filepath.Join(tmp, d), 0o750); err != nil {
			return Result{}, err
		}
	}
	_, err = t.Run(ctx, Timeout(sum.DurationS), t.FFmpeg, Args(in, tmp, ps, sum.AudioTracks > 0, alt, threads)...)
	if err != nil {
		return Result{}, probe.ProcErr(ctx, err, "ошибка нарезки HLS (ffmpeg)")
	}
	r := Result{Key: key, Audio: len(alt)}
	for _, d := range dirs {
		if err := checkPlaylist(filepath.Join(tmp, d, "index.m3u8")); err != nil {
			return Result{}, mediajob.Permanent{Msg: "HLS: неполный плейлист " + d}
		}
	}
	for _, p := range ps {
		r.Profiles = append(r.Profiles, p.Name)
	}
	if _, err := os.Stat(filepath.Join(tmp, "master.m3u8")); err != nil {
		return Result{}, mediajob.Permanent{Msg: "HLS: нет master.m3u8"}
	}
	subs, err := buildSubs(ctx, t, in, tmp, Subs(sum), sum.DurationS)
	if err != nil {
		return Result{}, err
	}
	for i := range subs {
		if err := checkPlaylist(filepath.Join(tmp, "subs", "s"+strconv.Itoa(i)+".m3u8")); err != nil {
			return Result{}, mediajob.Permanent{Msg: "HLS: неполный плейлист субтитров"}
		}
	}
	r.Subtitles = len(subs)
	if len(alt) > 0 || len(subs) > 0 {
		if err := rewriteMaster(filepath.Join(tmp, "master.m3u8"), alt, subs); err != nil {
			return Result{}, err
		}
	}
	if err := CheckMaster(filepath.Join(tmp, "master.m3u8")); err != nil {
		return Result{}, mediajob.Permanent{Msg: "HLS: неверный master.m3u8"}
	}
	err = filepath.WalkDir(tmp, func(_ string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		fi, err := d.Info()
		if err == nil {
			r.Bytes += fi.Size()
		}
		return err
	})
	if err != nil {
		return Result{}, err
	}
	if err := os.Rename(tmp, filepath.Join(s.Dir, key)); err != nil {
		return Result{}, err
	}
	ok = true
	return r, nil
}

// checkPlaylist: VOD-плейлист с концом и хотя бы одним сегментом, все сегменты на месте.
func checkPlaylist(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()
	dir := filepath.Dir(path)
	segs, end := 0, false
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		l := strings.TrimSpace(sc.Text())
		switch {
		case l == "#EXT-X-ENDLIST":
			end = true
		case strings.HasPrefix(l, "#EXT-X-MAP:"):
			m := mapURI.FindStringSubmatch(l)
			if m == nil {
				return errors.New("hls: неверный EXT-X-MAP")
			}
			if _, err := os.Stat(filepath.Join(dir, m[1])); err != nil {
				return err
			}
		case l != "" && !strings.HasPrefix(l, "#"):
			if strings.ContainsAny(l, "/\\") {
				return errors.New("hls: путь в плейлисте")
			}
			if _, err := os.Stat(filepath.Join(dir, l)); err != nil {
				return err
			}
			segs++
		}
	}
	if err := sc.Err(); err != nil {
		return err
	}
	if !end || segs == 0 {
		return errors.New("hls: плейлист без сегментов или без #EXT-X-ENDLIST")
	}
	return nil
}

// FileRe — все файлы, которые пишет Build (совпадает с выдачей в internal/server).
var FileRe = regexp.MustCompile(`^(master\.m3u8|([0-9]{3,4}p|a[0-3])/(index\.m3u8|init(_[0-9])?\.mp4|seg_[0-9]{5}\.m4s)|subs/s[0-3]\.(m3u8|vtt))$`)

var uriAttr = regexp.MustCompile(`URI="([^"]*)"`)

// CheckMaster: каждая ссылка master.m3u8 (строки вариантов и URI="…") — относительный путь из FileRe, файл есть.
func CheckMaster(path string) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	dir := filepath.Dir(path)
	n := 0
	for _, l := range strings.Split(string(b), "\n") {
		l = strings.TrimSpace(l)
		var refs []string
		if l != "" && !strings.HasPrefix(l, "#") {
			refs = append(refs, l)
		}
		for _, m := range uriAttr.FindAllStringSubmatch(l, -1) {
			refs = append(refs, m[1])
		}
		for _, r := range refs {
			if r == "master.m3u8" || !FileRe.MatchString(r) {
				return fmt.Errorf("hls: ссылка %q вне допустимых", r)
			}
			if _, err := os.Stat(filepath.Join(dir, r)); err != nil {
				return err
			}
			n++
		}
	}
	if n == 0 {
		return errors.New("hls: пустой master")
	}
	return nil
}
