package rules

import (
	"context"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"diskwise/internal/clean"
	"diskwise/internal/scan"
)

func big(t *testing.T, p string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(strings.Repeat("0123456789abcdef", MinSize/16+4096)), 0o644); err != nil {
		t.Fatal(err)
	}
}

func touch(t *testing.T, p, s string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(p, []byte(s), 0o644); err != nil {
		t.Fatal(err)
	}
}

func TestDetectAndClean(t *testing.T) {
	h, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("npm_config_cache", filepath.Join(h, "elsewhere"))
	app := h + "/code/app"
	touch(t, app+"/package.json", "{}")
	touch(t, app+"/.gitignore", "node_modules\n")
	big(t, app+"/node_modules/x/data")
	big(t, app+"/dist/kept") // not ignored by git: must not be offered
	if out, err := exec.Command("git", "init", app).CombinedOutput(); err != nil {
		t.Fatalf("%v %s", err, out)
	}
	big(t, h+"/code/plain/node_modules/data") // no package.json
	touch(t, h+"/.tool/package.json", "{}")   // a tool's own folder
	big(t, h+"/.tool/node_modules/data")
	big(t, h+"/.npm/_cacache/data")              // cache that moved
	big(t, h+"/.cache/some.app/data")            // cache of an unknown app
	big(t, h+"/Library/Caches/com.apple.x/data") // Apple's own
	big(t, h+"/code/out/Build/data")             // Xcode output with any name
	touch(t, h+"/code/out/ModuleCache.noindex/x", "x")
	touch(t, h+"/code/py/anyname/pyvenv.cfg", "") // virtual environment with any name
	big(t, h+"/code/py/anyname/lib/data")
	touch(t, h+"/code/tool/x/CACHEDIR.TAG", "")
	big(t, h+"/code/tool/x/data")
	touch(t, h+"/code/repo/.claude/worktrees/a/Cargo.toml", "") // copy made by an agent
	big(t, h+"/code/repo/.claude/worktrees/a/target/data")

	touch(t, h+"/code/runner/lib/node_modules/npm/package.json", "{}") // an installed program
	big(t, h+"/code/runner/lib/node_modules/npm/node_modules/data")
	touch(t, h+"/code/rel/Cargo.toml", "")
	big(t, h+"/code/rel/target/bundle/app.dmg")

	res, err := scan.Scan(context.Background(), h, nil)
	if err != nil {
		t.Fatal(err)
	}
	u := clean.User{Home: h, UID: os.Getuid(), GID: os.Getgid()}
	got := map[string]*Finding{}
	for _, f := range Detect(context.Background(), res.Root, u) {
		got[filepath.ToSlash(strings.TrimPrefix(f.Path, h))] = f
	}
	want := map[string]Level{
		"/code/app/node_modules": Downloads, "/.npm/_cacache": Downloads, "/.cache/some.app": Leftovers, "/code/out": Builds,
		"/code/py/anyname": Downloads, "/code/tool/x": Downloads, "/code/repo/.claude/worktrees/a/target": Builds, "/code/rel/target": OldFiles,
	}
	for p, l := range want {
		if got[p] == nil {
			t.Errorf("%s not found", p)
		} else if got[p].Level() != l {
			t.Errorf("%s is level %d, want %d", p, got[p].Level(), l)
		}
	}
	for p := range got {
		if want[p] == NoLevel {
			t.Errorf("%s must not be offered", p)
		}
	}
	if t.Failed() {
		t.FailNow()
	}
	if got["/.npm/_cacache"].Note == "" {
		t.Error("no note about the moved cache")
	}
	if got["/code/app/node_modules"].Auto(MaxCleaned) || !got["/.cache/some.app"].Auto(Leftovers) || got["/.npm/_cacache"].Auto(Builds) {
		t.Error("levels must skip new project files, and take caches up to their level")
	}
	delete(got, "/code/rel/target") // would go to the real trash
	for p, f := range got {
		if err := f.Clean(u); err != nil {
			t.Errorf("clean %s: %v", p, err)
		}
	}
	if _, err := os.Stat(app + "/node_modules"); err == nil {
		t.Error("node_modules still there")
	}
	for _, p := range []string{"/.npm/_cacache", "/code/app/dist/kept", "/code/app/package.json", "/Library/Caches/com.apple.x/data"} {
		if _, err := os.Stat(h + p); err != nil {
			t.Errorf("%s must stay", p)
		}
	}
}

// These look like caches and are not.
func TestLookAlikes(t *testing.T) {
	h, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for i := range 256 { // the layout of a restic backup, and of Go's cache
		touch(t, fmt.Sprintf("%s/code/backup/data/%02x/x", h, i), "x")
	}
	big(t, h+"/code/backup/data/00/pack")
	touch(t, h+"/code/project/pyvenv.cfg", "") // python -m venv .
	touch(t, h+"/code/project/main.py", "")
	big(t, h+"/code/project/lib/data")
	big(t, h+"/.cache/JetBrains/Idea/LocalHistory/data")
	big(t, h+"/.cache/rclone/vfs/data")
	big(t, h+"/.cache/huggingface/other/data")
	big(t, h+"/.cache/odd/repo/.git/data")
	big(t, h+"/mine/my-model/data")
	t.Setenv("HF_HUB_CACHE", filepath.Join(h, "mine"))
	big(t, h+"/.cache/JetBrains/Idea/caches/data")

	res, err := scan.Scan(context.Background(), h, nil)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]Level{}
	for _, f := range Detect(context.Background(), res.Root, clean.User{Home: h, UID: os.Getuid(), GID: os.Getgid()}) {
		got[filepath.ToSlash(strings.TrimPrefix(f.Path, h))] = f.Level()
	}
	want := map[string]Level{"/mine": OldFiles, "/.cache/odd": OldFiles, "/.cache/JetBrains/Idea/caches": Builds}
	if !maps.Equal(got, want) {
		t.Errorf("have %v, want %v", got, want)
	}
}

