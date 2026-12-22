package ui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"diskwise/internal/clean"
	"diskwise/internal/rules"
	"diskwise/internal/scan"
	"diskwise/internal/update"
)

func press(m *model, keys ...string) {
	for _, k := range keys {
		m.key(k)
	}
}

// drain runs commands the way the program would, until nothing moves.
func drain(m *model, cmd tea.Cmd) {
	for queue := []tea.Cmd{cmd}; len(queue) > 0; {
		cmd, queue = queue[0], queue[1:]
		if cmd == nil {
			continue
		}
		msg := cmd()
		if b, ok := msg.(tea.BatchMsg); ok {
			queue = append(queue, b...)
			continue
		}
		_, next := m.Update(msg)
		queue = append(queue, next)
		_ = m.render()
	}
}

const fixtureFiles = 4

func fixture(t *testing.T) *model {
	t.Helper()
	h, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	files := []string{".cache/one/data", ".cache/two/data", ".rustup/toolchains/old/data"}
	if runtime.GOOS != "windows" {
		files = append(files, "work/evil\x1b[31m\nname")
	} else {
		files = append(files, "work/file")
	}
	data := []byte(strings.Repeat("0123456789abcdef", rules.MinSize/16+4096))
	for _, p := range files {
		p = filepath.Join(h, p)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, data, 0o644); err != nil {
			t.Fatal(err)
		}
	}
	return load(t, h, clean.User{Home: h, UID: os.Getuid(), GID: os.Getgid()})
}

func load(t *testing.T, root string, u clean.User) *model {
	t.Helper()
	m := newModel([]string{root}, u)
	res, err := scan.Scan(context.Background(), root, nil)
	if err != nil {
		t.Fatal(err)
	}
	m.Update(tea.WindowSizeMsg{Width: 120, Height: 36})
	m.Update(scannedMsg{res: res, finds: rules.Detect(context.Background(), res.Root, u), big: scan.BigFiles(res.Root, 300),
		vol: scan.VolumeOf(root), vols: scan.Volumes()})
	return m
}

func TestEveryScreenFits(t *testing.T) {
	m := fixture(t)
	m.up, m.latest = &update.Updater{Current: "1.0.0"}, "1.1.0"
	for _, size := range [][2]int{{60, 16}, {80, 24}, {99, 30}, {100, 30}, {120, 36}, {220, 60}} {
		m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		for tab := range numTabs + 1 {
			if m.inKind = tab == numTabs; m.inKind {
				tab = tabOverview
				m.openKind(scan.CatCache)
			}
			for _, o := range []overlay{overlayNone, overlayConfirm, overlayHelp, overlayVolumes} {
				m.tab, m.overlay = tab, o
				if o == overlayConfirm {
					m.pickDisks()
					m.overlay = o
					m.pending = []job{{title: "x", size: 1, again: rules.Download, paths: []string{"/x"}}}
				}
				lines := strings.Split(m.render(), "\n")
				name := fmt.Sprintf("%v tab %d overlay %d", size, tab, o)
				if len(lines) != size[1] {
					t.Errorf("%s: %d lines", name, len(lines))
				}
				for i, l := range lines {
					if w := ansi.StringWidth(l); w > size[0] {
						t.Errorf("%s line %d: %d cells", name, i, w)
					}
				}
			}
		}
	}
}

func TestCleanByLevel(t *testing.T) {
	m := fixture(t)
	press(m, "3", "right")
	if m.level != rules.Leftovers || len(m.marked) != 2 {
		t.Fatalf("level %d marked %d, want the 2 caches", m.level, len(m.marked))
	}
	press(m, "right", "right", "right", "right")
	if m.level != rules.MaxCleaned || len(m.marked) != 2 {
		t.Fatalf("level %d marked %d: a toolchain changed today must not be marked", m.level, len(m.marked))
	}
	press(m, "c", "n")
	if m.pending != nil || m.overlay != overlayNone {
		t.Fatal("n must cancel")
	}
	if len(m.finds) != 3 {
		t.Fatalf("%d findings, want 3", len(m.finds))
	}
	press(m, "c")
	before := m.res.Root.Size
	drain(m, m.key("y"))
	if m.failed {
		t.Fatal(m.status)
	}
	if m.working || len(m.finds) != 1 || m.freed != before-m.res.Root.Size || m.freed < 2*rules.MinSize {
		t.Errorf("working %v, %d findings left, freed %d", m.working, len(m.finds), m.freed)
	}
	if e, err := os.ReadDir(filepath.Join(m.user.Home, ".cache", "one")); err != nil || len(e) != 0 {
		t.Errorf("cache folder must stay, empty: %v %v", e, err)
	}
	if _, err := os.Stat(m.user.Home + "/.rustup/toolchains/old/data"); err != nil {
		t.Error("an unmarked item was removed")
	}
	if len(m.big) != fixtureFiles-2 {
		t.Errorf("big files still list deleted ones: %d", len(m.big))
	}
}

