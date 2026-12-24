package server

import (
	"os"
	"regexp"
	"strings"
	"testing"

	"goanime/internal/flags"
	"goanime/internal/frame"
	"goanime/internal/poster"
)

// Сверка маршрутов Echo с реестром docs/route-matrix.md (срез 4).
func TestRoutesMatchMatrix(t *testing.T) {
	b, err := os.ReadFile("../../docs/route-matrix.md")
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	start := strings.Index(s, "## Реестр")
	if start < 0 {
		t.Fatal("нет раздела «Реестр»")
	}
	s = s[start:]
	if end := strings.Index(s[3:], "\n## "); end >= 0 {
		s = s[:end+3]
	}
	row := regexp.MustCompile("(?m)^\\| `([^`]+)` \\| ([A-Z]+) \\|.*\\| (есть|план|скрыт|staging) \\|$")
	param := regexp.MustCompile(`\{([a-z_]+)\}`)
	want := map[string]bool{} // "GET /path" со статусом «есть»
	hidden := map[string]bool{}
	staging := map[string]bool{} // только при APP_ADMIN=true
	rows := 0
	for _, m := range row.FindAllStringSubmatch(s, -1) {
		rows++
		key := m[2] + " " + param.ReplaceAllString(m[1], ":$1")
		switch m[3] {
		case "есть":
			want[key] = true
		case "скрыт":
			hidden[key] = true
		case "staging":
			staging[key] = true
		}
	}
	if rows < 10 {
		t.Fatalf("реестр распознан не полностью: %d строк", rows)
	}
	if len(staging) == 0 {
		t.Fatal("нет строк staging (/login, /logout, /admin)")
	}
	// С APP_ADMIN и флагами из config/flags.yaml (как на сервере): зарегистрированы ровно staging-маршруты сверх «есть».
	fl, err := flags.Load("../../config/flags.yaml")
	if err != nil {
		t.Fatal(err)
	}
	// Публичные зависимости включённых флагов (форма /feedback — только при флаге и заданном Feedback).
	public := Deps{Flags: fl}
	if fl.Enabled("feedback") {
		public.Feedback = newFakeFeedback()
	}
	if fl.Enabled("social_feed") {
		public.Feed = &fakeFeed{}
	}
	if fl.Enabled("title_frames") {
		st, err := frame.Open(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		public.FrameUploads = st
		public.Frames = fakePublicFrames{}
	}
	adminDeps := public
	adminDeps.Admin = &fakeAdmin{sessions: map[string]bool{}}
	adminDeps.AdminMedia = newFakeAdminMedia()
	adminDeps.AdminRights = &fakeAdminRights{}
	adminDeps.Viewers = newFakeViewers()
	adminDeps.AdminViewers = newFakeViewers()
	if fl.Enabled("account_self_service") {
		adminDeps.SelfService = &fakeSelf{fv: newFakeViewers()}
	}
	adminDeps.AdminFeedback = newFakeFeedback()
	adminDeps.Passkeys = &fakePasskeys{}
	adminDeps.Enroll = &fakeEnroll{}
	adminDeps.AdminStaff = &fakeStaff{}
	adminDeps.Ratings = &fakeRatings{}
	if fl.Enabled("articles") {
		adminDeps.Articles = newFakeArticles()
		adminDeps.AdminArticles = newFakeAdminArticles()
	}
	if fl.Enabled("moderation") || fl.Enabled("episode_comments") {
		adminDeps.Moderation = &fakeModerator{}
		adminDeps.Comments = &fakeEpisodeComments{}
	}
	if fl.Enabled("favorites") {
		adminDeps.Favorites = &fakeFavorites{}
	}
	if fl.Enabled("watchlist") {
		adminDeps.Watchlist = &fakeWatchlist{}
	}
	if fl.Enabled("episode_notifications") {
		adminDeps.Follows = &fakeFollows{}
	}
	if fl.Enabled("in_app_notifications") {
		adminDeps.Notifications = newFakeNotifications()
	}
	if fl.Enabled("user_mute") {
		adminDeps.Mutes = fakeMutes{}
	}
	if fl.Enabled("social_feed") {
		adminDeps.Feed = &fakeFeed{}
	}
	if fl.Enabled("view_stats") {
		adminDeps.ViewStats = fakeViewStats{}
	}
	if fl.Enabled("avatar_premoderation") {
		st, err := poster.Open(t.TempDir())
		if err != nil {
			t.Fatal(err)
		}
		adminDeps.Avatars = st
	}
	withAdmin := map[string]bool{}
	for _, r := range New(adminDeps).Router().Routes() {
		withAdmin[r.Method+" "+r.Path] = true
	}
	for key := range staging {
		if !withAdmin[key] {
			t.Errorf("staging-маршрут %s не зарегистрирован при APP_ADMIN", key)
		}
	}
	for key := range withAdmin {
		if !want[key] && !staging[key] {
			t.Errorf("при APP_ADMIN зарегистрирован %s без строки «есть»/«staging»", key)
		}
	}
	got := map[string]bool{}
	for _, r := range New(public).Router().Routes() {
		key := r.Method + " " + r.Path
		got[key] = true
		if staging[key] {
			t.Errorf("маршрут %s (staging) зарегистрирован без APP_ADMIN", key)
		} else if hidden[key] {
			t.Errorf("маршрут %s помечен «скрыт» (уровень/флаг), но зарегистрирован", key)
		} else if !want[key] {
			t.Errorf("маршрут %s зарегистрирован, но в route-matrix.md нет строки со статусом «есть»", key)
		}
	}
	for key := range want {
		if !got[key] {
			t.Errorf("в route-matrix.md %s со статусом «есть», но в Echo не зарегистрирован", key)
		}
	}
}
