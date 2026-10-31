package catalog

import (
	"go/ast"
	"go/parser"
	"go/token"
	"strings"
	"testing"
)

// Страница эпизода не грузит тяжёлые данные тайтла: ни s.Anime, ни связанные тайтлы, жанры,
// студии и полный список серий — только шапку, сам эпизод и соседей.
func TestEpisodeUsesLightQueries(t *testing.T) {
	fs := token.NewFileSet()
	f, err := parser.ParseFile(fs, "pages.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	var body *ast.BlockStmt
	for _, d := range f.Decls {
		if fn, ok := d.(*ast.FuncDecl); ok && fn.Name.Name == "Episode" && fn.Recv != nil {
			body = fn.Body
		}
	}
	if body == nil {
		t.Fatal("нет метода Episode")
	}
	called := map[string]bool{}
	ast.Inspect(body, func(n ast.Node) bool {
		if c, ok := n.(*ast.CallExpr); ok {
			if sel, ok := c.Fun.(*ast.SelectorExpr); ok {
				called[sel.Sel.Name] = true
			}
		}
		return true
	})
	for _, bad := range []string{"Anime", "GetPublishedAnimeBySlug", "ListRelatedAnime", "ListGenresForAnime", "ListStudiosForAnime", "ListPublishedEpisodes"} {
		if called[bad] {
			t.Errorf("Episode вызывает тяжёлый %s", bad)
		}
	}
	for _, want := range []string{"GetPublishedAnimeHeader", "GetPublishedEpisodeByAnime", "GetEpisodeNeighbours"} {
		if !called[want] {
			t.Errorf("Episode не вызывает %s", want)
		}
	}
}

func TestEpisodeURL(t *testing.T) {
	if episodeURL("a-b", 0) != "" || episodeURL("a-b", -1) != "" {
		t.Error("нет соседа → пустой URL")
	}
	if u := episodeURL("a-b", 3); !strings.HasSuffix(u, "/anime/a-b/episodes/3") {
		t.Error(u)
	}
}
