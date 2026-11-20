package notify

import (
	"context"
	"strings"
	"testing"
	"time"

	"goanime/internal/db"
	"goanime/internal/mail"
)

func TestBackoff(t *testing.T) {
	if backoff(1) != time.Minute || backoff(8) != 24*time.Hour {
		t.Fatalf("backoff: %v %v", backoff(1), backoff(8))
	}
}

func TestComposeMailRUAndEN(t *testing.T) {
	row := db.GetNotifyJobMailRow{
		Email: "viewer@example.com", Locale: "ru",
		Number: 3, EpisodeTitle: "Начало <script>", AnimeTitle: "Фонарь & co",
		Slug: "lantern",
	}
	m := composeMail(context.Background(), "https://hp.example/", row, "tok_abc")
	if m.To != "viewer@example.com" {
		t.Fatal(m.To)
	}
	if !strings.Contains(m.Subject, "Фонарь & co") || !strings.Contains(m.Subject, "серия 3") {
		t.Fatalf("тема: %s", m.Subject)
	}
	if !strings.Contains(m.Text, "https://hp.example/anime/lantern/episodes/3") {
		t.Fatalf("ссылка: %s", m.Text)
	}
	if !strings.Contains(m.Text, "https://hp.example/account/notifications/unsubscribe?t=tok_abc") {
		t.Fatalf("отписка: %s", m.Text)
	}
	if m.ListUnsubscribe != "https://hp.example/account/notifications/unsubscribe?t=tok_abc" {
		t.Fatal(m.ListUnsubscribe)
	}
	if strings.Contains(m.HTML, "<script>") || !strings.Contains(m.HTML, "Начало &lt;script&gt;") {
		t.Fatalf("HTML не экранирован: %s", m.HTML)
	}
	if strings.Contains(m.HTML, "Фонарь & co") { // должно быть &amp;
		if !strings.Contains(m.HTML, "Фонарь &amp; co") {
			t.Fatalf("амперсанд: %s", m.HTML)
		}
	}

	row.Locale = "en"
	row.AnimeTitleEn = "Lantern EN"
	row.EpisodeTitleEn = "The Start"
	en := composeMail(context.Background(), "https://hp.example", row, "tok_abc")
	if !strings.Contains(en.Subject, "Lantern EN") || !strings.Contains(en.Subject, "episode 3") {
		t.Fatalf("EN тема: %s", en.Subject)
	}
	if !strings.Contains(en.Text, "The Start") || !strings.Contains(en.Text, "Unsubscribe") {
		t.Fatalf("EN тело: %s", en.Text)
	}
}

func TestComposeMailDefaultLocaleRU(t *testing.T) {
	m := composeMail(context.Background(), "https://hp.example", db.GetNotifyJobMailRow{
		Email: "a@example.com", Locale: "", Number: 1, AnimeTitle: "Тайтл", Slug: "slug",
	}, "t")
	if !strings.Contains(m.Subject, "Новая серия") {
		t.Fatalf("пустой locale должен дать RU: %s", m.Subject)
	}
}

func TestClipErrScrubs(t *testing.T) {
	s := clipErr("rcpt: 550 <viewer@example.com> user unknown")
	if strings.Contains(s, "viewer@example.com") {
		t.Fatalf("адрес в ошибке: %s", s)
	}
}

func TestRecorderIsSender(t *testing.T) {
	var r mail.Recorder
	if err := r.Send(context.Background(), mail.Message{To: "a@example.com", Subject: "s", Text: "t"}); err != nil {
		t.Fatal(err)
	}
	if len(r.Messages()) != 1 {
		t.Fatal("не записалось")
	}
}
