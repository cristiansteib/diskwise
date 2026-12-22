package clean

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func testUser(t *testing.T) User {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, d := range []string{"Library/Caches/app/x", ".ssh", "Documents/work", "proj/node_modules/a", ".Trash"} {
		if err := os.MkdirAll(filepath.Join(home, d), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	return User{Home: home, UID: os.Getuid(), GID: os.Getgid()}
}

func TestDeleteAndEmpty(t *testing.T) {
	u := testUser(t)
	caches := filepath.Join(u.Home, "Library", "Caches")
	if runtime.GOOS != "windows" {
		if err := os.Symlink(u.Home+"/Documents", caches+"/link"); err != nil {
			t.Fatal(err)
		}
	}
	if err := u.Empty(caches); err != nil {
		t.Fatal(err)
	}
	if e, err := os.ReadDir(caches); err != nil || len(e) != 0 {
		t.Errorf("Caches must exist and be empty: %v %v", e, err)
	}
	if _, err := os.Stat(u.Home + "/Documents/work"); err != nil {
		t.Error("deleting a symlink deleted its target")
	}
	if err := u.Delete(filepath.Join(u.Home, "proj", "node_modules")); err != nil {
		t.Error(err)
	}
	if u.Delete(filepath.Join(u.Home, ".ssh")) == nil {
		t.Error("deleted .ssh")
	}
}

func TestTrash(t *testing.T) {
	if os.Getenv("CI") == "" {
		t.Skip("moves a file to the real trash; runs in CI")
	}
	u := testUser(t)
	if runtime.GOOS != "windows" {
		real, err := CurrentUser() // the trash tool needs the real home
		if err != nil {
			t.Fatal(err)
		}
		dir, err := os.MkdirTemp(real.Home, "diskwise-test-")
		if err != nil {
			t.Fatal(err)
		}
		defer os.RemoveAll(dir)
		u = real
		p := filepath.Join(dir, "file")
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := u.Trash(p); err != nil {
			t.Fatal(err)
		}
		if _, err := os.Lstat(p); err == nil {
			t.Error("still there")
		}
		return
	}
	p := filepath.Join(u.Home, "proj", "node_modules")
	if err := u.Trash(p); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Lstat(p); err == nil {
		t.Error("still there")
	}
}
