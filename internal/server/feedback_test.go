package server

import (
	"context"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgtype"

	"goanime/internal/db"
	"goanime/internal/feedback"
	"goanime/internal/flags"
	"goanime/internal/manage"
)

// fakeFeedback — обращения в памяти (ADR 0019): приём с настоящей проверкой полей и очередь админки.
type fakeFeedback struct {
	cat      *fakeAdminCatalog
	rows     []db.AdminGetFeedbackRow
	replies  map[int64][]db.AdminListFeedbackRepliesRow
	viewerOf map[string]int64
	limit    int
	sent     map[string]int
	mailErr  error
	mailOff  bool
}

func newFakeFeedback() *fakeFeedback {
	return &fakeFeedback{viewerOf: map[string]int64{}, replies: map[int64][]db.AdminListFeedbackRepliesRow{}, limit: feedback.SubmitLimit, sent: map[string]int{}}
}

func (f *fakeFeedback) Submit(ctx context.Context, in feedback.Input, viewerID int64, ip string) (string, error) {
	v, err := in.Validate(ctx)
	if err != nil {
		return "", err
	}
	if f.sent[ip]++; f.sent[ip] > f.limit {
		return "", feedback.ErrThrottled
	}
	ref := feedback.NewRef()
	f.rows = append(f.rows, db.AdminGetFeedbackRow{ID: int64(len(f.rows) + 1), Ref: ref, Category: v.Category, Subject: v.Subject, Body: v.Body,
		ReplyEmail: pgtype.Text{String: v.Email, Valid: v.Email != ""}, State: "new"})
	f.viewerOf[ref] = viewerID
	return ref, nil
}

func (f *fakeFeedback) ListFeedback(_ context.Context, category, state string, _, _ int64) ([]db.AdminListFeedbackRow, error) {
	var out []db.AdminListFeedbackRow
	for i := len(f.rows) - 1; i >= 0; i-- {
		r := f.rows[i]
		if (category == "" || r.Category == category) && (state == "" || r.State == state) {
			out = append(out, db.AdminListFeedbackRow{ID: r.ID, Ref: r.Ref, Category: r.Category, Subject: r.Subject, State: r.State})
		}
	}
	return out, nil
}

func (f *fakeFeedback) get(id int64) (*db.AdminGetFeedbackRow, error) {
	if id < 1 || int(id) > len(f.rows) {
		return nil, manage.ErrNotFound
	}
	return &f.rows[id-1], nil
}

func (f *fakeFeedback) Feedback(_ context.Context, id int64) (db.AdminGetFeedbackRow, error) {
	r, err := f.get(id)
	if err != nil {
		return db.AdminGetFeedbackRow{}, err
	}
	return *r, nil
}

func (f *fakeFeedback) SetFeedbackState(_ context.Context, a manage.Actor, id int64, state string) error {
	if state != "new" && state != "closed" && state != "spam" {
		return manage.Invalid{"state": "x"}
	}
	r, err := f.get(id)
	if err != nil {
		return err
	}
	if r.State == state {
		return manage.ErrNoChange
	}
	r.State = state
	f.cat.audit(a, "feedback.state", id)
	return nil
}

func (f *fakeFeedback) SetFeedbackNote(_ context.Context, a manage.Actor, id int64, note string) error {
	if len([]rune(note)) > feedback.NoteMax {
		return manage.Invalid{"note": "Заметка: до 2000 символов."}
	}
	r, err := f.get(id)
	if err != nil {
		return err
	}
	r.Note = note
	f.cat.audit(a, "feedback.note", id)
	return nil
}

func (f *fakeFeedback) ListFeedbackReplies(_ context.Context, id int64) ([]db.AdminListFeedbackRepliesRow, error) {
	if _, err := f.get(id); err != nil {
		return nil, err
	}
	return f.replies[id], nil
}

