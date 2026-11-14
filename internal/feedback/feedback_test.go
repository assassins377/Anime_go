package feedback

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"testing"
)

func TestValidate(t *testing.T) {
	ok := Input{Category: "suggestion", Subject: "  Тема  ", Body: "строка 1\r\nстрока 2\tи таб", Email: " A@B.example "}
	v, err := ok.Validate(context.Background())
	if err != nil || v.Subject != "Тема" || v.Body != "строка 1\nстрока 2\tи таб" || v.Email != "a@b.example" {
		t.Fatalf("%+v %v", v, err)
	}
	for name, in := range map[string]Input{
		"category":    {Category: "Question", Subject: "Тема", Body: "достаточно текста"},
		"subject":     {Category: "bug", Subject: "a\u2028b", Body: "достаточно текста"},
		"subject_len": {Category: "bug", Subject: strings.Repeat("ы", SubjectMax+1), Body: "достаточно текста"},
		"body":        {Category: "bug", Subject: "Тема", Body: "a\x1bb достаточно текста"},
		"body_len":    {Category: "bug", Subject: "Тема", Body: "123456789"},
		"email":       {Category: "bug", Subject: "Тема", Body: "достаточно текста", Email: "a@b"},
		"utf8":        {Category: "bug", Subject: "Тема\xff", Body: "достаточно текста"},
	} {
		var bad Invalid
		if _, err := in.Validate(context.Background()); !errors.As(err, &bad) || len(bad) != 1 {
			t.Errorf("%s: %v", name, bad)
		}
	}
	if _, err := (Input{Category: "bug", Subject: "Тема", Body: strings.Repeat("я", BodyMax)}).Validate(context.Background()); err != nil {
		t.Fatal("граница длины текста", err)
	}
}

func TestNewRef(t *testing.T) {
	re := regexp.MustCompile(`^FB-[0-9A-HJKMNP-TV-Z]{8}$`)
	seen := map[string]bool{}
	for i := 0; i < 2000; i++ {
		r := NewRef()
		if !re.MatchString(r) || seen[r] {
			t.Fatalf("номер %q (повтор=%v)", r, seen[r])
		}
		seen[r] = true
	}
	if len(refAlphabet) != 32 {
		t.Fatal("алфавит")
	}
}
