// Package probe — проверка исходного видео в media-worker (ADR 0011): ffprobe (формат, потоки,
// пределы) и фактическое декодирование первых секунд видео ffmpeg. Внешние процессы — с пустым
// окружением, только протокол file, с таймаутами; при отмене контекста процесс убивается.
package probe

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"time"

	"goanime/internal/mediajob"
	"goanime/internal/mediasrc"
)

// Пределы (ADR 0011).
const (
	MinDuration   = 1.0
	MaxDuration   = 6 * 3600.0
	MinSide       = 64
	MaxWidth      = 7680
	MaxHeight     = 4320
	MaxStreams    = 16
	MaxAudio      = 8
	DecodeSeconds = 30
	ProbeTimeout  = 60 * time.Second
	DecodeTimeout = 5 * time.Minute
	maxOutput     = 1 << 20
)

// VideoCodecs — допустимые кодеки видео.
var VideoCodecs = []string{"h264", "hevc", "vp8", "vp9", "av1", "mpeg4"}

// Summary — сводка в media_sources.probe (без тегов-метаданных файла).
type Summary struct {
	Format      string   `json:"format"`
	DurationS   float64  `json:"duration_s"`
	Width       int      `json:"width"`
	Height      int      `json:"height"`
	VideoCodec  string   `json:"video_codec"`
	FPS         float64  `json:"fps,omitempty"`
	AudioTracks int      `json:"audio_tracks"`
	AudioCodecs []string `json:"audio_codecs,omitempty"`
	// Дорожки для HLS (ADR 0026): только порядковый номер внутри типа, язык (проверенный код) и флаг
	// «по умолчанию». Названия (title) и прочие теги файла не сохраняются: это недоверенный текст.
	Audio     []Track `json:"audio,omitempty"`
	Subtitles []Track `json:"subtitles,omitempty"`
	// SubtitlesSkipped — субтитры в неподдерживаемом (растровом и т. п.) формате: в HLS не попадают.
	SubtitlesSkipped int `json:"subtitles_skipped,omitempty"`
}

// Track — дорожка исходника: Index — номер среди потоков своего типа (0:a:N / 0:s:N).
type Track struct {
	Index   int    `json:"index"`
	Lang    string `json:"lang,omitempty"`
	Default bool   `json:"default,omitempty"`
}

// TextSubtitleCodecs — текстовые субтитры, которые ffmpeg переводит в WebVTT (ADR 0026).
// Растровые (hdmv_pgs_subtitle, dvd_subtitle, dvb_subtitle) не поддерживаются.
var TextSubtitleCodecs = []string{"subrip", "mov_text", "webvtt", "ass", "ssa", "text"}

var lang3to2 = map[string]string{"jpn": "ja", "rus": "ru", "eng": "en", "ukr": "uk", "kaz": "kk", "deu": "de", "ger": "de",
	"fra": "fr", "fre": "fr", "spa": "es", "ita": "it", "kor": "ko", "zho": "zh", "chi": "zh", "por": "pt", "bel": "be"}

// Lang — код языка из тега дорожки: только [a-z]{2,3} (ISO 639-1/2), трёхбуквенные известные — в двухбуквенные;
// «und», «zxx», «mul», мусор — "" (язык не указан).
func Lang(tag string) string {
	l := strings.ToLower(strings.TrimSpace(tag))
	if len(l) < 2 || len(l) > 3 || strings.Trim(l, "abcdefghijklmnopqrstuvwxyz") != "" || l == "und" || l == "zxx" || l == "mul" || l == "mis" {
		return ""
	}
	if v, ok := lang3to2[l]; ok {
		return v
	}
	return l
}

// Tools — пути к ffprobe и ffmpeg.
type Tools struct {
	FFprobe, FFmpeg string
}

type ffStream struct {
	CodecType    string `json:"codec_type"`
	CodecName    string `json:"codec_name"`
	Width        int    `json:"width"`
	Height       int    `json:"height"`
	AvgFrameRate string `json:"avg_frame_rate"`
	Tags         struct {
		Language string `json:"language"`
	} `json:"tags"`
	Disposition struct {
		Default int `json:"default"`
	} `json:"disposition"`
}