func (f *fakeFeedback) ReplyFeedback(_ context.Context, a manage.Actor, id int64, body string) error {
	text := strings.TrimSpace(body)
	if text == "" || len([]rune(text)) > feedback.BodyMax {
		return manage.Invalid{"body": "Ответ: от 1 до 5000 символов."}
	}
	if f.mailOff {
		return manage.ErrReplyMailOff
	}
	r, err := f.get(id)
	if err != nil {
		return err
	}
	if !r.ReplyEmail.Valid || r.ReplyEmail.String == "" {
		return manage.ErrReplyNoEmail
	}
	if f.mailErr != nil {
		return f.mailErr
	}
	f.replies[id] = append(f.replies[id], db.AdminListFeedbackRepliesRow{ID: int64(len(f.replies[id]) + 1), Author: a.Name, Body: text})
	r.State = "answered"
	f.cat.audit(a, "feedback.reply", id)
	return nil
}

var feedbackOn = flags.File{Flags: map[string]flags.Flag{"feedback": {Default: true}}}
var feedbackRepliesOn = flags.File{CurrentLevel: "L1", Flags: map[string]flags.Flag{
	"feedback": {Default: true}, "feedback_replies": {Level: "L3", Default: true},
}}

func feedbackForm(tok string) url.Values {
	return url.Values{"_csrf": {tok}, "category": {"bug"}, "subject": {"Плеер не открывает серию"}, "body": {"После входа серия 1 показывает оболочку без потока."}}
}

var refRe = regexp.MustCompile(`FB-[0-9A-HJKMNP-TV-Z]{8}`)

func TestFeedbackFlagOff(t *testing.T) {
	fb := newFakeFeedback()
	d := deps()
	d.Feedback = fb
	for _, m := range []string{http.MethodGet, http.MethodPost} {
		if r := req(t, d, m, "/feedback"); r.Code != http.StatusNotFound {
			t.Errorf("%s /feedback без флага: %d", m, r.Code)
		}
	}
	if b := req(t, d, http.MethodGet, "/").Body.String(); strings.Contains(b, `href="/feedback"`) {
		t.Fatal("ссылка в подвале без флага")
	}
	// Флаг включён, но приём не настроен (нет БД) — маршрутов тоже нет.
	d2 := deps()
	d2.Flags = feedbackOn
	if r := req(t, d2, http.MethodGet, "/feedback"); r.Code != http.StatusNotFound {
		t.Fatalf("без сервиса: %d", r.Code)
	}
}

func feedbackClient(t *testing.T) (*adminClient, *fakeFeedback) {
	t.Helper()
	fb := newFakeFeedback()
	c, _ := newAdminClientWith(t, true, func(d *Deps) {
		d.Admin, d.AdminCatalog, d.AdminMedia, d.AdminRights = nil, nil, nil, nil
		d.Flags = feedbackOn
		d.Feedback = fb
	})
	return c, fb
}

