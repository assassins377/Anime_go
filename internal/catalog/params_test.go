package catalog

import (
	"os"
	"regexp"
	"slices"
	"testing"
)

func TestAllowlistMatchesRouteMatrix(t *testing.T) {
	b, err := os.ReadFile("../../docs/route-matrix.md")
	if err != nil {
		t.Fatal(err)
	}
	s := string(b)
	i := regexp.MustCompile(`(?m)^## Allowlist`).FindStringIndex(s)
	if i == nil {
		t.Fatal("нет раздела Allowlist в route-matrix.md")
	}
	var doc []string
	for _, m := range regexp.MustCompile("(?m)^\\| `([a-z_]+)` \\|").FindAllStringSubmatch(s[i[0]:], -1) {
		doc = append(doc, m[1])
	}
	a, d := slices.Clone(AllowedParams), slices.Clone(doc)
	slices.Sort(a)
	slices.Sort(d)
	if !slices.Equal(a, d) {
		t.Fatalf("allowlist: код %v, документ %v", a, d)
	}
	for _, v := range append(append(slices.Clone(SortValues), KindValues...), StatusValues...) {
		if !regexp.MustCompile("`" + v + "`").MatchString(s[i[0]:]) {
			t.Errorf("значение %q не описано в route-matrix.md", v)
		}
	}
}