func TestCleanTheScannedFolder(t *testing.T) {
	h := fixture(t).user.Home
	m := load(t, filepath.Join(h, ".cache", "one"), clean.User{Home: h, UID: os.Getuid(), GID: os.Getgid()})
	press(m, "3", "right", "c")
	drain(m, m.key("y"))
	if m.failed || m.res.Root.Size >= rules.MinSize || m.freed < rules.MinSize {
		t.Errorf("%s: size %d, freed %d", m.status, m.res.Root.Size, m.freed)
	}
	press(m, "2", "left", "enter")
	_ = m.render()
}

func TestTrashIsEmptiedFirst(t *testing.T) {
	m := fixture(t)
	m.finds = []*rules.Finding{
		{Info: rules.Info{Title: "big", Risk: rules.Careful}, Nodes: []*scan.Node{{Name: "/a", Size: 9}}},
		{Info: rules.Info{Title: "trash", Risk: rules.Careful}, Purge: true, Nodes: []*scan.Node{{Name: "/b", Size: 1}}},
	}
	m.marked = map[*rules.Finding]bool{m.finds[0]: true, m.finds[1]: true}
	press(m, "3", "c")
	if len(m.pending) != 2 || !m.pending[0].purge {
		t.Errorf("%+v", m.pending)
	}
}

func TestGroupsAndFilter(t *testing.T) {
	m := fixture(t)
	press(m, "3")
	// Leftovers, App cache x2, Old files, Rust toolchain
	if len(m.rowList) != 4 {
		t.Fatalf("%d rows: %+v", len(m.rowList), m.rowList)
	}
	press(m, "down", "enter")
	if len(m.rowList) != 6 {
		t.Fatalf("enter must unfold the group: %d rows", len(m.rowList))
	}
	press(m, "down", "space")
	if len(m.marked) != 1 {
		t.Errorf("space marked %d", len(m.marked))
	}
	press(m, "g", "space")
	if len(m.marked) != 2 {
		t.Errorf("space on a level marked %d", len(m.marked))
	}
	press(m, "space", "g", "space")
	press(m, "g", "enter")
	if len(m.rowList) != 3 {
		t.Errorf("enter must close the level: %d rows", len(m.rowList))
	}
	press(m, "/", "R", "u", "s", "t", "q")
	if m.filter != "Rustq" || len(m.rowList) != 0 {
		t.Errorf("filter %q, %d rows", m.filter, len(m.rowList))
	}
	press(m, "backspace", "enter")
	if len(m.rowList) != 2 {
		t.Errorf("filter %q, %d rows", m.filter, len(m.rowList))
	}
	press(m, "esc")
	if m.filter != "" || len(m.rowList) != 3 {
		t.Error("esc must clear the filter")
	}
}

func TestPickDisks(t *testing.T) {
	m := fixture(t)
	m.volumes = []scan.Volume{{Name: "System disk", Path: scan.SystemRoot()}, {Name: "ssd", Path: "/Volumes/ssd"}}
	m.roots = []string{scan.SystemRoot()}
	press(m, "v")
	if m.overlay != overlayVolumes || !m.picked[scan.SystemRoot()] || m.picked["/Volumes/ssd"] {
		t.Fatal("the current disk must be marked")
	}
	press(m, "down", "space", "enter") // the returned scan command is not run
	if len(m.roots) != 2 || m.overlay != overlayNone || m.res != nil {
		t.Errorf("roots %v", m.roots)
	}
	press(m, "v", "esc")
	if len(m.roots) != 2 {
		t.Error("esc must change nothing")
	}
	m.cancel()
}

func TestExploreNavigation(t *testing.T) {
	m := fixture(t)
	press(m, "2", "enter")
	if m.dir == m.res.Root {
		t.Fatal("enter did not open the folder")
	}
	opened := m.dir
	press(m, "left")
	if m.dir != m.res.Root || m.selected() != opened {
		t.Error("left must go up with the same folder selected")
	}
	press(m, "G", "down", "g", "up", "pgdown", "4", "enter")
	if m.tab != tabExplore || m.selected() == nil || m.selected().Dir {
		t.Error("enter on a big file must show it in Explore")
	}
	press(m, "2", "backspace", "backspace", "backspace", "backspace")
	press(m, "1", "x")
	if m.overlay != overlayNone {
		t.Error("x must do nothing in Overview")
	}
}