func TestFeedbackSubmit(t *testing.T) {
	c, fb := feedbackClient(t)
	if b := c.get("/").Body.String(); !strings.Contains(b, `href="/feedback"`) {
		t.Fatal("нет ссылки в подвале при флаге")
	}
	g := c.get("/feedback")
	if g.Code != http.StatusOK || g.Header().Get("Cache-Control") != "no-store" || !strings.Contains(g.Body.String(), "noindex") {
		t.Fatalf("форма: %d %v", g.Code, g.Header())
	}
	tok := csrfFrom(t, g.Body.String())
	// Без токена, с чужим Origin, с cross-site Fetch Metadata — 403 и ничего не сохранено.
	if r := c.post("/feedback", feedbackForm(""), nil); r.Code != http.StatusForbidden {
		t.Fatalf("без CSRF: %d", r.Code)
	}
	if r := c.post("/feedback", feedbackForm(tok), map[string]string{"Origin": "https://evil.example"}); r.Code != http.StatusForbidden {
		t.Fatalf("чужой Origin: %d", r.Code)
	}
	if r := c.post("/feedback", feedbackForm(tok), map[string]string{"Sec-Fetch-Site": "cross-site"}); r.Code != http.StatusForbidden {
		t.Fatalf("cross-site: %d", r.Code)
	}
	if len(fb.rows) != 0 {
		t.Fatal("сохранено при отказе")
	}
	// Без подтверждения возраста POST закрыт (age gate).
	nr := httptest.NewRequest(http.MethodPost, "/feedback", strings.NewReader(feedbackForm(tok).Encode()))
	nr.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	rec := httptest.NewRecorder()
	c.h.ServeHTTP(rec, nr)
	if rec.Code != http.StatusForbidden {
		t.Fatalf("без age gate: %d", rec.Code)
	}
	// Успех: номер обращения на странице, без кэша; владелец из формы не принимается.
	form := feedbackForm(tok)
	form.Set("email", " Reply@Example.com ")
	form.Set("viewer_id", "7")
	form.Set("state", "closed")
	r := c.post("/feedback", form, map[string]string{"Origin": "https://hentaiplus.example", "Sec-Fetch-Site": "same-origin"})
	ref := refRe.FindString(r.Body.String())
	if r.Code != http.StatusOK || ref == "" || r.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("отправка: %d %q", r.Code, ref)
	}
	if len(fb.rows) != 1 || fb.rows[0].Ref != ref || fb.rows[0].ReplyEmail.String != "reply@example.com" || fb.viewerOf[ref] != 0 || fb.rows[0].State != "new" {
		t.Fatalf("сохранено: %+v viewer=%d", fb.rows, fb.viewerOf[ref])
	}
}

func TestFeedbackValidation(t *testing.T) {
	c, fb := feedbackClient(t)
	tok := csrfFrom(t, c.get("/feedback").Body.String())
	cases := []struct {
		field, value, msg string
	}{
		{"category", "admin", "Выберите категорию"},
		{"subject", "ab", "Тема"},
		{"subject", "две\nстроки", "Тема"},
		{"subject", strings.Repeat("я", 121), "Тема"},
		{"body", "коротко", "Сообщение"},
		{"body", strings.Repeat("x", 5001), "Сообщение"},
		{"body", "текст с \x00 нулём внутри", "Сообщение"},
		{"email", "not-an-email", "адрес почты"},
	}
	for _, tc := range cases {
		f := feedbackForm(tok)
		f.Set(tc.field, tc.value)
		r := c.post("/feedback", f, nil)
		if r.Code != http.StatusUnprocessableEntity || !strings.Contains(r.Body.String(), tc.msg) || refRe.MatchString(r.Body.String()) {
			t.Errorf("%s=%q: %d", tc.field, tc.value, r.Code)
		}
	}
	// XSS: введённое возвращается в форму экранированным.
	f := feedbackForm(tok)
	f.Set("subject", `<script>alert(1)</script>`)
	f.Set("body", "x")
	b := c.post("/feedback", f, nil).Body.String()
	if strings.Contains(b, "<script>alert(1)") || !strings.Contains(b, "&lt;script&gt;alert(1)") {
		t.Fatal("значение не экранировано")
	}
	if len(fb.rows) != 0 {
		t.Fatal("неверная форма сохранена")
	}
}

func TestFeedbackThrottle(t *testing.T) {
	c, fb := feedbackClient(t)
	fb.limit = 2
	tok := csrfFrom(t, c.get("/feedback").Body.String())
	for i := 0; i < 2; i++ {
		if r := c.post("/feedback", feedbackForm(tok), nil); r.Code != http.StatusOK {
			t.Fatalf("отправка %d: %d", i, r.Code)
		}
	}
	r := c.post("/feedback", feedbackForm(tok), nil)
	if r.Code != http.StatusTooManyRequests || r.Header().Get("Retry-After") == "" || !strings.Contains(r.Body.String(), "Плеер не открывает серию") {
		t.Fatalf("лимит: %d", r.Code)
	}
}

