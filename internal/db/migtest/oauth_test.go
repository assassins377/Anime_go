package migtest

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"goanime/internal/auth"
	"goanime/internal/mail"
	"goanime/internal/oauth"
	"goanime/internal/viewer"
)

type oauthBlocker struct{ banned map[int64]bool }

func (b oauthBlocker) LoginBlock(_ context.Context, id int64) (string, time.Time, bool, error) {
	return "спам", time.Time{}, b.banned[id], nil
}

// TestViewerOAuth — ADR 0090 на настоящей БД под рантайм-ролью: state одноразовый и привязан к браузеру
// и провайдеру (replay, mix-up, чужой браузер, срок), вход, санкция, отказ при занятом адресе (без
// автопривязки), приглашение, регистрация без пароля, привязка только из своей сессии, отвязка
// последнего способа, свежесть подтверждения, выгрузка, каскад удаления, повторная открытая регистрация.
func TestViewerOAuth(t *testing.T) {
	ctx := context.Background()
	url := migratedAsOwner(t)
	mig, err := pgxpool.New(ctx, asRole(t, url, migratorRole))
	if err != nil {
		t.Fatal(err)
	}
	defer mig.Close()
	app, err := pgxpool.New(ctx, asRole(t, url, appRole))
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	one := func(sql string, args ...any) int64 {
		t.Helper()
		var n int64
		if err := mig.QueryRow(ctx, sql, args...).Scan(&n); err != nil {
			t.Fatalf("%s: %v", sql, err)
		}
		return n
	}
	const pw = "correct horse battery staple"
	hash, _ := auth.HashPassword(pw)
	block := oauthBlocker{banned: map[int64]bool{}}
	rec := &mail.Recorder{}
	now := time.Now()
	svc := viewer.Service{DB: app, Mail: rec, SyncMail: true, BaseURL: "https://example.test", LoginBlocker: block, Now: func() time.Time { return now }}

	begin := func(p oauth.Provider, purpose, sess, inv string) viewer.OAuthBegin {
		t.Helper()
		b, err := svc.OAuthStart(ctx, p, purpose, sess, "/catalog", inv)
		if err != nil {
			t.Fatal(err)
		}
		return b
	}
	flow := func(p oauth.Provider, sub, email string, verified bool, sess string, openReg bool) (viewer.OAuthOutcome, error) {
		t.Helper()
		purpose := viewer.PurposeLogin
		if sess != "" {
			purpose = viewer.PurposeLink
		}
		b := begin(p, purpose, sess, "")
		st, err := svc.OAuthConsume(ctx, p, b.State, b.Binding)
		if err != nil {
			t.Fatal(err)
		}
		return svc.OAuthFinish(ctx, st, oauth.Identity{Provider: p, Subject: sub, Email: email, EmailVerified: verified}, sess, openReg)
	}

	// --- state: чужой браузер, mix-up, повтор, срок, формат.
	b := begin(oauth.Google, viewer.PurposeLogin, "", "")
	other, _ := oauth.Random()
	if _, err := svc.OAuthConsume(ctx, oauth.Google, b.State, other); !errors.Is(err, viewer.ErrOAuthState) {
		t.Fatalf("чужой браузер: %v", err)
	}
	if _, err := svc.OAuthConsume(ctx, oauth.Google, b.State, b.Binding); !errors.Is(err, viewer.ErrOAuthState) {
		t.Fatalf("state после неудачной попытки должен быть погашен: %v", err)
	}
	b = begin(oauth.Google, viewer.PurposeLogin, "", "")
	if _, err := svc.OAuthConsume(ctx, oauth.Yandex, b.State, b.Binding); !errors.Is(err, viewer.ErrOAuthState) {
		t.Fatalf("mix-up (state Google на возврате Яндекса): %v", err)
	}
	b = begin(oauth.Google, viewer.PurposeLogin, "", "")
	st, err := svc.OAuthConsume(ctx, oauth.Google, b.State, b.Binding)
	if err != nil || st.Verifier != b.Verifier || st.Nonce != b.Nonce || st.Next != "/catalog" {
		t.Fatalf("%+v %v", st, err)
	}
	if _, err := svc.OAuthConsume(ctx, oauth.Google, b.State, b.Binding); !errors.Is(err, viewer.ErrOAuthState) {
		t.Fatalf("повтор того же state (replay): %v", err)
	}
	if _, err := svc.OAuthFinish(ctx, st, oauth.Identity{Provider: oauth.VK, Subject: "1"}, "", true); !errors.Is(err, viewer.ErrOAuthState) {
		t.Fatalf("личность другого провайдера: %v", err)
	}
	b = begin(oauth.VK, viewer.PurposeLogin, "", "")
	later := svc
	later.Now = func() time.Time { return now.Add(11 * time.Minute) }
	if _, err := later.OAuthConsume(ctx, oauth.VK, b.State, b.Binding); !errors.Is(err, viewer.ErrOAuthState) {
		t.Fatalf("истёкший state: %v", err)
	}
	if _, err := svc.OAuthConsume(ctx, oauth.VK, "short", "short"); !errors.Is(err, viewer.ErrOAuthState) {
		t.Fatal(err)
	}
	if _, err := svc.OAuthStart(ctx, "github", viewer.PurposeLogin, "", "", ""); !errors.Is(err, viewer.ErrOAuthState) {
		t.Fatal("неизвестный провайдер")
	}

	// --- занятый адрес: без автопривязки (и для подтверждённого провайдером адреса).
	alice := one(`INSERT INTO viewer_users (email, password_hash, email_confirmed_at) VALUES ('alice@example.com', $1, now()) RETURNING id`, hash)
	if _, err := flow(oauth.Google, "g-alice", "Alice@Example.com", true, "", true); !errors.Is(err, viewer.ErrOAuthEmailExists) {
		t.Fatalf("автопривязка по адресу: %v", err)
	}
	// Регистрация только по приглашению.
	if _, err := flow(oauth.Google, "g-new", "new@example.com", true, "", false); !errors.Is(err, viewer.ErrOAuthInviteOnly) {
		t.Fatalf("invite only: %v", err)
	}
	if _, err := flow(oauth.Google, "g-new", "", true, "", true); !errors.Is(err, viewer.ErrOAuthNoEmail) {
		t.Fatalf("без адреса: %v", err)
	}

	// --- новый аккаунт (Google, адрес подтверждён).
	out, err := flow(oauth.Google, "g-new", "new@example.com", true, "", true)
	if err != nil || out.Kind != "signup" || out.Pending == "" {
		t.Fatalf("%+v %v", out, err)
	}
	pi, err := svc.OAuthPendingInfo(ctx, out.Pending)
	if err != nil || pi.Email != "new@example.com" || !pi.Verified || pi.Provider != oauth.Google {
		t.Fatalf("%+v %v", pi, err)
	}
	tokNew, next, err := svc.OAuthSignup(ctx, out.Pending, "192.0.2.1")
	if err != nil || next != "/catalog" {
		t.Fatalf("signup: %v %q", err, next)
	}
	if _, _, err := svc.OAuthSignup(ctx, out.Pending, "192.0.2.1"); !errors.Is(err, viewer.ErrToken) {
		t.Fatalf("повтор регистрации по тому же токену: %v", err)
	}
	se, err := svc.Session(ctx, tokNew)
	if err != nil || !se.Confirmed {
		t.Fatalf("%+v %v", se, err)
	}
	newID := se.UserID
	// Пароля нет: вход паролем и смена пароля закрыты, хеш не пустой.
	if _, err := svc.Login(ctx, "new@example.com", "", "192.0.2.1"); !errors.Is(err, viewer.ErrInvalid) {
		t.Fatal(err)
	}
	// Повторный вход тем же внешним аккаунтом.
	out, err = flow(oauth.Google, "g-new", "new@example.com", true, "", true)
	if err != nil || out.Kind != "login" || out.Session == "" {
		t.Fatalf("%+v %v", out, err)
	}
	// Санкция «вход».
	block.banned[newID] = true
	var ban viewer.LoginBanned
	if _, err := flow(oauth.Google, "g-new", "", true, "", true); !errors.As(err, &ban) {
		t.Fatalf("санкция: %v", err)
	}
	block.banned[newID] = false

	// --- свежесть подтверждения для аккаунта без пароля.
	if err := svc.OAuthReauth(ctx, tokNew, ""); err != nil {
		t.Fatalf("свежий вход: %v", err)
	}
	if _, err := mig.Exec(ctx, `UPDATE viewer_sessions SET created_at = now() - interval '30 minutes', last_seen_at = now() WHERE user_id = $1`, newID); err != nil {
		t.Fatal(err)
	}
	if err := svc.OAuthReauth(ctx, tokNew, "anything"); !errors.Is(err, viewer.ErrReauthStale) {
		t.Fatalf("устаревший вход: %v", err)
	}
	if _, err := svc.ExportData(ctx, tokNew, ""); !errors.Is(err, viewer.ErrReauthStale) {
		t.Fatalf("выгрузка без свежего входа: %v", err)
	}
	if _, err := svc.DeleteSelf(ctx, tokNew, "", "удалить"); !errors.Is(err, viewer.ErrReauthStale) {
		t.Fatalf("удаление без свежего входа: %v", err)
	}
	_, _ = mig.Exec(ctx, `UPDATE viewer_sessions SET created_at = now() WHERE user_id = $1`, newID)

	// --- отвязка последнего способа входа запрещена.
	if err := svc.OAuthUnlink(ctx, tokNew, "", oauth.Google); !errors.Is(err, viewer.ErrOAuthLastMethod) {
		t.Fatalf("последний способ: %v", err)
	}

	// --- привязка из сессии Алисы (пароль), чужой сессией, уже занятый внешний аккаунт.
	aliceTok, err := svc.Login(ctx, "alice@example.com", pw, "192.0.2.2")
	if err != nil {
		t.Fatal(err)
	}
	if err := svc.OAuthReauth(ctx, aliceTok, "wrong password"); !errors.Is(err, viewer.ErrInvalid) {
		t.Fatalf("неверный пароль: %v", err)
	}
	if _, err := flow(oauth.Google, "g-new", "", true, aliceTok, true); !errors.Is(err, viewer.ErrOAuthTaken) {
		t.Fatalf("чужой внешний аккаунт: %v", err)
	}
	// Возврат привязки в другой сессии (не той, что начала) — отказ.
	lb := begin(oauth.Yandex, viewer.PurposeLink, aliceTok, "")
	lst, err := svc.OAuthConsume(ctx, oauth.Yandex, lb.State, lb.Binding)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := svc.OAuthFinish(ctx, lst, oauth.Identity{Provider: oauth.Yandex, Subject: "y-alice"}, tokNew, true); !errors.Is(err, viewer.ErrOAuthState) {
		t.Fatalf("привязка в чужой сессии: %v", err)
	}
	out, err = flow(oauth.Yandex, "y-alice", "alice@yandex.ru", true, aliceTok, true)
	if err != nil || out.Kind != "linked" {
		t.Fatalf("%+v %v", out, err)
	}
	if _, err := flow(oauth.Yandex, "y-alice2", "", true, aliceTok, true); !errors.Is(err, viewer.ErrOAuthHasProvider) {
		t.Fatalf("второй аккаунт того же провайдера: %v", err)
	}
	list, pwSet, err := svc.OAuthIdentities(ctx, aliceTok)
	if err != nil || len(list) != 1 || !pwSet || list[0].Provider != oauth.Yandex {
		t.Fatalf("%+v %v %v", list, pwSet, err)
	}
	// Вход через привязанный Яндекс открывает аккаунт Алисы.
	out, err = flow(oauth.Yandex, "y-alice", "", true, "", true)
	if err != nil || out.Kind != "login" {
		t.Fatal(err)
	}
	if s2, _ := svc.Session(ctx, out.Session); s2.UserID != alice {
		t.Fatalf("сессия не Алисы: %d", s2.UserID)
	}
	// Отвязка у аккаунта с паролем — по паролю.
	if err := svc.OAuthUnlink(ctx, aliceTok, pw, oauth.Yandex); err != nil {
		t.Fatal(err)
	}
	var actions []string
	rows, _ := mig.Query(ctx, `SELECT action || ':' || details::text || ':' || coalesce(ip,'') FROM admin_audit_log WHERE action LIKE 'viewer.oauth_%' ORDER BY id`)
	for rows.Next() {
		var a string
		_ = rows.Scan(&a)
		actions = append(actions, a)
	}
	rows.Close()
	j := strings.Join(actions, " ")
	if !strings.Contains(j, "viewer.oauth_signup") || !strings.Contains(j, "viewer.oauth_link") || !strings.Contains(j, "viewer.oauth_unlink") || strings.Contains(j, "@") {
		t.Fatalf("журнал: %s", j)
	}

	// --- VK: адрес не подтверждён → аккаунт без подтверждения, письмо со ссылкой.
	out, err = flow(oauth.VK, "vk-1", "vk@example.com", false, "", true)
	if err != nil {
		t.Fatal(err)
	}
	vkTok, _, err := svc.OAuthSignup(ctx, out.Pending, "192.0.2.3")
	if err != nil {
		t.Fatal(err)
	}
	if s3, _ := svc.Session(ctx, vkTok); s3.Confirmed {
		t.Fatal("адрес VK не должен считаться подтверждённым")
	}
	if len(rec.Messages()) == 0 {
		t.Fatal("нет письма подтверждения")
	}
	vkID := one(`SELECT user_id FROM viewer_oauth_identities WHERE provider = 'vk' AND subject = 'vk-1'`)
	// Повторная открытая регистрация неподтверждённого адреса снимает привязку прежнего владельца.
	if _, err := svc.RegisterOpen(ctx, "vk@example.com", "another long password", "192.0.2.4"); err != nil {
		t.Fatal(err)
	}
	if n := one(`SELECT count(*) FROM viewer_oauth_identities WHERE user_id = $1`, vkID); n != 0 {
		t.Fatalf("привязка VK осталась после перерегистрации: %d", n)
	}

	// --- приглашение: адрес аккаунта — из приглашения, приглашение гасится.
	inv, err := svc.CreateInvite(ctx, viewer.Actor{Name: "cli"}, "invited@example.com")
	if err != nil {
		t.Fatal(err)
	}
	itok := inv.Link[strings.Index(inv.Link, "?t=")+3:]
	ib := begin(oauth.Google, viewer.PurposeLogin, "", itok)
	ist, _ := svc.OAuthConsume(ctx, oauth.Google, ib.State, ib.Binding)
	out, err = svc.OAuthFinish(ctx, ist, oauth.Identity{Provider: oauth.Google, Subject: "g-inv", Email: "other@gmail.com"}, "", false)
	if err != nil || out.Kind != "signup" {
		t.Fatalf("по приглашению при закрытой регистрации: %v", err)
	}
	if _, _, err := svc.OAuthSignup(ctx, out.Pending, "192.0.2.5"); err != nil {
		t.Fatal(err)
	}
	if n := one(`SELECT count(*) FROM viewer_users WHERE email = 'invited@example.com' AND email_confirmed_at IS NOT NULL AND NOT password_set`); n != 1 {
		t.Fatal("аккаунт по приглашению")
	}
	if n := one(`SELECT count(*) FROM viewer_invites WHERE email = 'invited@example.com' AND used_at IS NOT NULL`); n != 1 {
		t.Fatal("приглашение не погашено")
	}

	// --- выгрузка (свежий вход) содержит привязки, удаление каскадом.
	ex, err := svc.ExportData(ctx, tokNew, "")
	if err != nil {
		t.Fatal(err)
	}
	var doc struct{ Data map[string]json.RawMessage }
	_ = json.Unmarshal(ex.JSON, &doc)
	data := doc.Data
	if !strings.Contains(string(data["oauth_identities"]), `"g-new"`) || !strings.Contains(string(data["profile"]), `"password_set": false`) && !strings.Contains(string(data["profile"]), `"password_set":false`) {
		t.Fatalf("выгрузка: %s / %s", data["oauth_identities"], data["profile"])
	}
	if _, err := svc.DeleteSelf(ctx, tokNew, "", "удалить"); err != nil {
		t.Fatal(err)
	}
	if n := one(`SELECT count(*) FROM viewer_oauth_identities WHERE user_id = $1`, newID); n != 0 {
		t.Fatal("привязки не удалены каскадом")
	}
	// После удаления тот же внешний аккаунт — снова регистрация, а не вход в удалённый.
	if out, err := flow(oauth.Google, "g-new", "new@example.com", true, "", true); err != nil || out.Kind != "signup" {
		t.Fatalf("%+v %v", out, err)
	}
}
