package main

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/user"
	"path/filepath"
	"strconv"
	"time"

	"github.com/jackc/pgx/v5"

	"goanime/internal/manage"
	"goanime/internal/mediasrc"
)

// mediaImport — admin media-import <id эпизода> <файл> [--replace] (ADR 0011).
func mediaImport(dsn string, args []string) error {
	replace := false
	if len(args) == 3 && args[2] == "--replace" {
		replace, args = true, args[:2]
	}
	if len(args) != 2 {
		return errors.New(usage)
	}
	ep, err := strconv.ParseInt(args[0], 10, 64)
	if err != nil || ep < 1 {
		return errors.New("id эпизода — положительное число (видно в адресе /admin/episodes/<id>)")
	}
	// Выключатель загрузки (ADR 0013): MEDIA_UPLOADS=false в .env.migrate.
	if os.Getenv("MEDIA_UPLOADS") == "false" {
		return errors.New("загрузка видео выключена (MEDIA_UPLOADS=false)")
	}
	dir := os.Getenv("APP_MEDIA_DIR")
	if dir == "" {
		return errors.New("APP_MEDIA_DIR не задан (на сервере /opt/anime_go/media)")
	}
	maxBytes, err := mediaMaxBytes(os.Getenv("MEDIA_MAX_BYTES"))
	if err != nil {
		return err
	}
	gid, err := mediaGID(os.Getenv("MEDIA_GROUP"), os.LookupEnv)
	if err != nil {
		return err
	}
	store, err := mediasrc.Open(filepath.Join(dir, "sources"), gid)
	if err != nil {
		return err
	}
	// Копирование большого файла может занять долго; запросы к БД — короткие.
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Hour)
	defer cancel()
	conn, err := pgx.Connect(ctx, dsn)
	if err != nil {
		return errors.New("не удалось подключиться к БД (MIGRATE_DATABASE_URL)")
	}
	defer conn.Close(context.Background())
	res, err := manage.Service{DB: conn, Media: store}.ImportSource(ctx, manage.Actor{Name: cliActor()}, ep, args[1], replace, maxBytes)
	switch {
	case errors.Is(err, manage.ErrNotFound):
		return fmt.Errorf("эпизод %d не найден", ep)
	case errors.Is(err, manage.ErrHasSource):
		return fmt.Errorf("у эпизода %d уже есть исходное видео; заменить — с флагом --replace", ep)
	case errors.Is(err, mediasrc.ErrSize):
		return fmt.Errorf("размер файла вне пределов (от 1 МиБ до %d байт, MEDIA_MAX_BYTES)", maxBytes)
	case err != nil:
		return err
	}
	verb := "загружено"
	if res.Replaced {
		verb = "заменено"
	}
	fmt.Printf("эпизод %d: исходное видео %s (%s, %d байт), задача проверки #%d в очереди\n", ep, verb, res.Container, res.Size, res.JobID)
	return nil
}

func mediaMaxBytes(v string) (int64, error) {
	if v == "" {
		return mediasrc.DefaultBytes, nil
	}
	n, err := strconv.ParseInt(v, 10, 64)
	if err != nil || n < mediasrc.MinBytes || n > mediasrc.MaxBytesCap {
		return 0, fmt.Errorf("MEDIA_MAX_BYTES: от %d до %d", mediasrc.MinBytes, mediasrc.MaxBytesCap)
	}
	return n, nil
}

// mediaGID — группа файлов исходников: не задано — goanime-media; пустая строка — не менять (-1).
func mediaGID(v string, lookup func(string) (string, bool)) (int, error) {
	if _, set := lookup("MEDIA_GROUP"); set && v == "" {
		return -1, nil
	}
	if v == "" {
		v = "goanime-media"
	}
	g, err := user.LookupGroup(v)
	if err != nil {
		return 0, fmt.Errorf("группа %q не найдена (MEDIA_GROUP; пусто — не менять группу)", v)
	}
	return strconv.Atoi(g.Gid)
}
