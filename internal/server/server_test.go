package server

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type fakeDB struct{ err error }

func (f fakeDB) Ping(context.Context) error { return f.err }

func do(t *testing.T, db Pinger, path string) *httptest.ResponseRecorder {
	t.Helper()
	rec := httptest.NewRecorder()
	New(Deps{DB: db}).ServeHTTP(rec, Adult(httptest.NewRequest(http.MethodGet, path, nil)))
	return rec
}

func TestLivez(t *testing.T) {
	rec := do(t, nil, "/livez")
	if rec.Code != http.StatusOK || rec.Body.String() != "ok" {
		t.Fatalf("got %d %q", rec.Code, rec.Body.String())
	}
	if rec.Header().Get("X-Content-Type-Options") != "nosniff" {
		t.Fatal("missing nosniff")
	}
}

func TestHome(t *testing.T) {
	rec := do(t, nil, "/")
	if rec.Code != http.StatusOK {
		t.Fatalf("got %d", rec.Code)
	}
	if !strings.HasPrefix(rec.Header().Get("Content-Type"), "text/html") {
		t.Fatalf("content-type %q", rec.Header().Get("Content-Type"))
	}
	if !strings.Contains(rec.Body.String(), "Hentaiplus") {
		t.Fatal("page body missing brand")
	}
}

func TestReadyz(t *testing.T) {
	if c := do(t, fakeDB{}, "/readyz").Code; c != http.StatusOK {
		t.Fatalf("ok db: %d", c)
	}
	if c := do(t, fakeDB{errors.New("x")}, "/readyz").Code; c != http.StatusServiceUnavailable {
		t.Fatalf("bad db: %d", c)
	}
	if c := do(t, nil, "/readyz").Code; c != http.StatusServiceUnavailable {
		t.Fatalf("nil db: %d", c)
	}
}

func TestUnknownIs404(t *testing.T) {
	if c := do(t, nil, "/nope").Code; c != http.StatusNotFound {
		t.Fatalf("got %d", c)
	}
}
