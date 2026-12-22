package scan

import (
	"bytes"
	"context"
	"errors"
	"path/filepath"
	"testing"
)

func TestCodec(t *testing.T) {
	root := t.TempDir()
	write(t, root+"/a/big.bin", 3<<20)
	write(t, root+"/b/x.go", 9000)
	want, err := Scan(context.Background(), root, nil)
	if err != nil {
		t.Fatal(err)
	}
	want.Root.Child("b").Kinds = &[NumCats]int64{CatCode: 12288}
	var b bytes.Buffer
	if err := Write(&b, want); err != nil {
		t.Fatal(err)
	}
	data := b.Bytes()
	got, err := Read(bytes.NewReader(data))
	if err != nil {
		t.Fatal(err)
	}
	check(t, got.Root)
	if got.Root.Size != want.Root.Size || got.Cats != want.Cats || got.Ages != want.Ages || len(got.Exts) != len(want.Exts) ||
		got.Root.Find(filepath.Join(want.Root.Name, "a", "big.bin")) == nil {
		t.Errorf("result changed: %+v", got)
	}
	if KindsOf(got.Root) != KindsOf(want.Root) {
		t.Error("kinds of small files are lost")
	}
	if _, err := Read(bytes.NewReader(data[:len(data)-3])); err == nil {
		t.Error("cut data must fail")
	}
	if _, err := Read(bytes.NewReader(append([]byte("xiskwise-scan 0\n"), data...))); !errors.Is(err, ErrFormat) {
		t.Error(err)
	}
}

func TestJoin(t *testing.T) {
	leaf := func(root string, size int64) *Result {
		root = filepath.FromSlash(root)
		n := &Node{Name: root, Dir: true, Size: size, Files: 1}
		n.Children = []*Node{{Name: "f", Parent: n, Size: size, Files: 1}}
		return &Result{Root: n, Cats: [NumCats]int64{size}, Exts: []ExtStat{{"go", size, 1}}}
	}
	for _, first := range []string{"/", "/Volumes/a"} {
		r := Join([]*Result{leaf("/Volumes/b", 5), leaf(first, 10)})
		check(t, r.Root)
		if r.Root.Size != 15 || r.Cats[0] != 15 || r.Exts[0].Size != 15 {
			t.Errorf("%s: sizes %d %d", first, r.Root.Size, r.Cats[0])
		}
		if n := r.Root.Find(filepath.FromSlash("/Volumes/b/f")); n == nil || n.Path() != filepath.FromSlash("/Volumes/b/f") {
			t.Errorf("%s: disk b is not at its place", first)
		}
	}
}
