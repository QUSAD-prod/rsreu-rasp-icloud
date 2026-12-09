package rsreu

import (
	"os"
	"testing"
)

func TestParseCatalogFixture(t *testing.T) {
	b, err := os.ReadFile("testdata/group-faculty4.html")
	if err != nil {
		t.Fatal(err)
	}
	faculties, groups, err := ParseCatalog(string(b))
	if err != nil {
		t.Fatal(err)
	}
	if len(faculties) != 7 {
		t.Fatalf("факультетов %d, хочу 7", len(faculties))
	}
	if len(groups) != 139 {
		t.Fatalf("групп %d, хочу 139", len(groups))
	}
	found := false
	for _, g := range groups {
		if g.Value == 882 {
			found = true
			if g.Label != "447" {
				t.Fatalf("882 = %q, хочу 447", g.Label)
			}
		}
	}
	if !found {
		t.Fatal("группа 882 не найдена")
	}
}

func TestParseCatalogEmpty(t *testing.T) {
	_, _, err := ParseCatalog("<html><body>нет ничего</body></html>")
	if err == nil {
		t.Fatal("ожидалась ошибка на пустой странице")
	}
}