func TestFeedbackLinkedToViewer(t *testing.T) {
	fb := newFakeFeedback()
	c, fv := viewerClient(t, func(d *Deps) {
		d.Flags = feedbackOn
		d.Feedback = fb
	})
	fv.add("v@example.com", "correct horse battery")
	c.viewerLogin("v@example.com", "correct horse battery", "")
	g := c.get("/feedback")
	if !strings.Contains(g.Body.String(), "связано с вашим аккаунтом") {
		t.Fatal("нет пометки о связи с аккаунтом")
	}
	r := c.post("/feedback", feedbackForm(csrfFrom(t, g.Body.String())), nil)
	ref := refRe.FindString(r.Body.String())
	if r.Code != http.StatusOK || ref == "" || fb.viewerOf[ref] != fv.ids["v@example.com"] || fb.viewerOf[ref] == 0 {
		t.Fatalf("связь с аккаунтом: %d %d", r.Code, fb.viewerOf[ref])
	}
}

func feedbackAdmin(t *testing.T) (*adminClient, *fakeFeedback) {
	t.Helper()
	fb := newFakeFeedback()
	c, fa := newAdminClientWith(t, true, func(d *Deps) {
		d.AdminFeedback = fb
		d.Flags = feedbackRepliesOn
		d.MailOn = true
		d.ContactEmail = "lainlinux@lainlinux.ru"
	})
	fb.cat = c.cat
	fa.hasTOTP = true
	return c, fb
}

func TestAdminFeedbackRequiresMFA(t *testing.T) {
	c, fb := feedbackAdmin(t)
	if _, err := fb.Submit(context.Background(), feedback.Input{Category: "bug", Subject: "Тема", Body: "Достаточно длинный текст"}, 0, "ip"); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"/admin/feedback", "/admin/feedback/1"} {
		if r := c.get(p); r.Code != http.StatusSeeOther || r.Header().Get("Location") != "/login" {
			t.Errorf("%s без сессии: %d", p, r.Code)
		}
	}
	if r := c.post("/admin/feedback/1/state", url.Values{"state": {"closed"}}, nil); r.Code != http.StatusForbidden && r.Code != http.StatusSeeOther {
		t.Errorf("POST без сессии: %d", r.Code)
	}
	if fb.rows[0].State != "new" {
		t.Fatal("состояние изменено без сессии")
	}
	// Зритель (не администратор) в админку не попадает.
	vc, fv := viewerClient(t, func(d *Deps) { d.AdminFeedback = fb })
	fv.add("v@example.com", "correct horse battery")
	vc.viewerLogin("v@example.com", "correct horse battery", "")
	if r := vc.get("/admin/feedback/1"); r.Code != http.StatusSeeOther || r.Header().Get("Location") != "/login" {
		t.Fatalf("зритель в админке: %d", r.Code)
	}
}

