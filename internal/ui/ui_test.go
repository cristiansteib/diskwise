package ui

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	tea "charm.land/bubbletea/v2"
	"github.com/charmbracelet/x/ansi"

	"diskwise/internal/clean"
	"diskwise/internal/rules"
	"diskwise/internal/scan"
)

func press(m *model, keys ...string) {
	for _, k := range keys {
		m.key(k)
	}
}

// drain runs a command chain the way the program would.
func drain(m *model, cmd tea.Cmd) {
	for cmd != nil {
		_, cmd = m.Update(cmd())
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
	for _, size := range [][2]int{{60, 16}, {80, 24}, {99, 30}, {100, 30}, {120, 36}, {220, 60}} {
		m.Update(tea.WindowSizeMsg{Width: size[0], Height: size[1]})
		for tab := range numTabs {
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
}