func TestChangedAfterScan(t *testing.T) {
	h, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	touch(t, h+"/app/package.json", "")
	big(t, h+"/app/node_modules/data")
	old := time.Now().Add(-time.Hour)
	if err := os.Chtimes(h+"/app/node_modules/data", old, old); err != nil {
		t.Fatal(err)
	}
	res, err := scan.Scan(context.Background(), h, nil)
	if err != nil {
		t.Fatal(err)
	}
	u := clean.User{Home: h, UID: os.Getuid(), GID: os.Getgid()}
	fs := Detect(context.Background(), res.Root, u)
	touch(t, h+"/app/node_modules/new", "x")
	if len(fs) != 1 || fs[0].Clean(u) == nil {
		t.Errorf("must refuse a folder that changed: %+v", fs)
	}
}

func TestOpenFilesAreKept(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("Windows refuses by itself")
	}
	h, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	p := h + "/.cache/app/data"
	big(t, p)
	cmd := exec.Command("tail", "-f", p)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	defer func() { _ = cmd.Process.Kill(); _ = cmd.Wait() }()
	for range 50 {
		if readOpenFiles()[p] != "" {
			break
		}
		time.Sleep(100 * time.Millisecond)
	}
	openMu.Lock()
	openList = nil
	openMu.Unlock()
	res, err := scan.Scan(context.Background(), h, nil)
	if err != nil {
		t.Fatal(err)
	}
	u := clean.User{Home: h, UID: os.Getuid(), GID: os.Getgid()}
	fs := Detect(context.Background(), res.Root, u)
	if len(fs) != 1 || fs[0].InUse != "tail" || fs[0].Auto(MaxCleaned) || fs[0].Clean(u) == nil {
		t.Errorf("a cache in use must not be cleaned: %+v", fs)
	}
	if _, err := os.Stat(p); err != nil {
		t.Error("deleted a file in use")
	}
}

func TestProjectArea(t *testing.T) {
	if runtime.GOOS == "windows" {
		for p, want := range map[string]bool{`C:\`: true, `C:\Users\me\code`: true, `C:\dev`: true, `D:\code`: true,
			`C:\Windows`: false, `C:\Users\me\AppData`: false, `C:\Users\other`: false, `C:\Program Files`: false} {
			if projectArea(p, `C:\`, `C:\Users\me`) != want {
				t.Errorf("projectArea(%s) != %v", p, want)
			}
		}
		return
	}
	for p, want := range map[string]bool{
		"/": true, "/Users": true, "/Users/me": true, "/Users/me/code": true, "/Volumes/x/code": true,
		"/Users/me/Library": false, "/opt/homebrew": false, "/System": false, "/private": false,
	} {
		if projectArea(p, "/", "/Users/me") != want {
			t.Errorf("projectArea(%s) != %v", p, want)
		}
	}
}

func TestExplain(t *testing.T) {
	h := filepath.FromSlash("/Users/me")
	for p, want := range map[string]string{
		"/.ssh": "SSH keys", "/.npm/_cacache/deep/er": "npm download cache",
		"/code/x/.git/objects": "Git history", "/code": "",
	} {
		if in, _ := Explain(h+filepath.FromSlash(p), h); in.Title != want {
			t.Errorf("Explain(%s) = %q, want %q", p, in.Title, want)
		}
	}
	sys, want := "/System/Library", "macOS system files"
	if runtime.GOOS == "windows" {
		sys, want = scan.SystemRoot()+`windows\System32`, "Windows"
	}
	if in, _ := Explain(sys, h); in.Title != want || in.Level() != NoLevel {
		t.Errorf("Explain(%s) = %q", sys, in.Title)
	}
}

// Every rule must have a full hint: that is what the tool is for.
func TestCatalogIsComplete(t *testing.T) {
	all := []Info{names[".git"], derivedData, taggedCache, pythonEnv}
	for _, r := range append(append([]Rule{}, catalog...), places...) {
		all = append(all, r.Info)
		if len(r.Paths) == 0 {
			t.Errorf("%s has no paths", r.Title)
		}
		for _, p := range r.Paths {
			if _, err := path.Match(p, ""); err != nil || p != strings.TrimSuffix(p, "/") {
				t.Errorf("%s: bad pattern %q", r.Title, p)
			}
		}
	}
	for _, a := range artifacts {
		all = append(all, a.Info)
	}
	level := map[string]Level{}
	for _, in := range all {
		if in.Title == "" || in.What == "" || in.Lose == "" || in.Back == "" || in.Again == AgainUnknown {
			t.Errorf("incomplete hint: %+v", in)
		}
		if l, ok := level[in.Title]; ok && l != in.Level() && in.Title != "Xcode build output" {
			t.Errorf("%s has two levels: %d and %d", in.Title, l, in.Level())
		}
		level[in.Title] = in.Level()
	}
}

// No rule may match a disk, the home folder or a folder above them.
func TestNoRuleTakesTooMuch(t *testing.T) {
	sys, home := scan.SystemRoot(), filepath.FromSlash("/Users/me")
	if runtime.GOOS == "windows" {
		home = sys + `Users\me`
	}
	for _, r := range append(append([]Rule{}, catalog...), places...) {
		if r.Risk == Keep {
			continue
		}
		for _, p := range r.Paths {
			for _, dir := range []string{sys, filepath.Dir(home), home} {
				if parts, ok := below(place(p, home), dir); ok && len(parts) == 0 {
					t.Errorf("%s: %q matches %s", r.Title, p, dir)
				}
			}
		}
	}
}