func TestAdminFeedbackFlow(t *testing.T) {
	c, fb := feedbackAdmin(t)
	ctx := context.Background()
	ref, _ := fb.Submit(ctx, feedback.Input{Category: "bug", Subject: `<b>Плеер</b>`, Body: "<script>alert(1)</script> не играет", Email: "r@example.com"}, 0, "ip")
	ref2, _ := fb.Submit(ctx, feedback.Input{Category: "question", Subject: "Вопрос про сайт", Body: "Когда выйдет новая серия?"}, 0, "ip")
	c.login("owner", "correct horse battery", nil)
	v := c.get("/admin/totp")
	if r := c.post("/admin/totp", url.Values{"_csrf": {csrfFrom(t, v.Body.String())}, "code": {"123456"}}, nil); r.Code != http.StatusSeeOther {
		t.Fatal(r.Code)
	}
	l := c.get("/admin/feedback")
	b := l.Body.String()
	if l.Code != 200 || l.Header().Get("Cache-Control") != "no-store" || !strings.Contains(b, ref) || !strings.Contains(b, ref2) || !strings.Contains(b, `href="/admin/feedback"`) {
		t.Fatalf("очередь: %d", l.Code)
	}
	if strings.Contains(b, "<b>Плеер") || strings.Contains(b, "r@example.com") {
		t.Fatal("очередь: неэкранированная тема или контакт в списке")
	}
	if b := c.get("/admin/feedback?category=question&state=new").Body.String(); strings.Contains(b, ref) || !strings.Contains(b, ref2) {
		t.Fatal("фильтр категории")
	}
	if b := c.get("/admin/feedback?category=x'or'1&state=zzz").Body.String(); !strings.Contains(b, ref) || !strings.Contains(b, ref2) {
		t.Fatal("неизвестный фильтр должен означать «все»")
	}
	if r := c.get("/admin/feedback?before=-1"); r.Code != http.StatusBadRequest {
		t.Fatalf("before: %d", r.Code)
	}
	if r := c.get("/admin/feedback?after=-1"); r.Code != http.StatusBadRequest {
		t.Fatalf("after: %d", r.Code)
	}
	if r := c.get("/admin/feedback?before=2&after=1"); r.Code != http.StatusBadRequest {
		t.Fatalf("before+after: %d", r.Code)
	}
	item := c.get("/admin/feedback/1")
	ib := item.Body.String()
	if item.Code != 200 || !strings.Contains(ib, "r@example.com") || strings.Contains(ib, "<script>alert(1)") || !strings.Contains(ib, "&lt;script&gt;") {
		t.Fatalf("карточка: %d", item.Code)
	}
	for _, p := range []string{"/admin/feedback/99", "/admin/feedback/0", "/admin/feedback/01", "/admin/feedback/x"} {
		if r := c.get(p); r.Code != http.StatusNotFound {
			t.Errorf("%s: %d", p, r.Code)
		}
	}
	tok := csrfFrom(t, ib)
	if r := c.post("/admin/feedback/1/state", url.Values{"state": {"closed"}}, nil); r.Code != http.StatusForbidden {
		t.Fatalf("без CSRF: %d", r.Code)
	}
	if r := c.post("/admin/feedback/1/state", url.Values{"_csrf": {tok}, "state": {"closed"}}, map[string]string{"Origin": "https://evil.example"}); r.Code != http.StatusForbidden {
		t.Fatalf("чужой Origin: %d", r.Code)
	}
	if r := c.post("/admin/feedback/1/state", url.Values{"_csrf": {tok}, "state": {"deleted"}}, nil); r.Code != http.StatusBadRequest {
		t.Fatalf("неизвестное состояние: %d", r.Code)
	}
	r := c.post("/admin/feedback/1/state", url.Values{"_csrf": {tok}, "state": {"closed"}}, nil)
	if r.Code != http.StatusSeeOther || r.Header().Get("Location") != "/admin/feedback/1?ok=feedback_state" || fb.rows[0].State != "closed" {
		t.Fatalf("закрыть: %d %s", r.Code, r.Header().Get("Location"))
	}
	if r := c.post("/admin/feedback/1/state", url.Values{"_csrf": {tok}, "state": {"closed"}}, nil); r.Header().Get("Location") != "/admin/feedback/1?e=nochange" {
		t.Fatalf("повтор: %s", r.Header().Get("Location"))
	}
	if r := c.post("/admin/feedback/99/state", url.Values{"_csrf": {tok}, "state": {"spam"}}, nil); r.Code != http.StatusNotFound {
		t.Fatalf("несуществующее: %d", r.Code)
	}
	if r := c.post("/admin/feedback/2/note", url.Values{"_csrf": {tok}, "note": {"<i>проверить</i>"}}, nil); r.Code != http.StatusSeeOther || fb.rows[1].Note != "<i>проверить</i>" {
		t.Fatalf("заметка: %d", r.Code)
	}
	if b := c.get("/admin/feedback/2").Body.String(); strings.Contains(b, "<i>проверить") {
		t.Fatal("заметка не экранирована")
	}
	if r := c.post("/admin/feedback/2/note", url.Values{"_csrf": {tok}, "note": {strings.Repeat("я", 2001)}}, nil); r.Code != http.StatusUnprocessableEntity {
		t.Fatalf("длинная заметка: %d", r.Code)
	}
	want := []string{"owner feedback.state 1", "owner feedback.note 2"}
	var got []string
	for _, l := range c.cat.log {
		if strings.Contains(l, "feedback.") {
			got = append(got, l)
		}
	}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("журнал: %v", got)
	}
}

