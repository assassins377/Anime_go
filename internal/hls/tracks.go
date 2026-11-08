package hls

// Дорожки (ADR 0026): несколько аудиодорожек — альтернативная группа HLS (a0…a3), текстовые
// субтитры — WebVTT одним сегментом на дорожку (subs/s0…s3). Одна аудиодорожка без субтитров —
// прежняя раскладка ADR 0012 (звук внутри профилей), плееры и сохранённые каталоги не меняются.

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"html"
	"math"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"goanime/internal/probe"
)

// Пределы дорожек.
const (
	MaxAudioRenditions = 4
	MaxSubtitles       = 4
	AudioKbps          = 128
	SubtitleTimeout    = 2 * time.Minute
	MaxVTTBytes        = 2 << 20
	maxCues            = 20000
	maxCueLines        = 4
	maxCueLine         = 500
)

// AltAudio — дорожки для альтернативной группы: только если их больше одной (первые MaxAudioRenditions).
func AltAudio(sum probe.Summary) []probe.Track {
	if len(sum.Audio) < 2 {
		return nil
	}
	return sum.Audio[:min(len(sum.Audio), MaxAudioRenditions)]
}

// Subs — текстовые субтитры для HLS (первые MaxSubtitles).
func Subs(sum probe.Summary) []probe.Track {
	return sum.Subtitles[:min(len(sum.Subtitles), MaxSubtitles)]
}

var langNames = map[string]string{"ja": "Японский", "ru": "Русский", "en": "Английский", "uk": "Украинский", "kk": "Казахский",
	"de": "Немецкий", "fr": "Французский", "es": "Испанский", "it": "Итальянский", "ko": "Корейский", "zh": "Китайский",
	"pt": "Португальский", "be": "Белорусский"}

// Labels — подписи дорожек для меню: из проверенного кода языка, без текста из файла.
// Неизвестный язык — «<fallback> N»; повтор языка — «Русский 2».
func Labels(ts []probe.Track, fallback string) []string {
	out := make([]string, len(ts))
	seen := map[string]int{}
	for i, t := range ts {
		l, ok := langNames[t.Lang]
		if !ok {
			l = fallback + " " + strconv.Itoa(i+1)
		}
		seen[l]++
		if n := seen[l]; n > 1 {
			l += " " + strconv.Itoa(n)
		}
		out[i] = l
	}
	return out
}

func defaultAudio(ts []probe.Track) int {
	for i, t := range ts {
		if t.Default {
			return i
		}
	}
	return 0
}

var (
	vttTiming = regexp.MustCompile(`^((?:\d{2,}:)?\d{2}:\d{2}\.\d{3}) --> ((?:\d{2,}:)?\d{2}:\d{2}\.\d{3})`)
	vttTag    = regexp.MustCompile(`<[^>]*>`)
)

