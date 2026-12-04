package legaltext

import (
	"strings"
	"testing"
)

func TestRenderBothTexts(t *testing.T) {
	for _, kind := range Kinds {
		d, err := Render(kind, "owner@example.org")
		if err != nil {
			t.Fatalf("%s: %v", kind, err)
		}
		if len(d.TOC) < 8 {
			t.Errorf("%s: в оглавлении %d разделов, ждали не меньше 8", kind, len(d.TOC))
		}
		for _, it := range d.TOC {
			if !strings.Contains(d.HTML, `id="`+it.ID+`"`) || it.Title == "" {
				t.Errorf("%s: якорь %q без заголовка или без id в теле", kind, it.ID)
			}
		}
		if !strings.Contains(d.HTML, `href="mailto:owner@example.org"`) {
			t.Errorf("%s: нет ссылки на контакт", kind)
		}
		if strings.Contains(d.HTML, "{{") || strings.Contains(d.HTML, "<script") {
			t.Errorf("%s: неподставленный токен или сырой HTML", kind)
		}
	}
}

// Без APP_CONTACT_EMAIL — ни mailto, ни токена, ни обещаний «будет указан».
func TestRenderWithoutContact(t *testing.T) {
	for _, kind := range Kinds {
		d, err := Render(kind, "")
		if err != nil {
			t.Fatal(err)
		}
		if strings.Contains(d.HTML, "mailto:") || strings.Contains(d.HTML, ContactToken) || strings.Contains(d.HTML, "будет указан") {
			t.Errorf("%s без контакта: адрес или обещание в тексте", kind)
		}
	}
}

// Подозрительный контакт не превращается в разметку.
func TestRenderRejectsOddContact(t *testing.T) {
	d, err := Render("privacy", `x"><script>@e.org`)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(d.HTML, "<script") || strings.Contains(d.HTML, "mailto:") {
		t.Error("контакт с опасными символами не должен попадать в разметку")
	}
}

// Каждое утверждение, привязанное к коду, должно жить в тексте: если фраза пропала при правке,
// тест напомнит свериться с docs/legal/privacy-terms-sync.md.
func TestAnchorsStatements(t *testing.T) {
	want := map[string][]string{
		"privacy": {
			"cookie `age_ok`", "30 суток", "Argon2id", "не дольше 15 дней", "до 90 суток",
			"Timeweb S3, регион ru-1", "3 копии", "не дольше 30 суток",
			"Аналитических, рекламных и сторонних cookie на сайте нет", "самостоятельной выгрузки",
			"текст остаётся в базе данных", "20–21 152-ФЗ",
		},
		"terms": {
			"только для лиц, которым исполнилось 18 лет", "30 суток", "15 минут", "не короче 12 символов",
			"Предмодерация аватаров", "Пожаловаться", "одну апелляцию", "право Российской Федерации",
		},
	}
	for kind, phrases := range want {
		src, err := Source(kind)
		if err != nil {
			t.Fatal(err)
		}
		for _, p := range phrases {
			if !strings.Contains(src, p) {
				t.Errorf("%s: нет фразы %q — сверьтесь с docs/legal/privacy-terms-sync.md", kind, p)
			}
		}
	}
}

// Утверждения о том, чего на сайте нет, не должны вернуться без правки кода: проверяем только отсутствие
// обещаний, которых сайт не выполняет.
func TestNoUnsupportedPromises(t *testing.T) {
	for _, kind := range Kinds {
		src, err := Source(kind)
		if err != nil {
			t.Fatal(err)
		}
		for _, bad := range []string{"удалить аккаунт можно в настройках", "скачать мои данные", "Учётных записей посетителей нет", "на основании собственных прав"} {
			if strings.Contains(src, bad) {
				t.Errorf("%s: фраза %q не соответствует поведению сайта", kind, bad)
			}
		}
	}
}

func TestPlaceholdersListed(t *testing.T) {
	for _, kind := range Kinds {
		ph, err := Placeholders(kind)
		if err != nil {
			t.Fatal(err)
		}
		if len(ph) == 0 {
			t.Errorf("%s: нет меток ЗАПОЛНИТЬ — владельцу нечего подтверждать", kind)
		}
		for _, p := range ph {
			if len(p) < len("[ЗАПОЛНИТЬ: x]") {
				t.Errorf("%s: пустая метка %q", kind, p)
			}
		}
	}
}