func TestAdminFeedbackReply(t *testing.T) {
	c, fb := feedbackAdmin(t)
	ctx := context.Background()
	ref, _ := fb.Submit(ctx, feedback.Input{Category: "bug", Subject: "Тема письма", Body: "<b>исходный</b> текст обращения тут", Email: "r@example.com"}, 0, "ip")
	_, _ = fb.Submit(ctx, feedback.Input{Category: "question", Subject: "Без почты", Body: "Достаточно длинный текст вопроса"}, 0, "ip")
	c.login("owner", "correct horse battery", nil)
	v := c.get("/admin/totp")
	if r := c.post("/admin/totp", url.Values{"_csrf": {csrfFrom(t, v.Body.String())}, "code": {"123456"}}, nil); r.Code != http.StatusSeeOther {
		t.Fatal(r.Code)
	}
	item := c.get("/admin/feedback/1")
	ib := item.Body.String()
	if item.Code != 200 || !strings.Contains(ib, "Отправить ответ") || strings.Contains(ib, "<b>исходный") {
		t.Fatalf("форма ответа: %d", item.Code)
	}
	tok := csrfFrom(t, ib)
	if r := c.post("/admin/feedback/1/reply", url.Values{"body": {"Спасибо, проверим."}}, nil); r.Code != http.StatusForbidden {
		t.Fatalf("без CSRF: %d", r.Code)
	}
	if fb.rows[0].State != "new" {
		t.Fatal("состояние без CSRF")
	}
	if r := c.post("/admin/feedback/1/reply", url.Values{"_csrf": {tok}, "body": {"Спасибо, проверим."}}, map[string]string{"Origin": "https://evil.example"}); r.Code != http.StatusForbidden {
		t.Fatalf("чужой Origin: %d", r.Code)
	}
	r := c.post("/admin/feedback/1/reply", url.Values{"_csrf": {tok}, "body": {"Спасибо, проверим <script>x</script>."}}, nil)
	if r.Code != http.StatusSeeOther || r.Header().Get("Location") != "/admin/feedback/1?ok=feedback_reply" || fb.rows[0].State != "answered" {
		t.Fatalf("ответ: %d %s %s", r.Code, r.Header().Get("Location"), fb.rows[0].State)
	}
	got := c.get("/admin/feedback/1").Body.String()
	if !strings.Contains(got, "отвечено") || !strings.Contains(got, "owner") || !strings.Contains(got, "Спасибо, проверим") {
		t.Fatal("история ответа не показана")
	}
	if strings.Contains(got, "<script>x") || !strings.Contains(got, "&lt;script&gt;") {
		t.Fatal("текст ответа не экранирован")
	}
	if !strings.Contains(got, ref) {
		t.Fatal("номер обращения пропал")
	}
	// Нет адреса — причина, POST не меняет состояние.
	no := c.get("/admin/feedback/2").Body.String()
	if strings.Contains(no, "Отправить ответ") || !strings.Contains(no, "адрес для ответа не указан") {
		t.Fatal("причина отсутствия почты")
	}
	if r := c.post("/admin/feedback/2/reply", url.Values{"_csrf": {tok}, "body": {"Не должно уйти."}}, nil); r.Header().Get("Location") != "/admin/feedback/2?e=feedback_noemail" || fb.rows[1].State != "new" {
		t.Fatalf("без почты: %s %s", r.Header().Get("Location"), fb.rows[1].State)
	}
	// Ошибка почты — состояние new, истории нет.
	fb.mailErr = manage.ErrReplyMailOff // overwritten below
	fb.mailErr = errMailStub
	fb.rows[0].State = "new"
	fb.replies[1] = nil
	if r := c.post("/admin/feedback/1/reply", url.Values{"_csrf": {tok}, "body": {"Ещё раз."}}, nil); r.Header().Get("Location") != "/admin/feedback/1?e=feedback_mail" || fb.rows[0].State != "new" || len(fb.replies[1]) != 0 {
		t.Fatalf("ошибка почты: %s %s %d", r.Header().Get("Location"), fb.rows[0].State, len(fb.replies[1]))
	}
	errPage := c.get("/admin/feedback/1?e=feedback_mail").Body.String()
	if !strings.Contains(errPage, "Не удалось отправить письмо") || !strings.Contains(errPage, "Состояние обращения не изменено") {
		t.Fatal("текст ошибки почты")
	}
	if !strings.Contains(errPage, adminErrors["feedback_mail"]) && strings.Contains(adminErrors["feedback_mail"], "r@example.com") {
		t.Fatal("PII в тексте ошибки")
	}
	// Закрыть без ответа и открыть снова.
	if r := c.post("/admin/feedback/2/state", url.Values{"_csrf": {tok}, "state": {"closed"}}, nil); r.Code != http.StatusSeeOther || fb.rows[1].State != "closed" {
		t.Fatalf("закрыть без ответа: %d", r.Code)
	}
	if r := c.post("/admin/feedback/2/state", url.Values{"_csrf": {tok}, "state": {"new"}}, nil); fb.rows[1].State != "new" {
		t.Fatalf("открыть снова: %s", r.Header().Get("Location"))
	}
	want := []string{"owner feedback.reply 1", "owner feedback.state 2", "owner feedback.state 2"}
	var gotLog []string
	for _, l := range c.cat.log {
		if strings.Contains(l, "feedback.") {
			gotLog = append(gotLog, l)
		}
	}
	if strings.Join(gotLog, "|") != strings.Join(want, "|") {
		t.Fatalf("журнал: %v", gotLog)
	}
}