type ffOut struct {
	Streams []ffStream `json:"streams"`
	Format  struct {
		FormatName string `json:"format_name"`
		Duration   string `json:"duration"`
	} `json:"format"`
}

func bad(format string, a ...any) error { return mediajob.Permanent{Msg: fmt.Sprintf(format, a...)} }

// Check проверяет файл: ffprobe, затем декодирование. Ошибки входных данных — mediajob.Permanent.
func (t Tools) Check(ctx context.Context, path, container string) (Summary, error) {
	s, err := t.Probe(ctx, path, container)
	if err != nil {
		return Summary{}, err
	}
	// ffmpeg 7 при ошибках декодирования может завершиться с кодом 0: при -v error любая строка
	// в stderr — ошибка, значит файл повреждён.
	_, errOut, err := t.run(ctx, DecodeTimeout, t.FFmpeg, "-nostdin", "-hide_banner", "-v", "error", "-xerror",
		"-protocol_whitelist", "file", "-threads", "1", "-i", "file:"+path,
		"-map", "0:v:0", "-t", strconv.Itoa(DecodeSeconds), "-f", "null", "-")
	if err != nil {
		return Summary{}, procErr(ctx, err, decodeMsg)
	}
	if strings.TrimSpace(errOut) != "" {
		return Summary{}, fmt.Errorf("%w: %s", mediajob.Permanent{Msg: decodeMsg}, firstLine(errOut))
	}
	return s, nil
}

// Probe — только ffprobe и проверка пределов (без декодирования); нужен задаче HLS.
func (t Tools) Probe(ctx context.Context, path, container string) (Summary, error) {
	if !filepath.IsAbs(path) {
		return Summary{}, errors.New("probe: нужен абсолютный путь")
	}
	out, _, err := t.run(ctx, ProbeTimeout, t.FFprobe, "-v", "error", "-protocol_whitelist", "file",
		"-print_format", "json", "-show_format", "-show_streams", "-i", "file:"+path)
	if err != nil {
		return Summary{}, procErr(ctx, err, "файл не распознан как видео")
	}
	return Analyze(out, container)
}

// Run — внешний процесс с теми же ограничениями (пустое окружение, таймаут, SIGKILL при отмене);
// stderr — хвост для журнала воркера.
func (t Tools) Run(ctx context.Context, timeout time.Duration, bin string, args ...string) (string, error) {
	_, e, err := t.run(ctx, timeout, bin, args...)
	return e, err
}

// ProcErr — классификация ошибки процесса (см. procErr).
func ProcErr(ctx context.Context, err error, msg string) error { return procErr(ctx, err, msg) }

const decodeMsg = "видео не декодируется (файл повреждён)"

func firstLine(s string) string {
	l, _, _ := strings.Cut(strings.TrimSpace(s), "\n")
	return l
}

// procErr: отмена/таймаут — как есть (повтор или прерывание), ненулевой код — ошибка входных данных.
func procErr(ctx context.Context, err error, msg string) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if errors.Is(err, context.DeadlineExceeded) {
		return err
	}
	var ee *exec.ExitError
	if errors.As(err, &ee) {
		return fmt.Errorf("%w: %v", mediajob.Permanent{Msg: msg}, err)
	}
	return err
}