// Clicks go where the text is on screen.
func TestClickOverview(t *testing.T) {
	m := fixture(t)
	click := func(text string) {
		t.Helper()
		for y, l := range strings.Split(ansi.Strip(m.render()), "\n") {
			if i := strings.Index(l, text); y > 0 && i >= 0 {
				m.Update(tea.MouseClickMsg{X: ansi.StringWidth(l[:i]), Y: y, Button: tea.MouseLeft})
				return
			}
		}
		t.Fatalf("%q is not on screen", text)
	}
	for _, w := range []int{80, 120} {
		m.Update(tea.WindowSizeMsg{Width: w, Height: 40})
		m.tab, m.inKind = tabOverview, false
		click("Caches, logs & temp")
		if !m.inKind || m.kind != scan.CatCache || len(m.inRows) < 3 {
			t.Fatalf("width %d: kind %v %s, %d places", w, m.inKind, m.kind, len(m.inRows))
		}
		click(filepath.Join("cache", "two")) // selects
		if m.tab != tabOverview || m.selected().Name != "two" {
			t.Fatalf("width %d: %s selected", w, m.selected().Name)
		}
		click(filepath.Join("cache", "two")) // opens
		if m.tab != tabExplore || m.selected().Name != "two" {
			t.Fatalf("width %d: tab %d", w, m.tab)
		}
		press(m, "1", "esc")
		if m.inKind {
			t.Fatal("esc must go back")
		}
		click("Old files")
		if r := m.rowList[m.cur[tabClean].at]; m.tab != tabClean || r.level != rules.OldFiles {
			t.Fatalf("width %d: tab %d level %d", w, m.tab, r.level)
		}
	}
	m.tab = tabOverview
	click("App cache")
	if r := m.rowList[m.cur[tabClean].at]; r.title != "App cache" {
		t.Errorf("%+v", r)
	}
	m.tab, m.link = tabOverview, 0
	_ = m.render()
	press(m, "enter")
	if !m.inKind {
		t.Error("enter must open the first kind")
	}
}

// The chart follows the marks, shrinks while cleaning, and ends empty.
func TestLiveChart(t *testing.T) {
	m := fixture(t)
	m.tab = tabClean
	click := func(key string) {
		t.Helper()
		_ = m.render()
		for _, b := range m.buttons {
			if b.key == key {
				_, cmd := m.Update(tea.MouseClickMsg{X: b.x, Y: b.y, Button: tea.MouseLeft})
				drain(m, cmd)
				return
			}
		}
		t.Fatalf("no button for %q", key)
	}
	sum := func() (n int64) {
		for _, v := range m.live.marked {
			n += int64(v)
		}
		return n
	}
	click(levelKey + "1")
	if m.level != rules.Leftovers || sum() < 2*rules.MinSize {
		t.Fatalf("level %d, chart %d", m.level, sum())
	}
	before := m.res.Cats[scan.CatCache]
	click("c")
	click("y")
	if m.working || sum() != 0 || len(m.jobs) != 2 || m.jobs[0].gone < rules.MinSize {
		t.Fatalf("working %v, chart %d, jobs %+v", m.working, sum(), m.jobs)
	}
	if got := before - m.res.Cats[scan.CatCache]; got != m.freed {
		t.Errorf("caches shrank by %d, freed %d", got, m.freed)
	}
	if !strings.Contains(m.render(), "✓ Freed") {
		t.Error("the result is not shown")
	}
}

// A category lists what can go before the rest, and cleans it from there.
func TestCleanInKind(t *testing.T) {
	m := fixture(t)
	for k := range scan.NumCats {
		m.openKind(k)
		if m.inTotal != m.res.Cats[k] {
			t.Errorf("%s: %d listed of %d", k, m.inTotal, m.res.Cats[k])
		}
	}
	m.openKind(scan.CatCache)
	if m.inRows[0].part != partClean || len(m.inRows[0].items) != 2 {
		t.Fatalf("%+v", m.inRows)
	}
	press(m, "g", "space")
	if len(m.marked) != 2 {
		t.Fatalf("space on the first line marked %d", len(m.marked))
	}
	press(m, "g", "down", "space", "c")
	if len(m.pending) != 1 {
		t.Fatalf("%d pending, want 1", len(m.pending))
	}
	drain(m, m.key("y"))
	if m.failed || m.freed < rules.MinSize || len(m.finds) != 2 || m.inTotal != m.res.Cats[scan.CatCache] {
		t.Errorf("%s: freed %d, %d findings", m.status, m.freed, len(m.finds))
	}
	if !strings.Contains(m.render(), "✓ Freed") {
		t.Error("the result is not shown")
	}
}

