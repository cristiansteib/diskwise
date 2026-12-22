//go:build unix

package clean

import (
	"os"
	"path/filepath"
	"testing"
)

func TestCheckRefuses(t *testing.T) {
	u := testUser(t)
	h := u.Home
	if err := os.Symlink(h+"/Documents", h+"/proj/docs"); err != nil {
		t.Fatal(err)
	}
	for _, p := range []string{"/", "", "relative", "/Users", "/System", "/System/Library", "/usr/bin", "/USR/bin", "/etc/hosts",
		"/Applications", "/Library", "/private", "/private/var", h, filepath.Dir(h), h + "/", h + "/proj/../.ssh",
		h + "/Library", h + "/library", h + "/Library/Caches", h + "/Documents", h + "/.ssh", h + "/.ssh/id", h + "/.Trash",
		h + "/proj/docs/work", h + "/missing"} {
		if u.Check(p) == nil {
			t.Errorf("Check(%q) allows it", p)
		}
	}
	for _, p := range []string{h + "/Library/Caches/app", h + "/Documents/work", h + "/proj/node_modules", h + "/proj/docs"} {
		if err := u.Check(p); err != nil {
			t.Errorf("Check(%q): %v", p, err)
		}
	}
}

func TestMoveIntoKeepsBoth(t *testing.T) {
	u := testUser(t)
	for range 2 {
		p := u.Home + "/f"
		if err := os.WriteFile(p, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		if _, err := moveInto(u.Home+"/.Trash", p); err != nil {
			t.Fatal(err)
		}
	}
	if e, _ := os.ReadDir(u.Home + "/.Trash"); len(e) != 2 {
		t.Errorf("want 2 files in the trash, have %d", len(e))
	}
}

func TestMounts(t *testing.T) {
	if len(mountPoints()) == 0 || mountIn("/") == "" {
		t.Error("no mounts found")
	}
	if m := mountIn(t.TempDir()); m != "" {
		t.Error(m)
	}
}