// Analyze разбирает вывод ffprobe и проверяет пределы.
func Analyze(out []byte, container string) (Summary, error) {
	var f ffOut
	if err := json.Unmarshal(out, &f); err != nil {
		return Summary{}, bad("файл не распознан как видео")
	}
	names := strings.Split(f.Format.FormatName, ",")
	switch {
	case container == mediasrc.MP4 && (slices.Contains(names, "mp4") || slices.Contains(names, "mov")):
	case container == mediasrc.Matroska && (slices.Contains(names, "matroska") || slices.Contains(names, "webm")):
	default:
		return Summary{}, bad("формат не совпадает с сигнатурой файла")
	}
	if len(f.Streams) > MaxStreams {
		return Summary{}, bad("слишком много потоков (%d, допустимо до %d)", len(f.Streams), MaxStreams)
	}
	s := Summary{Format: container}
	var video *ffStream
	subs := 0
	for i := range f.Streams {
		st := &f.Streams[i]
		switch st.CodecType {
		case "video":
			if video == nil {
				video = st
			}
		case "audio":
			s.Audio = append(s.Audio, Track{Index: s.AudioTracks, Lang: Lang(st.Tags.Language), Default: st.Disposition.Default == 1})
			s.AudioTracks++
			if !slices.Contains(s.AudioCodecs, st.CodecName) {
				s.AudioCodecs = append(s.AudioCodecs, st.CodecName)
			}
		case "subtitle":
			if slices.Contains(TextSubtitleCodecs, st.CodecName) {
				s.Subtitles = append(s.Subtitles, Track{Index: subs, Lang: Lang(st.Tags.Language), Default: st.Disposition.Default == 1})
			} else {
				s.SubtitlesSkipped++
			}
			subs++
		}
	}
	if video == nil {
		return Summary{}, bad("нет видеопотока")
	}
	if s.AudioTracks > MaxAudio {
		return Summary{}, bad("слишком много аудиодорожек (%d, допустимо до %d)", s.AudioTracks, MaxAudio)
	}
	if !slices.Contains(VideoCodecs, video.CodecName) {
		return Summary{}, bad("кодек видео не поддерживается")
	}
	if video.Width < MinSide || video.Height < MinSide || video.Width > MaxWidth || video.Height > MaxHeight {
		return Summary{}, bad("размер кадра вне пределов (%d×%d)", video.Width, video.Height)
	}
	d, err := strconv.ParseFloat(f.Format.Duration, 64)
	if err != nil || math.IsNaN(d) || d < MinDuration || d > MaxDuration {
		return Summary{}, bad("длительность вне пределов (от 1 с до 6 ч)")
	}
	s.DurationS = math.Round(d*10) / 10
	s.Width, s.Height, s.VideoCodec = video.Width, video.Height, video.CodecName
	if n, dd, ok := strings.Cut(video.AvgFrameRate, "/"); ok {
		a, e1 := strconv.ParseFloat(n, 64)
		b, e2 := strconv.ParseFloat(dd, 64)
		if e1 == nil && e2 == nil && b > 0 && a/b > 0 && a/b < 1000 {
			s.FPS = math.Round(a/b*1000) / 1000
		}
	}
	for i, c := range s.AudioCodecs {
		if len(c) > 32 {
			s.AudioCodecs[i] = c[:32]
		}
	}
	return s, nil
}

// run запускает инструмент: пустое окружение (только PATH), без stdin, ограниченный вывод,
// таймаут; при отмене — SIGKILL. stderr в ошибку не попадает целиком (только хвост для журнала воркера).
func (t Tools) run(ctx context.Context, timeout time.Duration, bin string, args ...string) (out []byte, errOut string, err error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, bin, args...)
	cmd.Env = []string{"PATH=/usr/local/bin:/usr/bin:/bin"}
	cmd.Stdin = nil
	var stdout, stderr limited
	stdout.max, stderr.max = maxOutput, 4096
	cmd.Stdout, cmd.Stderr = &stdout, &stderr
	cmd.WaitDelay = 5 * time.Second
	err = cmd.Run()
	if ctx.Err() == context.DeadlineExceeded {
		return nil, "", fmt.Errorf("%s: %w", filepath.Base(bin), context.DeadlineExceeded)
	}
	if err != nil {
		return nil, "", fmt.Errorf("%s: %w: %s", filepath.Base(bin), err, firstLine(stderr.String()))
	}
	if stdout.over {
		return nil, "", mediajob.Permanent{Msg: "слишком большой вывод ffprobe"}
	}
	return stdout.Bytes(), stderr.String(), nil
}

// limited — буфер, молча отбрасывающий всё сверх max.
type limited struct {
	bytes.Buffer
	max  int
	over bool
}

func (l *limited) Write(p []byte) (int, error) {
	if room := l.max - l.Len(); room < len(p) {
		l.over = true
		if room > 0 {
			l.Buffer.Write(p[:room])
		}
		return len(p), nil
	}
	return l.Buffer.Write(p)
}

var _ io.Writer = (*limited)(nil)