var errMailStub = errMailSent{}

type errMailSent struct{}

func (errMailSent) Error() string { return "mail: data: connection reset" }

func TestAdminFeedbackReplyFlagOff(t *testing.T) {
	fb := newFakeFeedback()
	c, fa := newAdminClientWith(t, true, func(d *Deps) {
		d.AdminFeedback = fb
		d.Flags = feedbackOn
		d.MailOn = true
	})
	fb.cat = c.cat
	fa.hasTOTP = true
	_, _ = fb.Submit(context.Background(), feedback.Input{Category: "bug", Subject: "Тема", Body: "Достаточно длинный текст", Email: "r@example.com"}, 0, "ip")
	c.login("owner", "correct horse battery", nil)
	v := c.get("/admin/totp")
	tok := csrfFrom(t, v.Body.String())
	if r := c.post("/admin/totp", url.Values{"_csrf": {tok}, "code": {"123456"}}, nil); r.Code != http.StatusSeeOther {
		t.Fatal(r.Code)
	}
	item := c.get("/admin/feedback/1").Body.String()
	if strings.Contains(item, "Отправить ответ") || strings.Contains(item, "Ответить письмом") {
		t.Fatal("форма ответа при выключенном флаге")
	}
	if r := c.post("/admin/feedback/1/reply", url.Values{"_csrf": {csrfFrom(t, item)}, "body": {"Не должно уйти."}}, nil); r.Code != http.StatusNotFound {
		t.Fatalf("POST при выключенном флаге: %d", r.Code)
	}
	if fb.rows[0].State != "new" {
		t.Fatal("состояние изменено при выключенном флаге")
	}
}
