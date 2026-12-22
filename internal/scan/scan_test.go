package scan

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func write(t *testing.T, p string, size int) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	b := make([]byte, size)
	for i := range b {
		b[i] = byte(i*7 + i>>8)
	}
	if err := os.WriteFile(p, b, 0o644); err != nil {
		t.Fatal(err)
	}
}

func check(t *testing.T, n *Node) {
	t.Helper()
	if !n.Dir {
		return
	}
	size, files := n.SmallSize, n.SmallCount
	for _, c := range n.Children {
		check(t, c)
		size += c.Size
		files += c.Files
	}
	if size != n.Size || files != n.Files {
		t.Errorf("%s: totals %d/%d, children sum to %d/%d", n.Path(), n.Size, n.Files, size, files)
	}
}

func TestScan(t *testing.T) {
	root := t.TempDir()
	write(t, root+"/a/big.bin", 3<<20)
	write(t, root+"/a/small.txt", 5000)
	write(t, root+"/b/deep/er/x.go", 9000)
	if runtime.GOOS != "windows" { // hard links are not known there, and symlinks need rights
		if err := os.Link(root+"/a/big.bin", root+"/b/link.bin"); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(root+"/a", root+"/loop"); err != nil {
			t.Fatal(err)
		}
	}
	write(t, root+"/env/pyvenv.cfg", 10)
	write(t, root+"/tagged/CACHEDIR.TAG", 10)
	res, err := Scan(context.Background(), root, nil)
	if err != nil {
		t.Fatal(err)
	}
	check(t, res.Root)
	if res.Root.Size < 3<<20 || res.Root.Size > 4<<20 {
		t.Errorf("size %d: hard link counted twice or symlink followed", res.Root.Size)
	}
	var cats, ages int64
	for _, v := range res.Cats {
		cats += v
	}
	for _, v := range res.Ages {
		ages += v
	}
	if cats != res.Root.Size || ages != res.Root.Size {
		t.Errorf("categories %d and ages %d must sum to %d", cats, ages, res.Root.Size)
	}

	if res.Root.Child("env").Marks != MarkVenv || res.Root.Child("tagged").Marks != MarkCacheTag {
		t.Error("marker files not recorded")
	}

	a := res.Root.Find(filepath.Join(res.Root.Name, "a"))
	if a == nil {
		t.Fatal("a not found")
	}
	a.Replace(nil)
	check(t, res.Root)
	if res.Root.Find(filepath.Join(res.Root.Name, "a")) != nil {
		t.Error("a still in the tree")
	}
}

func TestFindFromSlash(t *testing.T) {
	sys := SystemRoot()
	root := &Node{Name: sys, Dir: true}
	u := &Node{Name: "Users", Parent: root, Dir: true}
	root.Children = []*Node{u}
	if root.Find(sys+"Users") != u || root.Find(sys) != root || root.Find(sys+"nope") != nil {
		t.Error("Find is wrong at /")
	}
	if u.Path() != sys+"Users" {
		t.Error(u.Path())
	}
}

func TestCancel(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := Scan(ctx, t.TempDir(), nil); err == nil {
		t.Error("a cancelled scan must fail")
	}
}

func TestVolumes(t *testing.T) {
	vs := Volumes()
	if len(vs) == 0 || vs[0].Path != SystemRoot() || vs[0].Total <= 0 || vs[0].Used() <= 0 {
		t.Fatalf("%+v", vs)
	}
	home := t.TempDir()
	if v := VolumeFor(home); !Within(home, v) {
		t.Errorf("%s is not on %s", home, v)
	}
}
