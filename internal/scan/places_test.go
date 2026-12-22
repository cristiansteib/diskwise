package scan

import (
	"context"
	"os"
	"path/filepath"
	"testing"
)

func TestPlaces(t *testing.T) {
	// Not in the temp folder: everything there counts as cache.
	h, err := os.MkdirTemp(".", "places-*")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(h)
	if h, err = filepath.Abs(h); err != nil {
		t.Fatal(err)
	}
	const mb = 1 << 20
	write(t, h+"/app/node_modules/a/x.js", 3*mb)
	write(t, h+"/app/node_modules/b/y.js", 3*mb)
	for _, n := range []string{"a", "b", "c", "d"} {
		write(t, h+"/app/src/"+n+"/main.go", mb/2) // small files count too
	}
	write(t, h+"/Pictures/one.jpg", 2*mb)
	write(t, h+"/Pictures/two.jpg", 2*mb)
	write(t, h+"/Pictures/three.jpg", 2*mb)
	write(t, h+"/stuff/film.mp4", 9*mb)
	write(t, h+"/stuff/tiny.jpg", 9000)
	res, err := Scan(context.Background(), h, nil)
	if err != nil {
		t.Fatal(err)
	}
	for k, want := range map[Category][]string{
		CatDev: {"app/node_modules"}, CatCode: {"app/src"}, CatMedia: {"stuff/film.mp4", "Pictures"},
	} {
		list, _ := Places(res.Root, k, h)
		var got []string
		for _, p := range list {
			rel, _ := filepath.Rel(h, p.Node.Path())
			got = append(got, filepath.ToSlash(rel))
		}
		if len(got) != len(want) {
			t.Errorf("%s: %v, want %v", k, got, want)
			continue
		}
		for i := range got {
			if got[i] != want[i] {
				t.Errorf("%s: %v, want %v", k, got, want)
			}
		}
	}
	for k := range NumCats { // nothing is lost or counted twice
		if _, total := Places(res.Root, k, h); total != res.Cats[k] {
			t.Errorf("%s: %d, want %d", k, total, res.Cats[k])
		}
	}
	if got := KindsOf(res.Root); got != res.Cats {
		t.Errorf("%v, want %v", got, res.Cats)
	}
}
