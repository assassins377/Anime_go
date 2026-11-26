package migtest

import (
	"bytes"
	"context"
	"image"
	"image/png"
	"testing"

	"github.com/jackc/pgx/v5/pgxpool"

	"goanime/internal/db"
	"goanime/internal/frame"
	"goanime/internal/manage"
)

func pngWH(t *testing.T, w, h int) []byte {
	t.Helper()
	var b bytes.Buffer
	if err := png.Encode(&b, image.NewRGBA(image.Rect(0, 0, w, h))); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func TestTitleFramesSeedRightsAndLimit(t *testing.T) {
	ctx := context.Background()
	url := migratedAsOwner(t)
	owner, err := pgxpool.New(ctx, asRole(t, url, migratorRole))
	if err != nil {
		t.Fatal(err)
	}
	defer owner.Close()
	app, err := pgxpool.New(ctx, asRole(t, url, appRole))
	if err != nil {
		t.Fatal(err)
	}
	defer app.Close()
	st, err := frame.Open(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	s := manage.Service{DB: app, Frames: st}
	who := manage.Actor{Name: "cli:tester"}

	normal, err := s.CreateAnime(ctx, who, manage.AnimeInput{
		Slug: "lantern-frames", Title: "Фонарь", Synopsis: "тест", Kind: "ona", Year: "2026", AgeRating: "18+", ReleaseStatus: "completed",
	})
	if err != nil {
		t.Fatal(err)
	}
	demo, err := s.CreateAnime(ctx, who, manage.AnimeInput{
		Slug: "demo-lantern", Title: "Демо", Synopsis: "Демо.", Kind: "ona", Year: "2026", AgeRating: "18+", ReleaseStatus: "completed",
	})
	if err != nil {
		t.Fatal(err)
	}

	img, err := frame.Process(bytes.NewReader(pngWH(t, 640, 360)))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := s.AddFrame(ctx, who, demo, img.Full, img.Thumb, ""); err != frame.ErrDemo {
		t.Fatalf("demo: %v", err)
	}
	if _, err := s.AddFrame(ctx, who, normal, img.Full, img.Thumb, "Площадь"); err != nil {
		t.Fatal(err)
	}
	ok, err := s.FramesPublicOK(ctx, normal)
	if err != nil || ok {
		t.Fatalf("без прав должно быть скрыто: %v %v", ok, err)
	}
	pub, err := s.PublicFrames(ctx, normal, "lantern-frames")
	if err != nil || len(pub) != 0 {
		t.Fatalf("публично без promo: %d %v", len(pub), err)
	}

	if _, err := owner.Exec(ctx, `INSERT INTO content_rights (anime_id, basis, holder, contract_ref, territories, uses, valid_from, state)
		VALUES ($1, 'own', 'Владелец', 'исходники', 'WW', 'stream', '2020-01-01', 'approved')`, normal); err != nil {
		t.Fatal(err)
	}
	if ok, _ = s.FramesPublicOK(ctx, normal); ok {
		t.Fatal("stream открыл кадры")
	}
	if _, err := owner.Exec(ctx, `INSERT INTO content_rights (anime_id, basis, holder, contract_ref, territories, uses, valid_from, state)
		VALUES ($1, 'own', 'Владелец', 'исходники', 'WW', 'promo', '2020-01-01', 'approved')`, normal); err != nil {
		t.Fatal(err)
	}
	if ok, err = s.FramesPublicOK(ctx, normal); err != nil || !ok {
		t.Fatalf("promo: %v %v", ok, err)
	}
	pub, err = s.PublicFrames(ctx, normal, "lantern-frames")
	if err != nil || len(pub) != 1 || pub[0].Alt != "Площадь" {
		t.Fatalf("public: %+v %v", pub, err)
	}
	pub, err = s.PublicFrames(ctx, normal, "demo-x")
	if err != nil || len(pub) != 0 {
		t.Fatalf("скрытие по demo-слагу: %d %v", len(pub), err)
	}

	for i := 0; i < 7; i++ {
		img, err = frame.Process(bytes.NewReader(pngWH(t, 640, 360)))
		if err != nil {
			t.Fatal(err)
		}
		if _, err := s.AddFrame(ctx, who, normal, img.Full, img.Thumb, ""); err != nil {
			t.Fatal(i, err)
		}
	}
	if _, err := s.AddFrame(ctx, who, normal, img.Full, img.Thumb, ""); err != frame.ErrFull {
		t.Fatalf("9-й кадр: %v", err)
	}
	n, err := db.New(app).CountAnimeFrames(ctx, normal)
	if err != nil || n != 8 {
		t.Fatalf("count %d %v", n, err)
	}

	first := (func() int64 {
		list, err := s.ListFrames(ctx, normal)
		if err != nil || len(list) == 0 {
			t.Fatal(err, list)
		}
		return list[0].ID
	})()
	if err := s.DeleteFrame(ctx, who, normal, first); err != nil {
		t.Fatal(err)
	}
	n, err = db.New(app).CountAnimeFrames(ctx, normal)
	if err != nil || n != 7 {
		t.Fatalf("after delete %d %v", n, err)
	}
}