// x takes a whole folder only when the line stands for all of it.
func TestTrashInKind(t *testing.T) {
	m := fixture(t)
	n := m.res.Root.Child("work")
	m.tab = tabOverview
	set := func(size int64) {
		m.inKind, m.inRows, m.cur[tabOverview] = true, []row{{title: "work", node: n, size: size}}, cursor{}
	}
	set(n.Size)
	press(m, "x")
	if m.overlay != overlayConfirm || len(m.pending) != 1 {
		t.Fatalf("x must ask: %s", m.status)
	}
	press(m, "n")
	set(n.Size - 1)
	press(m, "x")
	if m.overlay != overlayNone || m.tab != tabExplore {
		t.Error("a folder with other things in it must open in Explore")
	}
}

func TestVersion(t *testing.T) {
	m := fixture(t)
	show := func(want string) {
		t.Helper()
		if !strings.Contains(ansi.Strip(m.render()), want) {
			t.Errorf("%q is not on screen", want)
		}
	}
	m.up = &update.Updater{Current: "dev"}
	show("diskwise dev · local build")
	m.up = &update.Updater{Current: "1.0.0", Exe: "/x"}
	show("diskwise 1.0.0 ")
	m.Update(latestMsg{})
	show("diskwise 1.0.0 · latest")
	if press(m, "u"); m.updating {
		t.Error("there is nothing to update to")
	}
	m.Update(latestMsg{version: "1.1.0"})
	show("diskwise 1.0.0 is outdated")
	b := m.buttons[len(m.buttons)-1]
	line := []rune(strings.Split(ansi.Strip(m.render()), "\n")[b.y])
	if got := string(line[b.x : b.x+b.w]); got != " u  Update to 1.1.0 " {
		t.Errorf("the button is at %q", got)
	}
	m.working = true
	if press(m, "u"); m.updating {
		t.Error("a cleanup must end first")
	}
	m.working = false
	m.Update(tea.MouseClickMsg{X: b.x, Y: b.y, Button: tea.MouseLeft})
	if !m.updating {
		t.Error("the button must start the update")
	}
}

// After an update the app shows the same disks and the same list.
func TestResume(t *testing.T) {
	m := fixture(t)
	m.progs = []*scan.Progress{{}}
	m.openKind(scan.CatCache)
	t.Setenv(resumeEnv, "")
	if err := m.saveScreen(); err != nil {
		t.Fatal(err)
	}
	n := newModel(nil, m.user)
	if !n.loadScreen() || len(n.roots) != 1 || n.roots[0] != m.roots[0] || os.Getenv(resumeEnv) != "" {
		t.Fatalf("roots %v", n.roots)
	}
	n.Update(tea.WindowSizeMsg{Width: 120, Height: 36})
	n.Update(scannedMsg{res: m.res, finds: m.finds})
	if !n.inKind || n.kind != scan.CatCache {
		t.Error("the category must open again")
	}
	if newModel(nil, m.user).loadScreen() {
		t.Error("nothing is saved now")
	}
}

func TestNamesCannotSendEscapes(t *testing.T) {
	m := fixture(t)
	m.tab = tabBig
	if strings.Contains(m.render(), "evil\x1b") {
		t.Error("raw escape sequence from a file name on screen")
	}
}

// TestDump prints the screens for a real folder: DUMP=/path go test -run Dump -v
func TestDump(t *testing.T) {
	root := os.Getenv("DUMP")
	if root == "" {
		t.Skip("set DUMP")
	}
	u, err := clean.CurrentUser()
	if err != nil {
		t.Fatal(err)
	}
	m := load(t, root, u)
	for tab := range numTabs {
		m.tab = tab
		if tab == tabClean {
			press(m, "right", "right")
		}
		fmt.Println(ansi.Strip(m.render()))
	}
	m.tab = tabOverview
	for k := range scan.NumCats {
		start := time.Now()
		m.openKind(k)
		took := time.Since(start)
		fmt.Println(ansi.Strip(m.render()), took)
	}
}
