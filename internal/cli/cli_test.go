package cli

import (
	"bytes"
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"diskwise/internal/clean"
	"diskwise/internal/rules"
)

func TestOptions(t *testing.T) {
	for _, args := range [][]string{{"summary", "--bad"}, {"ls", "-n"}, {"ls", "-n", "-3"}, {"summary", "--yes"}, {"clean"}, {"clean", "--level", "5"}, {"clean", "--level", "1", "/x"}, {"summary", "--level", "1"}, {"explain"}, {"ls", "/a", "/b"}} {
		if err := Run(context.Background(), &bytes.Buffer{}, clean.User{Home: filepath.FromSlash("/Users/me")}, args); err == nil {
			t.Errorf("%v must fail", args)
		}
	}
}

func TestExplainJSON(t *testing.T) {
	var b bytes.Buffer
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if err := Run(context.Background(), &b, clean.User{Home: home}, []string{"explain", filepath.Join(home, ".ssh"), "--json"}); err != nil {
		t.Fatal(err)
	}
	var v map[string]any
	if err := json.Unmarshal(b.Bytes(), &v); err != nil || v["level_name"] != "Keep" {
		t.Errorf("%v %v", err, v)
	}
}

// TestCleanNeedsYes scans the disk that holds the temp folder, so it is only
// quick where that disk is small. Set DISKWISE_SLOW=1 to run it.
func TestCleanNeedsYes(t *testing.T) {
	if os.Getenv("DISKWISE_SLOW") == "" {
		t.Skip("set DISKWISE_SLOW=1")
	}
	h, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p := filepath.Join(h, ".cache", "one")
	if err := os.MkdirAll(p, 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p+"/data", []byte(strings.Repeat("0123456789abcdef", rules.MinSize/16+4096)), 0o644); err != nil {
		t.Fatal(err)
	}
	run := func(args ...string) (string, error) {
		var b bytes.Buffer
		a := &app{ctx: context.Background(), out: &b, user: clean.User{Home: h, UID: os.Getuid(), GID: os.Getgid()}, args: []string{p}, yes: len(args) > 0}
		err := a.clean()
		return b.String(), err
	}
	if out, err := run(); err != nil || !strings.Contains(out, "Nothing was changed") {
		t.Fatal(out, err)
	}
	if _, err := os.Stat(p + "/data"); err != nil {
		t.Fatal("cleaned without --yes")
	}
	if out, err := run("--yes"); err != nil {
		t.Fatal(out, err)
	}
	if _, err := os.Stat(p + "/data"); err == nil {
		t.Error("--yes did not clean")
	}
	if _, err := os.Stat(p); err != nil {
		t.Error("the cache folder must stay")
	}
}

func TestScanIsKept(t *testing.T) {
	a := &app{ctx: context.Background(), cacheDir: t.TempDir()}
	root := t.TempDir()
	if _, err := a.scan(root); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(a.cacheFile(root)); err != nil {
		t.Error(err)
	}
}