// SanitizeVTT пересобирает WebVTT: только таймкоды и текст. Теги, настройки cue, STYLE/REGION/NOTE
// отбрасываются, текст — валидный UTF-8 с экранированием & < >, пределы на число и длину строк.
// Нет ни одной реплики — ошибка (дорожка не публикуется).
func SanitizeVTT(in []byte) ([]byte, error) {
	if len(in) > MaxVTTBytes {
		return nil, errors.New("vtt: слишком большой файл")
	}
	in = bytes.TrimPrefix(in, []byte("\xef\xbb\xbf"))
	if !bytes.HasPrefix(in, []byte("WEBVTT")) {
		return nil, errors.New("vtt: нет заголовка WEBVTT")
	}
	text := strings.ToValidUTF8(strings.ReplaceAll(string(in), "\r\n", "\n"), "\uFFFD")
	var b strings.Builder
	b.WriteString("WEBVTT\n")
	cues := 0
	for _, block := range strings.Split(text, "\n\n") {
		lines := strings.Split(strings.Trim(block, "\n"), "\n")
		at := -1
		for i, l := range lines {
			if vttTiming.MatchString(l) {
				at = i
				break
			}
		}
		if at < 0 || at > 1 { // таймкод — первая строка или после идентификатора
			continue
		}
		m := vttTiming.FindStringSubmatch(lines[at])
		var body []string
		for _, l := range lines[at+1:] {
			l = strings.TrimSpace(html.UnescapeString(vttTag.ReplaceAllString(l, "")))
			if l == "" || strings.Contains(l, "-->") {
				continue
			}
			if r := []rune(l); len(r) > maxCueLine {
				l = string(r[:maxCueLine])
			}
			body = append(body, strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;").Replace(l))
			if len(body) == maxCueLines {
				break
			}
		}
		if len(body) == 0 {
			continue
		}
		if cues++; cues > maxCues {
			return nil, errors.New("vtt: слишком много реплик")
		}
		fmt.Fprintf(&b, "\n%s --> %s\n%s\n", m[1], m[2], strings.Join(body, "\n"))
	}
	if cues == 0 {
		return nil, errors.New("vtt: нет реплик")
	}
	return []byte(b.String()), nil
}

// subtitlePlaylist — VOD-плейлист из одного сегмента WebVTT на всю длительность.
func subtitlePlaylist(vtt string, durationS float64) string {
	d := math.Max(durationS, 1)
	return fmt.Sprintf("#EXTM3U\n#EXT-X-VERSION:3\n#EXT-X-TARGETDURATION:%d\n#EXT-X-MEDIA-SEQUENCE:0\n#EXT-X-PLAYLIST-TYPE:VOD\n#EXTINF:%.3f,\n%s\n#EXT-X-ENDLIST\n",
		int(math.Ceil(d)), d, vtt)
}

// buildSubs извлекает текстовые субтитры в tmp/subs: ffmpeg → WebVTT → SanitizeVTT → s<N>.vtt + s<N>.m3u8.
// Дорожка, которая не извлеклась или пуста, пропускается (видео публикуется без неё).
func buildSubs(ctx context.Context, t probe.Tools, in, tmp string, subs []probe.Track, durationS float64) ([]probe.Track, error) {
	if len(subs) == 0 {
		return nil, nil
	}
	dir := filepath.Join(tmp, "subs")
	if err := os.Mkdir(dir, 0o750); err != nil {
		return nil, err
	}
	var ok []probe.Track
	for _, s := range subs {
		n := len(ok)
		raw := filepath.Join(dir, "raw.vtt")
		_, err := t.Run(ctx, SubtitleTimeout, t.FFmpeg, "-nostdin", "-hide_banner", "-v", "error", "-protocol_whitelist", "file",
			"-i", "file:"+in, "-map", "0:s:"+strconv.Itoa(s.Index), "-c:s", "webvtt", "-fs", strconv.Itoa(MaxVTTBytes+1), "-f", "webvtt", "-y", "file:"+raw)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		var clean []byte
		if err == nil {
			var b []byte
			if b, err = os.ReadFile(raw); err == nil {
				clean, err = SanitizeVTT(b)
			}
		}
		_ = os.Remove(raw)
		if err != nil {
			continue
		}
		name := "s" + strconv.Itoa(n)
		if err := os.WriteFile(filepath.Join(dir, name+".vtt"), clean, 0o640); err != nil {
			return nil, err
		}
		if err := os.WriteFile(filepath.Join(dir, name+".m3u8"), []byte(subtitlePlaylist(name+".vtt", durationS)), 0o640); err != nil {
			return nil, err
		}
		ok = append(ok, s)
	}
	if len(ok) == 0 {
		_ = os.Remove(dir)
	}
	return ok, nil
}

var mediaAudio = regexp.MustCompile(`^#EXT-X-MEDIA:TYPE=AUDIO,.*URI="a([0-9])/index\.m3u8"`)
var mediaName = regexp.MustCompile(`NAME="[^"]*"`)

// rewriteMaster: подписи аудиодорожек из Labels (вместо служебных имён ffmpeg), группа субтитров
// и ссылка на неё в каждом варианте. URI — только относительные пути этого каталога.
func rewriteMaster(path string, audio, subs []probe.Track) error {
	b, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	al, sl := Labels(audio, "Дорожка"), Labels(subs, "Субтитры")
	var out strings.Builder
	sc := bufio.NewScanner(bytes.NewReader(b))
	for sc.Scan() {
		l := sc.Text()
		if m := mediaAudio.FindStringSubmatch(l); m != nil {
			i, _ := strconv.Atoi(m[1])
			if i >= len(al) {
				return errors.New("hls: лишняя аудиодорожка в master")
			}
			l = mediaName.ReplaceAllString(l, `NAME="`+al[i]+`"`)
		}
		if strings.HasPrefix(l, "#EXT-X-STREAM-INF:") && len(subs) > 0 {
			l += `,SUBTITLES="subs"`
		}
		out.WriteString(l + "\n")
		if strings.HasPrefix(l, "#EXT-X-VERSION:") {
			for i, s := range subs {
				lang := ""
				if s.Lang != "" {
					lang = `,LANGUAGE="` + s.Lang + `"`
				}
				fmt.Fprintf(&out, "#EXT-X-MEDIA:TYPE=SUBTITLES,GROUP-ID=\"subs\",NAME=\"%s\"%s,DEFAULT=NO,AUTOSELECT=NO,FORCED=NO,URI=\"subs/s%d.m3u8\"\n", sl[i], lang, i)
			}
		}
	}
	if err := sc.Err(); err != nil {
		return err
	}
	return os.WriteFile(path, []byte(out.String()), 0o640)
}
